// Package config carga y valida la configuración desde variables de entorno, la validación ocurre al arrancar: el servicio no inicia con configuración inválida.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	EntornoDev  = "dev"
	EntornoTest = "test"
	EntornoProd = "prod"

	// MaxUploadBytesTope es el máximo absoluto que acepta el servicio (MF-03).
	MaxUploadBytesTope = 10 << 20
)

var (
	reLangs    = regexp.MustCompile(`^[a-z]{3}(_[a-z]+)?(\+[a-z]{3}(_[a-z]+)?)*$`)
	reCookie   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	reLogLevel = regexp.MustCompile(`^(debug|info|warn|error)$`)
)

// Config es la configuración validada del servicio.
type Config struct {
	Version string
	Env     string
	Port    int

	DatabaseURL string
	FrontendURL string

	AuthJWKSURL    string
	AuthIssuer     string
	AuthAudience   string
	AuthCookieName string
	AuthDevBypass  bool

	BovedaURL         string
	HTTPClientTimeout time.Duration

	TesseractBin string
	OCRLangs     string
	OCRTimeout   time.Duration
	MaxUpload    int64

	// ObsoletaTras es la antigüedad desde la cual una extracción en "procesando"
	// se considera interrumpida al arrancar el servicio.
	ObsoletaTras time.Duration

	LogLevel string
}

// Load construye la configuración a partir de getenv (os.Getenv en producción)
// y devuelve todos los errores de validación juntos.
func Load(getenv func(string) string, version string) (Config, error) {
	var errs []error
	get := func(k, def string) string {
		if v := strings.TrimSpace(getenv(k)); v != "" {
			return v
		}
		return def
	}
	fail := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }

	c := Config{Version: version}
	c.Env = get("API_ENV", EntornoProd)
	switch c.Env {
	case EntornoDev, EntornoTest, EntornoProd:
	default:
		fail("API_ENV debe ser dev, test o prod (se recibió %q)", c.Env)
	}

	c.Port = intVar(get("API_PORT", "8080"), "API_PORT", 1, 65535, &errs)
	c.LogLevel = get("LOG_LEVEL", "info")
	if !reLogLevel.MatchString(c.LogLevel) {
		fail("LOG_LEVEL debe ser debug, info, warn o error")
	}

	c.DatabaseURL = get("DATABASE_URL", "")
	switch {
	case c.DatabaseURL == "":
		fail("DATABASE_URL es obligatoria")
	case placeholder(c.DatabaseURL):
		fail("DATABASE_URL conserva el valor de plantilla")
	default:
		if u, err := url.Parse(c.DatabaseURL); err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
			fail("DATABASE_URL debe ser una URL postgres://")
		}
	}

	c.FrontendURL = strings.TrimRight(get("FRONTEND_URL", ""), "/")
	if c.FrontendURL == "" {
		fail("FRONTEND_URL es obligatoria (origen permitido por CORS)")
	} else if err := checkOrigin(c.FrontendURL); err != nil {
		fail("FRONTEND_URL: %v", err)
	}

	c.AuthDevBypass = get("AUTH_DEV_BYPASS", "false") == "true"
	if c.AuthDevBypass && c.Env != EntornoDev {
		fail("AUTH_DEV_BYPASS solo puede activarse con API_ENV=dev")
	}
	c.AuthJWKSURL = get("AUTH_JWKS_URL", "")
	if !c.AuthDevBypass {
		switch {
		case c.AuthJWKSURL == "":
			fail("AUTH_JWKS_URL es obligatoria")
		case placeholder(c.AuthJWKSURL):
			fail("AUTH_JWKS_URL conserva el valor de plantilla")
		default:
			if err := checkServiceURL(c.AuthJWKSURL, c.Env); err != nil {
				fail("AUTH_JWKS_URL: %v", err)
			}
		}
	}
	c.AuthIssuer = get("AUTH_ISSUER", "")
	c.AuthAudience = get("AUTH_AUDIENCE", "")
	c.AuthCookieName = get("AUTH_COOKIE_NAME", "session")
	if !reCookie.MatchString(c.AuthCookieName) {
		fail("AUTH_COOKIE_NAME contiene caracteres inválidos")
	}

	c.BovedaURL = strings.TrimRight(get("BOVEDA_URL", ""), "/")
	switch {
	case c.BovedaURL == "" && c.Env == EntornoProd:
		fail("BOVEDA_URL es obligatoria en producción")
	case c.BovedaURL != "" && placeholder(c.BovedaURL):
		if c.Env == EntornoProd {
			fail("BOVEDA_URL conserva el valor de plantilla")
		}
		c.BovedaURL = ""
	case c.BovedaURL != "":
		if err := checkServiceURL(c.BovedaURL, c.Env); err != nil {
			fail("BOVEDA_URL: %v", err)
		}
	}
	c.HTTPClientTimeout = durVar(get("HTTP_CLIENT_TIMEOUT", "5s"), "HTTP_CLIENT_TIMEOUT", time.Second, 30*time.Second, &errs)

	c.TesseractBin = get("TESSERACT_BIN", "tesseract")
	c.OCRLangs = get("OCR_LANGS", "spa+eng")
	if !reLangs.MatchString(c.OCRLangs) {
		fail("OCR_LANGS inválido (ejemplo: spa+eng)")
	}
	c.OCRTimeout = durVar(get("OCR_TIMEOUT", "20s"), "OCR_TIMEOUT", time.Second, 2*time.Minute, &errs)
	c.MaxUpload = int64(intVar(get("MAX_UPLOAD_BYTES", strconv.Itoa(MaxUploadBytesTope)), "MAX_UPLOAD_BYTES", 1024, MaxUploadBytesTope, &errs))
	c.ObsoletaTras = durVar(get("EXTRACCION_OBSOLETA_TRAS", "5m"), "EXTRACCION_OBSOLETA_TRAS", time.Minute, 24*time.Hour, &errs)

	return c, errors.Join(errs...)
}

func placeholder(v string) bool { return strings.Contains(v, "replace-with-") }

func intVar(raw, name string, min, max int, errs *[]error) int {
	n, err := strconv.Atoi(raw)
	if err != nil || n < min || n > max {
		*errs = append(*errs, fmt.Errorf("%s debe ser un entero entre %d y %d", name, min, max))
		return min
	}
	return n
}

func durVar(raw, name string, min, max time.Duration, errs *[]error) time.Duration {
	d, err := time.ParseDuration(raw)
	if err != nil || d < min || d > max {
		*errs = append(*errs, fmt.Errorf("%s debe ser una duración entre %s y %s", name, min, max))
		return min
	}
	return d
}

func checkOrigin(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Path != "" || u.RawQuery != "" {
		return errors.New("debe ser un origen http(s) sin ruta (ej. http://localhost:5150)")
	}
	return nil
}

// checkServiceURL exige https fuera de dev/test para que el JWT y los datos no viajen en claro.
func checkServiceURL(raw, env string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("debe ser una URL http(s) válida")
	}
	if u.Scheme == "http" && env == EntornoProd {
		return errors.New("en producción debe usar https")
	}
	return nil
}
