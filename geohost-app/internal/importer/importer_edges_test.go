package importer

import (
	"strings"
	"testing"
)

func TestImporterEdgeBranches(t *testing.T) {
	if _, err := FromVercelJSON(`{bad`); err == nil {
		t.Fatal("expected error for invalid vercel.json")
	}
	res, err := ImportAuto("vercel.json", `{"installCommand":"npm ci","buildCommand":"npm run build","outputDirectory":"dist","redirects":[{"source":"/a","destination":"/b","permanent":true}],"headers":[{"source":"/*","headers":[{"key":"X-Test","value":"1"}]}],"crons":[{"path":"/cron","schedule":"0 * * * *"}],"rewrites":[{"source":"/r","destination":"/d"}]}`)
	if err != nil || res.Score >= 100 || !strings.Contains(res.GeohostTOML, "[[headers]]") || !strings.Contains(res.GeohostTOML, "[[crons]]") {
		t.Fatalf("unexpected vercel result: %+v err=%v", res, err)
	}
	netRes, err := ImportAuto("netlify.toml", "[build]\ncommand = \"npm run build\"\npublish = \"out\"\n[[plugins]]\npackage = \"x\"")
	if err != nil || len(netRes.Warnings) == 0 {
		t.Fatalf("expected netlify plugin warning: %+v err=%v", netRes, err)
	}
	railEmpty, err := ImportAuto("railway.toml", "")
	if err != nil || len(railEmpty.Warnings) == 0 {
		t.Fatalf("expected railway empty warning: %+v err=%v", railEmpty, err)
	}
}
