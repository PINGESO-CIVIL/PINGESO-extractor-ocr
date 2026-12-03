// Package auth valida JWT contra el JWKS del servicio de Identidad y aplica
// la matriz de permisos por rol.
package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"extractor-ocr/internal/domain"
	"extractor-ocr/internal/httpx"
)

// Permisos: <recurso>:<accion>.
const (
	PermisoLeer   = "extracciones:leer"
	PermisoOperar = "extracciones:operar"
)

// matriz asigna permisos a roles. Los nombres de rol deben coincidir con los que
// emite el servicio de Identidad en el claim "roles"; ajustar aquí si difieren.
var matriz = map[string][]string{
	"admin":    {PermisoLeer, PermisoOperar},
	"operador": {PermisoLeer, PermisoOperar},
	"consulta": {PermisoLeer},
}

// Principal es la identidad autenticada de la petición.
type Principal struct {
	Sub   string
	Roles []string
	Token string // JWT original, para reenviarlo a otros servicios
}

// Tiene indica si alguno de sus roles concede el permiso.
func (p Principal) Tiene(permiso string) bool {
	for _, r := range p.Roles {
		for _, perm := range matriz[r] {
			if perm == permiso {
				return true
			}
		}
	}
	return false
}

// Actor convierte el principal al actor de dominio.
func (p Principal) Actor(requestID string) domain.Actor {
	return domain.Actor{ID: p.Sub, Token: p.Token, RequestID: requestID}
}

// ErrToken indica un token ausente, mal formado, vencido o con firma inválida.
var ErrToken = errors.New("token inválido")

// Verificador valida un JWT y devuelve el principal.
type Verificador interface {
	Verificar(ctx context.Context, token string) (Principal, error)
}

// Opciones de validación de claims.
type Opciones struct {
	Issuer   string
	Audience string
	Ahora    func() time.Time
}

// ParseadorJWT valida firma (clave del JWKS), expiración, issuer y audience.
type ParseadorJWT struct {
	claves *JWKS
	op     Opciones
}

// NuevoParseador crea un verificador respaldado por un JWKS.
func NuevoParseador(claves *JWKS, op Opciones) *ParseadorJWT {
	if op.Ahora == nil {
		op.Ahora = time.Now
	}
	return &ParseadorJWT{claves: claves, op: op}
}

// Verificar implementa Verificador.
func (p *ParseadorJWT) Verificar(ctx context.Context, raw string) (Principal, error) {
	opts := []jwt.ParserOption{
		jwt.WithValidMethods([]string{"RS256", "RS384", "RS512", "PS256", "ES256", "ES384"}),
		jwt.WithExpirationRequired(),
		jwt.WithLeeway(30 * time.Second),
		jwt.WithTimeFunc(p.op.Ahora),
	}
	if p.op.Issuer != "" {
		opts = append(opts, jwt.WithIssuer(p.op.Issuer))
	}
	if p.op.Audience != "" {
		opts = append(opts, jwt.WithAudience(p.op.Audience))
	}
	claims := jwt.MapClaims{}
	_, err := jwt.NewParser(opts...).ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		return p.claves.Clave(ctx, kid)
	})
	if err != nil {
		return Principal{}, fmt.Errorf("%w: %v", ErrToken, err)
	}
	sub, _ := claims["sub"].(string)
	if sub == "" {
		return Principal{}, fmt.Errorf("%w: falta el claim sub", ErrToken)
	}
	return Principal{Sub: sub, Roles: rolesDe(claims), Token: raw}, nil
}

func rolesDe(c jwt.MapClaims) []string {
	var out []string
	switch v := c["roles"].(type) {
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok && s != "" {
				out = append(out, s)
			}
		}
	case string:
		out = append(out, strings.Fields(v)...)
	}
	if s, ok := c["rol"].(string); ok && s != "" {
		out = append(out, s)
	}
	return out
}

type ctxKey struct{}

// PrincipalDe devuelve el principal autenticado del contexto.
func PrincipalDe(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}

// ConPrincipal agrega p al contexto (útil en pruebas).
func ConPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// Autenticador exige un JWT válido (cabecera Bearer o cookie de sesión) y el permiso indicado.
type Autenticador struct {
	Verificador Verificador
	Cookie      string
	Origen      string // FRONTEND_URL, para validar Origin en peticiones con cookie
	DevBypass   bool
}

// Exigir envuelve next exigiendo el permiso. Responde 401 sin token válido y 403 sin permiso.
func (a *Autenticador) Exigir(permiso string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.DevBypass {
			p := Principal{Sub: "dev-user", Roles: []string{"admin"}}
			next.ServeHTTP(w, r.WithContext(ConPrincipal(r.Context(), p)))
			return
		}
		token, desdeCookie := a.extraer(r)
		if token == "" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="extractor-ocr"`)
			httpx.Problema(w, r, http.StatusUnauthorized, "Se requiere autenticación.")
			return
		}
		// Con cookie, una petición que cambia datos debe venir del frontend autorizado (defensa CSRF
		// adicional a SameSite=Lax).
		if desdeCookie && r.Method != http.MethodGet && r.Method != http.MethodHead {
			if o := r.Header.Get("Origin"); o != "" && o != a.Origen {
				httpx.Problema(w, r, http.StatusForbidden, "Origen no autorizado.")
				return
			}
		}
		p, err := a.Verificador.Verificar(r.Context(), token)
		if err != nil {
			w.Header().Set("WWW-Authenticate", `Bearer realm="extractor-ocr", error="invalid_token"`)
			httpx.Problema(w, r, http.StatusUnauthorized, "El token no es válido o expiró.")
			return
		}
		if !p.Tiene(permiso) {
			httpx.Problema(w, r, http.StatusForbidden, "Tu rol no tiene el permiso "+permiso+".")
			return
		}
		next.ServeHTTP(w, r.WithContext(ConPrincipal(r.Context(), p)))
	})
}

func (a *Autenticador) extraer(r *http.Request) (token string, cookie bool) {
	if h := r.Header.Get("Authorization"); h != "" {
		if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
			return strings.TrimSpace(h[7:]), false
		}
		return "", false
	}
	if c, err := r.Cookie(a.Cookie); err == nil && c.Value != "" {
		return c.Value, true
	}
	return "", false
}
