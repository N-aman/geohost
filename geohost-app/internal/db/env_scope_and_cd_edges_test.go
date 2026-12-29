package db

import "testing"

func TestUpdateEnvVarScopeAndCDSettingsEdges(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	uid, _ := d.CreatePasswordUser("envscope@example.com", "password123", "Env")
	pid, _ := d.CreatePendingProject("env-scope-edges", &uid, 100, "")

	if err := d.UpdateEnvVarScope(pid, "bad key!", "build"); err == nil {
		t.Fatal("expected invalid key error")
	}
	if err := d.UpdateEnvVarScope(pid, "MISSING_KEY", "build"); err == nil {
		t.Fatal("expected not found error")
	}
	if err := d.UpsertEnvVarScoped(pid, "API_URL", "enc", false, "both"); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateEnvVarScope(pid, "API_URL", "runtime"); err != nil {
		t.Fatalf("UpdateEnvVarScope failed: %v", err)
	}
	vars, err := d.ListEnvVarMeta(pid)
	if err != nil || len(vars) != 1 || vars[0].Scope != "runtime" {
		t.Fatalf("expected runtime scope, got %+v err=%v", vars, err)
	}

	// Custom domain delete nonexistent
	if _, err := d.DeleteCustomDomain(pid, 9999); err == nil {
		t.Fatal("expected error deleting nonexistent custom domain")
	}

	// Closed DB errors on UpdateProjectCDSettings
	_ = d.Close()
	s := "val"
	b := true
	if err := d.UpdateProjectCDSettings(pid, &s, nil, nil, nil); err == nil {
		t.Fatal("expected closed db error for webhook")
	}
	if err := d.UpdateProjectCDSettings(pid, nil, &s, nil, nil); err == nil {
		t.Fatal("expected closed db error for pre_deploy")
	}
	if err := d.UpdateProjectCDSettings(pid, nil, nil, &b, nil); err == nil {
		t.Fatal("expected closed db error for wait_for_ci")
	}
	if err := d.UpdateProjectCDSettings(pid, nil, nil, nil, &s); err == nil {
		t.Fatal("expected closed db error for runtime_version")
	}
}
