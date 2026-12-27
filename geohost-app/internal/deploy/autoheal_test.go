package deploy

import "testing"

func TestDiagnoseBuildFailure(t *testing.T) {
	rep := DiagnoseBuildFailure(4, "Step 8/14: RUN npm run build\nsh: next: not found\nEACCES: permission denied, mkdir '/app/.next'", "exit status 127")
	if len(rep.Patches) < 2 {
		t.Fatalf("expected at least 2 patches, got %+v", rep)
	}
	if !rep.CanAutoRetry {
		t.Fatalf("expected CanAutoRetry=true")
	}

	py := DiagnoseBuildFailure(5, "ModuleNotFoundError: No module named 'uvicorn'", "exit status 1")
	if len(py.Patches) == 0 || py.Patches[0].ID != "install-py-module" {
		t.Fatalf("expected python patch, got %+v", py)
	}

	hc := DiagnoseBuildFailure(6, "timeout waiting for health probe on 127.0.0.1:18001", "health check failed")
	if len(hc.Patches) == 0 || hc.Patches[0].ID != "bind-all-interfaces" {
		t.Fatalf("expected host binding patch, got %+v", hc)
	}
}
