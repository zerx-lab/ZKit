package server

import (
	"net/http"
	"strings"

	"github.com/zerx-lab/zkit/internal/auth"
	"github.com/zerx-lab/zkit/internal/casbin"
)

// authorizeHTTP parses the bearer access token and authorizes the caller against
// a connectRPC procedure using the same rules as the Casbin interceptor (admin
// bypass; otherwise any role granting the procedure). On failure it writes the
// response and returns ok=false.
func authorizeHTTP(w http.ResponseWriter, r *http.Request, issuer *auth.Issuer, enforcer *casbin.Enforcer, procedure string) (*auth.Claims, bool) {
	raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return nil, false
	}
	claims, err := issuer.ParseAccess(raw)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return nil, false
	}
	allowed, err := auth.AuthorizeProcedure(r.Context(), enforcer, claims.Roles, procedure)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return nil, false
	}
	if allowed {
		return claims, true
	}
	http.Error(w, "forbidden", http.StatusForbidden)
	return nil, false
}
