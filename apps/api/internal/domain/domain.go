// Package domain define las entidades y los errores de negocio del servicio.
// No depende de ningún otro paquete interno: es la base del grafo de dependencias.
package domain

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// Estado de una extracción.
type Estado string

const (
	EstadoProcesando Estado = "procesando"
	EstadoCompletado Estado = "completado"
	EstadoFallido    Estado = "fallido"
)

// Valido indica si e es un estado conocido.
func (e Estado) Valido() bool {
	switch e {
	case EstadoProcesando, EstadoCompletado, EstadoFallido:
		return true
	}
	return false
}

// Bloque es una línea de texto detectada por el motor OCR.
type Bloque struct {
	Linea     int     `json:"linea"`
	Texto     string  `json:"texto"`
	Confianza float64 `json:"confianza"`
}

// Resultado es la salida del motor OCR.
type Resultado struct {
	Texto     string
	Confianza float64
	Bloques   []Bloque
}

// Extraccion es el registro persistido de un procesamiento OCR.
type Extraccion struct {
	ID                 uuid.UUID
	DocumentoID        *uuid.UUID
	NombreArchivo      string
	TipoMIME           string
	TamanoBytes        int64
	SHA256             string
	Estado             Estado
	TextoExtraido      string
	ConfianzaPromedio  *float64
	Bloques            []Bloque
	MotivoFallo        *string
	CreadoPor          string
	FechaCreacion      time.Time
	FechaActualizacion time.Time
}

// Actor identifica a quien ejecuta una operación y transporta lo necesario para
// reenviar su identidad a otros servicios (JWT y X-Request-Id).
type Actor struct {
	ID        string
	Token     string
	RequestID string
}

// Tipo clasifica un error de negocio; el handler lo traduce a un estado HTTP.
type Tipo string

const (
	TipoInvalido              Tipo = "invalido"
	TipoNoAutenticado         Tipo = "no_autenticado"
	TipoProhibido             Tipo = "prohibido"
	TipoNoEncontrado          Tipo = "no_encontrado"
	TipoConflicto             Tipo = "conflicto"
	TipoTamanoExcedido        Tipo = "tamano_excedido"
	TipoFormatoNoSoportado    Tipo = "formato_no_soportado"
	TipoNoProcesable          Tipo = "no_procesable"
	TipoDependencia           Tipo = "dependencia"
	TipoDependenciaNoDisponib Tipo = "dependencia_no_disponible"
	TipoTiempoAgotado         Tipo = "tiempo_agotado"
	TipoInterno               Tipo = "interno"
)

// Error es un error de negocio con un detalle seguro para mostrar al cliente.
// La causa interna (Err) nunca se expone en las respuestas.
type Error struct {
	Tipo    Tipo
	Detalle string
	Err     error
}

func (e *Error) Error() string {
	if e.Err != nil {
		return string(e.Tipo) + ": " + e.Detalle + ": " + e.Err.Error()
	}
	return string(e.Tipo) + ": " + e.Detalle
}

func (e *Error) Unwrap() error { return e.Err }

// Nuevo crea un error de negocio.
func Nuevo(tipo Tipo, detalle string) *Error { return &Error{Tipo: tipo, Detalle: detalle} }

// Envolver crea un error de negocio conservando la causa interna para los logs.
func Envolver(tipo Tipo, detalle string, causa error) *Error {
	return &Error{Tipo: tipo, Detalle: detalle, Err: causa}
}

// TipoDe devuelve el tipo del error; los errores desconocidos son TipoInterno.
func TipoDe(err error) Tipo {
	var de *Error
	if errors.As(err, &de) {
		return de.Tipo
	}
	return TipoInterno
}
