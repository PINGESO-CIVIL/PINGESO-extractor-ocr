package main

import (
	"fmt"
	"net/http"
	"os"

	"extractor-ocr/internal/config"
	"extractor-ocr/internal/handler"
)

func main() {
	if err := generar(); err != nil {
		fmt.Fprintln(os.Stderr, "no se pudo generar OpenAPI:", err)
		os.Exit(1)
	}
}

func generar() error {
	mux := http.NewServeMux()
	h := &handler.Handler{MaxUpload: config.MaxUploadBytesTope}
	contenido, err := h.RegistrarAPI(mux, "").OpenAPI().YAML()
	if err != nil {
		return fmt.Errorf("serializar especificación: %w", err)
	}

	for _, ruta := range []string{"../../contracts/openapi.yaml", "internal/docs/openapi.yaml"} {
		if err := os.WriteFile(ruta, contenido, 0o644); err != nil {
			return fmt.Errorf("escribir %s: %w", ruta, err)
		}
	}
	return nil
}
