package handler

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"extractor-ocr/internal/api"
	"extractor-ocr/internal/auth"
	"extractor-ocr/internal/domain"
	"extractor-ocr/internal/httpx"
	"extractor-ocr/internal/service"
)

const sobrecargaMultipart = 64 << 10

func (h *Handler) listar(w http.ResponseWriter, r *http.Request) {
	q, errs := api.ParseListarQuery(r.URL.Query())
	if len(errs) > 0 {
		httpx.Problema(w, r, http.StatusBadRequest, "Los parámetros de consulta no son válidos.", errs...)
		return
	}
	exts, err := h.Casos.Listar(r.Context(), domain.FiltroExtracciones{
		Estado: q.Estado, Desde: q.Desde, Hasta: q.Hasta, Limite: q.Limite, Desplazamiento: q.Desplazamiento,
	})
	if err != nil {
		h.escribirError(w, r, err)
		return
	}
	out := make([]api.ExtraccionResponse, 0, len(exts))
	for _, e := range exts {
		out = append(out, aRespuesta(e))
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *Handler) obtener(w http.ResponseWriter, r *http.Request) {
	id, ok := esUUIDCanonico(r.PathValue("id"))
	if !ok {
		httpx.Problema(w, r, http.StatusBadRequest, "El identificador debe ser un UUID.", api.ErrorCampo{Campo: "id", Mensaje: "debe ser un UUID"})
		return
	}
	e, err := h.Casos.Obtener(r.Context(), id)
	if err != nil {
		h.escribirError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, aRespuesta(e))
}

func (h *Handler) crear(w http.ResponseWriter, r *http.Request) {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/form-data" {
		httpx.Problema(w, r, http.StatusUnsupportedMediaType, "El Content-Type debe ser multipart/form-data.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, h.MaxUpload+sobrecargaMultipart)

	req, errs, err := h.leerMultipart(r)
	if err != nil {
		h.escribirError(w, r, err)
		return
	}
	req.IdempotencyKey = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	errs = append(errs, req.Validar()...)
	if len(errs) > 0 {
		httpx.Problema(w, r, http.StatusBadRequest, "La solicitud no es válida.", errs...)
		return
	}

	p, _ := auth.PrincipalDe(r.Context())
	res, err := h.Casos.Crear(r.Context(), p.Actor(httpx.RequestID(r.Context())), service.ParamsCrear{
		Imagen: req.Imagen, NombreArchivo: req.NombreArchivo, DocumentoID: req.DocumentoID, IdempotencyKey: req.IdempotencyKey,
	})
	if err != nil {
		h.escribirError(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/extracciones/"+res.Extraccion.ID.String())
	if res.Repetida {
		w.Header().Set("Idempotent-Replayed", "true")
	}
	httpx.JSON(w, http.StatusCreated, aRespuesta(res.Extraccion))
}

// leerMultipart lee el cuerpo en streaming (sin archivos temporales) respetando el máximo de bytes.
func (h *Handler) leerMultipart(r *http.Request) (api.CrearExtraccionRequest, []api.ErrorCampo, error) {
	var req api.CrearExtraccionRequest
	var errs []api.ErrorCampo
	mr, err := r.MultipartReader()
	if err != nil {
		return req, nil, domain.Nuevo(domain.TipoInvalido, "El cuerpo multipart es inválido.")
	}
	vistaImagen := false
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return req, nil, errMultipart(err)
		}
		switch part.FormName() {
		case "imagen":
			if vistaImagen {
				return req, nil, domain.Nuevo(domain.TipoInvalido, "Solo se admite un archivo 'imagen'.")
			}
			vistaImagen = true
			b, err := io.ReadAll(io.LimitReader(part, h.MaxUpload+1))
			if err != nil {
				return req, nil, errMultipart(err)
			}
			if int64(len(b)) > h.MaxUpload {
				return req, nil, domain.Nuevo(domain.TipoTamanoExcedido, "La imagen excede el tamaño máximo permitido (10 MB).")
			}
			req.Imagen, req.NombreArchivo = b, part.FileName()
		case "documento_id":
			b, err := io.ReadAll(io.LimitReader(part, 65))
			if err != nil {
				return req, nil, errMultipart(err)
			}
			if id, ok := esUUIDCanonico(strings.TrimSpace(string(b))); ok {
				req.DocumentoID = &id
			} else {
				errs = append(errs, api.ErrorCampo{Campo: "documento_id", Mensaje: "debe ser un UUID"})
			}
		default:
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 1<<10))
		}
	}
	return req, errs, nil
}

func errMultipart(err error) error {
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		return domain.Nuevo(domain.TipoTamanoExcedido, "La solicitud excede el tamaño máximo permitido (10 MB).")
	}
	return domain.Nuevo(domain.TipoInvalido, "El cuerpo multipart es inválido.")
}
