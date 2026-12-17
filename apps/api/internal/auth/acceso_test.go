package auth_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"extractor-ocr/internal/api"
	"extractor-ocr/internal/auth"
	"extractor-ocr/internal/testutil"
)

const (
	origenFrontend = "http://localhost:5150"
	cookieSesion   = "session"
)

func nuevoAutenticadorPrueba(t *testing.T, op auth.Opciones) (*auth.Autenticador, *testutil.Claves) {
	t.Helper()
	claves := testutil.NuevasClaves(t, "k-acceso-1")
	srv := testutil.ServidorJWKS(t, claves)
	jwks := auth.NuevoJWKS(srv.URL, srv.Client(), nil)
	return &auth.Autenticador{
		Verificador: auth.NuevoParseador(jwks, op),
		Cookie:      cookieSesion,
		Origen:      origenFrontend,
	}, claves
}

func TestMatrizAccesoPorRol(t *testing.T) {
	aut, claves := nuevoAutenticadorPrueba(t, auth.Opciones{})

	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := auth.PrincipalDe(r.Context())
		if !ok || p.Sub == "" {
			t.Error("se esperaba Principal en el contexto")
		}
		w.WriteHeader(http.StatusOK)
	})

	casos := []struct {
		nombre     string
		claims     jwt.MapClaims
		metodo     string
		permiso    string
		wantStatus int
	}{
		{
			nombre:     "admin puede leer",
			claims:     jwt.MapClaims{"sub": "u-admin", "roles": []string{"admin"}, "exp": time.Now().Add(time.Hour).Unix()},
			metodo:     http.MethodGet,
			permiso:    auth.PermisoLeer,
			wantStatus: http.StatusOK,
		},
		{
			nombre:     "admin puede operar",
			claims:     jwt.MapClaims{"sub": "u-admin", "roles": []string{"admin"}, "exp": time.Now().Add(time.Hour).Unix()},
			metodo:     http.MethodPost,
			permiso:    auth.PermisoOperar,
			wantStatus: http.StatusOK,
		},
		{
			nombre:     "operador puede leer",
			claims:     jwt.MapClaims{"sub": "u-op", "roles": []string{"operador"}, "exp": time.Now().Add(time.Hour).Unix()},
			metodo:     http.MethodGet,
			permiso:    auth.PermisoLeer,
			wantStatus: http.StatusOK,
		},
		{
			nombre:     "operador puede operar",
			claims:     jwt.MapClaims{"sub": "u-op", "roles": []string{"operador"}, "exp": time.Now().Add(time.Hour).Unix()},
			metodo:     http.MethodPost,
			permiso:    auth.PermisoOperar,
			wantStatus: http.StatusOK,
		},
		{
			nombre:     "consulta puede leer",
			claims:     jwt.MapClaims{"sub": "u-cons", "roles": []string{"consulta"}, "exp": time.Now().Add(time.Hour).Unix()},
			metodo:     http.MethodGet,
			permiso:    auth.PermisoLeer,
			wantStatus: http.StatusOK,
		},
		{
			nombre:     "consulta no puede operar",
			claims:     jwt.MapClaims{"sub": "u-cons", "roles": []string{"consulta"}, "exp": time.Now().Add(time.Hour).Unix()},
			metodo:     http.MethodPost,
			permiso:    auth.PermisoOperar,
			wantStatus: http.StatusForbidden,
		},
		{
			nombre:     "claim rol singular consulta lee pero no opera",
			claims:     jwt.MapClaims{"sub": "u-cons-2", "rol": "consulta", "exp": time.Now().Add(time.Hour).Unix()},
			metodo:     http.MethodPost,
			permiso:    auth.PermisoOperar,
			wantStatus: http.StatusForbidden,
		},
		{
			nombre:     "sin roles no puede leer",
			claims:     jwt.MapClaims{"sub": "u-vacio", "roles": []string{}, "exp": time.Now().Add(time.Hour).Unix()},
			metodo:     http.MethodGet,
			permiso:    auth.PermisoLeer,
			wantStatus: http.StatusForbidden,
		},
		{
			nombre:     "rol desconocido no puede leer",
			claims:     jwt.MapClaims{"sub": "u-inv", "roles": []string{"invitado"}, "exp": time.Now().Add(time.Hour).Unix()},
			metodo:     http.MethodGet,
			permiso:    auth.PermisoLeer,
			wantStatus: http.StatusForbidden,
		},
	}

	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			tok := claves.TokenConClaims(t, c.claims)
			req := httptest.NewRequest(c.metodo, "/api/v1/extracciones", nil)
			req.Header.Set("Authorization", "Bearer "+tok)
			rec := httptest.NewRecorder()

			aut.Exigir(c.permiso, okHandler).ServeHTTP(rec, req)

			if rec.Code != c.wantStatus {
				t.Fatalf("status = %d, esperado %d (body: %s)", rec.Code, c.wantStatus, rec.Body.String())
			}
			if c.wantStatus == http.StatusForbidden {
				if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, api.ContentTypeProblem) {
					t.Fatalf("Content-Type = %q, esperado %q", ct, api.ContentTypeProblem)
				}
			}
		})
	}
}

func TestAutenticacionRechazaTokensInvalidos(t *testing.T) {
	aut, claves := nuevoAutenticadorPrueba(t, auth.Opciones{
		Issuer:   "https://identidad.local",
		Audience: "extractor-ocr",
	})
	otrasClaves := testutil.NuevasClaves(t, "k-desconocida")

	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	casos := []struct {
		nombre string
		header string
	}{
		{
			nombre: "sin token",
			header: "",
		},
		{
			nombre: "esquema no bearer",
			header: "Basic dXNlcjpwYXNz",
		},
		{
			nombre: "token mal formado",
			header: "Bearer no.es.un.jwt",
		},
		{
			nombre: "token expirado",
			header: "Bearer " + claves.TokenConClaims(t, jwt.MapClaims{
				"sub": "u-1", "roles": []string{"admin"},
				"iss": "https://identidad.local", "aud": "extractor-ocr",
				"exp": time.Now().Add(-5 * time.Minute).Unix(),
			}),
		},
		{
			nombre: "firma de otra clave",
			header: "Bearer " + otrasClaves.TokenConClaims(t, jwt.MapClaims{
				"sub": "u-1", "roles": []string{"admin"},
				"iss": "https://identidad.local", "aud": "extractor-ocr",
				"exp": time.Now().Add(time.Hour).Unix(),
			}),
		},
		{
			nombre: "sin claim sub",
			header: "Bearer " + claves.TokenConClaims(t, jwt.MapClaims{
				"roles": []string{"admin"},
				"iss":   "https://identidad.local", "aud": "extractor-ocr",
				"exp": time.Now().Add(time.Hour).Unix(),
			}),
		},
		{
			nombre: "issuer incorrecto",
			header: "Bearer " + claves.TokenConClaims(t, jwt.MapClaims{
				"sub": "u-1", "roles": []string{"admin"},
				"iss": "https://otro-emisor.local", "aud": "extractor-ocr",
				"exp": time.Now().Add(time.Hour).Unix(),
			}),
		},
		{
			nombre: "audience incorrecta",
			header: "Bearer " + claves.TokenConClaims(t, jwt.MapClaims{
				"sub": "u-1", "roles": []string{"admin"},
				"iss": "https://identidad.local", "aud": "otro-servicio",
				"exp": time.Now().Add(time.Hour).Unix(),
			}),
		},
	}

	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/extracciones", nil)
			if c.header != "" {
				req.Header.Set("Authorization", c.header)
			}
			rec := httptest.NewRecorder()

			aut.Exigir(auth.PermisoLeer, okHandler).ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, esperado 401 (body: %s)", rec.Code, rec.Body.String())
			}
			if rec.Header().Get("WWW-Authenticate") == "" {
				t.Fatal("se esperaba cabecera WWW-Authenticate en 401")
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, api.ContentTypeProblem) {
				t.Fatalf("Content-Type = %q, esperado %q", ct, api.ContentTypeProblem)
			}
		})
	}
}

func TestAccesoPorCookieYProteccionOrigin(t *testing.T) {
	aut, claves := nuevoAutenticadorPrueba(t, auth.Opciones{})
	tok := claves.Token(t, "u-cookie", "operador")

	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	t.Run("GET con cookie sin Origin permitido", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/extracciones", nil)
		req.AddCookie(&http.Cookie{Name: cookieSesion, Value: tok})
		rec := httptest.NewRecorder()
		aut.Exigir(auth.PermisoLeer, okHandler).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, esperado 200", rec.Code)
		}
	})

	t.Run("POST con cookie y Origin autorizado", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/extracciones", nil)
		req.AddCookie(&http.Cookie{Name: cookieSesion, Value: tok})
		req.Header.Set("Origin", origenFrontend)
		rec := httptest.NewRecorder()
		aut.Exigir(auth.PermisoOperar, okHandler).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, esperado 200", rec.Code)
		}
	})

	t.Run("POST con cookie y Origin ajeno rechazado (403)", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/extracciones", nil)
		req.AddCookie(&http.Cookie{Name: cookieSesion, Value: tok})
		req.Header.Set("Origin", "https://atacante.example")
		rec := httptest.NewRecorder()
		aut.Exigir(auth.PermisoOperar, okHandler).ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, esperado 403", rec.Code)
		}
	})
}
