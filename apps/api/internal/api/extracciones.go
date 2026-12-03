// Package api contiene las estructuras de request y response del contrato OpenAPI
// (contracts/openapi.yaml). Es la única fuente de verdad de los nombres JSON.
package api

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Permisos que declara cada endpoint (extensión x-permiso del contrato).
const (
	PermisoLeer   = "extracciones:leer"
	PermisoOperar = "extracciones:operar"
)

const (
	LimiteDefecto     = 50
	LimiteMaximo      = 100
	MaxNombreArchivo  = 255
	MaxIdempotencyKey = 128
	MinIdempotencyKey = 8
)

var reIdempotencyKey = regexp.MustCompile(`^[A-Za-z0-9_.:-]+$`)

// BloqueTexto es una línea detectada por el motor OCR.
type BloqueTexto struct {
	Linea     int     `json:"linea" example:"1" minimum:"1"`
	Texto     string  `json:"texto" example:"FACTURA N 1234"`
	Confianza float64 `json:"confianza" example:"0.98" minimum:"0" maximum:"1"`
}

// ExtraccionResponse es la representación pública de una extracción.
type ExtraccionResponse struct {
	ID                uuid.UUID     `json:"id" example:"9b1deb4d-3b7d-4bad-9bdd-2b0d7b3dcb6d"`
	DocumentoID       *uuid.UUID    `json:"documento_id,omitempty" example:"3fa85f64-5717-4562-b3fc-2c963f66afa6"`
	NombreArchivo     string        `json:"nombre_archivo" example:"factura.png" maxLength:"255"`
	Estado            string        `json:"estado" example:"completado" enums:"procesando,completado,fallido"`
	TextoExtraido     string        `json:"texto_extraido" example:"FACTURA N 1234"`
	ConfianzaPromedio *float64      `json:"confianza_promedio,omitempty" example:"0.95" minimum:"0" maximum:"1"`
	Bloques           []BloqueTexto `json:"bloques"`
	MotivoFallo       *string       `json:"motivo_fallo,omitempty" example:"tiempo de procesamiento agotado"`
	FechaCreacion     time.Time     `json:"fecha_creacion" example:"2026-11-23T19:00:00Z"`
}

// CrearExtraccionRequest es la petición multipart de POST /api/v1/extracciones.
// Imagen y DocumentoID no vienen en JSON: el handler los lee del multipart.
type CrearExtraccionRequest struct {
	Imagen         []byte     `json:"-"`
	NombreArchivo  string     `json:"-"`
	DocumentoID    *uuid.UUID `json:"documento_id,omitempty"`
	IdempotencyKey string     `json:"-"`
}

// Validar comprueba las reglas del contrato que no dependen de la imagen en sí.
func (r *CrearExtraccionRequest) Validar() []ErrorCampo {
	var errs []ErrorCampo
	if len(r.Imagen) == 0 && r.DocumentoID == nil {
		errs = append(errs, ErrorCampo{"imagen", "se requiere un archivo 'imagen' o un 'documento_id' de la Bóveda Documental"})
	}
	if r.DocumentoID != nil && r.IdempotencyKey == "" {
		errs = append(errs, ErrorCampo{"Idempotency-Key", "es obligatoria cuando se envía documento_id (la operación modifica datos en la Bóveda)"})
	}
	if r.IdempotencyKey != "" {
		if n := len(r.IdempotencyKey); n < MinIdempotencyKey || n > MaxIdempotencyKey || !reIdempotencyKey.MatchString(r.IdempotencyKey) {
			errs = append(errs, ErrorCampo{"Idempotency-Key", "debe tener entre 8 y 128 caracteres [A-Za-z0-9_.:-]"})
		}
	}
	return errs
}

// ListarExtraccionesQuery son los parámetros de GET /api/v1/extracciones.
type ListarExtraccionesQuery struct {
	Estado         string     `json:"estado,omitempty" enums:"procesando,completado,fallido"`
	Desde          *time.Time `json:"desde,omitempty"`
	Hasta          *time.Time `json:"hasta,omitempty"`
	Limite         int        `json:"limite" minimum:"1" maximum:"100" default:"50"`
	Desplazamiento int        `json:"desplazamiento" minimum:"0" default:"0"`
}

// ParseListarQuery valida los parámetros de consulta y devuelve los errores por campo.
func ParseListarQuery(v url.Values) (ListarExtraccionesQuery, []ErrorCampo) {
	q := ListarExtraccionesQuery{Limite: LimiteDefecto}
	var errs []ErrorCampo
	if s := v.Get("estado"); s != "" {
		switch s {
		case "procesando", "completado", "fallido":
			q.Estado = s
		default:
			errs = append(errs, ErrorCampo{"estado", "debe ser procesando, completado o fallido"})
		}
	}
	for _, p := range []struct {
		nombre string
		dest   **time.Time
	}{{"desde", &q.Desde}, {"hasta", &q.Hasta}} {
		if s := v.Get(p.nombre); s != "" {
			t, err := time.Parse(time.RFC3339, s)
			if err != nil {
				errs = append(errs, ErrorCampo{p.nombre, "debe ser una fecha-hora RFC 3339 (ej. 2026-11-23T19:00:00Z)"})
				continue
			}
			t = t.UTC()
			*p.dest = &t
		}
	}
	if q.Desde != nil && q.Hasta != nil && q.Desde.After(*q.Hasta) {
		errs = append(errs, ErrorCampo{"desde", "no puede ser posterior a 'hasta'"})
	}
	if s := v.Get("limite"); s != "" {
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || n < 1 || n > LimiteMaximo {
			errs = append(errs, ErrorCampo{"limite", "debe ser un entero entre 1 y 100"})
		} else {
			q.Limite = n
		}
	}
	if s := v.Get("desplazamiento"); s != "" {
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || n < 0 || n > 1_000_000 {
			errs = append(errs, ErrorCampo{"desplazamiento", "debe ser un entero mayor o igual a 0"})
		} else {
			q.Desplazamiento = n
		}
	}
	return q, errs
}
