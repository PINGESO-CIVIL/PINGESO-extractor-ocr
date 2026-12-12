// Package api contiene los modelos HTTP usados para describir la API con Huma.
package api

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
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
	Linea     int     `json:"linea" example:"1" minimum:"1" doc:"Número de línea detectada."`
	Texto     string  `json:"texto" example:"FACTURA N 1234" doc:"Texto reconocido en la línea."`
	Confianza float64 `json:"confianza" example:"0.98" format:"double" minimum:"0" maximum:"1" doc:"Confianza del motor OCR entre 0 y 1."`
}

// ExtraccionResponse es la representación pública de una extracción.
type ExtraccionResponse struct {
	ID                uuid.UUID     `json:"id" format:"uuid" example:"9b1deb4d-3b7d-4bad-9bdd-2b0d7b3dcb6d" doc:"Identificador UUID de la extracción."`
	DocumentoID       *uuid.UUID    `json:"documento_id,omitempty" format:"uuid" example:"3fa85f64-5717-4562-b3fc-2c963f66afa6" doc:"Identificador UUID opcional del documento en Bóveda."`
	NombreArchivo     string        `json:"nombre_archivo" example:"factura.png" maxLength:"255" doc:"Nombre seguro del archivo procesado."`
	Estado            string        `json:"estado" example:"completado" enum:"procesando,completado,fallido" doc:"Estado actual de la extracción."`
	TextoExtraido     string        `json:"texto_extraido" example:"FACTURA N 1234" doc:"Texto consolidado obtenido por el motor OCR."`
	ConfianzaPromedio *float64      `json:"confianza_promedio,omitempty" example:"0.95" format:"double" minimum:"0" maximum:"1" doc:"Confianza promedio del resultado OCR entre 0 y 1."`
	Bloques           []BloqueTexto `json:"bloques" doc:"Líneas de texto detectadas."`
	MotivoFallo       *string       `json:"motivo_fallo,omitempty" example:"tiempo de procesamiento agotado" doc:"Causa del fallo cuando el estado es fallido."`
	FechaCreacion     time.Time     `json:"fecha_creacion" format:"date-time" example:"2026-11-23T19:00:00Z" doc:"Instante de creación en UTC."`
}

// CrearExtraccionRequest es la petición multipart de POST /api/v1/extracciones.
// Imagen y DocumentoID no vienen en JSON: el handler los lee del multipart.
type CrearExtraccionRequest struct {
	Imagen         []byte     `json:"-"`
	NombreArchivo  string     `json:"-"`
	DocumentoID    *uuid.UUID `json:"documento_id,omitempty"`
	IdempotencyKey string     `json:"-"`
}

// CrearExtraccionFormulario describe los campos multipart de POST /api/v1/extracciones.
type CrearExtraccionFormulario struct {
	Imagen      huma.FormFile `form:"imagen" contentType:"image/png,image/jpeg,image/tiff,image/webp" doc:"Imagen a procesar; máximo 10 MiB."`
	DocumentoID string        `form:"documento_id" format:"uuid" example:"3fa85f64-5717-4562-b3fc-2c963f66afa6" doc:"UUID opcional del documento en Bóveda Documental."`
}

// CrearExtraccionInput describe la cabecera y el cuerpo multipart del endpoint de creación.
type CrearExtraccionInput struct {
	RawBody        huma.MultipartFormFiles[CrearExtraccionFormulario]
	IdempotencyKey string `header:"Idempotency-Key" minLength:"8" maxLength:"128" pattern:"^[A-Za-z0-9_.:-]+$" doc:"Obligatoria cuando se envía documento_id."`
}

// ListarExtraccionesInput describe y valida los parámetros de consulta del listado.
type ListarExtraccionesInput struct {
	Estado         string    `query:"estado" enum:"procesando,completado,fallido" doc:"Filtra por estado de procesamiento."`
	Desde          time.Time `query:"desde" format:"date-time" doc:"Fecha-hora RFC 3339 inicial, inclusive."`
	Hasta          time.Time `query:"hasta" format:"date-time" doc:"Fecha-hora RFC 3339 final, inclusive."`
	Limite         int       `query:"limite" minimum:"1" maximum:"100" default:"50" doc:"Cantidad máxima de resultados."`
	Desplazamiento int       `query:"desplazamiento" minimum:"0" maximum:"1000000" default:"0" doc:"Cantidad de resultados a omitir."`
}

// ObtenerExtraccionInput describe la ruta de consulta de una extracción.
type ObtenerExtraccionInput struct {
	ID string `path:"id" format:"uuid" example:"9b1deb4d-3b7d-4bad-9bdd-2b0d7b3dcb6d" doc:"Identificador UUID de la extracción."`
}

// ContentType fija el tipo RFC 9457 para los errores serializados por Huma.
func (Problem) ContentType(string) string { return ContentTypeProblem }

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
	Estado         string     `json:"estado,omitempty" query:"estado" enum:"procesando,completado,fallido" doc:"Filtra por estado de procesamiento."`
	Desde          *time.Time `json:"desde,omitempty" query:"desde" format:"date-time" doc:"Fecha-hora RFC 3339 inicial, inclusive."`
	Hasta          *time.Time `json:"hasta,omitempty" query:"hasta" format:"date-time" doc:"Fecha-hora RFC 3339 final, inclusive."`
	Limite         int        `json:"limite" query:"limite" minimum:"1" maximum:"100" default:"50" doc:"Cantidad máxima de resultados."`
	Desplazamiento int        `json:"desplazamiento" query:"desplazamiento" minimum:"0" maximum:"1000000" default:"0" doc:"Cantidad de resultados a omitir."`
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
