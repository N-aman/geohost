package handlers

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
)

func TestBugShareExpiredReceiptAndAdminOpsErrors(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	box, _ := gecrypto.NewSecretBox(bytes.Repeat([]byte("m"), 32))
	uid, _ := d.CreatePasswordUser("exp@example.com", "password123", "Exp")
	pid, _ := d.CreatePendingProject("expired-share-app", &uid, 100, "")

	// Insert expired bug share link -> 410 Gone
	tok := "ghs_expired0123456789abcdef012345"
	sum := sha256.Sum256([]byte(tok))
	enc, _ := box.Encrypt(`{"ok":true}`)
	_, _ = d.Conn().Exec(
		`INSERT INTO bug_share_links (project_id, token_hash, payload_enc, created_by, expires_at) VALUES (?, ?, ?, ?, ?)`,
		pid, hex.EncodeToString(sum[:]), enc, uid, time.Now().UTC().Add(-time.Hour),
	)
	rrExp := httptest.NewRecorder()
	PublicBugShareHandler(d, box)(rrExp, httptest.NewRequest(http.MethodGet, "/api/v1/bug-share/"+tok, nil))
	if rrExp.Code != http.StatusGone {
		t.Fatalf("expected 410 Gone, got %d %s", rrExp.Code, rrExp.Body.String())
	}

	// Bad JSON branches in auth confirm & incidents
	for _, fn := range []http.HandlerFunc{
		PasswordResetConfirmHandler(d),
		EmailVerifyConfirmHandler(d),
		AdminIncidentsHandler(d),
	} {
		rr := httptest.NewRecorder()
		fn(rr, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{bad`)))
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 bad json, got %d", rr.Code)
		}
	}
	rrBadPatch := httptest.NewRecorder()
	AdminIncidentsHandler(d)(rrBadPatch, httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(`{"id":0}`)))
	if rrBadPatch.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 bad patch id, got %d", rrBadPatch.Code)
	}
	rrBadTitle := httptest.NewRecorder()
	AdminIncidentsHandler(d)(rrBadTitle, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"title":""}`)))
	if rrBadTitle.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 empty title, got %d", rrBadTitle.Code)
	}

	// Receipt invalid subdomain + missing receipt + corrupt JSON
	rrSub := httptest.NewRecorder()
	PublicReceiptHandler(d)(rrSub, httptest.NewRequest(http.MethodGet, "/api/v1/receipt/!!", nil))
	if rrSub.Code != http.StatusNotFound {
		t.Fatalf("expected 404 invalid sub, got %d", rrSub.Code)
	}
	rrNoRec := httptest.NewRecorder()
	PublicReceiptHandler(d)(rrNoRec, httptest.NewRequest(http.MethodGet, "/api/v1/receipt/expired-share-app", nil))
	if rrNoRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 no receipt, got %d", rrNoRec.Code)
	}
	_ = d.SaveProjectReceipt(pid, "{not-json")
	rrCor := httptest.NewRecorder()
	PublicReceiptHandler(d)(rrCor, httptest.NewRequest(http.MethodGet, "/api/v1/receipt/expired-share-app", nil))
	if rrCor.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 corrupt receipt, got %d", rrCor.Code)
	}

	// Closed-DB error paths for admin ops/alerts/incidents/audit
	_ = d.Close()
	for _, fn := range []http.HandlerFunc{
		AdminIncidentsHandler(d),
		AdminOpsEventsHandler(d),
		AdminAlertHistoryHandler(d),
		ListAuditLogsHandler(AdminDeps{DB: d}),
	} {
		rr := httptest.NewRecorder()
		fn(rr, httptest.NewRequest(http.MethodGet, "/?paged=1", nil))
		if rr.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500 on closed db, got %d", rr.Code)
		}
	}
}
