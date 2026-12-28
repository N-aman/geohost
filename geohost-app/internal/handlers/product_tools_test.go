package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProductToolsHandlers(t *testing.T) {
	// ImportConfig
	rec := httptest.NewRecorder()
	ImportConfigHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/import-config",
		strings.NewReader(`{"filename":"vercel.json","content":"{\"buildCommand\":\"npm run build\"}"}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "geohost_toml") {
		t.Fatalf("import failed: %d %s", rec.Code, rec.Body.String())
	}

	// Bad filename
	rec = httptest.NewRecorder()
	ImportConfigHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/import-config",
		strings.NewReader(`{"filename":"nope.txt","content":""}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}

	// VibeAudit
	rec = httptest.NewRecorder()
	VibeAuditHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/vibe-audit",
		strings.NewReader(`{"files":{"a.js":"app.use(cors())"}}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "wildcard_cors") {
		t.Fatalf("vibe audit failed: %d %s", rec.Code, rec.Body.String())
	}

	// CostReceipt
	rec = httptest.NewRecorder()
	CostReceiptHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/cost-receipt",
		strings.NewReader(`{"requests":2000000,"egress_bytes":10737418240,"hard_cap_on":true}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "est_vercel_usd") {
		t.Fatalf("cost receipt failed: %d %s", rec.Code, rec.Body.String())
	}
}
