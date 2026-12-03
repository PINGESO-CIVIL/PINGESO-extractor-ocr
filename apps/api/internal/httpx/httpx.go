// Package httpx reúne las piezas HTTP Request-Id, logs JSON,
// recuperación de panics, CORS y errores RFC 9457.
package httpx

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"extractor-ocr/internal/api"
)

// HeaderRequestID es la cabecera de correlación entre servicios.
const HeaderRequestID = "X-Request-Id"

type ctxKey struct{}

var reRequestID = regexp.MustCompile(`^[A-Za-z0-9._-]{8,64}$`)

// NuevoID genera un UUID v4 como texto.
func NuevoID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// RequestID devuelve el identificador de correlación de la petición.
func RequestID(ctx context.Context) string {
	v, _ := ctx.Value(ctxKey{}).(string)
	return v
}

// ConRequestID guarda id en el contexto (útil en pruebas).
func ConRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ctxKey{}, id)
}

// AsignarRequestID reutiliza el X-Request-Id entrante si es válido; si no, genera uno.
func AsignarRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(HeaderRequestID)
		if !reRequestID.MatchString(id) {
			id = NuevoID()
		}
		w.Header().Set(HeaderRequestID, id)
		next.ServeHTTP(w, r.WithContext(ConRequestID(r.Context(), id)))
	})
}

var titulos = map[int]string{
	http.StatusBadRequest:            "Solicitud inválida",
	http.StatusUnauthorized:          "No autenticado",
	http.StatusForbidden:             "Acceso denegado",
	http.StatusNotFound:              "Recurso no encontrado",
	http.StatusMethodNotAllowed:      "Método no permitido",
	http.StatusConflict:              "Conflicto",
	http.StatusRequestEntityTooLarge: "Archivo demasiado grande",
	http.StatusUnsupportedMediaType:  "Formato no soportado",
	http.StatusUnprocessableEntity:   "Contenido no procesable",
	http.StatusInternalServerError:   "Error interno del servidor",
	http.StatusBadGateway:            "Error en un servicio dependiente",
	http.StatusServiceUnavailable:    "Servicio no disponible",
	http.StatusGatewayTimeout:        "Tiempo de espera agotado",
}

// Problema escribe un error RFC 9457 (application/problem+json).
func Problema(w http.ResponseWriter, r *http.Request, status int, detalle string, errores ...api.ErrorCampo) {
	titulo := titulos[status]
	if titulo == "" {
		titulo = http.StatusText(status)
	}
	p := api.Problem{
		Type:      "https://httpstatuses.io/" + strconv.Itoa(status),
		Title:     titulo,
		Status:    status,
		Detail:    detalle,
		Instance:  r.URL.Path,
		RequestID: RequestID(r.Context()),
		Errores:   errores,
	}
	w.Header().Set("Content-Type", api.ContentTypeProblem)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(p)
}

// JSON escribe una respuesta JSON.
func JSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type grabador struct {
	http.ResponseWriter
	estado  int
	escrito bool
}

func (g *grabador) WriteHeader(code int) {
	if !g.escrito {
		g.estado = code
		g.escrito = true
	}
	g.ResponseWriter.WriteHeader(code)
}

func (g *grabador) Write(b []byte) (int, error) {
	if !g.escrito {
		g.WriteHeader(http.StatusOK)
	}
	return g.ResponseWriter.Write(b)
}

// Recuperar convierte un panic en un 500 sin filtrar la traza al cliente.
func Recuperar(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					log.Error("panic recuperado",
						"request_id", RequestID(r.Context()),
						"panic", fmt.Sprint(rec),
						"traza", string(debug.Stack()))
					if g, ok := w.(*grabador); !ok || !g.escrito {
						Problema(w, r, http.StatusInternalServerError, "Ocurrió un error inesperado.")
					}
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// Registrar escribe un log JSON por petición. El logger ya trae servicio y version (ver main.go);
// cada línea incluye además request_id,
// metodo, ruta, estado y duracion_ms. No registra cabeceras, cookies ni cuerpos.
func Registrar(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			inicio := time.Now()
			g := &grabador{ResponseWriter: w, estado: http.StatusOK}
			next.ServeHTTP(g, r)
			nivel := slog.LevelInfo
			switch {
			case g.estado >= 500:
				nivel = slog.LevelError
			case g.estado >= 400:
				nivel = slog.LevelWarn
			}
			log.LogAttrs(r.Context(), nivel, "request",
				slog.String("request_id", RequestID(r.Context())),
				slog.String("metodo", r.Method),
				slog.String("ruta", rutaDe(r)),
				slog.Int("estado", g.estado),
				slog.Int64("duracion_ms", time.Since(inicio).Milliseconds()),
			)
		})
	}
}

// rutaDe prefiere el patrón del router (sin método) y evita registrar la query string.
func rutaDe(r *http.Request) string {
	if p := r.Pattern; p != "" {
		if i := strings.IndexByte(p, ' '); i >= 0 {
			return p[i+1:]
		}
		return p
	}
	return r.URL.Path
}

// CORS permite solo el origen configurado (FRONTEND_URL), con credenciales (cookie de sesión).
func CORS(origen string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Add("Vary", "Origin")
			o := r.Header.Get("Origin")
			if o != "" && o == origen {
				h := w.Header()
				h.Set("Access-Control-Allow-Origin", origen)
				h.Set("Access-Control-Allow-Credentials", "true")
				h.Set("Access-Control-Expose-Headers", "X-Request-Id, Idempotent-Replayed")
				if r.Method == http.MethodOptions {
					h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
					h.Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Idempotency-Key, X-Request-Id")
					h.Set("Access-Control-Max-Age", "600")
				}
			}
			if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
