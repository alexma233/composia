package repo

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Catalog indexes one Git commit. Worktree drafts and configured nodes are not part of this snapshot.
type Catalog struct {
	root, commit string
	dirs         []string
	entries      map[string]*catalogEntry
	byName       map[string][]string
	caddy        []string
	rustic       []string
}

type catalogEntry struct {
	name             string
	metadata         string
	encrypted        []gitBlob
	mu               sync.Mutex
	saved, candidate *renderedService
}

type gitBlob struct {
	path, oid string
}

// Only immutable Git inputs and digests may outlive a read, never credentials or decrypted files.
var recentCatalogs struct {
	sync.Mutex
	entries []*catalogSlot
}

type catalogSlot struct {
	sync.Mutex
	root, commit string
	catalog      *Catalog
}

func slotFor(root, commit string) *catalogSlot {
	recentCatalogs.Lock()
	defer recentCatalogs.Unlock()
	for i, slot := range recentCatalogs.entries {
		if slot.root == root && slot.commit == commit {
			copy(recentCatalogs.entries[1:i+1], recentCatalogs.entries[:i])
			recentCatalogs.entries[0] = slot
			return slot
		}
	}
	const limit = 8
	slot := &catalogSlot{root: root, commit: commit}
	recentCatalogs.entries = append([]*catalogSlot{slot}, recentCatalogs.entries[:min(len(recentCatalogs.entries), limit-1)]...)
	return slot
}

var errUnbornHead = errors.New("repository has no saved revision")

func CatalogAt(ctx context.Context, root, revision string) (*Catalog, error) {
	if root == "" {
		return nil, errors.New("repository directory is required")
	}
	if strings.TrimSpace(revision) == "" {
		return nil, errors.New("service revision is required")
	}
	// Resolve even a cached commit: an external checkout can change HEAD or remove a pinned object.
	resolved, err := gitOutputWithContext(ctx, root, nil, nil, "--no-replace-objects", "rev-parse", "--verify", "--quiet", "--end-of-options", revision+"^{commit}")
	if err != nil {
		var exit *exec.ExitError
		if revision == "HEAD" && errors.As(err, &exit) && exit.ExitCode() == 1 {
			return nil, errUnbornHead
		}
		return nil, err
	}
	commit := strings.TrimSpace(resolved)
	slot := slotFor(root, commit)
	slot.Lock()
	defer slot.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if slot.catalog == nil {
		c := &Catalog{root: root, commit: commit, entries: make(map[string]*catalogEntry), byName: make(map[string][]string)}
		if err := c.index(ctx); err != nil {
			return nil, err
		}
		slot.catalog = c
	}
	return slot.catalog, nil
}

func (c *Catalog) Commit() string { return c.commit }

func (c *Catalog) Directories() []string { return slices.Clone(c.dirs) }

func (c *Catalog) Name(dir string) string {
	if entry := c.entries[dir]; entry != nil {
		return entry.name
	}
	return ""
}

func (c *Catalog) index(ctx context.Context) error {
	tree, err := gitOutputWithContext(ctx, c.root, nil, nil, "--no-replace-objects", "ls-tree", "-rz", c.commit)
	if err != nil {
		return err
	}
	var metas []gitBlob
	encrypted := make(map[string][]gitBlob)
	for record := range strings.SplitSeq(tree, "\x00") {
		header, path, _ := strings.Cut(record, "\t")
		dir, relative, ok := strings.Cut(path, "/")
		if !ok || relative != MetaFileName && !IsEncryptedFilePath(relative) {
			continue
		}
		fields := strings.Fields(header)
		if len(fields) != 3 || fields[1] != "blob" {
			continue
		}
		if relative == MetaFileName {
			if fields[0] == "100644" || fields[0] == "100755" {
				metas = append(metas, gitBlob{strings.Clone(dir), strings.Clone(fields[2])})
			}
		} else {
			encrypted[dir] = append(encrypted[dir], gitBlob{strings.Clone(path), strings.Clone(fields[2])})
		}
	}
	return c.readBlobs(ctx, metas, func(dir, content string) error {
		entry := &catalogEntry{metadata: content, encrypted: encrypted[dir]}
		c.dirs = append(c.dirs, dir)
		c.entries[dir] = entry
		meta, err := decodeServiceMeta(dir+"/"+MetaFileName, content)
		if err != nil {
			// A saved invalid draft must not prevent resolving an unrelated service.
			return nil //nolint:nilerr
		}
		entry.name = meta.Name
		if meta.Name != "" {
			c.byName[meta.Name] = append(c.byName[meta.Name], dir)
		}
		if meta.Infra != nil && meta.Infra.Caddy != nil {
			c.caddy = append(c.caddy, dir)
		}
		if meta.Infra != nil && meta.Infra.Rustic != nil {
			c.rustic = append(c.rustic, dir)
		}
		return nil
	})
}

// Batch by object ID, not path: Git paths can contain newlines and the payload can be binary.
func (c *Catalog) readBlobs(ctx context.Context, blobs []gitBlob, visit func(string, string) error) error {
	if len(blobs) == 0 {
		return nil
	}
	var input strings.Builder
	for _, blob := range blobs {
		input.WriteString(blob.oid)
		input.WriteByte('\n')
	}
	output, err := gitWithInput(ctx, c.root, nil, nil, strings.NewReader(input.String()), "--no-replace-objects", "cat-file", "--batch")
	if err != nil {
		return err
	}
	for _, blob := range blobs {
		header, body, ok := strings.Cut(output, "\n")
		size, err := strconv.Atoi(strings.TrimPrefix(header, blob.oid+" blob "))
		if !ok || err != nil || size < 0 || size >= len(body) || body[size] != '\n' {
			return fmt.Errorf("cannot read Git blob %q at %s", blob.path, c.commit)
		}
		if err := visit(blob.path, body[:size]); err != nil {
			return err
		}
		output = body[size+1:]
	}
	return nil
}

func (c *Catalog) definition(dir string, nodes map[string]struct{}, historical bool, override string) (Service, error) {
	entry := c.entries[dir]
	if entry == nil {
		return Service{}, fmt.Errorf("service directory %q is not declared at %s", dir, c.commit)
	}
	path := filepath.Join(c.root, dir, MetaFileName)
	// Decode into a caller-owned graph; validation and planning may mutate nested fields.
	meta, err := decodeServiceMeta(path, cmp.Or(override, entry.metadata))
	if err != nil {
		return Service{}, err
	}
	if historical {
		nodes = make(map[string]struct{}, len(meta.Nodes))
		for _, node := range normalizedTargetNodes(meta) {
			nodes[node] = struct{}{}
		}
	}
	service, err := ServiceFromMeta(path, meta, nodes)
	if err != nil {
		return Service{}, err
	}
	service.Commit = c.commit
	return service, nil
}

func (c *Catalog) ByDirectory(dir string, nodes map[string]struct{}) (Service, error) {
	return c.definition(dir, nodes, false, "")
}

// Historical definitions may name retired peers. Admission still validates the execution node.
func (c *Catalog) Historical(dir string) (Service, error) {
	return c.definition(dir, nil, true, "")
}

func (c *Catalog) unique(label string, dirs []string, nodes map[string]struct{}) (Service, error) {
	switch len(dirs) {
	case 0:
		return Service{}, fmt.Errorf("%s is not declared", label)
	case 1:
		return c.ByDirectory(dirs[0], nodes)
	default:
		return Service{}, fmt.Errorf("%s is declared more than once: %s and %s", label, dirs[0], dirs[1])
	}
}

func (c *Catalog) Find(name string, nodes map[string]struct{}) (Service, error) {
	return c.unique(fmt.Sprintf("service %q", name), c.byName[name], nodes)
}

func (c *Catalog) Caddy(nodes map[string]struct{}) (Service, error) {
	return c.unique("caddy infra service", c.caddy, nodes)
}

func (c *Catalog) Rustic(nodes map[string]struct{}) (Service, error) {
	return c.unique("rustic infra service", c.rustic, nodes)
}

func (c *Catalog) Services(nodes map[string]struct{}) []Service {
	services := make([]Service, 0, len(c.byName))
	for _, name := range slices.Sorted(maps.Keys(c.byName)) {
		if service, err := c.Find(name, nodes); err == nil {
			services = append(services, service)
		}
	}
	return services
}

func (c *Catalog) AffectedServices(paths []string) []string {
	names := make(map[string]struct{})
	for _, path := range paths {
		dir, _, _ := strings.Cut(filepath.ToSlash(path), "/")
		if name := c.Name(dir); name != "" {
			names[name] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(names))
}
