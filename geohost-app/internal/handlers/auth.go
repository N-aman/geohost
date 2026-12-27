package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"geohost/internal/db"
)

const sessionCookieName = "geohost_session"
const sessionTTL = 24 * time.Hour

type contextKey string

const userContextKey contextKey = "user_id"

type loginRequest struct {
	Email       string `json:"email"`
	Password    string `json:"password"`
	DisplayName string `json:"display_name,omitempty"`
}

// RegisterHandler creates a new standard user account via email + password and sets an HttpOnly session cookie.
func RegisterHandler(database *db.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req loginRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		cleanEmail := strings.ToLower(strings.TrimSpace(req.Email))
		userID, err := database.CreatePasswordUser(cleanEmail, req.Password, req.DisplayName)
		if err != nil {
			if errors.Is(err, db.ErrEmailExists) {
				WriteJSONError(w, http.StatusConflict, "An account with this email already exists. Try signing in instead.")
				return
			}
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		token, err := database.CreateSession(userID, sessionTTL)
		if err != nil {
			log.Printf("register: error creating session: %v", err)
			WriteJSONError(w, http.StatusInternalServerError, "failed to create session")
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name:     sessionCookieName,
			Value:    token,
			Path:     "/",
			HttpOnly: true,
			Secure:   true,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   int(sessionTTL.Seconds()),
		})
		database.RecordAuditLog(nil, "auth.register", &userID, "email="+cleanEmail)
		user, _ := database.GetUserByID(userID)
		WriteJSON(w, http.StatusCreated, user)
	}
}

// LoginHandler authenticates a user via email + password and sets an HttpOnly cookie.
// Always returns structured JSON errors so frontend fetch callers never hit JSON parse failures.
func LoginHandler(database *db.DB) http.HandlerFunc {
	return loginHandlerInternal(database, false)
}

// AdminLoginHandler authenticates an administrator (is_admin = 1) via email + password.
func AdminLoginHandler(database *db.DB) http.HandlerFunc {
	return loginHandlerInternal(database, true)
}

func loginHandlerInternal(database *db.DB, adminOnly bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		var req loginRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid request body")
			return
		}

		cleanEmail := strings.ToLower(strings.TrimSpace(req.Email))
		var userID int64
		var err error
		if adminOnly {
			userID, err = database.AuthAdmin(cleanEmail, req.Password)
		} else {
			userID, err = database.AuthUser(cleanEmail, req.Password)
		}
		if err != nil {
			if errors.Is(err, db.ErrInvalidCredentials) {
				log.Printf("login: invalid credentials for email %q (adminOnly=%v)", cleanEmail, adminOnly)
				WriteJSONError(w, http.StatusUnauthorized, "Invalid email or password.")
				return
			}
			log.Printf("login: error authenticating: %v", err)
			WriteJSONError(w, http.StatusInternalServerError, "internal authentication error")
			return
		}

		token, err := database.CreateSession(userID, sessionTTL)
		if err != nil {
			log.Printf("login: error creating session: %v", err)
			WriteJSONError(w, http.StatusInternalServerError, "internal error")
			return
		}

		http.SetCookie(w, &http.Cookie{
			Name:     sessionCookieName,
			Value:    token,
			Path:     "/",
			HttpOnly: true,
			Secure:   true,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   int(sessionTTL.Seconds()),
		})

		user, _ := database.GetUserByID(userID)
		WriteJSON(w, http.StatusOK, user)
	}
}

// LogoutHandler invalidates the current session.
func LogoutHandler(database *db.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookieName)
		if err == nil {
			_ = database.DeleteSession(cookie.Value)
		}
		http.SetCookie(w, &http.Cookie{
			Name:     sessionCookieName,
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			Secure:   true,
			SameSite: http.SameSiteStrictMode,
			MaxAge:   -1,
		})
		w.WriteHeader(http.StatusOK)
	}
}

// RequireAuth wraps a handler so it only executes for requests with a valid session cookie.
// It attaches the authenticated user ID to the request context.
func RequireAuth(database *db.DB, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookieName)
		if err != nil {
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		userID, err := database.ValidateSession(cookie.Value)
		if err != nil {
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		ctx := context.WithValue(r.Context(), userContextKey, userID)
		next(w, r.WithContext(ctx))
	}
}

// RequireAdmin wraps a handler and ensures the authenticated user has is_admin == true,
// and enforces same-origin CSRF verification on all state-changing requests.
func RequireAdmin(database *db.DB, next http.HandlerFunc) http.HandlerFunc {
	return RequireAuth(database, func(w http.ResponseWriter, r *http.Request) {
		if isMutatingMethod(r.Method) && !VerifySameOrigin(r) {
			http.Error(w, "cross-origin admin request blocked (CSRF protection)", http.StatusForbidden)
			return
		}
		userID := GetUserIDFromContext(r)
		user, err := database.GetUserByID(userID)
		if err != nil || user == nil || !user.IsAdmin {
			http.Error(w, "forbidden: admin privileges required", http.StatusForbidden)
			return
		}
		next(w, r)
	})
}

// GetUserIDFromContext extracts the authenticated user ID from context.
func GetUserIDFromContext(r *http.Request) int64 {
	if val := r.Context().Value(userContextKey); val != nil {
		if id, ok := val.(int64); ok {
			return id
		}
	}
	return 0
}

// MeHandler returns the authenticated user's profile or 401.
func MeHandler(database *db.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookieName)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		userID, err := database.ValidateSession(cookie.Value)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		user, err := database.GetUserByID(userID)
		if err != nil || user == nil {
			http.Error(w, "user not found", http.StatusNotFound)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(user)
	}
}
