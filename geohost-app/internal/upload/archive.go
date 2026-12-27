// Package upload handles safe extraction and persistence of user-submitted
// static sites and dynamic app source bundles across all upload methods:
// .zip, .tar.gz/.tgz, browser folder uploads, and inline code deploys.
package upload

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const DefaultMaxFiles = 5000

// ExtractMode governs which file types are allowed during extraction.
type ExtractMode string

const (
	// ModeStatic strictly permits only safe static web assets.
	ModeStatic ExtractMode = "static"
	// ModeSource permits source code and config files needed to build static
	// frameworks or run containerized dynamic apps. Executables/binaries are
	// still blocked.
	ModeSource ExtractMode = "source"
)

// allowedSourceExtensions extends static assets with safe text/source files
// needed for Node.js, Python, Go, Rust, and static-site builds.
var allowedSourceExtensions = map[string]bool{
	".html": true, ".htm": true, ".css": true, ".scss": true, ".sass": true, ".less": true,
	".js": true, ".mjs": true, ".cjs": true, ".jsx": true, ".ts": true, ".tsx": true,
	".vue": true, ".svelte": true, ".astro": true, ".mdx": true,
	".json": true, ".jsonc": true, ".yaml": true, ".yml": true, ".toml": true, ".xml": true, ".ini": true, ".cfg": true,
	".py": true, ".go": true, ".mod": true, ".sum": true, ".rb": true, ".php": true,
	".sql": true, ".graphql": true, ".gql": true, ".proto": true, ".prisma": true,
	".sh": true, ".env": false, // explicitly reject .env secrets in archives
	".txt": true, ".md": true, ".csv": true, ".lock": true,
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".svg": true, ".webp": true, ".ico": true, ".avif": true,
	".woff": true, ".woff2": true, ".ttf": true, ".eot": true, ".otf": true,
	".map": true, ".wasm": true,
}

// allowedExtensionlessFiles permits standard project manifests with no extension.
var allowedExtensionlessFiles = map[string]bool{
	"dockerfile": true,
	"procfile":   true,
	"makefile":   true,
	"gemfile":    true,
	"license":    true,
	"readme":     true,
	"caddyfile":  true,
	"_redirects": true,
	"_headers":   true,
	".gitignore": true,
	".dockerignore": true,
	".nvmrc":     true,
	".node-version": true,
	".python-version": true,
	".browserslistrc": true,
	".editorconfig":   true,
	".env.example":    true,
	".env.template":   true,
}

// IsAllowedFile checks whether a filename is permitted under mode.
func IsAllowedFile(name string, mode ExtractMode) bool {
	base := strings.ToLower(filepath.Base(name))
	if mode == ModeStatic {
		if base == "_redirects" || base == "_headers" {
			return true
		}
		ext := strings.ToLower(filepath.Ext(base))
		return allowedExtensions[ext]
	}

	// Reject dotfiles that commonly leak secrets or execute hooks
	if base == ".env" || strings.HasPrefix(base, ".env.") && base != ".env.example" && base != ".env.template" {
		return false
	}
	if strings.Contains(strings.ToLower(filepath.ToSlash(name)), "/.git/") ||
		strings.HasPrefix(strings.ToLower(filepath.ToSlash(name)), ".git/") {
		return false
	}

	ext := strings.ToLower(filepath.Ext(base))
	if ext == "" || strings.HasPrefix(base, ".") {
		if allowedExtensionlessFiles[base] {
			return true
		}
		if ext == "" {
			return false
		}
	}
	allowed, ok := allowedSourceExtensions[ext]
	return ok && allowed
}

// SafePath validates that relPath is a clean relative path strictly inside destDirAbs.
func SafePath(destDirAbs, rawName string) (string, error) {
	// Normalize Windows backslashes so cross-platform archives cannot smuggle traversal.
	normalized := strings.ReplaceAll(rawName, "\\", "/")
	if strings.ContainsRune(normalized, 0) {
		return "", fmt.Errorf("archive entry %q contains null byte", rawName)
	}
	if strings.HasPrefix(normalized, "/") {
		return "", fmt.Errorf("archive entry %q is an absolute path", rawName)
	}
	cleanRel := filepath.Clean(filepath.FromSlash(normalized))
	if cleanRel == "." || cleanRel == "" {
		return "", fmt.Errorf("invalid empty entry path %q", rawName)
	}
	if strings.HasPrefix(cleanRel, "..") || filepath.IsAbs(cleanRel) || strings.Contains(cleanRel, ":"+string(os.PathSeparator)) {
		return "", fmt.Errorf("archive entry %q attempts path traversal", rawName)
	}
	// Reject Windows drive letters like C:foo
	if len(cleanRel) >= 2 && cleanRel[1] == ':' {
		return "", fmt.Errorf("archive entry %q attempts drive-relative path", rawName)
	}

	destPath := filepath.Join(destDirAbs, cleanRel)
	prefix := destDirAbs + string(os.PathSeparator)
	if !strings.HasPrefix(destPath, prefix) {
		return "", fmt.Errorf("archive entry %q resolves outside destination", rawName)
	}
	return destPath, nil
}

// SafeExtractZipWithMode extracts a .zip archive using mode and file count caps.
func SafeExtractZipWithMode(zipPath, destDir string, maxTotalBytes int64, maxFiles int, mode ExtractMode) (*ExtractResult, error) {
	if maxFiles <= 0 {
		maxFiles = DefaultMaxFiles
	}
	destDirAbs, err := filepath.Abs(destDir)
	if err != nil {
		return nil, fmt.Errorf("resolving destination dir: %w", err)
	}

	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, fmt.Errorf("opening zip: %w", err)
	}
	defer r.Close()

	result := &ExtractResult{}
	for _, f := range r.File {
		// Reject symlinks, devices, FIFOs, etc.
		m := f.Mode()
		if m&os.ModeSymlink != 0 || (!m.IsRegular() && !m.IsDir() && m.Type() != 0) {
			return nil, fmt.Errorf("archive entry %q is not a regular file, rejected", f.Name)
		}
		if f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/") {
			continue
		}
		if result.FilesExtracted >= maxFiles {
			return nil, fmt.Errorf("archive exceeds maximum file count (%d)", maxFiles)
		}
		if mode == ModeStatic {
			if !IsAllowedFile(f.Name, mode) {
				return nil, fmt.Errorf("archive entry %q has disallowed extension %q", f.Name, filepath.Ext(f.Name))
			}
		} else {
			if !IsAllowedFile(f.Name, mode) {
				continue // skip disallowed junk/env files in source repos or reject binaries?
			}
		}

		destPath, err := SafePath(destDirAbs, f.Name)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
			return nil, fmt.Errorf("creating directory for %q: %w", f.Name, err)
		}
		if err := extractOneFile(f, destPath, maxTotalBytes, result); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// SafeExtractTarGz extracts a .tar.gz / .tgz archive safely with tar-slip,
// symlink, hardlink, device-node, extension allowlist, file count, and streaming
// decompression bomb defenses.
func SafeExtractTarGz(tarGzPath, destDir string, maxTotalBytes int64, maxFiles int, mode ExtractMode) (*ExtractResult, error) {
	if maxFiles <= 0 {
		maxFiles = DefaultMaxFiles
	}
	destDirAbs, err := filepath.Abs(destDir)
	if err != nil {
		return nil, fmt.Errorf("resolving destination dir: %w", err)
	}

	f, err := os.Open(tarGzPath)
	if err != nil {
		return nil, fmt.Errorf("opening tar.gz: %w", err)
	}
	defer f.Close()

	gzr, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("opening gzip stream: %w", err)
	}
	defer gzr.Close()

	// Cap total decompressed stream bytes as well to defeat sparse/metadata bombs.
	streamLimit := maxTotalBytes + 16*1024*1024
	if streamLimit < maxTotalBytes {
		streamLimit = maxTotalBytes
	}
	tr := tar.NewReader(io.LimitReader(gzr, streamLimit))
	result := &ExtractResult{}

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading tar entry: %w", err)
		}

		switch hdr.Typeflag {
		case tar.TypeDir, tar.TypeXHeader, tar.TypeXGlobalHeader, tar.TypeGNULongName, tar.TypeGNULongLink:
			continue
		case tar.TypeSymlink, tar.TypeLink:
			return nil, fmt.Errorf("archive entry %q is a link, rejected", hdr.Name)
		case tar.TypeReg, tar.TypeRegA:
			// permitted
		default:
			return nil, fmt.Errorf("archive entry %q has unsupported special file type", hdr.Name)
		}

		if result.FilesExtracted >= maxFiles {
			return nil, fmt.Errorf("archive exceeds maximum file count (%d)", maxFiles)
		}

		if !IsAllowedFile(hdr.Name, mode) {
			if mode == ModeStatic {
				return nil, fmt.Errorf("archive entry %q has disallowed file type %q", hdr.Name, filepath.Ext(hdr.Name))
			}
			continue
		}

		destPath, err := SafePath(destDirAbs, hdr.Name)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
			return nil, fmt.Errorf("creating directory for %q: %w", hdr.Name, err)
		}

		if err := writeLimitedFile(destPath, tr, maxTotalBytes, result); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// SafeExtractAuto detects .zip vs .tar.gz/.tgz and extracts safely.
func SafeExtractAuto(archivePath, origName, destDir string, maxTotalBytes int64, maxFiles int, mode ExtractMode) (*ExtractResult, error) {
	lower := strings.ToLower(origName)
	switch {
	case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz"):
		return SafeExtractTarGz(archivePath, destDir, maxTotalBytes, maxFiles, mode)
	case strings.HasSuffix(lower, ".zip"):
		return SafeExtractZipWithMode(archivePath, destDir, maxTotalBytes, maxFiles, mode)
	default:
		return nil, fmt.Errorf("unsupported archive format: use .zip, .tar.gz, or .tgz")
	}
}

// FilePayload represents a single file uploaded via folder drop or inline code editor.
type FilePayload struct {
	Path    string
	Content []byte
}

// SafeWriteFiles writes in-memory uploaded files into destDir with full path
// containment, allowlist, file count, and size cap enforcement.
func SafeWriteFiles(destDir string, files []FilePayload, maxTotalBytes int64, maxFiles int, mode ExtractMode) (*ExtractResult, error) {
	if maxFiles <= 0 {
		maxFiles = DefaultMaxFiles
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no files provided")
	}
	if len(files) > maxFiles {
		return nil, fmt.Errorf("upload exceeds maximum file count (%d)", maxFiles)
	}
	destDirAbs, err := filepath.Abs(destDir)
	if err != nil {
		return nil, fmt.Errorf("resolving destination dir: %w", err)
	}

	result := &ExtractResult{}
	for _, fp := range files {
		if !IsAllowedFile(fp.Path, mode) {
			return nil, fmt.Errorf("file %q has disallowed extension or name", fp.Path)
		}
		destPath, err := SafePath(destDirAbs, fp.Path)
		if err != nil {
			return nil, err
		}
		remaining := maxTotalBytes - result.TotalBytes
		if int64(len(fp.Content)) > remaining {
			return nil, fmt.Errorf("upload exceeds total size limit of %d bytes", maxTotalBytes)
		}
		if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
			return nil, fmt.Errorf("creating directory for %q: %w", fp.Path, err)
		}
		if err := os.WriteFile(destPath, fp.Content, 0o644); err != nil {
			return nil, fmt.Errorf("writing %q: %w", fp.Path, err)
		}
		result.TotalBytes += int64(len(fp.Content))
		result.FilesExtracted++
	}
	return result, nil
}

// StripSingleTopFolder unwraps a single wrapping folder (common in GitHub zip
// downloads and macOS Finder zips) if destDir contains only one subdirectory
// and no files at root.
func StripSingleTopFolder(destDir string) error {
	entries, err := os.ReadDir(destDir)
	if err != nil {
		return err
	}
	if len(entries) != 1 || !entries[0].IsDir() {
		return nil
	}
	subDir := filepath.Join(destDir, entries[0].Name())
	subEntries, err := os.ReadDir(subDir)
	if err != nil {
		return err
	}
	for _, se := range subEntries {
		src := filepath.Join(subDir, se.Name())
		dst := filepath.Join(destDir, se.Name())
		if err := os.Rename(src, dst); err != nil {
			return err
		}
	}
	return os.Remove(subDir)
}

func writeLimitedFile(destPath string, src io.Reader, maxTotalBytes int64, result *ExtractResult) error {
	remaining := maxTotalBytes - result.TotalBytes
	if remaining <= 0 {
		return fmt.Errorf("extraction exceeded total size limit of %d bytes", maxTotalBytes)
	}
	out, err := os.OpenFile(destPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("creating extracted file: %w", err)
	}
	defer out.Close()

	written, err := io.Copy(out, io.LimitReader(src, remaining+1))
	if err != nil {
		return fmt.Errorf("writing extracted file: %w", err)
	}
	if written > remaining {
		return fmt.Errorf("extraction exceeded total size limit of %d bytes", maxTotalBytes)
	}
	result.TotalBytes += written
	result.FilesExtracted++
	return nil
}
