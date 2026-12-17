package repo

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
)

// Each caller owns the definition and manifest. Installation uses the immutable snapshot, not these copies.
type ServiceRevision struct {
	Commit      string
	Directory   string
	Name        string
	Fingerprint string
	Definition  Service
	Manifest    []ServiceManifestFile
	Metadata    string
	snapshot    *renderedService
}

// SecretSource returns the digest and decryptor for one identity snapshot. Only the digest is reusable.
type SecretSource func() (identity [32]byte, decrypt func([]byte) (string, error), err error)

type renderedService struct {
	catalog     *Catalog
	dir         string
	identity    [32]byte
	override    string
	files       []ServiceManifestFile
	fingerprint string
}

func (c *Catalog) Render(ctx context.Context, dir string, secrets SecretSource) (ServiceRevision, error) {
	service, err := c.Historical(dir)
	if err != nil {
		return ServiceRevision{}, err
	}
	return c.render(ctx, service, dir, "", secrets)
}

func (c *Catalog) Desired(ctx context.Context, name string, nodes map[string]struct{}, secrets SecretSource) (ServiceRevision, error) {
	service, err := c.Find(name, nodes)
	if err != nil {
		return ServiceRevision{}, err
	}
	return c.render(ctx, service, c.byName[name][0], "", secrets)
}

// Candidate uses the same metadata bytes and mode for the proposed install and the eventual commit.
func (c *Catalog) Candidate(ctx context.Context, dir string, targets []string, nodes map[string]struct{}, secrets SecretSource) (ServiceRevision, error) {
	entry := c.entries[dir]
	if entry == nil || len(targets) == 0 {
		return ServiceRevision{}, errors.New("migration requires a service and final nodes")
	}
	meta, err := RewriteServiceTargetNodesContent(path.Join(dir, MetaFileName), entry.metadata, targets, nodes)
	if err != nil {
		return ServiceRevision{}, err
	}
	service, err := c.definition(dir, nodes, false, meta)
	if err != nil {
		return ServiceRevision{}, err
	}
	return c.render(ctx, service, dir, meta, secrets)
}

func (entry *catalogEntry) credentials(secrets SecretSource) ([32]byte, func([]byte) (string, error), error) {
	if len(entry.encrypted) == 0 {
		return [32]byte{}, nil, nil
	}
	if secrets == nil {
		return [32]byte{}, nil, errors.New("encrypted service files require a decryptor")
	}
	return secrets()
}

func (c *Catalog) render(ctx context.Context, service Service, dir, override string, secrets SecretSource) (ServiceRevision, error) {
	entry := c.entries[dir]
	identity, decrypt, err := entry.credentials(secrets)
	if err != nil {
		return ServiceRevision{}, err
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return ServiceRevision{}, err
	}
	// Migration checks alternate between the installed version and the proposed topology.
	slot := &entry.saved
	if override != "" {
		slot = &entry.candidate
	}
	snapshot := *slot
	if snapshot == nil || snapshot.identity != identity || snapshot.override != override {
		extras, err := c.runtimeFiles(ctx, entry, decrypt)
		if err != nil {
			return ServiceRevision{}, err
		}
		files, err := ServiceManifestWithMeta(ctx, c.root, c.commit, dir, extras, override)
		if err != nil {
			return ServiceRevision{}, err
		}
		if !slices.ContainsFunc(files, func(file ServiceManifestFile) bool { return file.Path == MetaFileName }) {
			return ServiceRevision{}, errors.New("service metadata missing from bundle")
		}
		snapshot = &renderedService{catalog: c, dir: dir, identity: identity, override: override, files: files, fingerprint: ServiceFingerprint(files)}
		*slot = snapshot
	}
	return ServiceRevision{
		Commit: c.commit, Directory: dir, Name: service.Name, Fingerprint: snapshot.fingerprint,
		Definition: service, Manifest: slices.Clone(snapshot.files), Metadata: override, snapshot: snapshot,
	}, nil
}

var ErrVersionMismatch = errors.New("rendered configuration no longer matches the pinned version")

// StreamBundle revalidates secrets before returning any bytes; a revision never holds plaintext.
func (v ServiceRevision) StreamBundle(ctx context.Context, secrets SecretSource, writer io.Writer) error {
	s := v.snapshot
	if s == nil || v.Commit != s.catalog.commit || v.Directory != s.dir || v.Metadata != s.override || v.Fingerprint != s.fingerprint {
		return ErrVersionMismatch
	}
	entry := s.catalog.entries[s.dir]
	if v.Name != entry.name {
		return ErrVersionMismatch
	}
	_, decrypt, err := entry.credentials(secrets)
	if err != nil {
		return err
	}
	extras, err := s.catalog.runtimeFiles(ctx, entry, decrypt)
	if err != nil {
		return err
	}
	remaining := len(extras)
	for _, file := range s.files {
		if remaining == 0 {
			break
		}
		if body, ok := extras[path.Join(s.dir, file.Path)]; ok {
			if fmt.Sprintf("%x", sha256.Sum256([]byte(body))) != file.SHA256 {
				return ErrVersionMismatch
			}
			remaining--
		}
	}
	if remaining != 0 {
		return ErrVersionMismatch
	}
	return StreamServiceBundleWithMeta(ctx, s.catalog.root, s.catalog.commit, s.dir, extras, s.override, writer)
}

func (c *Catalog) runtimeFiles(ctx context.Context, entry *catalogEntry, decrypt func([]byte) (string, error)) (map[string]string, error) {
	extras := make(map[string]string, len(entry.encrypted))
	err := c.readBlobs(ctx, entry.encrypted, func(name, content string) error {
		runtimePath := RuntimeFilePath(name)
		cleaned, err := normalizeBundleExtraPath(runtimePath)
		if err != nil || cleaned != runtimePath || !IsValidEncryptedFilePath(name) || HasEncryptedParent(name) {
			return fmt.Errorf("invalid encrypted file path %q", name)
		}
		decrypted, err := decrypt([]byte(content))
		if err != nil {
			return err
		}
		extras[runtimePath] = decrypted
		return nil
	})
	return extras, err
}
