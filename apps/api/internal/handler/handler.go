// Package handler traduce HTTP a casos de uso. Solo habla con el service, nunca con el store ni con SQL.
package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"extractor-ocr/internal/api"
	"extractor-ocr/internal/auth"
	"extractor-ocr/internal/docs"
	"extractor-ocr/internal/domain"
	"extractor-ocr/internal/httpx"
	"extractor-ocr/internal/service"
)

// Casos son los casos de uso que expone el service al handler.
type Casos interface {
	Crear(ctx context.Context, actor domain.Actor, p service.ParamsCrear) (service.ResultadoCrear, error)
	Obtener(ctx context.Context, id uuid.UUID) (domain.Extraccion, error)
	Listar(ctx context.Context, f domain.FiltroExtracciones) ([]domain.Extraccion, error)
	Listo(ctx context.Context) error
}

// Handler agrupa dependencias de las rutas HTTP.
type Handler struct {
	Casos     Casos
	Auth      *auth.Autenticador
	Log       *slog.Logger
	MaxUpload int64
	Docs      bool // /api/docs solo con API_ENV=dev
}

// Rutas construye el router. Cada endpoint declara su permiso (x-permiso en el contrato).
func (h *Handler) Rutas() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", h.healthz)
	mux.HandleFunc("GET /readyz", h.readyz)
	metodoNoPermitido(mux, "/healthz", "GET")
	metodoNoPermitido(mux, "/readyz", "GET")

	mux.Handle("GET /api/v1/extracciones", h.Auth.Exigir(api.PermisoLeer, http.HandlerFunc(h.listar)))
	mux.Handle("POST /api/v1/extracciones", h.Auth.Exigir(api.PermisoOperar, http.HandlerFunc(h.crear)))
	mux.Handle("GET /api/v1/extracciones/{id}", h.Auth.Exigir(api.PermisoLeer, http.HandlerFunc(h.obtener)))
	metodoNoPermitido(mux, "/api/v1/extracciones", "GET, POST")
	metodoNoPermitido(mux, "/api/v1/extracciones/{id}", "GET")

	if h.Docs {
		mux.HandleFunc("GET /api/docs", docs.UI)
		mux.HandleFunc("GET /api/docs/openapi.yaml", docs.Especificacion)
	}

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		httpx.Problema(w, r, http.StatusNotFound, "La ruta solicitada no existe.")
	})
	return mux
}

func metodoNoPermitido(mux *http.ServeMux, ruta, permitidos string) {
	mux.HandleFunc(ruta, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Allow", permitidos)
		httpx.Problema(w, r, http.StatusMethodNotAllowed, "Método no permitido. Usa: "+permitidos+".")
	})
}

func (h *Handler) healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok"))
}

// readyz responde 200 solo si PostgreSQL contesta dentro de 2 s.
func (h *Handler) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := h.Casos.Listo(ctx); err != nil {
		h.Log.Warn("readyz: PostgreSQL no responde", "request_id", httpx.RequestID(r.Context()), "error", err.Error())
		httpx.Problema(w, r, http.StatusServiceUnavailable, "La base de datos no está disponible.")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ready"))
}

// escribirError traduce un error de negocio a RFC 9457. Las causas internas se registran, nunca se exponen.
func (h *Handler) escribirError(w http.ResponseWriter, r *http.Request, err error) {
	var status int
	detalle := "Ocurrió un error inesperado."
	switch tipo := domain.TipoDe(err); tipo {
	case domain.TipoInvalido:
		status = http.StatusBadRequest
	case domain.TipoNoAutenticado:
		status = http.StatusUnauthorized
	case domain.TipoProhibido:
		status = http.StatusForbidden
	case domain.TipoNoEncontrado:
		status = http.StatusNotFound
	case domain.TipoConflicto:
		status = http.StatusConflict
	case domain.TipoTamanoExcedido:
		status = http.StatusRequestEntityTooLarge
	case domain.TipoFormatoNoSoportado:
		status = http.StatusUnsupportedMediaType
	case domain.TipoNoProcesable:
		status = http.StatusUnprocessableEntity
	case domain.TipoDependencia:
		status = http.StatusBadGateway
	case domain.TipoDependenciaNoDisponib:
		status = http.StatusServiceUnavailable
	case domain.TipoTiempoAgotado:
		status = http.StatusGatewayTimeout
	default:
		status = http.StatusInternalServerError
	}
	var de *domain.Error
	if errors.As(err, &de) && status != http.StatusInternalServerError {
		detalle = de.Detalle
	}
	if status >= 500 {
		h.Log.Error("error al atender la petición", "request_id", httpx.RequestID(r.Context()), "estado", status, "error", err.Error())
	}
	httpx.Problema(w, r, status, detalle)
}

func aRespuesta(e domain.Extraccion) api.ExtraccionResponse {
	bl := make([]api.BloqueTexto, 0, len(e.Bloques))
	for _, b := range e.Bloques {
		bl = append(bl, api.BloqueTexto{Linea: b.Linea, Texto: b.Texto, Confianza: b.Confianza})
	}
	return api.ExtraccionResponse{
		ID: e.ID, DocumentoID: e.DocumentoID, NombreArchivo: e.NombreArchivo, Estado: string(e.Estado),
		TextoExtraido: e.TextoExtraido, ConfianzaPromedio: e.ConfianzaPromedio, Bloques: bl,
		MotivoFallo: e.MotivoFallo, FechaCreacion: e.FechaCreacion.UTC(),
	}
}

func esUUIDCanonico(s string) (uuid.UUID, bool) {
	if len(s) != 36 || strings.ContainsAny(s, "{}:") {
		return uuid.UUID{}, false
	}
	id, err := uuid.Parse(s)
	return id, err == nil
}
