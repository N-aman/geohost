package importer

import (
	"strings"
	"testing"
)

func TestImportVercelNetlifyRailway(t *testing.T) {
	vr, err := ImportAuto("vercel.json", `{"buildCommand":"npm run build","outputDirectory":"dist","redirects":[{"source":"/a","destination":"/b","permanent":true}],"crons":[{"path":"/api/cron","schedule":"0 * * * *"}],"rewrites":[{"source":"/x","destination":"/y"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if vr.Source != "vercel" || vr.Score != 90 || !strings.Contains(vr.GeohostTOML, "status = 301") || len(vr.Warnings) != 1 {
		t.Fatalf("unexpected vercel result: %+v", vr)
	}

	nr, err := ImportAuto("netlify.toml", "[build]\ncommand = \"vite build\"\npublish = \"dist\"\n[[plugins]]\npackage = \"foo\"\n")
	if err != nil || !strings.Contains(nr.GeohostTOML, `output_dir = "dist"`) || len(nr.Warnings) != 1 {
		t.Fatalf("unexpected netlify result: err=%v %+v", err, nr)
	}

	rr, err := ImportAuto("railway.toml", "[build]\nbuildCommand = \"go build\"\n[deploy]\nstartCommand = \"./app\"\n")
	if err != nil || !strings.Contains(rr.GeohostTOML, `start = "./app"`) {
		t.Fatalf("unexpected railway result: err=%v %+v", err, rr)
	}

	if _, err := ImportAuto("unknown.ini", ""); err == nil {
		t.Fatal("expected error for unsupported filename")
	}
	if _, err := FromVercelJSON("{bad"); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}
