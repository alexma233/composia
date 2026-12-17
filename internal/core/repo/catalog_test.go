package repo

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
)

func TestCatalogSeparatesDraftsAndTracksExternalGit(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	file := filepath.Join(root, "project", MetaFileName)
	writeFile(t, file, "name: api\nnodes: [old, main]\n")
	writeFile(t, filepath.Join(root, "unrelated", MetaFileName), "bad: [\n")
	gitRun(t, root, "init")
	available := map[string]struct{}{"main": {}, "old": {}}
	if list, err := DiscoverServices(root, available); err != nil || len(list) != 0 {
		t.Fatalf("unborn repository exposed drafts: %v, %v", list, err)
	}
	commitServices(t, root)
	original, err := CatalogAt(t.Context(), root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, file, "name: renamed\nnodes: [main]\n")
	writeFile(t, filepath.Join(root, "staged", MetaFileName), "name: api\nnodes: [main]\n")
	gitRun(t, root, "add", ".")
	service, err := FindService(root, available, "api")
	if err != nil || service.Commit != original.Commit() || service.MetaPath != file || !slices.Equal(service.TargetNodes, []string{"old", "main"}) {
		t.Fatalf("staged edits changed saved discovery: %+v, %v", service, err)
	}
	if _, err := FindService(root, available, "renamed"); err == nil {
		t.Fatal("worktree name leaked into saved catalog")
	}
	commitServices(t, root)
	available = map[string]struct{}{"main": {}}
	moved, err := FindService(root, available, "api")
	if err != nil || moved.Commit == original.Commit() || filepath.Base(moved.Directory) != "staged" {
		t.Fatalf("external commit not visible: %+v, %v", moved, err)
	}
	if _, err := original.Find("api", available); err == nil {
		t.Fatal("cached snapshot skipped current node validation")
	}
	historical, err := original.Historical("project")
	if err != nil || historical.Name != "api" || !slices.Contains(historical.TargetNodes, "old") {
		t.Fatalf("retired peer invalidated pinned service: %+v, %v", historical, err)
	}
	if _, err := original.Historical("staged"); err == nil {
		t.Fatal("missing historical directory fell back to HEAD")
	}
}

func TestCatalogManifestReuseAndIsolation(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "app[1]", MetaFileName), "name: demo\nnodes: [main]\n")
	writeFile(t, filepath.Join(root, "app[1]", "sub", "a.env.enc"), "binary\x00payload\n")
	writeFile(t, filepath.Join(root, "app1", MetaFileName), "name: foreign\nnodes: [main]\n")
	commitServices(t, root)
	c, err := CatalogAt(t.Context(), root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	var decryptions atomic.Int32
	secrets := func() ([32]byte, func([]byte) (string, error), error) {
		return [32]byte{1}, func(body []byte) (string, error) {
			if string(body) != "binary\x00payload\n" {
				return "", errors.New("encrypted Git blob was truncated")
			}
			decryptions.Add(1)
			return "TOKEN=secret", nil
		}, nil
	}
	var readers sync.WaitGroup
	for range 8 {
		readers.Go(func() {
			v, err := c.Render(t.Context(), "app[1]", secrets)
			if err != nil || v.Name != "demo" || v.Definition.Meta.Nodes[0] != "main" || len(v.Manifest) != 2 || v.Manifest[1].Path != "sub/a.env" || v.Manifest[1].Mode != 0o600 {
				t.Errorf("unexpected snapshot: %+v, %v", v, err)
				return
			}
			v.Manifest[1].Path = "changed"
			v.Definition.Meta.Nodes[0] = "changed"
		})
	}
	readers.Wait()
	if decryptions.Load() != 1 {
		t.Fatalf("decrypted %d times for identical manifest reads", decryptions.Load())
	}
	v, err := c.Render(t.Context(), "app[1]", secrets)
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	if err := v.StreamBundle(t.Context(), secrets, &archive); err != nil {
		t.Fatal(err)
	}
	files := readGzipTarFiles(t, archive.Bytes())
	if len(files) != 2 || files["app[1]/sub/a.env"] != "TOKEN=secret" || decryptions.Load() != 2 {
		t.Fatal("bundle did not rematerialize exactly the authorized service")
	}
	archive.Reset()
	changed := func() ([32]byte, func([]byte) (string, error), error) {
		return [32]byte{2}, func([]byte) (string, error) { return "different", nil }, nil
	}
	if err := v.StreamBundle(t.Context(), changed, &archive); !errors.Is(err, ErrVersionMismatch) || archive.Len() != 0 {
		t.Fatalf("pinned bundle leaked bytes after a secret change: %v", err)
	}
}

func TestCatalogCandidateMatchesCommittedMetadataAndMode(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	metaPath := filepath.Join(root, "backend", MetaFileName)
	writeFile(t, metaPath, "name: app\nnodes: [source]\n")
	if err := os.Chmod(metaPath, 0o700); err != nil { //nolint:gosec // The executable bit is the input under test.
		t.Fatal(err)
	}
	commitServices(t, root)
	c, err := CatalogAt(t.Context(), root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	nodes := map[string]struct{}{"source": {}, "target": {}}
	candidate, err := c.Candidate(t.Context(), "backend", []string{"target"}, nodes, nil)
	if err != nil || !slices.Equal(candidate.Definition.TargetNodes, []string{"target"}) || candidate.Manifest[0].Mode&0o100 == 0 {
		t.Fatalf("candidate lost the final topology or mode: %+v, %v", candidate, err)
	}
	var bundle bytes.Buffer
	if err := candidate.StreamBundle(t.Context(), nil, &bundle); err != nil {
		t.Fatal(err)
	}
	if readGzipTarFiles(t, bundle.Bytes())["backend/"+MetaFileName] != candidate.Metadata {
		t.Fatal("candidate bundle metadata differs from the commit payload")
	}
	writeFile(t, metaPath, candidate.Metadata)
	commitServices(t, root)
	current := func() ServiceRevision {
		t.Helper()
		latest, err := CatalogAt(t.Context(), root, "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		v, err := latest.Desired(t.Context(), "app", nodes, nil)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if installed := current(); installed.Fingerprint != candidate.Fingerprint || installed.Commit == candidate.Commit {
		t.Fatal("committed installation does not match candidate")
	}
	if err := os.Chmod(metaPath, 0o600); err != nil {
		t.Fatal(err)
	}
	commitServices(t, root)
	if current().Fingerprint == candidate.Fingerprint {
		t.Fatal("mode-only Git edit did not invalidate the version")
	}
}
