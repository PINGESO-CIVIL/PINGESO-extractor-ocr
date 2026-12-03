// Package service contiene la lógica de negocio. Orquesta Almacen (PostgreSQL),
package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"extractor-ocr/internal/boveda"
	"extractor-ocr/internal/domain"
	"extractor-ocr/internal/ocr"
)

const tiempoCierre = 5 * time.Second

// Servicio implementa los casos de uso de extracción OCR.
type Servicio struct {
	Almacen   domain.Almacen
	Motor     ocr.Motor
	Boveda    boveda.Servicio
	Reloj     func() time.Time
	Log       *slog.Logger
	MaxUpload int64
	Obsoleta  time.Duration
}

// ParamsCrear son los datos de una solicitud de extracción.
type ParamsCrear struct {
	Imagen         []byte // opcional si hay DocumentoID
	NombreArchivo  string
	DocumentoID    *uuid.UUID
	IdempotencyKey string
}

// ResultadoCrear es la extracción creada o, si es una repetición idempotente, la original.
type ResultadoCrear struct {
	Extraccion domain.Extraccion
	Repetida   bool
}

func (s *Servicio) ahora() time.Time {
	if s.Reloj != nil {
		return s.Reloj()
	}
	return time.Now()
}

// Crear ejecuta una extracción OCR completa:
//
//  1. valida la imagen (o la descarga de la Bóveda si solo hay documento_id),
//  2. reserva la Idempotency-Key,
//  3. registra la extracción "procesando" (con auditoría),
//  4. ejecuta el OCR,
//  5. si hay documento_id, envía el resultado a la Bóveda y exige su confirmación,
//  6. marca "completado" (con auditoría). Cualquier fallo deja la extracción "fallido".
func (s *Servicio) Crear(ctx context.Context, actor domain.Actor, p ParamsCrear) (ResultadoCrear, error) {
	if len(p.Imagen) == 0 && p.DocumentoID == nil {
		return ResultadoCrear{}, domain.Nuevo(domain.TipoInvalido, "Se requiere una imagen o un documento_id.")
	}
	if p.DocumentoID != nil && p.IdempotencyKey == "" {
		return ResultadoCrear{}, domain.Nuevo(domain.TipoInvalido, "Idempotency-Key es obligatoria cuando se envía documento_id.")
	}
	if s.MaxUpload > 0 && int64(len(p.Imagen)) > s.MaxUpload {
		return ResultadoCrear{}, domain.Nuevo(domain.TipoTamanoExcedido, "La imagen excede el tamaño máximo permitido.")
	}

	var img ocr.Imagen
	var bruto []byte
	if len(p.Imagen) > 0 {
		var err error
		if img, err = ocr.Preparar(p.Imagen); err != nil {
			return ResultadoCrear{}, err
		}
		bruto = p.Imagen
	}

	hash := huellaPeticion(bruto, p.DocumentoID, p.NombreArchivo)
	clave, repetida, err := s.reservarClave(ctx, actor, p.IdempotencyKey, hash)
	if err != nil {
		return ResultadoCrear{}, err
	}
	if repetida != nil {
		return ResultadoCrear{Extraccion: *repetida, Repetida: true}, nil
	}

	nombre := nombreSeguro(p.NombreArchivo)
	if bruto == nil { // por referencia: se descarga de la Bóveda
		doc, err := s.Boveda.Descargar(ctx, actor, *p.DocumentoID)
		if err != nil {
			s.liberarClave(clave)
			return ResultadoCrear{}, err
		}
		if s.MaxUpload > 0 && int64(len(doc.Contenido)) > s.MaxUpload {
			s.liberarClave(clave)
			return ResultadoCrear{}, domain.Nuevo(domain.TipoTamanoExcedido, "El documento de la Bóveda excede el tamaño máximo permitido.")
		}
		if img, err = ocr.Preparar(doc.Contenido); err != nil {
			s.liberarClave(clave)
			return ResultadoCrear{}, err
		}
		bruto = doc.Contenido
		if p.NombreArchivo == "" {
			nombre = nombreSeguro(doc.Nombre)
		}
	}

	suma := sha256.Sum256(bruto)
	ext, err := s.Almacen.CrearExtraccion(ctx, domain.NuevaExtraccion{
		DocumentoID: p.DocumentoID, NombreArchivo: nombre, TipoMIME: img.MIME,
		TamanoBytes: int64(len(bruto)), SHA256: hex.EncodeToString(suma[:]), CreadoPor: actor.ID,
	}, s.auditoria("extraccion.crear", actor, map[string]any{
		"documento_id": p.DocumentoID, "sha256": hex.EncodeToString(suma[:]), "tamano_bytes": len(bruto),
	}), clave)
	if err != nil {
		s.liberarClave(clave)
		return ResultadoCrear{}, err
	}

	res, err := s.Motor.Extraer(ctx, img.PNG)
	if err != nil {
		return ResultadoCrear{}, s.fallar(ext.ID, actor, clave, motivoOCR(err), err)
	}
	ext.TextoExtraido, ext.Bloques = res.Texto, res.Bloques
	conf := res.Confianza
	ext.ConfianzaPromedio = &conf

	if p.DocumentoID != nil {
		// Una operación que cambia datos de otro servicio solo se confirma si ese servicio la confirma.
		if err := s.Boveda.EnviarResultado(ctx, actor, *p.DocumentoID, ext.ID.String(), ext); err != nil {
			return ResultadoCrear{}, s.fallar(ext.ID, actor, clave, "la Bóveda Documental no confirmó el envío del resultado", err)
		}
	}

	cierre, cancel := context.WithTimeout(context.WithoutCancel(ctx), tiempoCierre)
	defer cancel()
	final, err := s.Almacen.CompletarExtraccion(cierre, ext.ID, res, s.auditoria("extraccion.completar", actor, map[string]any{
		"lineas": len(res.Bloques), "confianza_promedio": res.Confianza,
	}), clave)
	if err != nil {
		s.liberarClave(clave)
		return ResultadoCrear{}, err
	}
	return ResultadoCrear{Extraccion: final}, nil
}

// Obtener devuelve una extracción por id.
func (s *Servicio) Obtener(ctx context.Context, id uuid.UUID) (domain.Extraccion, error) {
	return s.Almacen.ObtenerExtraccion(ctx, id)
}

// Listar devuelve extracciones, de la más reciente a la más antigua.
func (s *Servicio) Listar(ctx context.Context, f domain.FiltroExtracciones) ([]domain.Extraccion, error) {
	return s.Almacen.ListarExtracciones(ctx, f)
}

// Listo indica si la base de datos responde (readiness).
func (s *Servicio) Listo(ctx context.Context) error { return s.Almacen.Ping(ctx) }

// RecuperarObsoletas cierra como fallidas las extracciones que quedaron "procesando"
// por una caída del proceso. Se ejecuta al arrancar.
func (s *Servicio) RecuperarObsoletas(ctx context.Context) (int, error) {
	return s.Almacen.FallarObsoletas(ctx, s.ahora().Add(-s.Obsoleta).UTC(), "sistema")
}

func (s *Servicio) auditoria(accion string, a domain.Actor, det map[string]any) domain.Auditoria {
	return domain.Auditoria{Accion: accion, Actor: a.ID, RequestID: a.RequestID, Detalle: det}
}

// fallar registra el fallo (con un contexto que sobrevive a la cancelación del cliente) y
// devuelve el error que se mostrará, sin detalles internos.
func (s *Servicio) fallar(id uuid.UUID, actor domain.Actor, clave *domain.ClaveIdem, motivo string, causa error) error {
	ctx, cancel := context.WithTimeout(context.Background(), tiempoCierre)
	defer cancel()
	if err := s.Almacen.FallarExtraccion(ctx, id, motivo, s.auditoria("extraccion.fallar", actor, map[string]any{"motivo": motivo}), clave); err != nil {
		s.log().Error("no se pudo registrar el fallo de la extracción", "extraccion_id", id.String(), "error", err.Error())
	}
	var de *domain.Error
	if errors.As(causa, &de) {
		return de
	}
	return domain.Envolver(domain.TipoInterno, "Error interno al procesar la extracción.", causa)
}

func (s *Servicio) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

func motivoOCR(err error) string {
	switch domain.TipoDe(err) {
	case domain.TipoTiempoAgotado:
		return "tiempo de procesamiento OCR agotado"
	case domain.TipoNoProcesable:
		return "el motor OCR no pudo procesar la imagen"
	}
	return "error interno del motor OCR"
}

func huellaPeticion(bruto []byte, doc *uuid.UUID, nombre string) string {
	h := sha256.New()
	if bruto != nil {
		s := sha256.Sum256(bruto)
		h.Write(s[:])
	}
	h.Write([]byte{0})
	if doc != nil {
		h.Write([]byte(doc.String()))
	}
	h.Write([]byte{0})
	h.Write([]byte(nombre))
	return hex.EncodeToString(h.Sum(nil))
}

// nombreSeguro deja solo el nombre base, sin caracteres de control, de hasta 255 caracteres.
func nombreSeguro(n string) string {
	n = strings.ReplaceAll(n, "\\", "/")
	n = filepath.Base(n)
	n = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, n)
	n = strings.TrimSpace(n)
	if n == "" || n == "." || n == "/" {
		return "imagen"
	}
	if r := []rune(n); len(r) > 255 {
		n = string(r[:255])
	}
	return n
}
