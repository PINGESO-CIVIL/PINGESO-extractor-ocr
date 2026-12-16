package docs

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestContratoEmbebidoCoincideConElPublicado(t *testing.T) {
	publicado, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "contracts", "openapi.yaml"))
	if err != nil {
		t.Skipf("no se encontró contracts/openapi.yaml: %v", err)
	}
	if !bytes.Equal(Contrato(), publicado) {
		t.Fatal("internal/docs/openapi.yaml difiere de contracts/openapi.yaml: ejecuta `pnpm codegen`")
	}
}

func TestEspecificacionSirveElContrato(t *testing.T) {
	res := httptest.NewRecorder()
	Especificacion(res, httptest.NewRequest(http.MethodGet, "/api/docs/openapi.yaml", nil))

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d", res.Code)
	}
	if got := res.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/yaml") {
		t.Fatalf("Content-Type = %q", got)
	}
	if !bytes.Equal(res.Body.Bytes(), Contrato()) {
		t.Fatal("el cuerpo no coincide con el contrato embebido")
	}
}

func TestUISirveSwagger(t *testing.T) {
	res := httptest.NewRecorder()
	UI(res, httptest.NewRequest(http.MethodGet, "/api/docs", nil))

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d", res.Code)
	}
	if got := res.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
		t.Fatalf("Content-Type = %q", got)
	}
	if !strings.Contains(res.Body.String(), "swagger-ui") {
		t.Fatal("la página no referencia Swagger UI")
	}
}
