package auth_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"extractor-ocr/internal/auth"
	"extractor-ocr/internal/testutil"
)

// servidorJWKS publica el cuerpo que devuelva cuerpo() con el estado indicado y cuenta las peticiones.
type servidorJWKS struct {
	*httptest.Server
	peticiones atomic.Int64
	estado     atomic.Int64
	cuerpo     atomic.Value // string
}

func nuevoServidorJWKS(t *testing.T, cuerpo string) *servidorJWKS {
	t.Helper()
	s := &servidorJWKS{}
	s.estado.Store(http.StatusOK)
	s.cuerpo.Store(cuerpo)
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.peticiones.Add(1)
		w.WriteHeader(int(s.estado.Load()))
		_, _ = w.Write([]byte(s.cuerpo.Load().(string)))
	}))
	t.Cleanup(s.Close)
	return s
}

func docJWKS(t *testing.T, claves ...map[string]string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"keys": claves})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func claveEC(t *testing.T, kid string, curva elliptic.Curve, crv string) map[string]string {
	t.Helper()
	k, err := ecdsa.GenerateKey(curva, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{"kty": "EC", "kid": kid, "crv": crv, "x": b64(k.X.Bytes()), "y": b64(k.Y.Bytes())}
}

func claveRSAJSON(t *testing.T, kid string, bits int) map[string]string {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{"kty": "RSA", "kid": kid, "n": b64(k.N.Bytes()), "e": b64([]byte{1, 0, 1})}
}

func TestJWKSDevuelveClavesRSAYEC(t *testing.T) {
	claves := testutil.NuevasClaves(t, "rsa-1")
	var doc struct {
		Keys []map[string]string `json:"keys"`
	}
	if err := json.Unmarshal(claves.JWKS(), &doc); err != nil {
		t.Fatal(err)
	}
	doc.Keys = append(doc.Keys,
		claveEC(t, "ec-256", elliptic.P256(), "P-256"),
		claveEC(t, "ec-384", elliptic.P384(), "P-384"),
	)
	srv := nuevoServidorJWKS(t, docJWKS(t, doc.Keys...))
	j := auth.NuevoJWKS(srv.URL, srv.Client(), nil)

	if k, err := j.Clave(context.Background(), "rsa-1"); err != nil {
		t.Fatal(err)
	} else if _, ok := k.(*rsa.PublicKey); !ok {
		t.Fatalf("rsa-1 es %T, esperado *rsa.PublicKey", k)
	}
	for _, kid := range []string{"ec-256", "ec-384"} {
		k, err := j.Clave(context.Background(), kid)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := k.(*ecdsa.PublicKey); !ok {
			t.Fatalf("%s es %T, esperado *ecdsa.PublicKey", kid, k)
		}
	}
	if got := srv.peticiones.Load(); got != 1 {
		t.Fatalf("las claves deben quedar en caché: %d peticiones", got)
	}
}

func TestJWKSSinKidUsaLaUnicaClave(t *testing.T) {
	srv := nuevoServidorJWKS(t, docJWKS(t, claveRSAJSON(t, "unica", 2048)))
	j := auth.NuevoJWKS(srv.URL, srv.Client(), nil)
	if _, err := j.Clave(context.Background(), ""); err != nil {
		t.Fatalf("con una sola clave publicada un kid vacío debe resolverse: %v", err)
	}
}

func TestJWKSRefrescaPorKidDesconocidoConEnfriamiento(t *testing.T) {
	ahora := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	srv := nuevoServidorJWKS(t, docJWKS(t, claveRSAJSON(t, "a", 2048)))
	j := auth.NuevoJWKS(srv.URL, srv.Client(), func() time.Time { return ahora })

	if _, err := j.Clave(context.Background(), "a"); err != nil {
		t.Fatal(err)
	}
	// kid desconocido dentro del enfriamiento: no vuelve a consultar.
	if _, err := j.Clave(context.Background(), "rotada"); err == nil {
		t.Fatal("se esperaba error por kid desconocido")
	}
	if got := srv.peticiones.Load(); got != 1 {
		t.Fatalf("dentro del enfriamiento no debe refrescar: %d peticiones", got)
	}

	// Pasado el enfriamiento y con la clave rotada ya publicada, se refresca y se encuentra.
	srv.cuerpo.Store(docJWKS(t, claveRSAJSON(t, "a", 2048), claveRSAJSON(t, "rotada", 2048)))
	ahora = ahora.Add(time.Minute)
	if _, err := j.Clave(context.Background(), "rotada"); err != nil {
		t.Fatalf("la clave rotada debía encontrarse tras el refresco: %v", err)
	}
	if got := srv.peticiones.Load(); got != 2 {
		t.Fatalf("peticiones = %d, esperado 2", got)
	}

	// Pasado el enfriamiento pero la clave sigue sin existir.
	ahora = ahora.Add(time.Minute)
	if _, err := j.Clave(context.Background(), "inexistente"); err == nil || !strings.Contains(err.Error(), "kid desconocido") {
		t.Fatalf("error = %v, esperado kid desconocido", err)
	}
}

func TestJWKSConservaLasClavesSiElRefrescoFalla(t *testing.T) {
	ahora := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	srv := nuevoServidorJWKS(t, docJWKS(t, claveRSAJSON(t, "a", 2048)))
	j := auth.NuevoJWKS(srv.URL, srv.Client(), func() time.Time { return ahora })
	if _, err := j.Clave(context.Background(), "a"); err != nil {
		t.Fatal(err)
	}

	srv.estado.Store(http.StatusInternalServerError)
	ahora = ahora.Add(11 * time.Minute) // vence el TTL de 10 minutos
	if _, err := j.Clave(context.Background(), "a"); err != nil {
		t.Fatalf("con el TTL vencido y el servidor caído debe servir la caché: %v", err)
	}

}

func TestJWKSPropagaElFalloDelRefrescoPorKidDesconocido(t *testing.T) {
	ahora := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	srv := nuevoServidorJWKS(t, docJWKS(t, claveRSAJSON(t, "a", 2048)))
	j := auth.NuevoJWKS(srv.URL, srv.Client(), func() time.Time { return ahora })
	if _, err := j.Clave(context.Background(), "a"); err != nil {
		t.Fatal(err)
	}

	srv.estado.Store(http.StatusInternalServerError)
	ahora = ahora.Add(time.Minute) // TTL vigente, pero el enfriamiento ya pasó
	_, err := j.Clave(context.Background(), "otra")
	if err == nil || !strings.Contains(err.Error(), "respondió 500") {
		t.Fatalf("error = %v, esperado el fallo del refresco", err)
	}
}

func TestJWKSRechazaDocumentosInvalidos(t *testing.T) {
	casos := map[string]struct {
		estado int
		cuerpo func(t *testing.T) string
		want   string
	}{
		"estado no OK":  {http.StatusBadGateway, func(*testing.T) string { return "{}" }, "respondió 502"},
		"JSON ilegible": {http.StatusOK, func(*testing.T) string { return "no es json" }, "ilegible"},
		"sin claves":    {http.StatusOK, func(t *testing.T) string { return docJWKS(t) }, "no contiene claves"},
		"uso de cifrado": {http.StatusOK, func(t *testing.T) string {
			k := claveRSAJSON(t, "enc", 2048)
			k["use"] = "enc"
			return docJWKS(t, k)
		}, "no contiene claves"},
		"RSA demasiado corta": {http.StatusOK, func(t *testing.T) string { return docJWKS(t, claveRSAJSON(t, "corta", 1024)) }, "no contiene claves"},
		"RSA base64 inválido": {http.StatusOK, func(t *testing.T) string {
			return docJWKS(t, map[string]string{"kty": "RSA", "kid": "x", "n": "***", "e": "AQAB"})
		}, "no contiene claves"},
		"EC curva no soportada": {http.StatusOK, func(t *testing.T) string {
			return docJWKS(t, claveEC(t, "ec", elliptic.P256(), "P-521"))
		}, "no contiene claves"},
		"EC punto fuera de la curva": {http.StatusOK, func(t *testing.T) string {
			return docJWKS(t, map[string]string{"kty": "EC", "kid": "ec", "crv": "P-256", "x": b64([]byte{1}), "y": b64([]byte{2})})
		}, "no contiene claves"},
		"EC base64 inválido": {http.StatusOK, func(t *testing.T) string {
			return docJWKS(t, map[string]string{"kty": "EC", "kid": "ec", "crv": "P-256", "x": "***", "y": "***"})
		}, "no contiene claves"},
		"tipo no soportado": {http.StatusOK, func(t *testing.T) string {
			return docJWKS(t, map[string]string{"kty": "oct", "kid": "sim"})
		}, "no contiene claves"},
		"más claves del máximo": {http.StatusOK, func(t *testing.T) string {
			var ks []map[string]string
			for i := 0; i < 50; i++ {
				ks = append(ks, map[string]string{"kty": "oct", "kid": "x"})
			}
			return docJWKS(t, append(ks, claveRSAJSON(t, "valida-pero-fuera-del-limite", 2048))...)
		}, "no contiene claves"},
	}
	for nombre, c := range casos {
		t.Run(nombre, func(t *testing.T) {
			srv := nuevoServidorJWKS(t, c.cuerpo(t))
			srv.estado.Store(int64(c.estado))
			j := auth.NuevoJWKS(srv.URL, srv.Client(), nil)
			_, err := j.Clave(context.Background(), "x")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %v, esperado que contenga %q", err, c.want)
			}
		})
	}
}

func TestJWKSErroresDeTransporteYDeURL(t *testing.T) {
	srv := nuevoServidorJWKS(t, "{}")
	url, cliente := srv.URL, srv.Client()
	srv.Close() // el servidor ya no responde

	_, err := auth.NuevoJWKS(url, cliente, nil).Clave(context.Background(), "x")
	if err == nil || !strings.Contains(err.Error(), "no se pudo obtener el JWKS") {
		t.Fatalf("error = %v", err)
	}

	if _, err := auth.NuevoJWKS("http://[::1", http.DefaultClient, nil).Clave(context.Background(), "x"); err == nil {
		t.Fatal("una URL inválida debe fallar")
	}
}
