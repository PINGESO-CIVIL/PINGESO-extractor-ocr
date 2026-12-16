package boveda

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"extractor-ocr/internal/domain"
)

func servidor(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func contenidoJSON(t *testing.T, datos []byte) string {
	t.Helper()
	b, err := json.Marshal(base64.StdEncoding.EncodeToString(datos))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func tipoDe(t *testing.T, err error) domain.Tipo {
	t.Helper()
	if err == nil {
		t.Fatal("se esperaba un error")
	}
	return domain.TipoDe(err)
}

func TestDescargarTraduceEstadosHTTP(t *testing.T) {
	casos := map[int]domain.Tipo{
		http.StatusNotFound:            domain.TipoNoProcesable,
		http.StatusUnauthorized:        domain.TipoProhibido,
		http.StatusForbidden:           domain.TipoProhibido,
		http.StatusInternalServerError: domain.TipoDependencia,
	}
	for estado, want := range casos {
		srv := servidor(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(estado) })
		c := NuevoCliente(srv.URL, srv.Client(), 1024)
		_, err := c.Descargar(context.Background(), domain.Actor{}, uuid.New())
		if got := tipoDe(t, err); got != want {
			t.Errorf("estado %d: tipo = %q, esperado %q", estado, got, want)
		}
	}
}

func TestDescargarRechazaCuerpos(t *testing.T) {
	grande := strings.Repeat("A", 4096)
	casos := map[string]struct {
		h    http.HandlerFunc
		want domain.Tipo
	}{
		"Content-Length excesivo": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`"` + grande + `"`))
		}, domain.TipoTamanoExcedido},
		"cuerpo excesivo sin Content-Length": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.(http.Flusher).Flush() // fuerza transferencia chunked: sin Content-Length
			_, _ = w.Write([]byte(`"` + grande + `"`))
		}, domain.TipoTamanoExcedido},
		"JSON que no es un string": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"a":1}`))
		}, domain.TipoDependencia},
	}
	for nombre, c := range casos {
		t.Run(nombre, func(t *testing.T) {
			srv := servidor(t, c.h)
			cl := NuevoCliente(srv.URL, srv.Client(), 16) // límite pequeño: JSON máximo ≈ 1,05 KB
			_, err := cl.Descargar(context.Background(), domain.Actor{}, uuid.New())
			if got := tipoDe(t, err); got != c.want {
				t.Fatalf("tipo = %q, esperado %q", got, c.want)
			}
		})
	}
}

func TestDescargarSinNombreUsaElIdentificador(t *testing.T) {
	id := uuid.New()
	srv := servidor(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(contenidoJSON(t, []byte("abc"))))
	})
	c := NuevoCliente(srv.URL, srv.Client(), 0) // 0 → límite por defecto de 10 MiB
	doc, err := c.Descargar(context.Background(), domain.Actor{}, id)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Nombre != "documento-"+id.String() || string(doc.Contenido) != "abc" {
		t.Fatalf("documento = %+v", doc)
	}
}

func TestDescargarReenviaIdentidadDelActor(t *testing.T) {
	var auth, rid string
	srv := servidor(t, func(w http.ResponseWriter, r *http.Request) {
		auth, rid = r.Header.Get("Authorization"), r.Header.Get("X-Request-Id")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(contenidoJSON(t, []byte("x"))))
	})
	c := NuevoCliente(srv.URL, srv.Client(), 1024)
	if _, err := c.Descargar(context.Background(), domain.Actor{Token: "jwt-1", RequestID: "req-12345678"}, uuid.New()); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer jwt-1" || rid != "req-12345678" {
		t.Fatalf("cabeceras reenviadas = %q, %q", auth, rid)
	}
}

func TestEnviarResultado(t *testing.T) {
	conf := 0.75
	ext := domain.Extraccion{
		ID: uuid.New(), TextoExtraido: "hola", ConfianzaPromedio: &conf,
		Bloques: []domain.Bloque{{Linea: 1, Texto: "hola", Confianza: 0.75}},
	}
	var cuerpo map[string]any
	var clave, rid string
	srv := servidor(t, func(w http.ResponseWriter, r *http.Request) {
		clave, rid = r.Header.Get("Idempotency-Key"), r.Header.Get("X-Request-Id")
		_ = json.NewDecoder(r.Body).Decode(&cuerpo)
		w.WriteHeader(http.StatusOK)
	})
	c := NuevoCliente(srv.URL, srv.Client(), 1024)

	if err := c.EnviarResultado(context.Background(), domain.Actor{RequestID: "req-12345678"}, uuid.New(), "clave-1", ext); err != nil {
		t.Fatal(err)
	}
	if clave != "clave-1" || rid != "req-12345678" {
		t.Fatalf("cabeceras = %q, %q", clave, rid)
	}
	if cuerpo["texto_extraido"] != "hola" || cuerpo["confianza_promedio"] != 0.75 {
		t.Fatalf("cuerpo enviado = %v", cuerpo)
	}

	// Sin confianza ni request-id.
	if err := c.EnviarResultado(context.Background(), domain.Actor{}, uuid.New(), "clave-2", domain.Extraccion{ID: uuid.New()}); err != nil {
		t.Fatal(err)
	}
}

func TestEnviarResultadoTraduceErrores(t *testing.T) {
	casos := map[int]domain.Tipo{
		http.StatusForbidden:  domain.TipoProhibido,
		http.StatusBadGateway: domain.TipoDependencia,
		http.StatusBadRequest: domain.TipoDependencia,
	}
	for estado, want := range casos {
		srv := servidor(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(estado) })
		c := NuevoCliente(srv.URL, srv.Client(), 1024)
		err := c.EnviarResultado(context.Background(), domain.Actor{}, uuid.New(), "k", domain.Extraccion{ID: uuid.New()})
		if got := tipoDe(t, err); got != want {
			t.Errorf("estado %d: tipo = %q, esperado %q", estado, got, want)
		}
	}
}

func TestErroresDeTransporte(t *testing.T) {
	// Bóveda caída: conexión rechazada.
	caida := servidor(t, func(http.ResponseWriter, *http.Request) {})
	url, cliente := caida.URL, caida.Client()
	caida.Close()
	c := NuevoCliente(url, cliente, 1024)
	_, err := c.Descargar(context.Background(), domain.Actor{}, uuid.New())
	if got := tipoDe(t, err); got != domain.TipoDependenciaNoDisponib {
		t.Fatalf("descarga con la Bóveda caída: tipo = %q", got)
	}
	err = c.EnviarResultado(context.Background(), domain.Actor{}, uuid.New(), "k", domain.Extraccion{ID: uuid.New()})
	if got := tipoDe(t, err); got != domain.TipoDependenciaNoDisponib {
		t.Fatalf("envío con la Bóveda caída: tipo = %q", got)
	}

	// Timeout del cliente HTTP.
	lenta := servidor(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	})
	rapido := &http.Client{Timeout: 50 * time.Millisecond}
	_, err = NuevoCliente(lenta.URL, rapido, 1024).Descargar(context.Background(), domain.Actor{}, uuid.New())
	if got := tipoDe(t, err); got != domain.TipoDependenciaNoDisponib || !strings.Contains(domain.Nuevo(got, "").Error(), "dependencia_no_disponible") {
		t.Fatalf("timeout: tipo = %q", got)
	}

	// Cancelación del contexto de la petición.
	ctx, cancelar := context.WithCancel(context.Background())
	cancelar()
	_, err = NuevoCliente(lenta.URL, lenta.Client(), 1024).Descargar(ctx, domain.Actor{}, uuid.New())
	if got := tipoDe(t, err); got != domain.TipoTiempoAgotado {
		t.Fatalf("cancelación: tipo = %q", got)
	}
}

func TestClienteSinInicializarConstruyeElClienteGenerado(t *testing.T) {
	srv := servidor(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(contenidoJSON(t, []byte("ok"))))
	})
	// Cliente armado a mano, sin pasar por NuevoCliente: usa http.Client propio o el por defecto.
	for _, h := range []*http.Client{srv.Client(), nil} {
		c := &Cliente{Base: srv.URL + "/", HTTP: h, MaxBytes: 1024}
		if _, err := c.Descargar(context.Background(), domain.Actor{}, uuid.New()); err != nil {
			t.Fatalf("HTTP=%v: %v", h, err)
		}
	}

	// Una URL base inválida no provoca pánico: la petición falla y se reporta como dependencia no disponible.
	roto := &Cliente{Base: "://invalida"}
	_, err := roto.Descargar(context.Background(), domain.Actor{}, uuid.New())
	if got := tipoDe(t, err); got != domain.TipoDependenciaNoDisponib {
		t.Fatalf("descarga: tipo = %q", got)
	}
	err = roto.EnviarResultado(context.Background(), domain.Actor{}, uuid.New(), "k", domain.Extraccion{ID: uuid.New()})
	if got := tipoDe(t, err); got != domain.TipoDependenciaNoDisponib {
		t.Fatalf("envío: tipo = %q", got)
	}
}

func TestNoConfiguradaRechazaTodo(t *testing.T) {
	var b NoConfigurada
	_, err := b.Descargar(context.Background(), domain.Actor{}, uuid.New())
	if got := tipoDe(t, err); got != domain.TipoDependenciaNoDisponib {
		t.Fatalf("descarga: tipo = %q", got)
	}
	err = b.EnviarResultado(context.Background(), domain.Actor{}, uuid.New(), "k", domain.Extraccion{})
	if got := tipoDe(t, err); got != domain.TipoDependenciaNoDisponib {
		t.Fatalf("envío: tipo = %q", got)
	}
}

func TestNoSigueRedirecciones(t *testing.T) {
	destino := servidor(t, func(http.ResponseWriter, *http.Request) {
		t.Error("no debe seguirse la redirección: se filtraría el JWT a otro host")
	})
	srv := servidor(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destino.URL, http.StatusFound)
	})
	c := NuevoCliente(srv.URL, srv.Client(), 1024)
	_, err := c.Descargar(context.Background(), domain.Actor{Token: "secreto"}, uuid.New())
	if got := tipoDe(t, err); got != domain.TipoDependencia {
		t.Fatalf("tipo = %q, esperado dependencia", got)
	}
}
