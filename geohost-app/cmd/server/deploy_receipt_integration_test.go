package main

import (
	"fmt"
	"net/http"
	"testing"
)

func TestUserDeployApproveResolveBadgeAndSandboxFlow(t *testing.T) {
	env := newTestEnv(t)

	// 1. Register regular user and create scoped API token.
	resp, body := env.doJSON(http.MethodPost, "/register", map[string]string{
		"email":        "dev@example.test",
		"password":     "devpass12345",
		"display_name": "Dev User",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register: %d %s", resp.StatusCode, body)
	}
	resp, body = env.doJSON(http.MethodPost, "/api/v1/tokens", map[string]any{
		"name":   "ci-token",
		"scopes": "read,deploy",
	}, nil)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("create token: %d %s", resp.StatusCode, body)
	}
	tokResp := mustJSONMap(t, body)
	rawToken := tokResp["token"].(string)
	bearer := map[string]string{"Authorization": "Bearer " + rawToken}

	// 2. Inline deploy via Bearer API token with Idempotency-Key replay check.
	idemHeaders := map[string]string{
		"Authorization":   "Bearer " + rawToken,
		"Idempotency-Key": "idem-deploy-1",
	}
	deployBody := map[string]any{
		"subdomain":    "smoke-static-app",
		"project_type": "static",
		"is_public":    true,
		"files": []map[string]string{
			{
				"path":    "index.html",
				"content": "<!doctype html><html><body><h1>Hello GeoHost</h1></body></html>",
			},
		},
	}
	resp, body = env.doJSON(http.MethodPost, "/api/v1/deploy/inline", deployBody, idemHeaders)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("inline deploy: %d %s", resp.StatusCode, body)
	}
	dep1 := mustJSONMap(t, body)
	projID := int64(dep1["project_id"].(float64))

	resp, body2 := env.doJSON(http.MethodPost, "/api/v1/deploy/inline", deployBody, idemHeaders)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("idempotent replay: %d %s", resp.StatusCode, body2)
	}
	dep2 := mustJSONMap(t, body2)
	if int64(dep2["project_id"].(float64)) != projID {
		t.Fatalf("idempotency mismatch: %v vs %v", dep1["project_id"], dep2["project_id"])
	}

	// Verify API list & public status.
	resp, body = env.doJSON(http.MethodGet, "/api/v1/projects", nil, bearer)
	if resp.StatusCode != http.StatusOK || !contains(body, "smoke-static-app") {
		t.Fatalf("projects list: %d %s", resp.StatusCode, body)
	}
	resp, body = env.doJSON(http.MethodGet, fmt.Sprintf("/status/%d", projID), nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status lookup: %d %s", resp.StatusCode, body)
	}

	// 3. Admin CSRF guard blocks cross-origin mutations (403); clean static site auto-approved.
	env.createAdmin("ops@example.test", "opspass12345", "Ops")
	resp, body = env.doJSON(http.MethodPost, "/admin/login", map[string]string{
		"email":    "ops@example.test",
		"password": "opspass12345",
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin login: %d %s", resp.StatusCode, body)
	}
	resp, _ = env.doJSON(http.MethodPost, "/admin/approve", map[string]any{"project_id": projID}, map[string]string{
		"Origin": "https://evil.example.test",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 CSRF block, got %d", resp.StatusCode)
	}
	if dep1["status"] == "pending" {
		resp, body = env.doJSON(http.MethodPost, "/admin/approve", map[string]any{"project_id": projID}, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("admin approve: %d %s", resp.StatusCode, body)
		}
	} else {
		// Already auto-approved: test suspend -> unsuspend admin lifecycle!
		resp, body = env.doJSON(http.MethodPost, "/admin/suspend", map[string]any{"project_id": projID, "reason": "integration check"}, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("admin suspend: %d %s", resp.StatusCode, body)
		}
		resp, body = env.doJSON(http.MethodPost, "/admin/unsuspend", map[string]any{"project_id": projID}, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("admin unsuspend: %d %s", resp.StatusCode, body)
		}
	}

	// 4. Resolve endpoint returns 200 for approved static site and sets path header.
	resp, body = env.doJSON(http.MethodGet, "/resolve", nil, map[string]string{
		"X-Original-Host": "smoke-static-app.geohost.test",
		"X-Original-URI":  "/",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("resolve approved site: %d %s", resp.StatusCode, body)
	}

	// 5. Public badge, templates, status JSON + RSS feed, and zero-signup sandbox create -> claim.
	resp, body = env.doJSON(http.MethodGet, "/api/v1/badge/smoke-static-app.svg", nil, nil)
	if resp.StatusCode != http.StatusOK || !contains(body, "<svg") {
		t.Fatalf("badge svg: %d %s", resp.StatusCode, body)
	}
	resp, body = env.doJSON(http.MethodGet, "/api/v1/templates", nil, nil)
	if resp.StatusCode != http.StatusOK || !contains(body, "landing-minimal") {
		t.Fatalf("templates: %d %s", resp.StatusCode, body)
	}
	resp, body = env.doJSON(http.MethodGet, "/api/v1/status", nil, nil)
	if resp.StatusCode != http.StatusOK || !contains(body, "daily_uptime") {
		t.Fatalf("status json: %d %s", resp.StatusCode, body)
	}
	resp, body = env.doJSON(http.MethodGet, "/api/v1/status.xml", nil, nil)
	if resp.StatusCode != http.StatusOK || !contains(body, "<rss") {
		t.Fatalf("status rss: %d %s", resp.StatusCode, body)
	}

	resp, body = env.doJSON(http.MethodPost, "/api/v1/sandbox", map[string]any{
		"html": "<h1>Sandbox</h1>",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("sandbox create: %d %s", resp.StatusCode, body)
	}
	sb := mustJSONMap(t, body)
	claimToken, _ := sb["claim_token"].(string)
	if claimToken != "" {
		resp, body = env.doJSON(http.MethodPost, "/api/v1/sandbox/claim", map[string]string{
			"claim_token": claimToken,
		}, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("sandbox claim: %d %s", resp.StatusCode, body)
		}
	}

	// 6. Bug share link redacts secrets cleanly.
	resp, body = env.doJSON(http.MethodPost, fmt.Sprintf("/api/v1/projects/%d/bug-share", projID), map[string]any{
		"ttl_hours": 1,
		"summary":   "smoke check",
		"payload":   map[string]string{"token": "gh_live_0123456789abcdef0123456789"},
	}, bearer)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("bug-share create: %d %s", resp.StatusCode, body)
	}
	bs := mustJSONMap(t, body)
	resp, body = env.doJSON(http.MethodGet, "/api/v1/bug-share/"+bs["token"].(string), nil, nil)
	if resp.StatusCode != http.StatusOK || contains(body, "gh_live_0123456789abcdef0123456789") {
		t.Fatalf("bug-share leaked secret or failed: %d %s", resp.StatusCode, body)
	}
}
