package deploy

import (
	"testing"
)

func TestIsSensitiveSnapshotFile(t *testing.T) {
	blocked := []string{".env", ".env.local", ".env.production", ".npmrc", ".netrc", ".pypirc", "credentials.json", "id_rsa", "id_ed25519", "server.pem", "private.key", "cert.p12"}
	for _, f := range blocked {
		if !isSensitiveSnapshotFile(f) {
			t.Fatalf("expected %q excluded from debug snapshot", f)
		}
	}
	allowed := []string{".env.example", "package.json", "index.html", "app.js", "README.md"}
	for _, f := range allowed {
		if isSensitiveSnapshotFile(f) {
			t.Fatalf("expected %q allowed in debug snapshot", f)
		}
	}
}
