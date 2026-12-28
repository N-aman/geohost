package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"geohost/internal/config"
	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
	"geohost/internal/deploy"
)

func TestReceiptSLSAProvenancePromoteCancelAndStatusDays(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	box, _ := gecrypto.NewSecretBox(bytes.Repeat([]byte("p"), 32))
	uid, _ := d.CreatePasswordUser("slsa@example.com", "password123", "SLSA")
	pid, _ := d.CreatePendingProject("slsa-demo-app", &uid, 100, "")

	// Mint signed receipt + SLSA v1.2 provenance
	secret := "master-test-secret-0123456789abcdef"
	signed, _ := gecrypto.SignBuildReceipt(gecrypto.BuildReceipt{
		ProjectID: pid, Subdomain: "slsa-demo-app", DeploymentID: 1, ImageTag: "geohost/app-1:1",
		ImageDigest: "sha256:abcd", Runtime: "runsc", ScanScore: 100,
	}, secret)
	rawR, _ := json.Marshal(signed)
	_ = d.SaveProjectReceipt(pid, string(rawR))
	_, priv, _ := gecrypto.DeriveReceiptSigner(secret)
	now := time.Now().UTC()
	prov := deploy.BuildSLSAProvenance("geohost/app-1:1", "abcd", "https://github.com/a/b", "", "https://geohost.site/builder/v1", now, now, priv)
	rawP, _ := json.Marshal(prov)
	_ = d.SaveProjectSLSAProvenance(pid, string(rawP))

	rrRec := httptest.NewRecorder()
	PublicReceiptHandler(d)(rrRec, httptest.NewRequest(http.MethodGet, "/api/v1/receipt/slsa-demo-app", nil))
	if rrRec.Code != http.StatusOK || !strings.Contains(rrRec.Body.String(), `"slsa_verified":true`) {
		t.Fatalf("expected slsa_verified:true, got %d %s", rrRec.Code, rrRec.Body.String())
	}

	// Platform status ?days=30 + incidents
	_ = d.RecordStatusSample("operational", true, true, 3)
	rrSt := httptest.NewRecorder()
	PublicPlatformStatusHandler(d, nil)(rrSt, httptest.NewRequest(http.MethodGet, "/api/v1/status?days=30", nil))
	if rrSt.Code != http.StatusOK || !strings.Contains(rrSt.Body.String(), `"daily_uptime"`) {
		t.Fatalf("status days=30 failed: %d %s", rrSt.Code, rrSt.Body.String())
	}

	// Project cancel queued deployment + terminal conflict
	depID, _ := d.CreateDeployment(db.Deployment{ProjectID: pid, Source: "git", Status: "building", Branch: "main"})
	tok, _ := d.CreateSession(uid, time.Hour)
	deps := APIv1Deps{DB: d, Box: box, Cfg: &config.Config{PublicURL: "https://geohost.site"}}
	rCancel := httptest.NewRequest(http.MethodPost, "/api/v1/deployments/"+strconv.FormatInt(depID, 10)+"/cancel", nil)
	rCancel.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
	rrC := httptest.NewRecorder()
	RequireAPIAuth(d, "deploy", DeploymentRouterHandler(deps))(rrC, rCancel)
	if rrC.Code != http.StatusOK || !strings.Contains(rrC.Body.String(), `"canceled":true`) {
		t.Fatalf("cancel failed: %d %s", rrC.Code, rrC.Body.String())
	}
	rCancel2 := httptest.NewRequest(http.MethodPost, "/api/v1/deployments/"+strconv.FormatInt(depID, 10)+"/cancel", nil)
	rCancel2.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
	rrC2 := httptest.NewRecorder()
	RequireAPIAuth(d, "deploy", DeploymentRouterHandler(deps))(rrC2, rCancel2)
	if rrC2.Code != http.StatusConflict {
		t.Fatalf("expected 409 on terminal cancel, got %d", rrC2.Code)
	}

	// Project cd-settings subroute via ProjectRouterHandler
	rCD := httptest.NewRequest(http.MethodGet, "/api/v1/projects/"+strconv.FormatInt(pid, 10)+"/cd-settings", nil)
	rCD.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
	rrCD := httptest.NewRecorder()
	RequireAPIAuth(d, "read", ProjectRouterHandler(deps))(rrCD, rCD)
	if rrCD.Code != http.StatusOK {
		t.Fatalf("cd-settings router failed: %d %s", rrCD.Code, rrCD.Body.String())
	}
}
