package boveda

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"extractor-ocr/internal/domain"
)

func TestDescargarDecodificaContenidoBase64(t *testing.T) {
	contenido := []byte{0, 1, 2, 255}
	id := uuid.New()
	body, err := json.Marshal(base64.StdEncoding.EncodeToString(contenido))
	if err != nil {
		t.Fatal(err)
	}
	peticion := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peticion <- r.Method + " " + r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="factura.png"`)
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	c := NuevoCliente(srv.URL, srv.Client(), int64(len(contenido)))
	got, err := c.Descargar(context.Background(), domain.Actor{}, id)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := <-peticion, "GET /api/v1/documentos/"+id.String()+"/contenido"; got != want {
		t.Fatalf("petición = %q, esperada %q", got, want)
	}
	if !bytes.Equal(got.Contenido, contenido) {
		t.Fatalf("contenido = %v, esperado %v", got.Contenido, contenido)
	}
	if got.Nombre != "factura.png" {
		t.Fatalf("nombre = %q, esperado factura.png", got.Nombre)
	}
}

func TestDescargarRechazaRespuestaInvalidaYSuperaLimite(t *testing.T) {
	casos := []struct {
		nombre      string
		contentType string
		body        string
		maxBytes    int64
	}{
		{"tipo de contenido", "text/plain", `"aGVsbG8="`, 10},
		{"base64 invalido", "application/json", `"no-base64!"`, 32},
		{"contenido excedido", "application/json", `"aGVsbG8="`, 4},
	}

	for _, caso := range casos {
		t.Run(caso.nombre, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", caso.contentType)
				_, _ = w.Write([]byte(caso.body))
			}))
			defer srv.Close()

			c := NuevoCliente(srv.URL, srv.Client(), caso.maxBytes)
			if _, err := c.Descargar(context.Background(), domain.Actor{}, uuid.New()); err == nil {
				t.Fatal("se esperaba un error")
			}
		})
	}
}
