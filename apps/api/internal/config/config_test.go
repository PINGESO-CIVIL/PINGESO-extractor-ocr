package config

import (
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func base() map[string]string {
	return map[string]string{
		"API_ENV":       "test",
		"DATABASE_URL":  "postgres://u:p@db:5432/x?sslmode=disable",
		"FRONTEND_URL":  "http://localhost:5150",
		"AUTH_JWKS_URL": "http://identidad/jwks",
	}
}

func TestLoadValida(t *testing.T) {
	c, err := Load(env(base()), "v1")
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != 8080 || c.OCRTimeout != 20*time.Second || c.HTTPClientTimeout != 5*time.Second || c.MaxUpload != 10<<20 {
		t.Fatalf("valores por defecto inesperados: %+v", c)
	}
	if c.Version != "v1" || c.AuthCookieName != "session" || c.OCRLangs != "spa+eng" {
		t.Fatalf("defaults inesperados: %+v", c)
	}
}

func TestLoadErrores(t *testing.T) {
	casos := map[string]struct {
		mut  func(map[string]string)
		want string
	}{
		"sin DATABASE_URL":       {func(m map[string]string) { delete(m, "DATABASE_URL") }, "DATABASE_URL es obligatoria"},
		"plantilla DATABASE_URL": {func(m map[string]string) { m["DATABASE_URL"] = "replace-with-db" }, "plantilla"},
		"esquema DATABASE_URL":   {func(m map[string]string) { m["DATABASE_URL"] = "mysql://x" }, "postgres://"},
		"sin FRONTEND_URL":       {func(m map[string]string) { delete(m, "FRONTEND_URL") }, "FRONTEND_URL es obligatoria"},
		"origen con ruta":        {func(m map[string]string) { m["FRONTEND_URL"] = "http://x/ruta" }, "sin ruta"},
		"entorno inválido":       {func(m map[string]string) { m["API_ENV"] = "staging" }, "API_ENV"},
		"puerto inválido":        {func(m map[string]string) { m["API_PORT"] = "99999" }, "API_PORT"},
		"sin JWKS":               {func(m map[string]string) { delete(m, "AUTH_JWKS_URL") }, "AUTH_JWKS_URL es obligatoria"},
		"JWKS plantilla":         {func(m map[string]string) { m["AUTH_JWKS_URL"] = "replace-with-auth-jwks-url" }, "plantilla"},
		"bypass fuera de dev":    {func(m map[string]string) { m["AUTH_DEV_BYPASS"] = "true" }, "AUTH_DEV_BYPASS"},
		"idiomas inválidos":      {func(m map[string]string) { m["OCR_LANGS"] = "es;rm -rf" }, "OCR_LANGS"},
		"timeout inválido":       {func(m map[string]string) { m["OCR_TIMEOUT"] = "mucho" }, "OCR_TIMEOUT"},
		"max upload excesivo":    {func(m map[string]string) { m["MAX_UPLOAD_BYTES"] = "999999999" }, "MAX_UPLOAD_BYTES"},
		"cookie inválida":        {func(m map[string]string) { m["AUTH_COOKIE_NAME"] = "a b" }, "AUTH_COOKIE_NAME"},
		"nivel de log inválido":  {func(m map[string]string) { m["LOG_LEVEL"] = "ruidoso" }, "LOG_LEVEL"},
		"boveda sin url en prod": {func(m map[string]string) {
			m["API_ENV"] = "prod"
			m["AUTH_JWKS_URL"] = "https://identidad/jwks"
		}, "BOVEDA_URL es obligatoria"},
		"https en prod": {func(m map[string]string) {
			m["API_ENV"] = "prod"
			m["BOVEDA_URL"] = "https://boveda"
		}, "AUTH_JWKS_URL: en producción debe usar https"},
	}
	for nombre, c := range casos {
		t.Run(nombre, func(t *testing.T) {
			m := base()
			c.mut(m)
			_, err := Load(env(m), "dev")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("se esperaba error con %q, se obtuvo %v", c.want, err)
			}
		})
	}
}

func TestLoadDevBypassYBoveda(t *testing.T) {
	m := base()
	m["API_ENV"] = "dev"
	m["AUTH_DEV_BYPASS"] = "true"
	delete(m, "AUTH_JWKS_URL")
	m["BOVEDA_URL"] = "replace-with-boveda-url"
	c, err := Load(env(m), "dev")
	if err != nil {
		t.Fatal(err)
	}
	if !c.AuthDevBypass || c.BovedaURL != "" {
		t.Fatalf("config inesperada: %+v", c)
	}
	m["BOVEDA_URL"] = "http://boveda:8080/"
	c, err = Load(env(m), "dev")
	if err != nil || c.BovedaURL != "http://boveda:8080" {
		t.Fatalf("BOVEDA_URL: %v %q", err, c.BovedaURL)
	}
}

func TestLoadAgregaErrores(t *testing.T) {
	_, err := Load(env(map[string]string{}), "dev")
	if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") || !strings.Contains(err.Error(), "FRONTEND_URL") {
		t.Fatalf("debe informar todos los errores juntos: %v", err)
	}
}
