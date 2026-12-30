package handlers

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"

	"geohost/internal/auth2fa"
	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
	"geohost/internal/notify"
)

func sessionCookieValue(r *http.Request) string {
	if c, err := r.Cookie(sessionCookieName); err == nil {
		return c.Value
	}
	return ""
}

// AccountTOTPStatusHandler handles GET /api/v1/account/2fa
func AccountTOTPStatusHandler(database *db.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid := GetUserIDFromContext(r)
		if uid <= 0 {
			WriteJSONError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		st, err := database.GetUserTOTP(uid)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "could not load 2FA status")
			return
		}
		WriteJSON(w, http.StatusOK, st)
	}
}

// AccountTOTPSetupHandler handles POST /api/v1/account/2fa/setup
func AccountTOTPSetupHandler(database *db.DB, box *gecrypto.SecretBox) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		uid := GetUserIDFromContext(r)
		if uid <= 0 {
			WriteJSONError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		u, err := database.GetUserByID(uid)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "user lookup failed")
			return
		}
		secret, err := auth2fa.GenerateSecret()
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "secret generation failed")
			return
		}
		plainCodes, hashes, err := auth2fa.GenerateRecoveryCodes(8)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "recovery code generation failed")
			return
		}
		enc, err := box.Encrypt(secret)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "encrypting secret failed")
			return
		}
		if err := database.SetUserTOTPSecret(uid, enc, hashes); err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "saving secret failed")
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"secret":         secret,
			"otpauth_uri":    auth2fa.OTPAuthURI("GeoHost", u.Email, secret),
			"recovery_codes": plainCodes,
		})
	}
}

// AccountTOTPEnableHandler handles POST /api/v1/account/2fa/enable
func AccountTOTPEnableHandler(database *db.DB, box *gecrypto.SecretBox) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		uid := GetUserIDFromContext(r)
		if uid <= 0 {
			WriteJSONError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		var req struct {
			Code string `json:"code"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		st, err := database.GetUserTOTP(uid)
		if err != nil || st.SecretEnc == "" {
			WriteJSONError(w, http.StatusBadRequest, "run 2FA setup first")
			return
		}
		secret, err := box.Decrypt(st.SecretEnc)
		if err != nil {
			WriteJSONError(w, http.StatusUnauthorized, "invalid 6-digit verification code")
			return
		}
		step, ok := auth2fa.VerifyStep(secret, req.Code, time.Now())
		if !ok {
			WriteJSONError(w, http.StatusUnauthorized, "invalid 6-digit verification code")
			return
		}
		if err := database.EnableUserTOTP(uid, true); err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "could not enable 2FA")
			return
		}
		_, _ = database.ClaimTOTPStep(uid, step)
		database.RecordAuditLog(nil, "account.2fa_enabled", &uid, "")
		WriteJSON(w, http.StatusOK, map[string]any{"enabled": true})
	}
}

// AccountTOTPDisableHandler handles POST /api/v1/account/2fa/disable
func AccountTOTPDisableHandler(database *db.DB, box *gecrypto.SecretBox) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		uid := GetUserIDFromContext(r)
		if uid <= 0 {
			WriteJSONError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		var req struct {
			Code string `json:"code"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		st, err := database.GetUserTOTP(uid)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "lookup failed")
			return
		}
		if st.Enabled && st.SecretEnc != "" {
			secret, dErr := box.Decrypt(st.SecretEnc)
			step, okCode := int64(0), false
			if dErr == nil {
				step, okCode = auth2fa.VerifyStep(secret, req.Code, time.Now())
			}
			if okCode {
				claimed, cErr := database.ClaimTOTPStep(uid, step)
				if cErr != nil || !claimed {
					WriteJSONError(w, http.StatusUnauthorized, "2FA code already used; wait for the next code")
					return
				}
			} else {
				used, _ := database.ConsumeTOTPRecoveryCode(uid, req.Code)
				if !used {
					WriteJSONError(w, http.StatusUnauthorized, "valid 2FA code or recovery code required")
					return
				}
			}
		}
		if err := database.EnableUserTOTP(uid, false); err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "could not disable 2FA")
			return
		}
		database.RecordAuditLog(nil, "account.2fa_disabled", &uid, "")
		WriteJSON(w, http.StatusOK, map[string]any{"enabled": false})
	}
}

// AccountSessionsHandler handles GET/DELETE/POST on /api/v1/account/sessions
func AccountSessionsHandler(database *db.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid := GetUserIDFromContext(r)
		if uid <= 0 {
			WriteJSONError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		cur := sessionCookieValue(r)
		switch r.Method {
		case http.MethodGet:
			list, err := database.ListUserSessions(uid, cur)
			if err != nil {
				WriteJSONError(w, http.StatusInternalServerError, "could not list sessions")
				return
			}
			WriteJSON(w, http.StatusOK, map[string]any{"sessions": list})
		case http.MethodDelete:
			id := strings.TrimSpace(r.URL.Query().Get("id"))
			if err := database.RevokeUserSessionByPrefix(uid, id); err != nil {
				WriteJSONError(w, http.StatusNotFound, "session not found")
				return
			}
			database.RecordAuditLog(nil, "account.session_revoked", &uid, "prefix="+id)
			WriteJSON(w, http.StatusOK, map[string]any{"revoked": id})
		case http.MethodPost:
			n, err := database.RevokeOtherUserSessions(uid, cur)
			if err != nil {
				WriteJSONError(w, http.StatusInternalServerError, "could not revoke sessions")
				return
			}
			database.RecordAuditLog(nil, "account.sessions_revoked_others", &uid, "")
			WriteJSON(w, http.StatusOK, map[string]any{"revoked_count": n})
		default:
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	}
}

// AccountExportHandler handles GET /api/v1/account/export (GDPR portable JSON export).
func AccountExportHandler(database *db.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		uid := GetUserIDFromContext(r)
		if uid <= 0 {
			WriteJSONError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		bundle, err := database.ExportUserData(uid)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "export failed")
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="geohost-account-export.json"`)
		WriteJSON(w, http.StatusOK, bundle)
	}
}

// AccountDeleteHandler handles DELETE /api/v1/account (self-service account deletion).
func AccountDeleteHandler(database *db.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		uid := GetUserIDFromContext(r)
		if uid <= 0 {
			WriteJSONError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		var req struct {
			Confirm string `json:"confirm"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if strings.TrimSpace(req.Confirm) != "DELETE" {
			WriteJSONError(w, http.StatusBadRequest, `confirm must equal "DELETE"`)
			return
		}
		if err := database.DeleteUserAccount(uid); err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "could not delete account")
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name:     sessionCookieName,
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
		})
		WriteJSON(w, http.StatusOK, map[string]any{"deleted": true})
	}
}

func smtpConfigured() bool {
	return strings.TrimSpace(os.Getenv("GEOHOST_SMTP_HOST")) != "" &&
		strings.TrimSpace(os.Getenv("GEOHOST_SMTP_FROM")) != ""
}

// PasswordResetRequestHandler handles POST /auth/password-reset/request.
// Fails closed with 503 when SMTP is not configured so we never pretend to send mail.
func PasswordResetRequestHandler(database *db.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if !smtpConfigured() {
			WriteJSONError(w, http.StatusServiceUnavailable, "SMTP email delivery is not configured on this server (set GEOHOST_SMTP_HOST and GEOHOST_SMTP_FROM)")
			return
		}
		var req struct {
			Email string `json:"email"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if uid, err := database.FindUserIDByEmail(req.Email); err == nil && uid > 0 {
			if rawTok, cErr := database.CreateAuthToken(uid, "password_reset", 30*time.Minute); cErr == nil {
				smtpCfg := notify.LoadSMTPConfigFromEnv()
				base := strings.TrimRight(os.Getenv("GEOHOST_PUBLIC_URL"), "/")
				if base == "" {
					base = "https://geohost.site"
				}
				go func(to, tok string) {
					_ = smtpCfg.SendText(to, "Reset your GeoHost password",
						"Use this one-time token (expires in 30 minutes) to reset your GeoHost password:\n\n"+tok+"\n\n"+base+"/login\n")
				}(strings.TrimSpace(req.Email), rawTok)
			}
			database.RecordAuditLog(nil, "account.password_reset_requested", &uid, "")
		}
		// Always return identical response to prevent user enumeration.
		WriteJSON(w, http.StatusOK, map[string]any{"message": "If an account exists for that email, a reset link has been queued."})
	}
}

// PasswordResetConfirmHandler handles POST /auth/password-reset/confirm.
func PasswordResetConfirmHandler(database *db.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			Token       string `json:"token"`
			NewPassword string `json:"new_password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if len(req.NewPassword) < 8 {
			WriteJSONError(w, http.StatusBadRequest, "password must be at least 8 characters")
			return
		}
		uid, err := database.ConsumeAuthToken("password_reset", req.Token)
		if err != nil {
			WriteJSONError(w, http.StatusUnauthorized, "invalid or expired reset token")
			return
		}
		if err := database.UpdateUserPassword(uid, req.NewPassword); err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "could not update password")
			return
		}
		_, _ = database.RevokeOtherUserSessions(uid, "")
		database.RecordAuditLog(nil, "account.password_reset_completed", &uid, "")
		WriteJSON(w, http.StatusOK, map[string]any{"reset": true})
	}
}

// EmailVerifyRequestHandler handles POST /api/v1/account/verify-email.
func EmailVerifyRequestHandler(database *db.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		uid := GetUserIDFromContext(r)
		if uid <= 0 {
			WriteJSONError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if !smtpConfigured() {
			WriteJSONError(w, http.StatusServiceUnavailable, "SMTP email delivery is not configured on this server (set GEOHOST_SMTP_HOST and GEOHOST_SMTP_FROM)")
			return
		}
		rawTok, err := database.CreateAuthToken(uid, "email_verify", 24*time.Hour)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "could not create token")
			return
		}
		if u, uErr := database.GetUserByID(uid); uErr == nil && u != nil && u.Email != "" {
			smtpCfg := notify.LoadSMTPConfigFromEnv()
			go func(to, tok string) {
				_ = smtpCfg.SendText(to, "Verify your GeoHost email",
					"Use this one-time verification token (expires in 24 hours):\n\n"+tok+"\n")
			}(u.Email, rawTok)
		}
		database.RecordAuditLog(nil, "account.email_verify_requested", &uid, "")
		WriteJSON(w, http.StatusOK, map[string]any{"sent": true})
	}
}

// EmailVerifyConfirmHandler handles POST /auth/verify-email.
func EmailVerifyConfirmHandler(database *db.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			Token string `json:"token"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		uid, err := database.ConsumeAuthToken("email_verify", req.Token)
		if err != nil {
			WriteJSONError(w, http.StatusUnauthorized, "invalid or expired verification token")
			return
		}
		if err := database.MarkUserEmailVerified(uid); err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "could not verify email")
			return
		}
		database.RecordAuditLog(nil, "account.email_verified", &uid, "")
		WriteJSON(w, http.StatusOK, map[string]any{"verified": true})
	}
}
