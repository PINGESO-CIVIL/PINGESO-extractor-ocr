package e2e_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"extractor-ocr/internal/api"
	"extractor-ocr/internal/httpx"
	"extractor-ocr/internal/testutil"
)

func TestE2EBinarioRealSalud(t *testing.T) {
	exigirTesseract(t)
	dbURL := testutil.BaseDatos(t)
	claves := testutil.NuevasClaves(t, "k-binario-1")
	jwksSrv := testutil.ServidorJWKS(t, claves)
	bov := nuevoMockBoveda(t)

	baseURL := iniciarBinarioReal(t, dbURL, jwksSrv.URL, bov.Server.URL)
	cli := &http.Client{Timeout: 5 * time.Second}

	t.Run("GET /healthz responde 200 ok", func(t *testing.T) {
		resp, err := cli.Get(baseURL + "/healthz")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK || string(body) != "ok" {
			t.Fatalf("status=%d body=%q, esperado 200 ok", resp.StatusCode, string(body))
		}
		if resp.Header.Get(httpx.HeaderRequestID) == "" {
			t.Fatal("se esperaba cabecera X-Request-Id en /healthz")
		}
	})

	t.Run("GET /readyz responde 200 ready contra PostgreSQL real", func(t *testing.T) {
		resp, err := cli.Get(baseURL + "/readyz")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK || string(body) != "ready" {
			t.Fatalf("status=%d body=%q, esperado 200 ready", resp.StatusCode, string(body))
		}
		if resp.Header.Get(httpx.HeaderRequestID) == "" {
			t.Fatal("se esperaba cabecera X-Request-Id en /readyz")
		}
	})

	t.Run("POST /healthz devuelve 405 RFC 9457", func(t *testing.T) {
		resp, err := cli.Post(baseURL+"/healthz", "text/plain", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("status=%d, esperado 405", resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, api.ContentTypeProblem) {
			t.Fatalf("Content-Type=%q, esperado %q", ct, api.ContentTypeProblem)
		}
	})

	t.Run("ruta inexistente devuelve 404 RFC 9457", func(t *testing.T) {
		resp, err := cli.Get(baseURL + "/api/v1/no-existe")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("status=%d, esperado 404", resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, api.ContentTypeProblem) {
			t.Fatalf("Content-Type=%q, esperado %q", ct, api.ContentTypeProblem)
		}
	})
}

func TestE2ESaludYCORSEnProceso(t *testing.T) {
	env := iniciarEntorno(t, opcionesEntorno{})

	t.Run("healthz y readyz en proceso", func(t *testing.T) {
		for _, tc := range []struct {
			ruta string
			body string
		}{
			{"/healthz", "ok"},
			{"/readyz", "ready"},
		} {
			resp, err := env.HTTP.Get(env.BaseURL + tc.ruta)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK || string(b) != tc.body {
				t.Fatalf("%s: status=%d body=%q, esperado 200 %q", tc.ruta, resp.StatusCode, string(b), tc.body)
			}
		}
	})

	t.Run("MF-08 preflight CORS origen autorizado y ajeno", func(t *testing.T) {
		reqOK, _ := http.NewRequest(http.MethodOptions, env.BaseURL+"/api/v1/extracciones", nil)
		reqOK.Header.Set("Origin", origenPrueba)
		reqOK.Header.Set("Access-Control-Request-Method", http.MethodPost)
		respOK, err := env.HTTP.Do(reqOK)
		if err != nil {
			t.Fatal(err)
		}
		_ = respOK.Body.Close()
		if respOK.StatusCode != http.StatusNoContent {
			t.Fatalf("CORS autorizado status=%d, esperado 204", respOK.StatusCode)
		}
		if got := respOK.Header.Get("Access-Control-Allow-Origin"); got != origenPrueba {
			t.Fatalf("Access-Control-Allow-Origin=%q, esperado %q", got, origenPrueba)
		}

		reqAjeno, _ := http.NewRequest(http.MethodOptions, env.BaseURL+"/api/v1/extracciones", nil)
		reqAjeno.Header.Set("Origin", "https://ajeno.example")
		reqAjeno.Header.Set("Access-Control-Request-Method", http.MethodPost)
		respAjeno, err := env.HTTP.Do(reqAjeno)
		if err != nil {
			t.Fatal(err)
		}
		_ = respAjeno.Body.Close()
		if respAjeno.StatusCode != http.StatusNoContent {
			t.Fatalf("CORS ajeno status=%d, esperado 204", respAjeno.StatusCode)
		}
		if got := respAjeno.Header.Get("Access-Control-Allow-Origin"); got != "" {
			t.Fatalf("no se esperaba Access-Control-Allow-Origin para origen ajeno, obtenido %q", got)
		}
	})
}
