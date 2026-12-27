package deploy

import (
	"bytes"
	"path/filepath"
	"testing"

	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
)

func TestDecryptProjectEnvVarsByScope(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "env.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer d.Close()
	box, _ := gecrypto.NewSecretBox(bytes.Repeat([]byte{0x11}, 32))
	uRes, _ := d.Conn().Exec(`INSERT INTO users (email, password_hash, is_admin) VALUES ('e@example.com', 'x', 0)`)
	uid, _ := uRes.LastInsertId()
	pRes, _ := d.Conn().Exec(`INSERT INTO projects (owner_id, subdomain, status) VALUES (?, 'envproj', 'approved')`, uid)
	pid, _ := pRes.LastInsertId()

	encB, _ := box.Encrypt("bval")
	encR, _ := box.Encrypt("rval")
	encA, _ := box.Encrypt("aval")
	_ = d.UpsertEnvVarScoped(pid, "BUILD_ONLY", encB, false, "build")
	_ = d.UpsertEnvVarScoped(pid, "RUNTIME_ONLY", encR, true, "runtime")
	_ = d.UpsertEnvVarScoped(pid, "SHARED_VAR", encA, true, "both")

	m := &Manager{DB: d, Box: box}

	buildVars, _ := m.DecryptProjectEnvVarsByScope(pid, "build")
	if buildVars["BUILD_ONLY"] != "bval" || buildVars["SHARED_VAR"] != "aval" || buildVars["RUNTIME_ONLY"] != "" {
		t.Fatalf("unexpected build vars: %+v", buildVars)
	}
	runVars, _ := m.DecryptProjectEnvVarsByScope(pid, "runtime")
	if runVars["RUNTIME_ONLY"] != "rval" || runVars["SHARED_VAR"] != "aval" || runVars["BUILD_ONLY"] != "" {
		t.Fatalf("unexpected runtime vars: %+v", runVars)
	}
	allVars, _ := m.DecryptProjectEnvVars(pid)
	if len(allVars) != 3 {
		t.Fatalf("expected all 3 vars for log redaction, got %+v", allVars)
	}
}
