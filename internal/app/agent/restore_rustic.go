package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var snapshotID = regexp.MustCompile(`^[0-9a-f]{8,64}$`)

// Machine output can contain file names and snapshot metadata; never stream it into task logs.
func (r *restoreRun) rustic(ctx context.Context, mounts []string, args ...string) ([]byte, error) {
	provider := r.Config.Rustic
	opts := buildRusticComposeRunArgs(r.Provider, provider.ComposeService, provider.Profile, append([]string{"-T", "--no-deps"}, mounts...), args...)
	cmd := exec.CommandContext(ctx, "docker", opts...) //nolint:gosec
	cmd.Dir = r.RusticRoot
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("run Rustic %s: %w", args[0], err)
	}
	return out, nil
}

type rusticSnapshot struct {
	ID        string           `json:"id"`
	Original  string           `json:"original"`
	Hostname  string           `json:"hostname"`
	Tags      []string         `json:"tags"`
	Delete    json.RawMessage  `json:"delete"`
	Snapshots []rusticSnapshot `json:"snapshots"`
}

func (r *restoreRun) snapshots(ctx context.Context, args ...string) ([]rusticSnapshot, error) {
	out, err := r.rustic(ctx, nil, append([]string{"snapshots", "--json"}, args...)...)
	if err != nil {
		return nil, err
	}
	var groups []rusticSnapshot
	if err = json.Unmarshal(out, &groups); err != nil || groups == nil {
		return nil, errors.New("invalid Rustic snapshots response")
	}
	var snapshots []rusticSnapshot
	for _, s := range groups {
		if s.Snapshots != nil {
			snapshots = append(snapshots, s.Snapshots...)
		} else {
			snapshots = append(snapshots, s)
		}
	}
	for _, s := range snapshots {
		if !snapshotID.MatchString(s.ID) || len(s.ID) != 64 {
			return nil, errors.New("missing full Rustic snapshot ID")
		}
	}
	return snapshots, nil
}

type rusticEntry struct {
	Path string  `json:"path"`
	Type string  `json:"type"`
	UID  *uint32 `json:"uid"`
	GID  *uint32 `json:"gid"`
	Mode *uint32 `json:"mode"`
	Size uint64  `json:"size"`
}

func snapshotRoot(entries []rusticEntry, root string) (string, error) {
	for _, e := range entries {
		if e.Path == root && e.Type == "dir" && e.UID != nil && e.GID != nil && e.Mode != nil {
			// Rustic stores special permission bits in Go FileMode positions.
			mode := *e.Mode & 0o7777
			if fs.FileMode(*e.Mode)&fs.ModeSetuid != 0 {
				mode |= 0o4000
			}
			if fs.FileMode(*e.Mode)&fs.ModeSetgid != 0 {
				mode |= 0o2000
			}
			if fs.FileMode(*e.Mode)&fs.ModeSticky != 0 {
				mode |= 0o1000
			}
			return fmt.Sprintf("%d %d %o", *e.UID, *e.GID, mode), nil
		}
	}
	return "", fmt.Errorf("missing volume root ownership or mode for %q", root)
}

func (r *restoreRun) list(ctx context.Context, ref string) ([]rusticEntry, error) {
	out, err := r.rustic(ctx, nil, "ls", ref, "--json", "--long")
	if err != nil {
		return nil, err
	}
	var entries []rusticEntry
	if err = json.Unmarshal(out, &entries); err != nil || len(entries) == 0 {
		return nil, errors.New("expected a nonempty Rustic long JSON listing")
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if !filepath.IsLocal(e.Path) || filepath.Clean(e.Path) != e.Path || seen[e.Path] || (e.Type != "file" && e.Type != "dir") {
			return nil, errors.New("snapshot contains an unsafe, duplicate, linked, or unsupported entry")
		}
		seen[e.Path] = true
	}
	return entries, nil
}

func snapshotSize(entries []rusticEntry, root string, dir bool) (uint64, error) {
	found := false
	var bytes uint64
	for _, e := range entries {
		if !pathInside(root, e.Path) {
			continue
		}
		if e.Path == root {
			if (e.Type == "dir") != dir {
				return 0, fmt.Errorf("snapshot type mismatch at %q", root)
			}
			found = true
		} else if !dir {
			return 0, errors.New("snapshot file has children")
		}
		if bytes > math.MaxUint64-8192 || e.Size > math.MaxUint64-8192-bytes {
			return 0, errors.New("snapshot size overflow")
		}
		bytes += (e.Size/4096 + 1) * 4096
	}
	if !found {
		return 0, fmt.Errorf("snapshot is missing %q", root)
	}
	return bytes, nil
}

func (r *restoreRun) countEntries(entries []rusticEntry, ref string) {
	if r.EntryCounts == nil {
		r.EntryCounts = map[string]int{}
	}
	if _, ok := r.EntryCounts[ref]; ok {
		return
	}
	_, root, _ := strings.Cut(ref, ":")
	n := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Path, root+"/") {
			n++
		}
	}
	r.EntryCounts[ref] = n
}

// Rustic diff returns success even for changed files. Only an all-identical summary is a match.
var sameRusticEntries = regexp.MustCompile(`^(?:Files|Dirs)\s*:\s*([0-9]+) =, 0 \+, 0 -, 0 M, 0 U$`)

func (r *restoreRun) diff(ctx context.Context, mounts []string, ref, path string, extra ...string) error {
	out, err := r.rustic(ctx, mounts, append([]string{"diff", ref, path}, extra...)...)
	if err != nil {
		return err
	}
	remaining, ok := r.EntryCounts[ref]
	if !ok {
		return errors.New("missing Rustic verification listing")
	}
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		match := sameRusticEntries.FindStringSubmatch(line)
		if match == nil {
			return errors.New("failed Rustic content verification")
		}
		n, err := strconv.Atoi(match[1])
		if err != nil || n > remaining {
			return errors.New("invalid Rustic diff count")
		}
		remaining -= n
	}
	if remaining != 0 {
		return errors.New("incomplete Rustic content verification")
	}
	return nil
}

func (r *restoreRun) stageSnapshot(ctx context.Context, mount, ref, dest string) error {
	flags := []string{"-v", mount}
	if _, err := r.rustic(ctx, flags, "restore", ref, dest); err != nil {
		return err
	}
	return r.diff(ctx, flags, ref, dest)
}

func (r *restoreRun) isSource(id string) bool {
	for _, item := range r.Config.Items {
		if strings.HasPrefix(id, item.ArtifactRef) {
			return true
		}
	}
	return false
}

func (r *restoreRun) rollbackSnapshot(ctx context.Context, t *restoreTarget) (*rusticSnapshot, error) {
	tag := "composia-rollback:" + t.Token
	snaps, err := r.snapshots(ctx, "--filter-tags", tag)
	if err != nil {
		return nil, err
	}
	if len(snaps) == 0 {
		return nil, nil //nolint:nilnil // Cleanup is idempotent when the protected snapshot has already been forgotten.
	}
	s := snaps[0]
	if len(snaps) != 1 || !slices.Contains(s.Tags, tag) || s.Hostname != r.Config.Rustic.NodeID || r.isSource(s.ID) {
		return nil, errors.New("unsafe or ambiguous rollback snapshot")
	}
	return &s, nil
}

func (r *restoreRun) protectVolume(ctx context.Context, t *restoreTarget) error {
	flags := []string{"-v", t.Name + ":/composia-original/contents:ro,nocopy"}
	tag := "composia-rollback:" + t.Token
	out, err := r.rustic(ctx, flags, "backup", "--json", "--host", r.Config.Rustic.NodeID, "--delete-never", "--tag", tag, "--as-path", "rollback", "/composia-original")
	if err != nil {
		return err
	}
	var created rusticSnapshot
	if err = json.Unmarshal(out, &created); err != nil || !snapshotID.MatchString(created.ID) {
		return errors.New("missing rollback snapshot ID")
	}
	snap, err := r.rollbackSnapshot(ctx, t)
	if err != nil {
		return err
	}
	if snap == nil || snap.ID != created.ID || string(snap.Delete) != `"Never"` {
		return errors.New("rollback snapshot protection not verified")
	}
	entries, err := r.list(ctx, snap.ID)
	if err != nil {
		return err
	}
	if _, err = snapshotSize(entries, "rollback/contents", true); err != nil {
		return err
	}
	r.countEntries(entries, snap.ID+":rollback/contents")
	if err := r.diff(ctx, flags, snap.ID+":rollback/contents", "/composia-original/contents"); err != nil {
		return err
	}
	r.Config.Plan.Progress.RollbackRefs[t.Include] = snap.ID
	return r.checkpoint(ctx, "staging")
}

// Removing delete-never rewrites the snapshot. Only forget the verified descendant, never a tag filter.
func (r *restoreRun) forgetRollback(ctx context.Context, t *restoreTarget) error {
	ref := r.Config.Plan.Progress.RollbackRefs[t.Include]
	s, err := r.rollbackSnapshot(ctx, t)
	if err != nil || s == nil {
		return err
	}
	if ref == "" {
		return fmt.Errorf("unverified rollback snapshot for %q; retain the snapshot and journal for inspection", t.Name)
	}
	if s.ID == ref && string(s.Delete) == `"Never"` {
		if _, err = r.rustic(ctx, nil, "rewrite", "--remove-delete", "--forget", ref); err != nil {
			return err
		}
		s, err = r.rollbackSnapshot(ctx, t)
		if err != nil || s == nil {
			return err
		}
	}
	if (s.Original != ref && s.ID != ref) || len(s.Delete) != 0 {
		return errors.New("rollback snapshot identity or protection changed")
	}
	if _, err = r.rustic(ctx, nil, "forget", s.ID); err != nil {
		return err
	}
	s, err = r.rollbackSnapshot(ctx, t)
	if err != nil {
		return err
	}
	if s != nil {
		return errors.New("rollback snapshot still present")
	}
	return nil
}

func (r *restoreRun) checkProtected(ctx context.Context, t *restoreTarget, ref string) error {
	s, err := r.rollbackSnapshot(ctx, t)
	if err != nil {
		return err
	}
	if s == nil || s.ID != ref || string(s.Delete) != `"Never"` {
		return fmt.Errorf("lost protected rollback snapshot for %q", t.Name)
	}
	return nil
}
