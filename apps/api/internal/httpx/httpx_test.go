package httpx

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAsignarRequestIDReutilizaOGenera(t *testing.T) {
	var visto string
	h := AsignarRequestID(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		visto = RequestID(r.Context())
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(HeaderRequestID, "abc-12345678")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if visto != "abc-12345678" || res.Header().Get(HeaderRequestID) != "abc-12345678" {
		t.Fatalf("debía reutilizar el id entrante, obtuvo %q", visto)
	}

	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(HeaderRequestID, "corto")
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if visto == "corto" || len(visto) != 36 {
		t.Fatalf("debía generar un UUID nuevo, obtuvo %q", visto)
	}
}

func TestRequestIDSinValor(t *testing.T) {
	if got := RequestID(context.Background()); got != "" {
		t.Fatalf("RequestID = %q, esperado vacío", got)
	}
}

func TestRecuperarPanicAntesDeEscribir(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	h := Registrar(log)(Recuperar(log)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	})))

	res := httptest.NewRecorder()
	h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/x", nil))

	if res.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, esperado 500", res.Code)
	}
	if strings.Contains(res.Body.String(), "boom") {
		t.Fatal("el cuerpo no debe filtrar el detalle del panic")
	}
	if !strings.Contains(logs.String(), "panic recuperado") {
		t.Fatalf("falta el log del panic: %s", logs.String())
	}
}

func TestRecuperarPanicDespuesDeEscribir(t *testing.T) {
	log := slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil))
	h := Registrar(log)(Recuperar(log)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		panic("tarde")
	})))

	res := httptest.NewRecorder()
	h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/x", nil))

	if res.Code != http.StatusAccepted {
		t.Fatalf("status = %d: no se debe reescribir una respuesta ya enviada", res.Code)
	}
}

func TestRegistrarNivelesYRuta(t *testing.T) {
	casos := []struct {
		estado int
		nivel  string
	}{
		{http.StatusOK, `"level":"INFO"`},
		{http.StatusNotFound, `"level":"WARN"`},
		{http.StatusBadGateway, `"level":"ERROR"`},
	}
	for _, c := range casos {
		var logs bytes.Buffer
		log := slog.New(slog.NewJSONHandler(&logs, nil))
		h := Registrar(log)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(c.estado)
			w.WriteHeader(http.StatusTeapot) // el segundo WriteHeader no debe cambiar el estado registrado
		}))
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/x?secreto=1", nil))

		salida := logs.String()
		if !strings.Contains(salida, c.nivel) {
			t.Errorf("estado %d: nivel esperado %s en %s", c.estado, c.nivel, salida)
		}
		if strings.Contains(salida, "secreto") {
			t.Error("el log no debe incluir la query string")
		}
	}
}

func TestRegistrarEscrituraSinCabeceraEsOK(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	h := Registrar(log)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("cuerpo"))
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/x", nil))
	if !strings.Contains(logs.String(), `"estado":200`) {
		t.Fatalf("Write sin WriteHeader debe registrarse como 200: %s", logs.String())
	}
}

func TestRutaDe(t *testing.T) {
	casos := []struct {
		patron, path, want string
	}{
		{"GET /api/v1/extracciones/{id}", "/api/v1/extracciones/123", "/api/v1/extracciones/{id}"},
		{"/healthz", "/healthz", "/healthz"},
		{"", "/otra?x=1", "/otra"},
	}
	for _, c := range casos {
		r := httptest.NewRequest(http.MethodGet, c.path, nil)
		r.Pattern = c.patron
		if got := rutaDe(r); got != c.want {
			t.Errorf("rutaDe(%q) = %q, esperado %q", c.patron, got, c.want)
		}
	}
}
