// Package testutil reúne ayudantes solo para pruebas (claves JWT, JWKS, bases de datos aisladas).
package testutil

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Claves es un par RSA con su kid, para firmar tokens y publicar el JWKS.
type Claves struct {
	Priv *rsa.PrivateKey
	Kid  string
}

// NuevasClaves genera un par RSA de 2048 bits.
func NuevasClaves(t testing.TB, kid string) *Claves {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return &Claves{Priv: k, Kid: kid}
}

// JWKS devuelve el documento JWKS con la clave pública.
func (c *Claves) JWKS() []byte {
	e := big.NewInt(int64(c.Priv.E)).Bytes()
	doc := map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "use": "sig", "alg": "RS256", "kid": c.Kid,
		"n": base64.RawURLEncoding.EncodeToString(c.Priv.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(e),
	}}}
	b, _ := json.Marshal(doc)
	return b
}

// Token firma un JWT RS256 con sub y roles, válido por una hora.
func (c *Claves) Token(t testing.TB, sub string, roles ...string) string {
	t.Helper()
	return c.TokenConClaims(t, jwt.MapClaims{"sub": sub, "roles": roles, "exp": time.Now().Add(time.Hour).Unix()})
}

// TokenConClaims firma claims arbitrarios.
func (c *Claves) TokenConClaims(t testing.TB, claims jwt.MapClaims) string {
	t.Helper()
	tk := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tk.Header["kid"] = c.Kid
	s, err := tk.SignedString(c.Priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// ServidorJWKS publica el JWKS por HTTP.
func ServidorJWKS(t testing.TB, c *Claves) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(c.JWKS())
	}))
	t.Cleanup(srv.Close)
	return srv
}
