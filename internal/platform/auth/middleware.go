package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/bayuleo/park-on-backend/internal/platform/httpx"
	"github.com/bayuleo/park-on-backend/internal/platform/tenant"
)

// Peran (sama dengan CHECK pada iam.membership.role).
const (
	RoleTenantAdmin = "tenant_admin"
	RoleOpsAdmin    = "ops_admin"
	RoleSupervisor  = "supervisor"
	RoleFinance     = "finance"
	RoleJukir       = "jukir"
)

type principalKey struct{}

// PrincipalFrom mengembalikan klaim token pada request yang sudah diautentikasi.
func PrincipalFrom(ctx context.Context) (Claims, bool) {
	c, ok := ctx.Value(principalKey{}).(Claims)
	return c, ok
}

// WithPrincipal dipakai test dan oleh Authenticate.
func WithPrincipal(ctx context.Context, c Claims) (context.Context, error) {
	ctx, err := tenant.With(ctx, c.Tenant)
	if err != nil {
		return ctx, err
	}
	return context.WithValue(ctx, principalKey{}, c), nil
}

// Authenticate mewajibkan header "Authorization: Bearer <token>" yang valid, lalu
// menaruh klaim dan tenant di context. Tanpa token yang valid: 401.
func Authenticate(iss *Issuer) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := r.Header.Get("Authorization")
			tok, ok := strings.CutPrefix(h, "Bearer ")
			if !ok || tok == "" {
				httpx.WriteError(w, r, http.StatusUnauthorized, "unauthenticated", "token akses wajib diisi")
				return
			}
			c, err := iss.Parse(tok)
			if err != nil {
				code := "token_invalid"
				if errors.Is(err, ErrTokenExpired) {
					code = "token_expired"
				}
				httpx.WriteError(w, r, http.StatusUnauthorized, code, err.Error())
				return
			}
			ctx, err := WithPrincipal(r.Context(), c)
			if err != nil {
				httpx.WriteError(w, r, http.StatusUnauthorized, "token_invalid", "tenant pada token tidak valid")
				return
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// RequireRole: 403 jika token tidak punya salah satu peran yang diminta.
func RequireRole(roles ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c, ok := PrincipalFrom(r.Context())
			if !ok || !c.HasRole(roles...) {
				httpx.WriteError(w, r, http.StatusForbidden, "forbidden", "peran tidak cukup untuk aksi ini")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireDevice: hanya token yang dikeluarkan untuk perangkat jukir terdaftar.
func RequireDevice(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, ok := PrincipalFrom(r.Context())
		if !ok || c.Device == "" || c.Employee == "" || !c.HasRole(RoleJukir) {
			httpx.WriteError(w, r, http.StatusForbidden, "device_required", "endpoint ini hanya untuk app jukir di perangkat terdaftar")
			return
		}
		next.ServeHTTP(w, r)
	})
}
