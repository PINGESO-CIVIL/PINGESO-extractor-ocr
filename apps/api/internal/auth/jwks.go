package auth

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"sync"
	"time"
)

const (
	jwksTTL       = 10 * time.Minute
	jwksCooldown  = 30 * time.Second
	jwksMaxBytes  = 1 << 20
	jwksMaxClaves = 50
)

// JWKS mantiene en caché las claves públicas publicadas por AUTH_JWKS_URL.
// Una clave desconocida fuerza un refresco (con enfriamiento) para soportar rotación.
type JWKS struct {
	url    string
	client *http.Client
	ahora  func() time.Time

	mu       sync.Mutex
	claves   map[string]crypto.PublicKey
	obtenido time.Time
	intento  time.Time
}

// NuevoJWKS crea el caché. client debe tener timeout explícito.
func NuevoJWKS(url string, client *http.Client, ahora func() time.Time) *JWKS {
	if ahora == nil {
		ahora = time.Now
	}
	return &JWKS{url: url, client: client, ahora: ahora}
}

// Clave devuelve la clave pública con ese kid.
func (j *JWKS) Clave(ctx context.Context, kid string) (crypto.PublicKey, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	ahora := j.ahora()
	if j.claves == nil || ahora.Sub(j.obtenido) > jwksTTL {
		if err := j.refrescar(ctx, ahora); err != nil && j.claves == nil {
			return nil, err
		}
	}
	if k, ok := j.buscar(kid); ok {
		return k, nil
	}
	if ahora.Sub(j.intento) >= jwksCooldown {
		if err := j.refrescar(ctx, ahora); err != nil {
			return nil, err
		}
		if k, ok := j.buscar(kid); ok {
			return k, nil
		}
	}
	return nil, errors.New("kid desconocido")
}

func (j *JWKS) buscar(kid string) (crypto.PublicKey, bool) {
	if kid == "" && len(j.claves) == 1 {
		for _, k := range j.claves {
			return k, true
		}
	}
	k, ok := j.claves[kid]
	return k, ok
}

type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

func (j *JWKS) refrescar(ctx context.Context, ahora time.Time) error {
	j.intento = ahora
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, j.url, nil)
	if err != nil {
		return err
	}
	resp, err := j.client.Do(req)
	if err != nil {
		return fmt.Errorf("no se pudo obtener el JWKS: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("el JWKS respondió %d", resp.StatusCode)
	}
	var doc struct {
		Keys []jwk `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, jwksMaxBytes)).Decode(&doc); err != nil {
		return fmt.Errorf("JWKS ilegible: %w", err)
	}
	nuevas := map[string]crypto.PublicKey{}
	for i, k := range doc.Keys {
		if i >= jwksMaxClaves {
			break
		}
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		pub, err := k.publica()
		if err != nil {
			continue
		}
		nuevas[k.Kid] = pub
	}
	if len(nuevas) == 0 {
		return errors.New("el JWKS no contiene claves de firma válidas")
	}
	j.claves, j.obtenido = nuevas, ahora
	return nil
}

func (k jwk) publica() (crypto.PublicKey, error) {
	switch k.Kty {
	case "RSA":
		n, err1 := b64Big(k.N)
		e, err2 := b64Big(k.E)
		if err1 != nil || err2 != nil || !e.IsInt64() || n.BitLen() < 2048 {
			return nil, errors.New("clave RSA inválida")
		}
		return &rsa.PublicKey{N: n, E: int(e.Int64())}, nil
	case "EC":
		var curva elliptic.Curve
		switch k.Crv {
		case "P-256":
			curva = elliptic.P256()
		case "P-384":
			curva = elliptic.P384()
		default:
			return nil, errors.New("curva no soportada")
		}
		x, err1 := b64Big(k.X)
		y, err2 := b64Big(k.Y)
		if err1 != nil || err2 != nil || !curva.IsOnCurve(x, y) {
			return nil, errors.New("clave EC inválida")
		}
		return &ecdsa.PublicKey{Curve: curva, X: x, Y: y}, nil
	}
	return nil, errors.New("tipo de clave no soportado")
}

func b64Big(s string) (*big.Int, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, err
	}
	return new(big.Int).SetBytes(b), nil
}
