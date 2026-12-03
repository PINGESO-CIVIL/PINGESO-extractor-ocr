package api

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestParseListarQueryDefecto(t *testing.T) {
	q, errs := ParseListarQuery(url.Values{})
	if len(errs) != 0 || q.Limite != LimiteDefecto || q.Desplazamiento != 0 || q.Estado != "" {
		t.Fatalf("%+v %v", q, errs)
	}
}

func TestParseListarQueryValido(t *testing.T) {
	v := url.Values{"estado": {"fallido"}, "limite": {"10"}, "desplazamiento": {"5"},
		"desde": {"2026-11-23T19:00:00-03:00"}, "hasta": {"2026-11-24T00:00:00Z"}}
	q, errs := ParseListarQuery(v)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	if q.Estado != "fallido" || q.Limite != 10 || q.Desplazamiento != 5 {
		t.Fatalf("%+v", q)
	}
	// Las fechas se normalizan a UTC sin importar el huso con que llegaron.
	if want := time.Date(2026, 11, 23, 22, 0, 0, 0, time.UTC); !q.Desde.Equal(want) || q.Desde.Location() != time.UTC {
		t.Fatalf("desde = %v", q.Desde)
	}
}

func TestParseListarQueryErrores(t *testing.T) {
	v := url.Values{"estado": {"x"}, "limite": {"0"}, "desplazamiento": {"-1"}, "desde": {"ayer"}, "hasta": {"2026-01-01"}}
	_, errs := ParseListarQuery(v)
	campos := map[string]bool{}
	for _, e := range errs {
		campos[e.Campo] = true
	}
	for _, c := range []string{"estado", "limite", "desplazamiento", "desde", "hasta"} {
		if !campos[c] {
			t.Errorf("falta el error del campo %s: %v", c, errs)
		}
	}
	_, errs = ParseListarQuery(url.Values{"limite": {"101"}})
	if len(errs) != 1 {
		t.Fatalf("limite 101 debe fallar: %v", errs)
	}
	_, errs = ParseListarQuery(url.Values{"desde": {"2026-02-01T00:00:00Z"}, "hasta": {"2026-01-01T00:00:00Z"}})
	if len(errs) != 1 || errs[0].Campo != "desde" {
		t.Fatalf("desde > hasta debe fallar: %v", errs)
	}
}

func TestValidarCrear(t *testing.T) {
	id := uuid.New()
	casos := []struct {
		nombre string
		req    CrearExtraccionRequest
		campos int
	}{
		{"imagen sola", CrearExtraccionRequest{Imagen: []byte{1}}, 0},
		{"nada", CrearExtraccionRequest{}, 1},
		{"referencia sin clave", CrearExtraccionRequest{DocumentoID: &id}, 1},
		{"referencia con clave", CrearExtraccionRequest{DocumentoID: &id, IdempotencyKey: "clave-valida-1"}, 0},
		{"clave corta", CrearExtraccionRequest{Imagen: []byte{1}, IdempotencyKey: "corta"}, 1},
		{"clave con espacios", CrearExtraccionRequest{Imagen: []byte{1}, IdempotencyKey: "tiene espacios!"}, 1},
		{"clave larga", CrearExtraccionRequest{Imagen: []byte{1}, IdempotencyKey: strings.Repeat("a", 129)}, 1},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			if got := c.req.Validar(); len(got) != c.campos {
				t.Fatalf("errores = %v, se esperaban %d", got, c.campos)
			}
		})
	}
}
