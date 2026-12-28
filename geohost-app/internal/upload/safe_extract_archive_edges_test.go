package upload

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func createZipWithModes(t *testing.T, path string, entries []struct {
	name string
	body string
	mode os.FileMode
}) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for _, e := range entries {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			hdr.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if len(e.body) > 0 {
			if _, err := w.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestLegacySafeExtractDefenses(t *testing.T) {
	tmp := t.TempDir()

	// Valid extraction with subdirectory entry
	validZip := filepath.Join(tmp, "valid.zip")
	createZipWithModes(t, validZip, []struct {
		name string
		body string
		mode os.FileMode
	}{
		{name: "assets/", mode: os.ModeDir | 0o755},
		{name: "index.html", body: "<h1>ok</h1>", mode: 0o644},
		{name: "assets/app.js", body: "console.log(1)", mode: 0o644},
	})
	dest := filepath.Join(tmp, "out-valid")
	_ = os.MkdirAll(dest, 0o755)
	res, err := SafeExtract(validZip, dest, 1024*1024)
	if err != nil || res.FilesExtracted != 2 || res.TotalBytes == 0 {
		t.Fatalf("expected valid SafeExtract (2 files), got res=%+v err=%v", res, err)
	}

	// Non-existent zip file
	if _, err := SafeExtract(filepath.Join(tmp, "missing.zip"), dest, 1024); err == nil {
		t.Fatal("expected error opening missing zip")
	}

	// Symlink rejected
	symZip := filepath.Join(tmp, "sym.zip")
	createZipWithModes(t, symZip, []struct {
		name string
		body string
		mode os.FileMode
	}{
		{name: "evil.html", body: "/etc/passwd", mode: os.ModeSymlink | 0o777},
	})
	if _, err := SafeExtract(symZip, t.TempDir(), 1024*1024); err == nil {
		t.Fatal("expected symlink rejected by SafeExtract")
	}

	// Disallowed extension rejected
	badExtZip := filepath.Join(tmp, "badext.zip")
	createTestZip(t, badExtZip, map[string]string{"shell.sh": "echo hi"})
	if _, err := SafeExtract(badExtZip, t.TempDir(), 1024*1024); err == nil {
		t.Fatal("expected disallowed extension rejected by SafeExtract")
	}

	// Zip-slip rejected
	slipZip := filepath.Join(tmp, "slip.zip")
	createTestZip(t, slipZip, map[string]string{"../escape.html": "bad"})
	if _, err := SafeExtract(slipZip, t.TempDir(), 1024*1024); err == nil {
		t.Fatal("expected zip-slip rejected by SafeExtract")
	}

	// Size cap exceeded (first file overflow + zero remaining budget)
	bigZip := filepath.Join(tmp, "big.zip")
	createTestZip(t, bigZip, map[string]string{"index.html": strings.Repeat("a", 100)})
	if _, err := SafeExtract(bigZip, t.TempDir(), 20); err == nil {
		t.Fatal("expected size cap error in SafeExtract")
	}
	twoZip := filepath.Join(tmp, "two.zip")
	createTestZip(t, twoZip, map[string]string{"a.html": "12345", "b.html": "67890"})
	if _, err := SafeExtract(twoZip, t.TempDir(), 5); err == nil {
		t.Fatal("expected cumulative remaining==0 error in SafeExtract")
	}
}

func TestIsAllowedFileMatrix(t *testing.T) {
	cases := []struct {
		name string
		mode ExtractMode
		want bool
	}{
		{"_redirects", ModeStatic, true},
		{"_headers", ModeStatic, true},
		{"index.html", ModeStatic, true},
		{"main.py", ModeStatic, false},
		{".env", ModeSource, false},
		{".env.production", ModeSource, false},
		{".env.example", ModeSource, true},
		{".env.template", ModeSource, true},
		{".git/config", ModeSource, false},
		{"repo/.git/HEAD", ModeSource, false},
		{"Dockerfile", ModeSource, true},
		{".gitignore", ModeSource, true},
		{"randombinary", ModeSource, false},
		{"src/app.tsx", ModeSource, true},
		{"malware.exe", ModeSource, false},
	}
	for _, tc := range cases {
		if got := IsAllowedFile(tc.name, tc.mode); got != tc.want {
			t.Errorf("IsAllowedFile(%q, %q) = %v, want %v", tc.name, tc.mode, got, tc.want)
		}
	}
}

func TestSafeExtractAutoAndArchiveEdgeCases(t *testing.T) {
	tmp := t.TempDir()

	// Unsupported extension
	if _, err := SafeExtractAuto("file.rar", "site.rar", tmp, 1024, 10, ModeStatic); err == nil {
		t.Fatal("expected unsupported archive error")
	}

	// Auto .zip with ModeSource skipping disallowed files
	srcZip := filepath.Join(tmp, "src.zip")
	createZipWithModes(t, srcZip, []struct {
		name string
		body string
		mode os.FileMode
	}{
		{name: "dir/", mode: os.ModeDir | 0o755},
		{name: ".env", body: "SECRET=1", mode: 0o644},
		{name: "app.go", body: "package main", mode: 0o644},
	})
	destZip := t.TempDir()
	res, err := SafeExtractAuto(srcZip, "repo.ZIP", destZip, 1024*1024, 0, ModeSource)
	if err != nil || res.FilesExtracted != 1 {
		t.Fatalf("expected 1 extracted source file, got res=%+v err=%v", res, err)
	}

	// ModeStatic rejects disallowed file & maxFiles cap & non-regular mode
	badStatic := filepath.Join(tmp, "badstatic.zip")
	createTestZip(t, badStatic, map[string]string{"app.py": "print(1)"})
	if _, err := SafeExtractZipWithMode(badStatic, t.TempDir(), 1024, 10, ModeStatic); err == nil {
		t.Fatal("expected ModeStatic to reject .py")
	}
	manyZip := filepath.Join(tmp, "many.zip")
	createTestZip(t, manyZip, map[string]string{"a.html": "1", "b.html": "2"})
	if _, err := SafeExtractZipWithMode(manyZip, t.TempDir(), 1024, 1, ModeStatic); err == nil {
		t.Fatal("expected maxFiles cap error")
	}
	fifoZip := filepath.Join(tmp, "fifo.zip")
	createZipWithModes(t, fifoZip, []struct {
		name string
		body string
		mode os.FileMode
	}{
		{name: "pipe.html", body: "", mode: os.ModeNamedPipe | 0o644},
	})
	if _, err := SafeExtractZipWithMode(fifoZip, t.TempDir(), 1024, 10, ModeStatic); err == nil {
		t.Fatal("expected FIFO rejected")
	}

	// Auto .tar.gz with ModeSource skipping .env + special entry + maxFiles + size cap
	srcTar := filepath.Join(tmp, "src.tar.gz")
	createTestTarGz(t, srcTar, []struct {
		name     string
		body     string
		typeflag byte
		linkname string
	}{
		{name: "sub/", typeflag: tar.TypeDir},
		{name: ".env", body: "A=B", typeflag: tar.TypeReg},
		{name: "sub/main.go", body: "package main", typeflag: tar.TypeReg},
	})
	res, err = SafeExtractAuto(srcTar, "bundle.tgz", t.TempDir(), 1024*1024, 0, ModeSource)
	if err != nil || res.FilesExtracted != 1 {
		t.Fatalf("expected 1 extracted tar source file, got res=%+v err=%v", res, err)
	}

	// Disallowed static extension, special typeflag, hardlink, maxFiles, size cap
	badTar := filepath.Join(tmp, "bad.tar.gz")
	createTestTarGz(t, badTar, []struct {
		name     string
		body     string
		typeflag byte
		linkname string
	}{{name: "bad.exe", body: "mz", typeflag: tar.TypeReg}})
	if _, err := SafeExtractTarGz(badTar, t.TempDir(), 1024, 10, ModeStatic); err == nil {
		t.Fatal("expected disallowed tar file in static mode")
	}
	fifoTar := filepath.Join(tmp, "fifo.tar.gz")
	createTestTarGz(t, fifoTar, []struct {
		name     string
		body     string
		typeflag byte
		linkname string
	}{{name: "dev", body: "", typeflag: tar.TypeFifo}})
	if _, err := SafeExtractTarGz(fifoTar, t.TempDir(), 1024, 10, ModeSource); err == nil {
		t.Fatal("expected special tar entry rejected")
	}
	linkTar := filepath.Join(tmp, "hard.tar.gz")
	createTestTarGz(t, linkTar, []struct {
		name     string
		body     string
		typeflag byte
		linkname string
	}{{name: "h.html", typeflag: tar.TypeLink, linkname: "index.html"}})
	if _, err := SafeExtractTarGz(linkTar, t.TempDir(), 1024, 10, ModeStatic); err == nil {
		t.Fatal("expected hardlink rejected")
	}
	if _, err := SafeExtractTarGz(srcTar, t.TempDir(), 2, 10, ModeSource); err == nil {
		t.Fatal("expected tar size cap error")
	}
	if _, err := SafeExtractTarGz(srcTar, t.TempDir(), 1024, 0, ModeSource); err != nil {
		t.Fatalf("unexpected error with default maxFiles: %v", err)
	}
	twoTar := filepath.Join(tmp, "two.tar.gz")
	createTestTarGz(t, twoTar, []struct {
		name     string
		body     string
		typeflag byte
		linkname string
	}{
		{name: "a.html", body: "111", typeflag: tar.TypeReg},
		{name: "b.html", body: "222", typeflag: tar.TypeReg},
	})
	if _, err := SafeExtractTarGz(twoTar, t.TempDir(), 1024, 1, ModeStatic); err == nil {
		t.Fatal("expected tar maxFiles error")
	}
	if _, err := SafeExtractTarGz(twoTar, t.TempDir(), 3, 10, ModeStatic); err == nil {
		t.Fatal("expected tar cumulative size cap error")
	}

	// Corrupt gzip & missing tar.gz
	corrupt := filepath.Join(tmp, "corrupt.tar.gz")
	_ = os.WriteFile(corrupt, []byte("not-gzip"), 0o644)
	if _, err := SafeExtractTarGz(corrupt, t.TempDir(), 1024, 10, ModeStatic); err == nil {
		t.Fatal("expected corrupt gzip error")
	}
	if _, err := SafeExtractTarGz(filepath.Join(tmp, "nope.tar.gz"), t.TempDir(), 1024, 10, ModeStatic); err == nil {
		t.Fatal("expected missing tar.gz error")
	}
	// Corrupt tar inside valid gzip
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	_, _ = gw.Write([]byte("not-a-valid-tar-header"))
	_ = gw.Close()
	badTarStream := filepath.Join(tmp, "badtar.tar.gz")
	_ = os.WriteFile(badTarStream, gzBuf.Bytes(), 0o644)
	if _, err := SafeExtractTarGz(badTarStream, t.TempDir(), 1024, 10, ModeStatic); err == nil {
		t.Fatal("expected corrupt tar stream error")
	}
}

func TestSafeWriteFilesAndStripTopFolderBranches(t *testing.T) {
	dir := t.TempDir()
	if _, err := SafeWriteFiles(dir, nil, 1024, 0, ModeStatic); err == nil {
		t.Fatal("expected empty files error")
	}
	if _, err := SafeWriteFiles(dir, []FilePayload{{Path: "a.html"}, {Path: "b.html"}}, 1024, 1, ModeStatic); err == nil {
		t.Fatal("expected maxFiles error")
	}
	if _, err := SafeWriteFiles(dir, []FilePayload{{Path: "../bad.html", Content: []byte("x")}}, 1024, 10, ModeStatic); err == nil {
		t.Fatal("expected traversal error")
	}
	if _, err := SafeWriteFiles(dir, []FilePayload{{Path: "a.html", Content: []byte("123456")}}, 4, 10, ModeStatic); err == nil {
		t.Fatal("expected size limit error")
	}

	// StripSingleTopFolder no-op when single file or missing dir
	emptyDir := t.TempDir()
	if err := StripSingleTopFolder(emptyDir); err != nil {
		t.Fatalf("empty StripSingleTopFolder err: %v", err)
	}
	_ = os.WriteFile(filepath.Join(emptyDir, "index.html"), []byte("hi"), 0o644)
	if err := StripSingleTopFolder(emptyDir); err != nil {
		t.Fatalf("single file StripSingleTopFolder err: %v", err)
	}
	if err := StripSingleTopFolder(filepath.Join(dir, "does-not-exist")); err == nil {
		t.Fatal("expected missing dir error")
	}
}
