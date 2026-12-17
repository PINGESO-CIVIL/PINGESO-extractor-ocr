package e2e_test

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"extractor-ocr/internal/api"
)

func TestE2ERechazosYResiliencia(t *testing.T) {
	t.Run("MF-02 formato no soportado (415) y MF-04 imagen corrupta (422)", func(t *testing.T) {
		env := iniciarEntorno(t, opcionesEntorno{})
		tok := env.Claves.Token(t, "u-rechazos", "operador")

		resp415, body415 := postMultipartExtraccion(t, env.HTTP, env.BaseURL, peticionExtraccion{
			Token:         tok,
			NombreArchivo: "notas.txt",
			Imagen:        []byte("esto es texto plano, no una imagen"),
		})
		if resp415.StatusCode != http.StatusUnsupportedMediaType {
			t.Fatalf("MF-02 status=%d, esperado 415 (body: %s)", resp415.StatusCode, string(body415))
		}
		if ct := resp415.Header.Get("Content-Type"); !strings.HasPrefix(ct, api.ContentTypeProblem) {
			t.Fatalf("MF-02 Content-Type=%q, esperado %q", ct, api.ContentTypeProblem)
		}

		pngTruncado := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, []byte("corrupto")...)
		resp422, body422 := postMultipartExtraccion(t, env.HTTP, env.BaseURL, peticionExtraccion{
			Token:         tok,
			NombreArchivo: "rota.png",
			Imagen:        pngTruncado,
		})
		if resp422.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("MF-04 status=%d, esperado 422 (body: %s)", resp422.StatusCode, string(body422))
		}
		if ct := resp422.Header.Get("Content-Type"); !strings.HasPrefix(ct, api.ContentTypeProblem) {
			t.Fatalf("MF-04 Content-Type=%q, esperado %q", ct, api.ContentTypeProblem)
		}
	})

	t.Run("MF-03 archivo supera MaxUpload (413)", func(t *testing.T) {
		env := iniciarEntorno(t, opcionesEntorno{maxUpload: 2048})
		tok := env.Claves.Token(t, "u-limite", "operador")

		resp413, body413 := postMultipartExtraccion(t, env.HTTP, env.BaseURL, peticionExtraccion{
			Token:         tok,
			NombreArchivo: "grande.png",
			Imagen:        bytes.Repeat([]byte("A"), 4096),
		})
		if resp413.StatusCode != http.StatusRequestEntityTooLarge {
			t.Fatalf("MF-03 status=%d, esperado 413 (body: %s)", resp413.StatusCode, string(body413))
		}
		if ct := resp413.Header.Get("Content-Type"); !strings.HasPrefix(ct, api.ContentTypeProblem) {
			t.Fatalf("MF-03 Content-Type=%q, esperado %q", ct, api.ContentTypeProblem)
		}
	})

	t.Run("MF-06 Boveda PT7 error 500 devuelve 502 y no confirma extraccion", func(t *testing.T) {
		env := iniciarEntorno(t, opcionesEntorno{})
		docID := uuid.New()
		env.Boveda.RegistrarDocumento(docID, cargarFacturaPrueba(t))
		env.Boveda.ConfigurarEnvio(http.StatusInternalServerError, 0)
		tok := env.Claves.Token(t, "u-boveda-err", "operador")

		resp502, body502 := postMultipartExtraccion(t, env.HTTP, env.BaseURL, peticionExtraccion{
			Token:          tok,
			IdempotencyKey: "idem-boveda-500-01",
			DocumentoID:    docID.String(),
		})
		if resp502.StatusCode != http.StatusBadGateway {
			t.Fatalf("MF-06 (500 PT7) status=%d, esperado 502 (body: %s)", resp502.StatusCode, string(body502))
		}
		if ct := resp502.Header.Get("Content-Type"); !strings.HasPrefix(ct, api.ContentTypeProblem) {
			t.Fatalf("MF-06 Content-Type=%q, esperado %q", ct, api.ContentTypeProblem)
		}

		var completadas int
		if err := env.Pool.QueryRow(context.Background(), `SELECT count(*) FROM extracciones WHERE documento_id = $1 AND estado = 'completado'`, docID).Scan(&completadas); err != nil {
			t.Fatalf("consultar extracciones: %v", err)
		}
		if completadas != 0 {
			t.Fatalf("la extracción no debe quedar completado si PT7 rechazó el resultado; completadas=%d", completadas)
		}
	})

	t.Run("MF-06 Boveda PT7 timeout devuelve 503", func(t *testing.T) {
		env := iniciarEntorno(t, opcionesEntorno{httpTimeout: time.Second})
		docID := uuid.New()
		env.Boveda.RegistrarDocumento(docID, cargarFacturaPrueba(t))
		env.Boveda.ConfigurarDescarga(http.StatusOK, 1500*time.Millisecond)
		tok := env.Claves.Token(t, "u-boveda-to", "operador")

		resp503, body503 := postMultipartExtraccion(t, env.HTTP, env.BaseURL, peticionExtraccion{
			Token:          tok,
			IdempotencyKey: "idem-boveda-timeout-01",
			DocumentoID:    docID.String(),
		})
		if resp503.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("MF-06 (timeout PT7) status=%d, esperado 503 (body: %s)", resp503.StatusCode, string(body503))
		}
		if ct := resp503.Header.Get("Content-Type"); !strings.HasPrefix(ct, api.ContentTypeProblem) {
			t.Fatalf("MF-06 timeout Content-Type=%q, esperado %q", ct, api.ContentTypeProblem)
		}
	})

	t.Run("MF-10 autorizacion en ruta real (401 sin token y 403 consulta en POST)", func(t *testing.T) {
		env := iniciarEntorno(t, opcionesEntorno{})
		tokConsulta := env.Claves.Token(t, "u-consulta-post", "consulta")

		resp401, _ := postMultipartExtraccion(t, env.HTTP, env.BaseURL, peticionExtraccion{
			Imagen: cargarFacturaPrueba(t),
		})
		if resp401.StatusCode != http.StatusUnauthorized {
			t.Fatalf("sin token status=%d, esperado 401", resp401.StatusCode)
		}

		resp403, _ := postMultipartExtraccion(t, env.HTTP, env.BaseURL, peticionExtraccion{
			Token:  tokConsulta,
			Imagen: cargarFacturaPrueba(t),
		})
		if resp403.StatusCode != http.StatusForbidden {
			t.Fatalf("rol consulta en POST status=%d, esperado 403", resp403.StatusCode)
		}
	})
}
