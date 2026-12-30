package db

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type UserTOTPState struct {
	Enabled        bool   `json:"enabled"`
	SecretEnc      string `json:"-"`
	RecoveryHashes string `json:"-"`
	RecoveryCount  int    `json:"recovery_codes_remaining"`
	EmailVerified  bool   `json:"email_verified"`
}

type SessionInfo struct {
	ID         string    `json:"id"` // first 12 hex chars of token_hash (never raw token)
	IPAddress  string    `json:"ip_address"`
	UserAgent  string    `json:"user_agent"`
	CreatedAt  time.Time `json:"created_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	IsCurrent  bool      `json:"is_current"`
}

type ProjectCDSettings struct {
	AlertWebhookConfigured bool   `json:"alert_webhook_configured"`
	AlertWebhookEnc        string `json:"-"`
	PreDeployCommand       string `json:"pre_deploy_command"`
	WaitForCI              bool   `json:"wait_for_ci"`
	RuntimeVersion         string `json:"runtime_version"`
}

func (d *DB) GetUserTOTP(userID int64) (*UserTOTPState, error) {
	var st UserTOTPState
	err := d.conn.QueryRow(
		`SELECT COALESCE(totp_enabled,0), COALESCE(totp_secret_enc,''), COALESCE(totp_recovery_hashes,'[]'), COALESCE(email_verified,0)
		 FROM users WHERE id = ?`, userID,
	).Scan(&st.Enabled, &st.SecretEnc, &st.RecoveryHashes, &st.EmailVerified)
	if err != nil {
		return nil, err
	}
	var hashes []string
	if json.Unmarshal([]byte(st.RecoveryHashes), &hashes) == nil {
		st.RecoveryCount = len(hashes)
	}
	return &st, nil
}

func (d *DB) SetUserTOTPSecret(userID int64, encSecret string, recoveryHashes []string) error {
	raw, _ := json.Marshal(recoveryHashes)
	_, err := d.conn.Exec(
		`UPDATE users SET totp_secret_enc = ?, totp_recovery_hashes = ?, totp_enabled = 0, totp_last_step = 0 WHERE id = ?`,
		encSecret, string(raw), userID,
	)
	return err
}

func (d *DB) EnableUserTOTP(userID int64, enabled bool) error {
	if !enabled {
		_, err := d.conn.Exec(
			`UPDATE users SET totp_enabled = 0, totp_secret_enc = '', totp_recovery_hashes = '[]', totp_last_step = 0 WHERE id = ?`,
			userID,
		)
		return err
	}
	_, err := d.conn.Exec(`UPDATE users SET totp_enabled = 1 WHERE id = ?`, userID)
	return err
}

// ClaimTOTPStep atomically records step for userID only if it is strictly newer
// than the last accepted RFC 6238 timestep, preventing replay within the skew window.
func (d *DB) ClaimTOTPStep(userID, step int64) (bool, error) {
	res, err := d.conn.Exec(
		`UPDATE users SET totp_last_step = ? WHERE id = ? AND COALESCE(totp_last_step, 0) < ?`,
		step, userID, step,
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// ConsumeTOTPRecoveryCode verifies and permanently removes a single-use recovery code hash.
func (d *DB) ConsumeTOTPRecoveryCode(userID int64, code string) (bool, error) {
	st, err := d.GetUserTOTP(userID)
	if err != nil {
		return false, err
	}
	var hashes []string
	if err := json.Unmarshal([]byte(st.RecoveryHashes), &hashes); err != nil {
		return false, nil
	}
	norm := strings.ToUpper(strings.TrimSpace(code))
	sum := sha256.Sum256([]byte(norm))
	target := hex.EncodeToString(sum[:])
	found := -1
	for i, h := range hashes {
		if h == target {
			found = i
			break
		}
	}
	if found < 0 {
		return false, nil
	}
	hashes = append(hashes[:found], hashes[found+1:]...)
	raw, _ := json.Marshal(hashes)
	_, err = d.conn.Exec(`UPDATE users SET totp_recovery_hashes = ? WHERE id = ?`, string(raw), userID)
	return err == nil, err
}

func (d *DB) ListUserSessions(userID int64, currentRawToken string) ([]SessionInfo, error) {
	curHash := ""
	if currentRawToken != "" {
		curHash = hashSessionToken(currentRawToken)
	}
	rows, err := d.conn.Query(
		`SELECT token_hash, COALESCE(ip_address,''), COALESCE(user_agent,''), created_at, expires_at
		 FROM sessions WHERE user_id = ? AND expires_at > CURRENT_TIMESTAMP
		 ORDER BY created_at DESC`, userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SessionInfo, 0)
	for rows.Next() {
		var s SessionInfo
		var th string
		if err := rows.Scan(&th, &s.IPAddress, &s.UserAgent, &s.CreatedAt, &s.ExpiresAt); err != nil {
			return nil, err
		}
		if len(th) > 12 {
			s.ID = th[:12]
		} else {
			s.ID = th
		}
		s.IsCurrent = curHash != "" && th == curHash
		out = append(out, s)
	}
	return out, rows.Err()
}

func (d *DB) RevokeUserSessionByPrefix(userID int64, prefix string) error {
	if len(prefix) < 8 {
		return fmt.Errorf("invalid session id")
	}
	res, err := d.conn.Exec(
		`DELETE FROM sessions WHERE user_id = ? AND token_hash LIKE ?`,
		userID, prefix+"%",
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) RevokeOtherUserSessions(userID int64, currentRawToken string) (int64, error) {
	curHash := ""
	if currentRawToken != "" {
		curHash = hashSessionToken(currentRawToken)
	}
	res, err := d.conn.Exec(
		`DELETE FROM sessions WHERE user_id = ? AND token_hash != ?`,
		userID, curHash,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func hashSessionToken(raw string) string {
	s := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(s[:])
}

func (d *DB) CreateAuthToken(userID int64, kind string, ttl time.Duration) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	raw := hex.EncodeToString(b)
	h := hashSessionToken(raw)
	exp := time.Now().UTC().Add(ttl)
	_, err := d.conn.Exec(
		`INSERT INTO auth_tokens (user_id, kind, token_hash, expires_at) VALUES (?, ?, ?, ?)`,
		userID, kind, h, exp,
	)
	if err != nil {
		return "", err
	}
	return raw, nil
}

func (d *DB) ConsumeAuthToken(kind, rawToken string) (int64, error) {
	h := hashSessionToken(strings.TrimSpace(rawToken))
	var id, userID int64
	var exp time.Time
	var used sql.NullTime
	err := d.conn.QueryRow(
		`SELECT id, user_id, expires_at, used_at FROM auth_tokens WHERE kind = ? AND token_hash = ?`,
		kind, h,
	).Scan(&id, &userID, &exp, &used)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrInvalidSession
		}
		return 0, err
	}
	if used.Valid || time.Now().UTC().After(exp) {
		return 0, ErrInvalidSession
	}
	if _, err := d.conn.Exec(`UPDATE auth_tokens SET used_at = CURRENT_TIMESTAMP WHERE id = ?`, id); err != nil {
		return 0, err
	}
	return userID, nil
}

func (d *DB) MarkUserEmailVerified(userID int64) error {
	_, err := d.conn.Exec(`UPDATE users SET email_verified = 1, email_verified_at = CURRENT_TIMESTAMP WHERE id = ?`, userID)
	return err
}

func (d *DB) UpdateUserPassword(userID int64, newPassword string) error {
	if len(newPassword) < 8 {
		return fmt.Errorf("password must be at least 8 characters")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = d.conn.Exec(`UPDATE users SET password_hash = ? WHERE id = ?`, string(hash), userID)
	return err
}

func (d *DB) FindUserIDByEmail(email string) (int64, error) {
	var id int64
	err := d.conn.QueryRow(`SELECT id FROM users WHERE email = ?`, strings.ToLower(strings.TrimSpace(email))).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// ExportUserData returns a portable JSON-serializable bundle of the user's account metadata (no secrets/hashes).
func (d *DB) ExportUserData(userID int64) (map[string]any, error) {
	u, err := d.GetUserByID(userID)
	if err != nil {
		return nil, err
	}
	var ghUser string
	_ = d.conn.QueryRow(`SELECT COALESCE(github_username,'') FROM users WHERE id = ?`, userID).Scan(&ghUser)
	projects, _ := d.ListProjectDetailsByOwner(userID)
	tokens, _ := d.ListAPITokens(userID)
	sessions, _ := d.ListUserSessions(userID, "")
	return map[string]any{
		"exported_at": time.Now().UTC().Format(time.RFC3339),
		"user": map[string]any{
			"id":              u.ID,
			"email":           u.Email,
			"display_name":    u.DisplayName,
			"is_admin":        u.IsAdmin,
			"github_username": ghUser,
			"created_at":      u.CreatedAt,
		},
		"projects": projects,
		"tokens":   tokens,
		"sessions": sessions,
	}, nil
}

// DeleteUserAccount removes the user, revokes sessions/tokens, and anonymizes audit references.
func (d *DB) DeleteUserAccount(userID int64) error {
	tx, err := d.conn.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id = ?`, userID); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.Exec(`DELETE FROM api_tokens WHERE user_id = ?`, userID); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.Exec(`DELETE FROM auth_tokens WHERE user_id = ?`, userID); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.Exec(`UPDATE audit_log SET actor_id = NULL WHERE actor_id = ?`, userID); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.Exec(`UPDATE audit_log SET project_id = NULL WHERE project_id IN (SELECT id FROM projects WHERE owner_id = ?)`, userID); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.Exec(`DELETE FROM projects WHERE owner_id = ?`, userID); err != nil {
		_ = tx.Rollback()
		return err
	}
	res, err := tx.Exec(`DELETE FROM users WHERE id = ?`, userID)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		_ = tx.Rollback()
		return ErrNotFound
	}
	return tx.Commit()
}

func (d *DB) GetProjectCDSettings(projectID int64) (*ProjectCDSettings, error) {
	var s ProjectCDSettings
	err := d.conn.QueryRow(
		`SELECT COALESCE(alert_webhook_enc,''), COALESCE(pre_deploy_command,''), COALESCE(wait_for_ci,0), COALESCE(runtime_version,'')
		 FROM projects WHERE id = ?`, projectID,
	).Scan(&s.AlertWebhookEnc, &s.PreDeployCommand, &s.WaitForCI, &s.RuntimeVersion)
	if err != nil {
		return nil, err
	}
	s.AlertWebhookConfigured = s.AlertWebhookEnc != ""
	return &s, nil
}

func (d *DB) UpdateProjectCDSettings(projectID int64, alertWebhookEnc *string, preDeployCmd *string, waitForCI *bool, runtimeVer *string) error {
	if alertWebhookEnc != nil {
		if _, err := d.conn.Exec(`UPDATE projects SET alert_webhook_enc = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, *alertWebhookEnc, projectID); err != nil {
			return err
		}
	}
	if preDeployCmd != nil {
		if _, err := d.conn.Exec(`UPDATE projects SET pre_deploy_command = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, strings.TrimSpace(*preDeployCmd), projectID); err != nil {
			return err
		}
	}
	if waitForCI != nil {
		if _, err := d.conn.Exec(`UPDATE projects SET wait_for_ci = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, *waitForCI, projectID); err != nil {
			return err
		}
	}
	if runtimeVer != nil {
		if _, err := d.conn.Exec(`UPDATE projects SET runtime_version = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, strings.TrimSpace(*runtimeVer), projectID); err != nil {
			return err
		}
	}
	return nil
}
