package repo

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizeBundleExtraPathRejectsEscapingPaths(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", ".", "../secret", `/abs/secret`, `..\secret`} {
		if _, err := normalizeBundleExtraPath(name); err == nil {
			t.Fatalf("expected %q to be rejected", name)
		}
	}
}

func TestNormalizeBundleExtraPathCleansSafePath(t *testing.T) {
	t.Parallel()

	got, err := normalizeBundleExtraPath("./demo/../demo/.composia-backup.json")
	if err != nil {
		t.Fatalf("normalize safe path: %v", err)
	}
	if got != "demo/.composia-backup.json" {
		t.Fatalf("unexpected normalized path %q", got)
	}
}

func TestStreamServiceBundleWithExtras(t *testing.T) {
	t.Parallel()

	repoDir := t.TempDir()
	gitRun(t, repoDir, "init")
	serviceDir := filepath.Join(repoDir, "app")
	if err := os.MkdirAll(serviceDir, 0o750); err != nil {
		t.Fatalf("create service dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(serviceDir, "compose.yaml"), []byte("services: {}\n"), 0o600); err != nil {
		t.Fatalf("write compose file: %v", err)
	}
	gitRun(t, repoDir, "add", ".")
	gitRun(t, repoDir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", "service")
	revision, err := CurrentRevision(repoDir)
	if err != nil {
		t.Fatalf("current revision: %v", err)
	}

	var bundle bytes.Buffer
	if err := StreamServiceBundleWithExtras(context.Background(), repoDir, revision, "app", map[string]string{"app/.composia-extra.json": `{"ok":true}`}, &bundle); err != nil {
		t.Fatalf("stream bundle: %v", err)
	}
	files := readGzipTarFiles(t, bundle.Bytes())
	if got := files["app/compose.yaml"]; got != "services: {}\n" {
		t.Fatalf("compose.yaml = %q", got)
	}
	if got := files["app/.composia-extra.json"]; got != `{"ok":true}` {
		t.Fatalf("extra file = %q", got)
	}
}

func TestStreamServiceBundleWithExtrasRejectsUnsafeExtraPath(t *testing.T) {
	t.Parallel()

	repoDir := t.TempDir()
	gitRun(t, repoDir, "init")
	if err := os.MkdirAll(filepath.Join(repoDir, "app"), 0o750); err != nil {
		t.Fatalf("create service dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "app", "compose.yaml"), []byte("services: {}\n"), 0o600); err != nil {
		t.Fatalf("write compose file: %v", err)
	}
	gitRun(t, repoDir, "add", ".")
	gitRun(t, repoDir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", "service")
	revision, err := CurrentRevision(repoDir)
	if err != nil {
		t.Fatalf("current revision: %v", err)
	}

	var bundle bytes.Buffer
	if err := StreamServiceBundleWithExtras(context.Background(), repoDir, revision, "app", map[string]string{"../secret": "nope"}, &bundle); err == nil {
		t.Fatalf("expected unsafe extra path error")
	}
}

func TestStreamServiceBundleWithExtrasReplacesEncryptedFile(t *testing.T) {
	t.Parallel()

	repoDir := t.TempDir()
	gitRun(t, repoDir, "init")
	if err := os.MkdirAll(filepath.Join(repoDir, "app"), 0o750); err != nil {
		t.Fatalf("create service dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "app", ".env.enc"), []byte("ciphertext"), 0o600); err != nil {
		t.Fatalf("write encrypted file: %v", err)
	}
	gitRun(t, repoDir, "add", ".")
	gitRun(t, repoDir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", "service")
	revision, err := CurrentRevision(repoDir)
	if err != nil {
		t.Fatalf("current revision: %v", err)
	}

	var bundle bytes.Buffer
	if err := StreamServiceBundleWithExtras(context.Background(), repoDir, revision, "app", map[string]string{"app/.env": "plaintext"}, &bundle); err != nil {
		t.Fatalf("stream bundle: %v", err)
	}
	files := readGzipTarFiles(t, bundle.Bytes())
	if files["app/.env"] != "plaintext" {
		t.Fatalf("runtime file = %q", files["app/.env"])
	}
	if _, exists := files["app/.env.enc"]; exists {
		t.Fatal("encrypted file remained in runtime bundle")
	}
	manifest, err := ServiceManifest(t.Context(), repoDir, revision, "app", map[string]string{"app/.env": "plaintext"})
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest) != 1 || manifest[0].Path != ".env" || manifest[0].Mode != 0o600 || manifest[0].SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte("plaintext"))) {
		t.Fatalf("manifest does not describe the deployed plaintext: %+v", manifest)
	}
	if _, err := ServiceManifest(t.Context(), repoDir, "missing-revision", "app", nil); err == nil {
		t.Fatal("expected invalid revision to fail")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ServiceManifest(ctx, repoDir, revision, "app", nil); err == nil {
		t.Fatal("expected cancelled manifest to fail")
	}
}

func readGzipTarFiles(t *testing.T, data []byte) map[string]string {
	t.Helper()

	gzipReader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("open gzip reader: %v", err)
	}
	defer func() {
		if err := gzipReader.Close(); err != nil {
			t.Fatalf("close gzip reader: %v", err)
		}
	}()

	files := map[string]string{}
	tarReader := tar.NewReader(gzipReader)
	for {
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("read tar entry: %v", err)
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		body, err := io.ReadAll(tarReader)
		if err != nil {
			t.Fatalf("read tar file %q: %v", header.Name, err)
		}
		files[header.Name] = string(body)
	}
	return files
}

func TestServiceFingerprint(t *testing.T) {
	a := ServiceManifestFile{Path: "README.md", SHA256: "a", Mode: 0o644}
	b := ServiceManifestFile{Path: ".env", SHA256: "b", Mode: 0o600}
	fingerprint := ServiceFingerprint([]ServiceManifestFile{a, b})
	if fingerprint != ServiceFingerprint([]ServiceManifestFile{b, a}) {
		t.Fatal("order changed fingerprint")
	}
	for _, change := range []ServiceManifestFile{{"file", a.SHA256, a.Mode}, {a.Path, "other", a.Mode}, {a.Path, a.SHA256, 0o755}} {
		if fingerprint == ServiceFingerprint([]ServiceManifestFile{change, b}) {
			t.Fatal("manifest change was ignored")
		}
	}
}
