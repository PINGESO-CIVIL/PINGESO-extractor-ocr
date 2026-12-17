package app

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"extractor-ocr/internal/config"
	"extractor-ocr/internal/testutil"
)

// exigirTesseract omite la prueba si el motor OCR no está instalado (igual que las pruebas de ocr y e2e).
func exigirTesseract(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("tesseract"); err != nil {
		t.Skip("tesseract no instalado")
	}
}

func logSilencioso() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func configBase(urlDB string) config.Config {
	return config.Config{
		Env: config.EntornoDev, DatabaseURL: urlDB, FrontendURL: "http://localhost:5150",
		AuthDevBypass: true, AuthCookieName: "session",
		TesseractBin: "tesseract", OCRLangs: "eng", OCRTimeout: 5 * time.Second,
		HTTPClientTimeout: 2 * time.Second, MaxUpload: 1 << 20, ObsoletaTras: 5 * time.Minute,
	}
}

func TestNuevaArmaLaAplicacionCompleta(t *testing.T) {
	exigirTesseract(t)
	cfg := configBase(testutil.BaseDatos(t))
	cfg.BovedaURL = "http://boveda.invalida.test" // se construye el cliente real (no se llama en esta prueba)

	a, err := Nueva(context.Background(), cfg, logSilencioso())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	res := httptest.NewRecorder()
	a.Handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if res.Code != http.StatusOK {
		t.Fatalf("/readyz = %d, cuerpo %s", res.Code, res.Body.String())
	}
	if res.Header().Get("X-Request-Id") == "" {
		t.Fatal("la cadena de middleware debe asignar X-Request-Id")
	}
	if n, err := a.Servicio.RecuperarObsoletas(context.Background()); err != nil || n != 0 {
		t.Fatalf("RecuperarObsoletas = %d, %v", n, err)
	}
}

func TestNuevaConAutenticacionJWT(t *testing.T) {
	exigirTesseract(t)
	cfg := configBase(testutil.BaseDatos(t))
	cfg.Env = config.EntornoTest
	cfg.AuthDevBypass = false
	cfg.AuthJWKSURL = "http://identidad.invalida.test/jwks"

	a, err := Nueva(context.Background(), cfg, logSilencioso())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	res := httptest.NewRecorder()
	a.Handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/v1/extracciones", nil))
	if res.Code != http.StatusUnauthorized {
		t.Fatalf("sin token = %d, esperado 401", res.Code)
	}
}

func TestNuevaRechazaConfiguracionInvalida(t *testing.T) {
	t.Run("DATABASE_URL ilegible", func(t *testing.T) {
		cfg := configBase("postgres://usuario:clave@host:puerto-no-numerico/db")
		if _, err := Nueva(context.Background(), cfg, logSilencioso()); err == nil || !strings.Contains(err.Error(), "DATABASE_URL inválida") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("motor OCR ausente", func(t *testing.T) {
		cfg := configBase("postgres://postgres:postgres@127.0.0.1:1/x?sslmode=disable")
		cfg.TesseractBin = "/no/existe/tesseract"
		if _, err := Nueva(context.Background(), cfg, logSilencioso()); err == nil || !strings.Contains(err.Error(), "motor OCR no disponible") {
			t.Fatalf("error = %v", err)
		}
	})
}
