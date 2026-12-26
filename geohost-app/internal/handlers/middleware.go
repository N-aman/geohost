package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"geohost/internal/db"
)

const scopesContextKey contextKey = "token_scopes"
const authMethodContextKey contextKey = "auth_method"

// AuthenticateRequest resolves the caller via either:
// 1. Authorization: Bearer gh_live_... scoped API token (CLI / CI/CD), or
// 2. HttpOnly geohost_session cookie (Browser SPA).
func AuthenticateRequest(database *db.DB, r *http.Request) (userID int64, scopes string, method string, ok bool) {
	if authHdr := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(authHdr), "bearer ") {
		raw := strings.TrimSpace(authHdr[7:])
		uid, sc, err := database.ValidateAPIToken(raw)
		if err == nil && uid > 0 {
			return uid, sc, "token", true
		}
		return 0, "", "", false
	}

	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return 0, "", "", false
	}
	uid, err := database.ValidateSession(cookie.Value)
	if err != nil || uid <= 0 {
		return 0, "", "", false
	}
	return uid, "deploy,read,admin", "cookie", true
}

// RequireAPIAuth enforces session or API token auth plus optional scope and CSRF checks.
func RequireAPIAuth(database *db.DB, requiredScope string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid, scopes, method, ok := AuthenticateRequest(database, r)
		if !ok {
			WriteJSONError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		// CSRF Origin check on state-changing cookie-authenticated requests
		if method == "cookie" && isMutatingMethod(r.Method) {
			if !VerifySameOrigin(r) {
				WriteJSONError(w, http.StatusForbidden, "cross-origin request blocked (CSRF protection)")
				return
			}
		}
		if requiredScope != "" && !hasScope(scopes, requiredScope) {
			WriteJSONError(w, http.StatusForbidden, "API token missing required scope: "+requiredScope)
			return
		}
		ctx := context.WithValue(r.Context(), userContextKey, uid)
		ctx = context.WithValue(ctx, scopesContextKey, scopes)
		ctx = context.WithValue(ctx, authMethodContextKey, method)
		next(w, r.WithContext(ctx))
	}
}

func isMutatingMethod(m string) bool {
	switch m {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// VerifySameOrigin defends cookie-authenticated mutations against CSRF by
// comparing Origin/Referer host against request Host when present.
func VerifySameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin != "" {
		u, err := url.Parse(origin)
		if err != nil {
			return false
		}
		return strings.EqualFold(u.Host, r.Host)
	}
	referer := r.Header.Get("Referer")
	if referer != "" {
		u, err := url.Parse(referer)
		if err != nil {
			return false
		}
		return strings.EqualFold(u.Host, r.Host)
	}
	// Requests with neither Origin nor Referer (e.g. curl/same-origin non-browser) are allowed
	// because session cookie already enforces SameSite=Lax.
	return true
}

func hasScope(scopes, target string) bool {
	for _, s := range strings.Split(scopes, ",") {
		if strings.TrimSpace(s) == target || strings.TrimSpace(s) == "*" {
			return true
		}
	}
	return false
}

func WriteJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func WriteJSONError(w http.ResponseWriter, status int, msg string) {
	WriteJSON(w, status, map[string]string{"error": msg})
}
