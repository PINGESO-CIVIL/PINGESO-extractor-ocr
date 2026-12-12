// Package handler traduce HTTP a casos de uso. Solo habla con el service, nunca con el store ni con SQL.
package handler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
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

const sobrecargaMultipart = 64 << 10

func errMultipart(err error) error {
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		return domain.Nuevo(domain.TipoTamanoExcedido, "La solicitud excede el tamaño máximo permitido (10 MB).")
	}
	return domain.Nuevo(domain.TipoInvalido, "El cuerpo multipart es inválido.")
}

// Handler agrupa dependencias de las rutas HTTP.
type Handler struct {
	Casos     Casos
	Auth      *auth.Autenticador
	Log       *slog.Logger
	MaxUpload int64
	Docs      bool // /api/docs solo con API_ENV=dev
}

type listarOutput struct {
	Body []api.ExtraccionResponse
}

type obtenerOutput struct {
	Body api.ExtraccionResponse
}

type crearOutput struct {
	Status             int
	Location           string   `header:"Location"`
	IdempotentReplayed []string `header:"Idempotent-Replayed"`
	Body               api.ExtraccionResponse
}

// RegistrarAPI configura Huma y registra todas las operaciones de la API.
// Puede utilizarse tanto desde el servidor HTTP como desde el generador OpenAPI.
func (h *Handler) RegistrarAPI(mux *http.ServeMux, openAPIPath string) huma.API {
	cfg := huma.DefaultConfig("API Extractor OCR", "1.1.0")
	cfg.Info.Description = "Microservicio del Paquete de Trabajo 5 (Grupo 5) para la extracción óptica de caracteres (OCR) a partir de imágenes digitalizadas, con persistencia en PostgreSQL e integración con Bóveda Documental (PT7)."
	cfg.Info.Contact = &huma.Contact{Name: "Grupo 5 - PINGESO DAS"}
	cfg.DocsPath = ""
	cfg.SchemasPath = ""
	cfg.Transformers = append(cfg.Transformers, transformarErrorHuma)
	cfg.OpenAPIPath = openAPIPath
	cfg.Servers = []*huma.Server{{URL: "http://localhost:5151", Description: "Entorno de desarrollo local"}}
	cfg.Tags = []*huma.Tag{
		{Name: "Extracciones", Description: "Procesamiento OCR y consulta de resultados estructurados."},
		{Name: "Salud", Description: "Verificaciones de liveness y readiness."},
	}
	cfg.Security = []map[string][]string{
		{"bearerAuth": {}},
		{"cookieAuth": {}},
	}
	cfg.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"bearerAuth": {
			Type:         "http",
			Scheme:       "bearer",
			BearerFormat: "JWT",
			Description:  "JWT validado contra AUTH_JWKS_URL.",
		},
		"cookieAuth": {
			Type:        "apiKey",
			In:          "cookie",
			Name:        "session",
			Description: "Cookie de sesión con el JWT.",
		},
	}
	humaAPI := humago.New(mux, cfg)

	registro := cfg.Components.Schemas
	esquemaExtraccion := huma.SchemaFromType(registro, reflect.TypeOf(api.ExtraccionResponse{}))
	esquemaProblema := huma.SchemaFromType(registro, reflect.TypeOf(api.Problem{}))

	respuestasLista := map[string]*huma.Response{
		"200": respuestaJSON("Lista de extracciones obtenida exitosamente", &huma.Schema{
			Type:     "array",
			MaxItems: punteroInt(api.LimiteMaximo),
			Items:    esquemaExtraccion,
		}),
	}
	agregarRespuestasProblema(respuestasLista, esquemaProblema, http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusUnprocessableEntity, http.StatusInternalServerError)
	opLista := huma.Operation{
		OperationID: "listar-extracciones",
		Method:      http.MethodGet,
		Path:        "/api/v1/extracciones",
		Tags:        []string{"Extracciones"},
		Summary:     "Lista el historial de extracciones OCR",
		Description: "Retorna extracciones recientes primero; permite filtrar, acotar por fechas y paginar.",
		Responses:   respuestasLista,
		Extensions:  map[string]any{"x-permiso": api.PermisoLeer},
	}
	opLista.Middlewares = h.exigirPermiso(api.PermisoLeer)
	huma.Register(humaAPI, opLista, h.listarTipado)

	respuestasCrear := map[string]*huma.Response{
		"201": {
			Description: "Extracción realizada exitosamente o repetición idempotente.",
			Headers: map[string]*huma.Param{
				"Location": {
					Description: "URL de la extracción creada.",
					Schema:      &huma.Schema{Type: "string", Examples: []any{"/api/v1/extracciones/9b1deb4d-3b7d-4bad-9bdd-2b0d7b3dcb6d"}},
				},
				"Idempotent-Replayed": {
					Description: "Indica si la respuesta corresponde a una solicitud anterior.",
					Schema:      &huma.Schema{Type: "string", Enum: []any{"true"}},
				},
				"X-Request-Id": esquemaCabeceraRequestID(),
			},
			Content: map[string]*huma.MediaType{
				"application/json": {Schema: esquemaExtraccion},
			},
		},
	}
	agregarRespuestasProblema(respuestasCrear, esquemaProblema,
		http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusConflict,
		http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity,
		http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable,
		http.StatusGatewayTimeout,
	)
	esquemaDocumentoID := esquemaCampo(registro, reflect.TypeOf(api.CrearExtraccionFormulario{}), "DocumentoID")
	esquemaDocumentoID.Format = "uuid"
	esquemaCuerpoCrear := &huma.Schema{
		Type: "object",
		Properties: map[string]*huma.Schema{
			"imagen": {
				Type:        "string",
				Format:      "binary",
				Description: "Imagen PNG, JPEG, TIFF o WEBP, máximo 10 MiB.",
			},
			"documento_id": esquemaDocumentoID,
		},
		AnyOf: []*huma.Schema{
			{Required: []string{"imagen"}},
			{Required: []string{"documento_id"}},
		},
	}
	opCrear := huma.Operation{
		OperationID:   "crear-extraccion",
		Method:        http.MethodPost,
		Path:          "/api/v1/extracciones",
		Tags:          []string{"Extracciones"},
		Summary:       "Solicita una extracción OCR",
		Description:   "Recibe una imagen o un documento_id. Idempotency-Key es obligatoria cuando se envía documento_id.",
		DefaultStatus: http.StatusCreated,
		RequestBody: &huma.RequestBody{
			Required:    true,
			Description: "Imagen a procesar o referencia UUID a un documento de Bóveda Documental.",
			Content: map[string]*huma.MediaType{
				"multipart/form-data": {
					Schema: esquemaCuerpoCrear,
					Encoding: map[string]*huma.Encoding{
						"imagen": {ContentType: "image/png, image/jpeg, image/tiff, image/webp"},
					},
				},
			},
		},
		Responses:  respuestasCrear,
		Extensions: map[string]any{"x-permiso": api.PermisoOperar},
	}
	opCrear.Middlewares = h.exigirPermisoConLimite(api.PermisoOperar, h.MaxUpload+sobrecargaMultipart)
	huma.Register(humaAPI, opCrear, h.crearTipado)

	respuestasObtener := map[string]*huma.Response{
		"200": respuestaJSON("Detalle de la extracción encontrado", esquemaExtraccion),
	}
	respuestasObtener["200"].Headers = map[string]*huma.Param{"X-Request-Id": esquemaCabeceraRequestID()}
	agregarRespuestasProblema(respuestasObtener, esquemaProblema,
		http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden,
		http.StatusNotFound, http.StatusUnprocessableEntity, http.StatusInternalServerError,
	)
	opObtener := huma.Operation{
		OperationID: "obtener-extraccion",
		Method:      http.MethodGet,
		Path:        "/api/v1/extracciones/{id}",
		Tags:        []string{"Extracciones"},
		Summary:     "Obtiene una extracción por UUID",
		Responses:   respuestasObtener,
		Extensions:  map[string]any{"x-permiso": api.PermisoLeer},
	}
	opObtener.Middlewares = h.exigirPermiso(api.PermisoLeer)
	huma.Register(humaAPI, opObtener, h.obtenerTipado)

	respuestasReady := map[string]*huma.Response{
		"200": {
			Description: "Base de datos lista.",
			Content: map[string]*huma.MediaType{
				"text/plain": {Schema: &huma.Schema{Type: "string", Examples: []any{"ready"}}},
			},
		},
		"503": respuestaProblema("Base de datos no disponible.", esquemaProblema),
	}
	huma.Register(humaAPI, huma.Operation{
		OperationID: "salud-proceso",
		Method:      http.MethodGet,
		Path:        "/healthz",
		Tags:        []string{"Salud"},
		Summary:     "Liveness check",
		Security:    []map[string][]string{{}},
		Responses: map[string]*huma.Response{
			"200": {
				Description: "Servicio vivo.",
				Content: map[string]*huma.MediaType{
					"text/plain": {Schema: &huma.Schema{Type: "string", Examples: []any{"ok"}}},
				},
			},
		},
	}, func(_ context.Context, _ *struct{}) (*huma.StreamResponse, error) {
		return h.streamResponse(http.HandlerFunc(h.healthz)), nil
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "salud-postgresql",
		Method:      http.MethodGet,
		Path:        "/readyz",
		Tags:        []string{"Salud"},
		Summary:     "Readiness check de PostgreSQL",
		Security:    []map[string][]string{{}},
		Responses:   respuestasReady,
	}, func(_ context.Context, _ *struct{}) (*huma.StreamResponse, error) {
		return h.streamResponse(http.HandlerFunc(h.readyz)), nil
	})
	return humaAPI
}

// Rutas construye el router HTTP y registra las rutas auxiliares.
func (h *Handler) Rutas() http.Handler {
	mux := http.NewServeMux()

	openAPIPath := ""
	if h.Docs {
		openAPIPath = "/api/docs/openapi"
	}

	// Registra todas las operaciones mediante la configuración compartida de Huma.
	h.RegistrarAPI(mux, openAPIPath)

	// Métodos HTTP permitidos para cada ruta.
	metodoNoPermitido(mux, "/healthz", "GET")
	metodoNoPermitido(mux, "/readyz", "GET")
	metodoNoPermitido(mux, "/api/v1/extracciones", "GET, POST")
	metodoNoPermitido(mux, "/api/v1/extracciones/{id}", "GET")

	// Documentación disponible únicamente en desarrollo.
	if h.Docs {
		mux.HandleFunc("GET /api/docs", docs.UI)
	}

	// Respuesta para rutas inexistentes.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		httpx.Problema(w, r, http.StatusNotFound, "La ruta solicitada no existe.")
	})

	return mux
}
func (h *Handler) exigirPermiso(permiso string) huma.Middlewares {
	return huma.Middlewares{func(ctx huma.Context, next func(huma.Context)) {
		r, w := humago.Unwrap(ctx)
		h.Auth.Exigir(permiso, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			next(huma.WithContext(ctx, r.Context()))
		})).ServeHTTP(w, r)
	}}
}

type bodyLimitReader struct {
	io.ReadCloser
	exceeded bool
}

func (r *bodyLimitReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		r.exceeded = true
	}
	return n, err
}

type responseBuffer struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func nuevoResponseBuffer(headers http.Header) *responseBuffer {
	clonados := make(http.Header, len(headers))
	for key, values := range headers {
		clonados[key] = append([]string(nil), values...)
	}
	return &responseBuffer{header: clonados}
}

func (w *responseBuffer) Header() http.Header { return w.header }

func (w *responseBuffer) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *responseBuffer) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.body.Write(body)
}

func (w *responseBuffer) writeTo(dst http.ResponseWriter) error {
	for key, values := range w.header {
		dst.Header()[key] = append([]string(nil), values...)
	}
	status := w.status
	if status == 0 {
		status = http.StatusOK
	}
	dst.WriteHeader(status)
	if _, err := dst.Write(w.body.Bytes()); err != nil {
		return fmt.Errorf("escribir cuerpo de respuesta: %w", err)
	}
	return nil
}

func (h *Handler) exigirPermisoConLimite(permiso string, limite int64) huma.Middlewares {
	return huma.Middlewares{func(ctx huma.Context, next func(huma.Context)) {
		r, w := humago.Unwrap(ctx)
		// El parser multipart de Huma no aplica MaxBodyBytes a RawBody.
		limitReader := &bodyLimitReader{ReadCloser: http.MaxBytesReader(w, r.Body, limite)}
		r.Body = limitReader
		buffer := nuevoResponseBuffer(w.Header())
		humaCtx := humago.NewContext(ctx.Operation(), r, buffer)

		h.Auth.Exigir(permiso, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			next(huma.WithContext(humaCtx, r.Context()))
		})).ServeHTTP(buffer, r)

		if limitReader.exceeded {
			httpx.Problema(w, r, http.StatusRequestEntityTooLarge, "La solicitud excede el tamaño máximo permitido (10 MB).")
			return
		}
		if err := buffer.writeTo(w); err != nil && h.Log != nil {
			h.Log.Error("no se pudo escribir la respuesta HTTP", "error", err)
		}
	}}
}

func (h *Handler) streamResponse(endpoint http.Handler) *huma.StreamResponse {
	return &huma.StreamResponse{Body: func(ctx huma.Context) {
		r, w := humago.Unwrap(ctx)
		endpoint.ServeHTTP(w, r)
	}}
}

func (h *Handler) listarTipado(ctx context.Context, input *api.ListarExtraccionesInput) (*listarOutput, error) {
	q := api.ListarExtraccionesQuery{
		Estado: input.Estado, Limite: input.Limite, Desplazamiento: input.Desplazamiento,
	}
	if q.Limite == 0 {
		q.Limite = api.LimiteDefecto
	}
	if !input.Desde.IsZero() {
		desde := input.Desde
		q.Desde = &desde
	}
	if !input.Hasta.IsZero() {
		hasta := input.Hasta
		q.Hasta = &hasta
	}
	if q.Desde != nil && q.Hasta != nil && q.Desde.After(*q.Hasta) {
		return nil, problemaHuma(http.StatusBadRequest, "Los parámetros de consulta no son válidos.",
			api.ErrorCampo{Campo: "desde", Mensaje: "no puede ser posterior a 'hasta'"})
	}

	extracciones, err := h.Casos.Listar(ctx, domain.FiltroExtracciones{
		Estado: q.Estado, Desde: q.Desde, Hasta: q.Hasta, Limite: q.Limite, Desplazamiento: q.Desplazamiento,
	})
	if err != nil {
		return nil, h.errorHuma(ctx, err)
	}
	body := make([]api.ExtraccionResponse, 0, len(extracciones))
	for _, extraccion := range extracciones {
		body = append(body, aRespuesta(extraccion))
	}
	return &listarOutput{Body: body}, nil
}

func (h *Handler) obtenerTipado(ctx context.Context, input *api.ObtenerExtraccionInput) (*obtenerOutput, error) {
	id, ok := esUUIDCanonico(input.ID)
	if !ok {
		return nil, problemaHuma(http.StatusBadRequest, "El identificador debe ser un UUID.",
			api.ErrorCampo{Campo: "id", Mensaje: "debe ser un UUID"})
	}
	extraccion, err := h.Casos.Obtener(ctx, id)
	if err != nil {
		return nil, h.errorHuma(ctx, err)
	}
	return &obtenerOutput{Body: aRespuesta(extraccion)}, nil
}

func (h *Handler) crearTipado(ctx context.Context, input *api.CrearExtraccionInput) (*crearOutput, error) {
	form := input.RawBody.Data()
	if form == nil {
		return nil, problemaHuma(http.StatusBadRequest, "El cuerpo multipart es inválido.")
	}

	req := api.CrearExtraccionRequest{
		IdempotencyKey: strings.TrimSpace(input.IdempotencyKey),
	}
	if documentoID := strings.TrimSpace(form.DocumentoID); documentoID != "" {
		id, ok := esUUIDCanonico(documentoID)
		if !ok {
			return nil, problemaHuma(http.StatusBadRequest, "La solicitud no es válida.", api.ErrorCampo{
				Campo: "documento_id", Mensaje: "debe ser un UUID",
			})
		}
		req.DocumentoID = &id
	}
	if form.Imagen.IsSet {
		defer form.Imagen.Close()
		imagen, err := io.ReadAll(io.LimitReader(form.Imagen, h.MaxUpload+1))
		if err != nil {
			return nil, h.errorHuma(ctx, errMultipart(err))
		}
		if int64(len(imagen)) > h.MaxUpload {
			return nil, h.errorHuma(ctx, domain.Nuevo(domain.TipoTamanoExcedido, "La imagen excede el tamaño máximo permitido (10 MB)."))
		}
		req.Imagen = imagen
		req.NombreArchivo = form.Imagen.Filename
	}
	if errores := req.Validar(); len(errores) > 0 {
		return nil, problemaHuma(http.StatusBadRequest, "La solicitud no es válida.", errores...)
	}

	principal, _ := auth.PrincipalDe(ctx)
	resultado, err := h.Casos.Crear(ctx, principal.Actor(httpx.RequestID(ctx)), service.ParamsCrear{
		Imagen: req.Imagen, NombreArchivo: req.NombreArchivo, DocumentoID: req.DocumentoID, IdempotencyKey: req.IdempotencyKey,
	})
	if err != nil {
		return nil, h.errorHuma(ctx, err)
	}

	output := &crearOutput{
		Status:   http.StatusCreated,
		Location: "/api/v1/extracciones/" + resultado.Extraccion.ID.String(),
		Body:     aRespuesta(resultado.Extraccion),
	}
	if resultado.Repetida {
		output.IdempotentReplayed = []string{"true"}
	}
	return output, nil
}

func problemaHuma(status int, detalle string, errores ...api.ErrorCampo) *huma.ErrorModel {
	model := &huma.ErrorModel{
		Type:   "https://httpstatuses.io/" + strconv.Itoa(status),
		Title:  tituloProblemaHuma(status),
		Status: status,
		Detail: detalle,
	}
	for _, err := range errores {
		model.Errors = append(model.Errors, &huma.ErrorDetail{Location: err.Campo, Message: err.Mensaje})
	}
	return model
}

func (h *Handler) errorHuma(ctx context.Context, err error) *huma.ErrorModel {
	status, detalle := h.detalleError(err)
	if status >= http.StatusInternalServerError && h.Log != nil {
		h.Log.Error("error al atender la petición", "request_id", httpx.RequestID(ctx), "estado", status, "error", err.Error())
	}
	return problemaHuma(status, detalle)
}

func esquemaCampo(registro huma.Registry, t reflect.Type, campo string) *huma.Schema {
	f, ok := t.FieldByName(campo)
	if !ok {
		panic("campo OpenAPI no encontrado: " + campo)
	}
	return huma.SchemaFromField(registro, f, "")
}

func respuestaJSON(descripcion string, esquema *huma.Schema) *huma.Response {
	return &huma.Response{
		Description: descripcion,
		Headers:     map[string]*huma.Param{"X-Request-Id": esquemaCabeceraRequestID()},
		Content: map[string]*huma.MediaType{
			"application/json": {Schema: esquema},
		},
	}
}

func respuestaProblema(descripcion string, esquema *huma.Schema) *huma.Response {
	return &huma.Response{
		Description: descripcion,
		Content: map[string]*huma.MediaType{
			api.ContentTypeProblem: {Schema: esquema},
		},
	}
}

func agregarRespuestasProblema(respuestas map[string]*huma.Response, esquema *huma.Schema, codigos ...int) {
	descripciones := map[int]string{
		http.StatusBadRequest:            "Solicitud inválida.",
		http.StatusUnauthorized:          "Falta el token o es inválido/expiró.",
		http.StatusForbidden:             "El rol no tiene el permiso requerido.",
		http.StatusNotFound:              "Recurso no encontrado.",
		http.StatusConflict:              "Conflicto de idempotencia.",
		http.StatusRequestEntityTooLarge: "El archivo supera el tamaño permitido.",
		http.StatusUnsupportedMediaType:  "Formato de archivo no soportado.",
		http.StatusUnprocessableEntity:   "El contenido no se puede procesar.",
		http.StatusInternalServerError:   "Error interno del servidor.",
		http.StatusBadGateway:            "La Bóveda respondió con un error inesperado.",
		http.StatusServiceUnavailable:    "La Bóveda o una dependencia no está disponible.",
		http.StatusGatewayTimeout:        "El procesamiento excedió el tiempo máximo.",
	}
	for _, codigo := range codigos {
		respuestas[strconv.Itoa(codigo)] = respuestaProblema(descripciones[codigo], esquema)
	}
}

func esquemaCabeceraRequestID() *huma.Param {
	return &huma.Param{
		Description: "Identificador de correlación de la petición.",
		Schema: &huma.Schema{
			Type:      "string",
			MaxLength: punteroInt(64),
		},
	}
}

func punteroInt(n int) *int { return &n }

func transformarErrorHuma(ctx huma.Context, status string, value any) (any, error) {
	model, ok := value.(*huma.ErrorModel)
	if !ok {
		return value, nil
	}
	codigo, err := strconv.Atoi(status)
	if err != nil {
		return nil, fmt.Errorf("estado HTTP inválido en respuesta Huma %q: %w", status, err)
	}

	errores := make([]api.ErrorCampo, 0, len(model.Errors))
	if codigo < http.StatusInternalServerError {
		for _, detalle := range model.Errors {
			if detalle != nil {
				errores = append(errores, api.ErrorCampo{Campo: detalle.Location, Mensaje: detalle.Message})
			}
		}
	}
	detalle := model.Detail
	if codigo >= http.StatusInternalServerError {
		detalle = "Ocurrió un error inesperado."
	}
	titulo := tituloProblemaHuma(codigo)
	if titulo == "" {
		titulo = model.Title
	}
	instancia := model.Instance
	if instancia == "" {
		instancia = ctx.URL().Path
	}

	return api.Problem{
		Type:      "https://httpstatuses.io/" + status,
		Title:     titulo,
		Status:    codigo,
		Detail:    detalle,
		Instance:  instancia,
		RequestID: httpx.RequestID(ctx.Context()),
		Errores:   errores,
	}, nil
}

func tituloProblemaHuma(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "Solicitud inválida"
	case http.StatusUnauthorized:
		return "No autenticado"
	case http.StatusForbidden:
		return "Acceso denegado"
	case http.StatusNotFound:
		return "Recurso no encontrado"
	case http.StatusMethodNotAllowed:
		return "Método no permitido"
	case http.StatusConflict:
		return "Conflicto"
	case http.StatusRequestEntityTooLarge:
		return "Archivo demasiado grande"
	case http.StatusUnsupportedMediaType:
		return "Formato no soportado"
	case http.StatusUnprocessableEntity:
		return "Contenido no procesable"
	case http.StatusInternalServerError:
		return "Error interno del servidor"
	case http.StatusBadGateway:
		return "Error en un servicio dependiente"
	case http.StatusServiceUnavailable:
		return "Servicio no disponible"
	case http.StatusGatewayTimeout:
		return "Tiempo de espera agotado"
	default:
		return ""
	}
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
	status, detalle := h.detalleError(err)
	if status >= 500 && h.Log != nil {
		h.Log.Error("error al atender la petición", "request_id", httpx.RequestID(r.Context()), "estado", status, "error", err.Error())
	}
	httpx.Problema(w, r, status, detalle)
}

func (h *Handler) detalleError(err error) (int, string) {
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
	return status, detalle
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
