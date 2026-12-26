package upload

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func createTestZip(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func createTestTarGz(t *testing.T, path string, entries []struct {
	name     string
	body     string
	typeflag byte
	linkname string
}) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	for _, e := range entries {
		tf := e.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		hdr := &tar.Header{
			Name:     e.name,
			Mode:     0o644,
			Size:     int64(len(e.body)),
			Typeflag: tf,
			Linkname: e.linkname,
		}
		if tf == tar.TypeSymlink || tf == tar.TypeLink {
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if tf == tar.TypeReg && len(e.body) > 0 {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSafePathDefenses(t *testing.T) {
	base := t.TempDir()
	cases := []struct {
		raw  string
		want bool
	}{
		{"index.html", true},
		{"assets/app.js", true},
		{"../escape.html", false},
		{"a/../../escape.html", false},
		{"..\\windows\\escape.html", false},
		{"/etc/passwd", false},
		{"C:\\Windows\\System32\\cmd.exe", false},
		{"good\x00evil.html", false},
	}
	for _, c := range cases {
		_, err := SafePath(base, c.raw)
		if (err == nil) != c.want {
			t.Errorf("SafePath(%q) err=%v, wantOK=%v", c.raw, err, c.want)
		}
	}
}

func TestSafeExtractTarGzDefenses(t *testing.T) {
	tmp := t.TempDir()

	// Valid static tar.gz
	validTar := filepath.Join(tmp, "valid.tar.gz")
	createTestTarGz(t, validTar, []struct {
		name, body string
		typeflag   byte
		linkname   string
	}{
		{name: "index.html", body: "<h1>hello</h1>"},
		{name: "styles/main.css", body: "body{}"},
	})
	dest := filepath.Join(tmp, "out1")
	_ = os.MkdirAll(dest, 0o755)
	res, err := SafeExtractTarGz(validTar, dest, 1024*1024, 100, ModeStatic)
	if err != nil || res.FilesExtracted != 2 {
		t.Fatalf("expected valid extract (2 files), got res=%+v err=%v", res, err)
	}

	// Tar-slip attempt
	slipTar := filepath.Join(tmp, "slip.tar.gz")
	createTestTarGz(t, slipTar, []struct {
		name, body string
		typeflag   byte
		linkname   string
	}{
		{name: "../../evil.html", body: "boom"},
	})
	dest2 := filepath.Join(tmp, "out2")
	_ = os.MkdirAll(dest2, 0o755)
	if _, err := SafeExtractTarGz(slipTar, dest2, 1024*1024, 100, ModeStatic); err == nil {
		t.Fatal("expected tar-slip archive to be rejected")
	}

	// Symlink attempt
	symTar := filepath.Join(tmp, "sym.tar.gz")
	createTestTarGz(t, symTar, []struct {
		name, body string
		typeflag   byte
		linkname   string
	}{
		{name: "link.html", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"},
	})
	dest3 := filepath.Join(tmp, "out3")
	_ = os.MkdirAll(dest3, 0o755)
	if _, err := SafeExtractTarGz(symTar, dest3, 1024*1024, 100, ModeStatic); err == nil {
		t.Fatal("expected symlink archive to be rejected")
	}
}

func TestSafeExtractZipAndStripTopFolder(t *testing.T) {
	tmp := t.TempDir()
	zipPath := filepath.Join(tmp, "site.zip")
	createTestZip(t, zipPath, map[string]string{
		"dist/index.html": "<h1>hi</h1>",
		"dist/app.js":     "console.log(1)",
	})
	dest := filepath.Join(tmp, "out")
	_ = os.MkdirAll(dest, 0o755)
	if _, err := SafeExtractZipWithMode(zipPath, dest, 1024*1024, 100, ModeStatic); err != nil {
		t.Fatalf("SafeExtractZipWithMode failed: %v", err)
	}
	if err := StripSingleTopFolder(dest); err != nil {
		t.Fatalf("StripSingleTopFolder failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "index.html")); err != nil {
		t.Fatalf("expected index.html at root after strip: %v", err)
	}
}

func TestSafeWriteFilesAndEnvRejection(t *testing.T) {
	dest := t.TempDir()
	if _, err := SafeWriteFiles(dest, []FilePayload{{Path: ".env", Content: []byte("SECRET=1")}}, 1024, 10, ModeSource); err == nil {
		t.Fatal("expected .env file to be rejected in source mode")
	}
	res, err := SafeWriteFiles(dest, []FilePayload{
		{Path: "index.html", Content: []byte("<h1>ok</h1>")},
		{Path: "Dockerfile", Content: []byte("FROM node:20-alpine\n")},
	}, 1024, 10, ModeSource)
	if err != nil || res.FilesExtracted != 2 {
		t.Fatalf("expected source write success, got res=%+v err=%v", res, err)
	}
}
