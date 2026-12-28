package handlers

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"geohost/internal/db"
	"google.golang.org/api/idtoken"
)

type googleAuthRequest struct {
	Credential string `json:"credential"`
}

// GoogleLoginHandler handles Google Identity Services (GIS) ID tokens.
// It verifies the cryptographic signature with Google's JWKS, validates audience,
// auto-registers the user or links their account, and issues a standard session cookie.
func GoogleLoginHandler(database *db.DB, clientID string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimSpace(clientID) == "" {
			http.Error(w, "google oauth is not configured", http.StatusServiceUnavailable)
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, 16*1024)
		var req googleAuthRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Credential) == "" {
			http.Error(w, "credential token required", http.StatusBadRequest)
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()

		// Validate token with Google's public keys.
		// If clientID is configured, it strictly enforces audience == clientID.
		payload, err := idtoken.Validate(ctx, req.Credential, clientID)
		if err != nil {
			slog.Warn("google auth token validation failed", "err", err)
			http.Error(w, "invalid or expired google token", http.StatusUnauthorized)
			return
		}

		finishGoogleLogin(w, database, payload.Claims, payload.Subject)
	}
}

func finishGoogleLogin(w http.ResponseWriter, database *db.DB, claims map[string]any, googleSub string) {
	emailVal, ok := claims["email"].(string)
	if !ok || emailVal == "" {
		http.Error(w, "email claim missing from token", http.StatusUnauthorized)
		return
	}
	email := strings.ToLower(strings.TrimSpace(emailVal))

	verified, _ := claims["email_verified"].(bool)
	if !verified {
		http.Error(w, "google email is not verified", http.StatusUnauthorized)
		return
	}

	name, _ := claims["name"].(string)

	userID, err := database.FindOrCreateGoogleUser(email, googleSub, name)
	if err != nil {
		slog.Error("google auth user creation failed", "email", email, "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	token, err := database.CreateSession(userID, sessionTTL)
	if err != nil {
		slog.Error("google auth session creation failed", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})

	user, _ := database.GetUserByID(userID)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(user)
}

