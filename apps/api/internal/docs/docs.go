// Package docs sirve la documentación interactiva (/api/docs) a partir del contrato embebido.
// internal/docs/openapi.yaml es una copia de contracts/openapi.yaml que mantiene `pnpm codegen`;
// docs_test.go falla si ambas difieren.
package docs

import (
	_ "embed"
	"net/http"
)

//go:embed openapi.yaml
var openapi []byte

// Contrato devuelve el YAML del contrato embebido.
func Contrato() []byte { return openapi }

// Especificacion sirve el contrato OpenAPI.
func Especificacion(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	_, _ = w.Write(openapi)
}

const pagina = `<!doctype html>
<html lang="es">
<head>
  <meta charset="utf-8">
  <title>API Extractor OCR — documentación</title>
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/swagger-ui-dist@5.17.14/swagger-ui.css">
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="https://cdn.jsdelivr.net/npm/swagger-ui-dist@5.17.14/swagger-ui-bundle.js"></script>
  <script>window.ui = SwaggerUIBundle({ url: "/api/docs/openapi.yaml", dom_id: "#swagger-ui" });</script>
</body>
</html>`

// UI sirve la página de Swagger UI (solo se registra con API_ENV=dev).
func UI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(pagina))
}
