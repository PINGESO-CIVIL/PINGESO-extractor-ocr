package handler

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"

	"github.com/google/uuid"

	"extractor-ocr/internal/auth"
	"extractor-ocr/internal/domain"
	"extractor-ocr/internal/service"
	"extractor-ocr/internal/testutil"
)

// casosFalsos implementa Casos con comportamiento configurable.
type casosFalsos struct {
	crear   func(service.ParamsCrear) (service.ResultadoCrear, error)
	obtener func(uuid.UUID) (domain.Extraccion, error)
	listar  func(domain.FiltroExtracciones) ([]domain.Extraccion, error)
	listo   error
}

func (c *casosFalsos) Crear(_ context.Context, _ domain.Actor, p service.ParamsCrear) (service.ResultadoCrear, error) {
	if c.crear != nil {
		return c.crear(p)
	}
	return service.ResultadoCrear{}, nil
}

func (c *casosFalsos) Obtener(_ context.Context, id uuid.UUID) (domain.Extraccion, error) {
	if c.obtener != nil {
		return c.obtener(id)
	}
	return domain.Extraccion{ID: id}, nil
}

func (c *casosFalsos) Listar(_ context.Context, f domain.FiltroExtracciones) ([]domain.Extraccion, error) {
	if c.listar != nil {
		return c.listar(f)
	}
	return nil, nil
}

func (c *casosFalsos) Listo(context.Context) error { return c.listo }

func nuevoHandler(c *casosFalsos) (*Handler, *bytes.Buffer) {
	var logs bytes.Buffer
	return &Handler{
		Casos: c, Auth: &auth.Autenticador{DevBypass: true}, MaxUpload: 1024,
		Log: slog.New(slog.NewJSONHandler(&logs, nil)),
	}, &logs
}

func peticion(h http.Handler, metodo, ruta string, cuerpo io.Reader, cabeceras ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(metodo, ruta, cuerpo)
	for i := 0; i+1 < len(cabeceras); i += 2 {
		req.Header.Set(cabeceras[i], cabeceras[i+1])
	}
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	return res
}

// multipartCon arma un cuerpo multipart con el archivo y el documento_id indicados (vacío = omitir).
func multipartCon(t *testing.T, archivo []byte, documentoID string) (*bytes.Buffer, string) {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	if archivo != nil {
		cab := textproto.MIMEHeader{}
		cab.Set("Content-Disposition", `form-data; name="imagen"; filename="scan.png"`)
		cab.Set("Content-Type", "image/png")
		fw, err := w.CreatePart(cab)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write(archivo)
	}
	if documentoID != "" {
		if err := w.WriteField("documento_id", documentoID); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return &body, w.FormDataContentType()
}

func TestSaludYRutasAuxiliares(t *testing.T) {
	h, logs := nuevoHandler(&casosFalsos{})
	rutas := h.Rutas()

	if res := peticion(rutas, http.MethodGet, "/healthz", nil); res.Code != http.StatusOK || res.Body.String() != "ok" {
		t.Fatalf("healthz = %d %q", res.Code, res.Body.String())
	}
	if res := peticion(rutas, http.MethodGet, "/readyz", nil); res.Code != http.StatusOK || res.Body.String() != "ready" {
		t.Fatalf("readyz = %d %q", res.Code, res.Body.String())
	}
	if res := peticion(rutas, http.MethodGet, "/no-existe", nil); res.Code != http.StatusNotFound {
		t.Fatalf("ruta inexistente = %d", res.Code)
	}
	if res := peticion(rutas, http.MethodPost, "/healthz", nil); res.Code != http.StatusMethodNotAllowed || res.Header().Get("Allow") != "GET" {
		t.Fatalf("POST /healthz = %d, Allow=%q", res.Code, res.Header().Get("Allow"))
	}
	if res := peticion(rutas, http.MethodOptions, "/api/v1/extracciones", nil); res.Code != http.StatusNoContent {
		t.Fatalf("OPTIONS = %d", res.Code)
	}
	if res := peticion(rutas, http.MethodDelete, "/api/v1/extracciones/"+uuid.NewString(), nil); res.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE = %d", res.Code)
	}

	h.Casos = &casosFalsos{listo: errors.New("sin bd")}
	res := peticion(h.Rutas(), http.MethodGet, "/readyz", nil)
	if res.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz sin base = %d", res.Code)
	}
	if !strings.Contains(logs.String(), "readyz") {
		t.Fatal("falta el log de readyz")
	}
}

func TestDocumentacionSoloEnDev(t *testing.T) {
	h, _ := nuevoHandler(&casosFalsos{})
	if res := peticion(h.Rutas(), http.MethodGet, "/api/docs", nil); res.Code != http.StatusNotFound {
		t.Fatalf("/api/docs sin Docs = %d, esperado 404", res.Code)
	}

	h.Docs = true
	rutas := h.Rutas()
	if res := peticion(rutas, http.MethodGet, "/api/docs", nil); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "swagger-ui") {
		t.Fatalf("/api/docs = %d", res.Code)
	}
	if res := peticion(rutas, http.MethodGet, "/api/docs/openapi.json", nil); res.Code != http.StatusOK {
		t.Fatalf("contrato OpenAPI = %d", res.Code)
	}
}

func TestObtenerExtraccion(t *testing.T) {
	id := uuid.New()
	conf := 0.9
	casos := []struct {
		nombre string
		ruta   string
		casos  *casosFalsos
		status int
	}{
		{"existente", "/api/v1/extracciones/" + id.String(), &casosFalsos{obtener: func(i uuid.UUID) (domain.Extraccion, error) {
			return domain.Extraccion{ID: i, Estado: domain.EstadoCompletado, ConfianzaPromedio: &conf, Bloques: []domain.Bloque{{Linea: 1, Texto: "a", Confianza: 1}}}, nil
		}}, http.StatusOK},
		// Huma valida el formato antes de llegar al handler (422)...
		{"identificador inválido", "/api/v1/extracciones/no-es-uuid", &casosFalsos{}, http.StatusUnprocessableEntity},
		// ...y el handler rechaza (400) las formas que uuid.Parse acepta pero no son la canónica.
		{"UUID con llaves", "/api/v1/extracciones/%7B" + id.String() + "%7D", &casosFalsos{}, http.StatusBadRequest},
		{"UUID sin guiones", "/api/v1/extracciones/" + strings.ReplaceAll(id.String(), "-", ""), &casosFalsos{}, http.StatusBadRequest},
		{"no encontrada", "/api/v1/extracciones/" + id.String(), &casosFalsos{obtener: func(uuid.UUID) (domain.Extraccion, error) {
			return domain.Extraccion{}, domain.Nuevo(domain.TipoNoEncontrado, "no existe")
		}}, http.StatusNotFound},
		{"error interno", "/api/v1/extracciones/" + id.String(), &casosFalsos{obtener: func(uuid.UUID) (domain.Extraccion, error) {
			return domain.Extraccion{}, errors.New("secreto interno")
		}}, http.StatusInternalServerError},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			h, logs := nuevoHandler(c.casos)
			res := peticion(h.Rutas(), http.MethodGet, c.ruta, nil)
			if res.Code != c.status {
				t.Fatalf("status = %d, esperado %d; cuerpo %s", res.Code, c.status, res.Body.String())
			}
			if c.status == http.StatusInternalServerError {
				if strings.Contains(res.Body.String(), "secreto interno") {
					t.Fatal("el cuerpo no debe filtrar la causa interna")
				}
				if !strings.Contains(logs.String(), "secreto interno") {
					t.Fatal("la causa interna debe quedar en el log")
				}
			}
		})
	}
}

func TestListarExtracciones(t *testing.T) {
	t.Run("usa el límite por defecto y devuelve el cuerpo", func(t *testing.T) {
		var filtro domain.FiltroExtracciones
		h, _ := nuevoHandler(&casosFalsos{listar: func(f domain.FiltroExtracciones) ([]domain.Extraccion, error) {
			filtro = f
			return []domain.Extraccion{{ID: uuid.New(), Estado: domain.EstadoFallido}}, nil
		}})
		res := peticion(h.Rutas(), http.MethodGet, "/api/v1/extracciones", nil)
		if res.Code != http.StatusOK || filtro.Limite != 50 || filtro.Desde != nil || filtro.Hasta != nil {
			t.Fatalf("status=%d filtro=%+v", res.Code, filtro)
		}
		if !strings.Contains(res.Body.String(), `"fallido"`) {
			t.Fatalf("cuerpo = %s", res.Body.String())
		}
	})
	t.Run("desde posterior a hasta", func(t *testing.T) {
		h, _ := nuevoHandler(&casosFalsos{})
		res := peticion(h.Rutas(), http.MethodGet, "/api/v1/extracciones?desde=2026-12-10T00:00:00Z&hasta=2026-12-01T00:00:00Z", nil)
		if res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), "posterior") {
			t.Fatalf("status=%d cuerpo=%s", res.Code, res.Body.String())
		}
	})
	t.Run("error del servicio", func(t *testing.T) {
		h, _ := nuevoHandler(&casosFalsos{listar: func(domain.FiltroExtracciones) ([]domain.Extraccion, error) {
			return nil, domain.Nuevo(domain.TipoDependenciaNoDisponib, "caído")
		}})
		if res := peticion(h.Rutas(), http.MethodGet, "/api/v1/extracciones", nil); res.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d", res.Code)
		}
	})
	t.Run("parámetro inválido pasa por el transformador de errores", func(t *testing.T) {
		h, _ := nuevoHandler(&casosFalsos{})
		res := peticion(h.Rutas(), http.MethodGet, "/api/v1/extracciones?limite=1000", nil)
		if res.Code != http.StatusUnprocessableEntity && res.Code != http.StatusBadRequest {
			t.Fatalf("status = %d", res.Code)
		}
		if !strings.Contains(res.Header().Get("Content-Type"), "problem+json") {
			t.Fatalf("Content-Type = %q", res.Header().Get("Content-Type"))
		}
	})
}

func TestCrearExtraccion(t *testing.T) {
	id := uuid.New()
	doc := uuid.New()
	ok := func(p service.ParamsCrear) (service.ResultadoCrear, error) {
		return service.ResultadoCrear{Extraccion: domain.Extraccion{ID: id, DocumentoID: p.DocumentoID}, Repetida: p.IdempotencyKey == "repetida-1"}, nil
	}

	t.Run("por documento con repetición idempotente", func(t *testing.T) {
		var recibido service.ParamsCrear
		h, _ := nuevoHandler(&casosFalsos{crear: func(p service.ParamsCrear) (service.ResultadoCrear, error) {
			recibido = p
			return ok(p)
		}})
		body, ct := multipartCon(t, nil, doc.String())
		res := peticion(h.Rutas(), http.MethodPost, "/api/v1/extracciones", body, "Content-Type", ct, "Idempotency-Key", "repetida-1")
		if res.Code != http.StatusCreated {
			t.Fatalf("status = %d, cuerpo %s", res.Code, res.Body.String())
		}
		if res.Header().Get("Idempotent-Replayed") != "true" {
			t.Fatal("falta la cabecera Idempotent-Replayed")
		}
		if recibido.DocumentoID == nil || *recibido.DocumentoID != doc || recibido.IdempotencyKey != "repetida-1" {
			t.Fatalf("parámetros = %+v", recibido)
		}
	})

	t.Run("documento_id inválido", func(t *testing.T) {
		h, _ := nuevoHandler(&casosFalsos{crear: ok})
		casos := map[string]int{
			"no-uuid":                http.StatusUnprocessableEntity, // lo frena Huma
			"{" + doc.String() + "}": http.StatusBadRequest,          // lo frena el handler
			strings.ReplaceAll(doc.String(), "-", ""): http.StatusBadRequest,
		}
		for valor, want := range casos {
			body, ct := multipartCon(t, nil, valor)
			res := peticion(h.Rutas(), http.MethodPost, "/api/v1/extracciones", body, "Content-Type", ct)
			if res.Code != want {
				t.Errorf("documento_id=%q: status = %d, esperado %d; cuerpo %s", valor, res.Code, want, res.Body.String())
			}
		}
	})

	t.Run("sin imagen ni documento_id", func(t *testing.T) {
		h, _ := nuevoHandler(&casosFalsos{crear: ok})
		body, ct := multipartCon(t, nil, "")
		res := peticion(h.Rutas(), http.MethodPost, "/api/v1/extracciones", body, "Content-Type", ct)
		if res.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, cuerpo %s", res.Code, res.Body.String())
		}
	})

	t.Run("imagen más grande que el máximo", func(t *testing.T) {
		h, _ := nuevoHandler(&casosFalsos{crear: ok})
		h.MaxUpload = 10
		body, ct := multipartCon(t, bytes.Repeat([]byte("x"), 200), "")
		res := peticion(h.Rutas(), http.MethodPost, "/api/v1/extracciones", body, "Content-Type", ct)
		if res.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, cuerpo %s", res.Code, res.Body.String())
		}
	})

	t.Run("cuerpo que excede el límite de la petición", func(t *testing.T) {
		h, _ := nuevoHandler(&casosFalsos{crear: ok})
		h.MaxUpload = 10
		body, ct := multipartCon(t, bytes.Repeat([]byte("x"), sobrecargaMultipart+4096), "")
		res := peticion(h.Rutas(), http.MethodPost, "/api/v1/extracciones", body, "Content-Type", ct)
		if res.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, cuerpo %s", res.Code, res.Body.String())
		}
	})

	t.Run("el servicio rechaza la imagen", func(t *testing.T) {
		h, _ := nuevoHandler(&casosFalsos{crear: func(service.ParamsCrear) (service.ResultadoCrear, error) {
			return service.ResultadoCrear{}, domain.Nuevo(domain.TipoFormatoNoSoportado, "formato")
		}})
		body, ct := multipartCon(t, []byte("datos"), "")
		res := peticion(h.Rutas(), http.MethodPost, "/api/v1/extracciones", body, "Content-Type", ct)
		if res.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("status = %d", res.Code)
		}
	})
}

func TestDetalleErrorMapeaCadaTipoAHTTP(t *testing.T) {
	h, _ := nuevoHandler(&casosFalsos{})
	casos := map[domain.Tipo]int{
		domain.TipoInvalido:              http.StatusBadRequest,
		domain.TipoNoAutenticado:         http.StatusUnauthorized,
		domain.TipoProhibido:             http.StatusForbidden,
		domain.TipoNoEncontrado:          http.StatusNotFound,
		domain.TipoConflicto:             http.StatusConflict,
		domain.TipoTamanoExcedido:        http.StatusRequestEntityTooLarge,
		domain.TipoFormatoNoSoportado:    http.StatusUnsupportedMediaType,
		domain.TipoNoProcesable:          http.StatusUnprocessableEntity,
		domain.TipoDependencia:           http.StatusBadGateway,
		domain.TipoDependenciaNoDisponib: http.StatusServiceUnavailable,
		domain.TipoTiempoAgotado:         http.StatusGatewayTimeout,
		domain.TipoInterno:               http.StatusInternalServerError,
	}
	for tipo, want := range casos {
		status, detalle := h.detalleError(domain.Nuevo(tipo, "detalle seguro"))
		if status != want {
			t.Errorf("%s: status = %d, esperado %d", tipo, status, want)
		}
		if (status == http.StatusInternalServerError) == (detalle == "detalle seguro") {
			t.Errorf("%s: el detalle de un error interno debe ocultarse y el resto mostrarse (%q)", tipo, detalle)
		}
	}
	if status, _ := h.detalleError(errors.New("desconocido")); status != http.StatusInternalServerError {
		t.Fatalf("error no tipado = %d, esperado 500", status)
	}
}

func TestTituloProblemaCubreLosEstadosDeclarados(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 405, 409, 413, 415, 422, 500, 502, 503, 504} {
		if tituloProblemaHuma(status) == "" {
			t.Errorf("falta el título para %d", status)
		}
	}
	if tituloProblemaHuma(418) != "" {
		t.Error("un estado no declarado no debe tener título propio")
	}
}

func TestAutenticacionYAutorizacionEnLasRutas(t *testing.T) {
	claves := testutil.NuevasClaves(t, "kid-handler")
	srv := testutil.ServidorJWKS(t, claves)
	aut := &auth.Autenticador{
		Verificador: auth.NuevoParseador(auth.NuevoJWKS(srv.URL, srv.Client(), nil), auth.Opciones{}),
		Cookie:      "session",
	}
	h := &Handler{Casos: &casosFalsos{}, Auth: aut, MaxUpload: 1024}
	rutas := h.Rutas()

	if res := peticion(rutas, http.MethodGet, "/api/v1/extracciones", nil); res.Code != http.StatusUnauthorized {
		t.Fatalf("sin token = %d", res.Code)
	}
	lector := claves.Token(t, "u-consulta", "consulta")
	if res := peticion(rutas, http.MethodGet, "/api/v1/extracciones", nil, "Authorization", "Bearer "+lector); res.Code != http.StatusOK {
		t.Fatalf("consulta lee = %d", res.Code)
	}
	body, ct := multipartCon(t, []byte("datos"), "")
	if res := peticion(rutas, http.MethodPost, "/api/v1/extracciones", body, "Content-Type", ct, "Authorization", "Bearer "+lector); res.Code != http.StatusForbidden {
		t.Fatalf("consulta opera = %d, esperado 403", res.Code)
	}
	body, ct = multipartCon(t, []byte("datos"), "")
	if res := peticion(rutas, http.MethodPost, "/api/v1/extracciones", body, "Content-Type", ct); res.Code != http.StatusUnauthorized {
		t.Fatalf("crear sin token = %d, esperado 401", res.Code)
	}
}

func TestResponseBufferConservaLaPrimeraCabeceraYReportaFallosDeEscritura(t *testing.T) {
	b := nuevoResponseBuffer(http.Header{"X-Uno": {"1"}})
	b.WriteHeader(http.StatusAccepted)
	b.WriteHeader(http.StatusTeapot) // solo cuenta el primero
	if _, err := b.Write([]byte("hola")); err != nil {
		t.Fatal(err)
	}
	res := httptest.NewRecorder()
	if err := b.writeTo(res); err != nil {
		t.Fatal(err)
	}
	if res.Code != http.StatusAccepted || res.Body.String() != "hola" || res.Header().Get("X-Uno") != "1" {
		t.Fatalf("respuesta = %d %q %v", res.Code, res.Body.String(), res.Header())
	}

	// Sin WriteHeader ni Write explícito: el estado por defecto es 200.
	vacio := nuevoResponseBuffer(nil)
	res = httptest.NewRecorder()
	if err := vacio.writeTo(res); err != nil || res.Code != http.StatusOK {
		t.Fatalf("buffer vacío: %d, %v", res.Code, err)
	}
	// Escribir sin cabecera previa fija 200.
	b2 := nuevoResponseBuffer(nil)
	_, _ = b2.Write([]byte("x"))
	if b2.status != http.StatusOK {
		t.Fatalf("status = %d", b2.status)
	}

	// Un destino que falla al escribir devuelve error.
	if err := b.writeTo(escritorRoto{httptest.NewRecorder()}); err == nil {
		t.Fatal("se esperaba el error de escritura")
	}
}

type escritorRoto struct{ *httptest.ResponseRecorder }

func (escritorRoto) Write([]byte) (int, error) { return 0, errors.New("conexión rota") }

func TestTransformarErrorHumaOcultaDetallesInternos(t *testing.T) {
	h, _ := nuevoHandler(&casosFalsos{obtener: func(uuid.UUID) (domain.Extraccion, error) {
		return domain.Extraccion{}, errors.New("detalle-privado-de-bd")
	}})
	res := peticion(h.Rutas(), http.MethodGet, "/api/v1/extracciones/"+uuid.NewString(), nil, "X-Request-Id", "req-abcdefgh")
	if res.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", res.Code)
	}
	cuerpo := res.Body.String()
	if strings.Contains(cuerpo, "detalle-privado") || !strings.Contains(cuerpo, "Ocurrió un error inesperado.") {
		t.Fatalf("cuerpo = %s", cuerpo)
	}
}
