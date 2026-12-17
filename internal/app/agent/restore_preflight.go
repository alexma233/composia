package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/observation"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"github.com/google/uuid"
)

var restoreName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// Persist the original field names so interrupted restores survive the protocol upgrade.
type restoreTarget struct {
	Include   string        `json:"Include"`
	Name      string        `json:"Name"`
	Token     string        `json:"Token"`
	Owner     string        `json:"Owner"`
	Volume    restoreVolume `json:"Volume"`
	HadOld    bool          `json:"HadOld"`
	Directory bool          `json:"Directory"`
	OldRoot   string        `json:"OldRoot"`
	NewRoot   string        `json:"NewRoot"`
	reuseOld  bool
	Ref       string `json:"Ref"`
	Stage     string `json:"Stage"`
	OldDigest string `json:"OldDigest"`
	NewDigest string `json:"NewDigest"`
}

func (t *restoreTarget) IsVolume() bool { return t.Volume.Name != "" }

type restoreJournal struct {
	ID            string                         `json:"ID"`
	Service       string                         `json:"Service"`
	Root          string                         `json:"Root"`
	Work          string                         `json:"Work"`
	RusticRoot    string                         `json:"RusticRoot"`
	Config        *backup.RestoreConfig          `json:"Config"`
	Provider      composeCommandConfig           `json:"Provider"`
	Before        composeCommandConfig           `json:"Before"`
	After         composeCommandConfig           `json:"After"`
	Previous      []*agentv1.ServiceManifestFile `json:"Previous"`
	Selected      []*agentv1.ServiceManifestFile `json:"Selected"`
	ProviderFiles []*agentv1.ServiceManifestFile `json:"ProviderFiles"`
	Targets       []*restoreTarget               `json:"Targets"`
	EntryCounts   map[string]int                 `json:"EntryCounts"`
	Stopped       bool                           `json:"Stopped"`
	Starting      bool                           `json:"Starting"`
}

type restoreRun struct {
	*restoreJournal
	reports agentv1connect.AgentReportServiceClient
	logs    *taskLogUploader
}

func (run *agentExecution) prepareRestore(ctx context.Context, params *agentv1.RestoreCommand, rc *backup.RestoreConfig) (*restoreRun, error) {
	cfg, pulled := run.cfg, run.job
	bundles, reports, logs := run.bundles, run.reports, run.logs
	plan := rc.Plan
	if !restoreName.MatchString(pulled.AttemptId) || rc.Rustic.ServiceDir == params.ServiceDir || rc.Rustic.NodeID != pulled.NodeId {
		return nil, errors.New("invalid restore identity or provider")
	}
	for _, item := range rc.Items {
		if !restoreName.MatchString(item.Name) || !snapshotID.MatchString(item.ArtifactRef) {
			return nil, errors.New("invalid restore item name or snapshot ID")
		}
	}
	root, rel, err := resolveRepoRelativePath(cfg.RepoDir, params.ServiceDir, "service_dir")
	if err != nil {
		return nil, err
	}
	if err := repo.CheckNoSymlinks(cfg.RepoDir, rel); err != nil {
		return nil, err
	}
	work := filepath.Join(filepath.Dir(root), ".composia-restore-"+pulled.AttemptId)
	r := &restoreRun{restoreJournal: &restoreJournal{Root: root, Work: work, ID: pulled.AttemptId, Service: pulled.ServiceName, Config: rc}, reports: reports, logs: logs}
	if plan.Action == backup.ActionImport {
		r.Root, r.RusticRoot, err = run.checkBackupFiles(ctx, params.ServiceDir, params.RusticRevision, rc.Rustic.ServiceDir)
		if err != nil {
			return nil, err
		}
		return r, preflightPostgres(ctx, r.Root, r.RusticRoot, rc)
	}
	manifest := func(dir, revision string, previous bool) ([]*agentv1.ServiceManifestFile, error) {
		m, err := bundles.GetServiceManifest(ctx, &agentv1.GetServiceManifestRequest{AttemptId: r.ID, ExecutionId: taskExecutionID(ctx), ServiceDir: dir, RestorePrevious: previous})
		if err != nil {
			return nil, err
		}
		if revision == "" || m.RepoRevision != revision || m.RelativeRoot != dir {
			return nil, errors.New("restore manifest differs from pinned revision or directory")
		}
		return m.Files, nil
	}
	check := func(path, dir string, files []*agentv1.ServiceManifestFile) error {
		err := verifyServiceFiles(path, files)
		_, reportErr := reports.ReportServiceConsistencyCheck(ctx, &agentv1.ReportServiceConsistencyCheckRequest{AttemptId: r.ID, ExecutionId: taskExecutionID(ctx), ServiceDir: dir, Files: consistencyOutcome(err), Compose: &agentv1.ServiceConsistencyOutcome{Status: observation.ConsistencyUnknown}})
		return errors.Join(err, reportErr)
	}
	fresh := plan.Action == backup.ActionApply || plan.Action == backup.ActionMigration
	if fresh && plan.PreviousRevision != "" {
		r.Previous, err = manifest(rel, plan.PreviousRevision, true)
		if err != nil {
			return nil, err
		}
		if err := check(root, rel, r.Previous); err != nil {
			return nil, err
		}
	}
	dir := rc.Rustic.ServiceDir
	r.RusticRoot, _, err = resolveRepoRelativePath(cfg.RepoDir, dir, "rustic_dir")
	if err != nil {
		return nil, err
	}
	if pathInside(root, r.RusticRoot) || pathInside(r.RusticRoot, root) {
		return nil, errors.New("restore and Rustic directories overlap")
	}
	if err := repo.CheckNoSymlinks(cfg.RepoDir, dir); err != nil {
		return nil, err
	}
	r.ProviderFiles, err = manifest(dir, params.RusticRevision, false)
	if err != nil {
		return nil, err
	}
	if err := check(r.RusticRoot, dir, r.ProviderFiles); err != nil {
		return nil, err
	}
	r.Provider, _, err = loadComposeCommandConfig(r.RusticRoot)
	if err != nil {
		return nil, err
	}
	if plan.Action == backup.ActionMigration {
		if params.MigrationRepositoryId == "" {
			return nil, errors.New("migration requires a verified provider")
		}
		if id, err := r.migrationRepository(ctx); err != nil || id != params.MigrationRepositoryId {
			return nil, errors.New("migration restore repository changed")
		}
		if err := checkMigrationDirectory(root, r.Previous); err != nil {
			return nil, err
		}
	}
	r.Selected, err = manifest(rel, pulled.RepoRevision, false)
	if err != nil {
		return nil, err
	}
	if !fresh {
		if plan.Action != backup.ActionConfirm && plan.Action != backup.ActionRollback {
			return nil, errors.New("unsupported restore decision")
		}
		if plan.Progress.Phase == backup.PhaseCleaning {
			if entries, err := os.ReadDir(r.Work); errors.Is(err, os.ErrNotExist) || err == nil && len(entries) == 0 {
				if plan.Action == backup.ActionConfirm {
					return r, verifyServiceFiles(root, r.Selected)
				}
				if plan.PreviousRevision != "" {
					r.Previous, err = manifest(rel, plan.PreviousRevision, true)
					if err != nil {
						return nil, err
					}
					return r, verifyServiceFiles(root, r.Previous)
				}
				return r, nil
			}
		}
		if err := r.load(); err != nil {
			return nil, err
		}
		if plan.Progress.Phase == backup.PhaseCleaning && plan.Action == backup.ActionRollback && plan.PreviousRevision != "" {
			return r, verifyServiceFiles(root, r.Previous)
		}
		if plan.Progress.Phase == backup.PhaseSwitched || plan.Progress.Phase == backup.PhaseCleaning && plan.Action == backup.ActionConfirm {
			if err := verifyServiceFiles(root, r.Selected); err != nil {
				return nil, err
			}
		}
		return r, nil
	}
	if plan.Progress.Sequence != 0 || len(plan.Includes) == 0 {
		return nil, errors.New("invalid initial restore plan")
	}
	if strings.Contains(work, ":") {
		return nil, errors.New("invalid restore mount path")
	}
	if err := os.MkdirAll(filepath.Dir(root), 0o750); err != nil {
		return nil, err
	}
	if err := os.Mkdir(work, 0o700); err != nil {
		return nil, err
	}
	if err = r.preflight(ctx, cfg, bundles, rel); err != nil {
		_ = os.RemoveAll(work)
		return nil, err
	}
	return r, nil
}

func (r *restoreRun) load() error {
	if err := repo.CheckNoSymlinks(r.Work, "journal"); err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(r.Work, "journal"))
	if err != nil {
		return err
	}
	var j restoreJournal
	if err := json.Unmarshal(data, &j); err != nil {
		return err
	}
	if j.ID != r.ID || j.Service != r.Service || j.Work != r.Work || j.Root != r.Root || j.RusticRoot != r.RusticRoot || j.Config == nil || j.Config.Plan == nil || !slices.Equal(j.Config.Plan.Includes, r.Config.Plan.Includes) {
		return errors.New("restore journal does not match task")
	}
	r.Targets, r.Before, r.After, r.Previous, r.Stopped = j.Targets, j.Before, j.After, j.Previous, j.Stopped
	r.EntryCounts = j.EntryCounts
	r.Starting = false
	return nil
}

func restoreCompose(root string) (composeCommandConfig, error) {
	compose, meta, err := loadComposeCommandConfig(root)
	if meta.IsConfigInfra() {
		return composeCommandConfig{}, nil
	}
	return compose, err
}

func (r *restoreRun) preflight(ctx context.Context, cfg *config.AgentConfig, bundles agentv1connect.BundleServiceClient, rel string) error {
	plan := r.Config.Plan
	selectedRoot := r.Root
	switch plan.Mode {
	case backup.ModeBackupConfig:
		staged := *cfg
		staged.RepoDir = filepath.Join(r.Work, "bundle")
		result, err := downloadServiceBundle(ctx, bundles, &staged, r.ID, "", func() error { return nil })
		if err != nil {
			return err
		}
		if result.RelativeRoot != rel {
			return errors.New("unexpected restore bundle directory")
		}
		selectedRoot = result.RootPath
	case backup.ModeDataOnly:
		if plan.PreviousRevision == "" {
			return errors.New("data-only restore requires applied configuration")
		}
	default:
		return errors.New("invalid restore mode")
	}
	if err := verifyServiceFiles(selectedRoot, r.Selected); err != nil {
		return err
	}
	var err error
	r.After, err = restoreCompose(selectedRoot)
	if err != nil {
		return err
	}
	if r.After.ProjectName != "" && r.After.ProjectName == r.Provider.ProjectName {
		return errors.New("restore project overlaps Rustic")
	}
	if plan.PreviousRevision != "" {
		r.Before, err = restoreCompose(r.Root)
		if err != nil {
			return err
		}
		if r.Before.ProjectName != "" && r.Before.ProjectName == r.Provider.ProjectName {
			return errors.New("target project overlaps Rustic")
		}
	}
	if plan.PreviousRevision == "" {
		if _, err := os.Lstat(filepath.Join(r.Root, ".env")); !errors.Is(err, os.ErrNotExist) {
			return errors.New("new restore target already has a local .env")
		}
	}
	if err := r.planPaths(selectedRoot); err != nil {
		return err
	}
	if err := r.inspectCompose(ctx, selectedRoot); err != nil {
		return err
	}
	if err := r.checkSnapshots(ctx); err != nil {
		return err
	}
	if plan.Action == backup.ActionMigration {
		return r.exclusive(ctx, "")
	}
	if err := r.exclusive(ctx, r.Before.ProjectName); err != nil {
		return err
	}
	if r.Before.ProjectName != "" {
		plan.Progress.WasRunning, err = composeProjectRunning(ctx, r.Root, r.Before)
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *restoreRun) inspectCompose(ctx context.Context, dir string) error {
	if r.After.ProjectName == "" {
		return nil
	}
	cmd := exec.CommandContext(ctx, "docker", buildComposeArgs(r.After, "config", "--format", "json")...) //nolint:gosec
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("resolve restore compose: %w", err)
	}
	var cfg struct {
		Services map[string]composeConfigService `json:"services"`
		Volumes  map[string]struct {
			Name       string            `json:"name"`
			Driver     string            `json:"driver"`
			DriverOpts map[string]string `json:"driver_opts"`
		} `json:"volumes"`
	}
	if json.Unmarshal(out, &cfg) != nil || len(cfg.Services) == 0 {
		return errors.New("invalid restore compose configuration")
	}
	if r.Config.Plan.Action == backup.ActionMigration {
		// A whole-directory deploy cannot preserve writable service-relative data.
		for name, service := range cfg.Services {
			for _, mount := range service.Volumes {
				if mount.Type != "bind" || mount.ReadOnly {
					continue
				}
				source := mount.Source
				if !filepath.IsAbs(source) {
					source = filepath.Join(dir, source)
				}
				if pathInside(dir, source) || pathInside(r.Root, source) {
					return fmt.Errorf("migration cannot preserve writable bind mount %q for %q inside the service directory", mount.Source, name)
				}
			}
		}
	}
	for _, t := range r.Targets {
		if t.IsVolume() {
			found := false
			for _, service := range cfg.Services {
				for _, mount := range service.Volumes {
					v := cfg.Volumes[mount.Source]
					if mount.Type == "volume" && v.Name == t.Name && (v.Driver == "" || v.Driver == "local") && len(v.DriverOpts) == 0 {
						found = true
					}
				}
			}
			if !found {
				return fmt.Errorf("no compatible Compose mapping for volume %q", t.Name)
			}
		}
	}
	return nil
}

func (r *restoreRun) planPaths(selectedRoot string) error {
	p := r.Config.Plan
	p.Progress.Targets = map[string]string{}
	p.Progress.RollbackRefs = map[string]string{}
	mounts, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return fmt.Errorf("inspect restore mounts: %w", err)
	}
	for line := range strings.SplitSeq(string(mounts), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 4 && pathInside(r.Root, strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(fields[4])) {
			return errors.New("nested mount in restore service directory")
		}
	}
	managed := map[string]*restoreTarget{}
	for _, file := range r.Previous {
		managed[file.Path] = &restoreTarget{Name: file.Path, HadOld: true}
	}
	for _, file := range r.Selected {
		t := managed[file.Path]
		if t == nil {
			t = &restoreTarget{Name: file.Path}
			managed[file.Path] = t
		}
		t.Stage = filepath.Join(selectedRoot, file.Path)
	}
	seen := map[string]bool{}
	for _, item := range r.Config.Items {
		if (item.Strategy != backupStrategyFilesCopy && item.Strategy != backupStrategyFilesCopyAfterStop) || len(item.Include) == 0 || seen[item.Name] {
			return fmt.Errorf("invalid file restore item %q", item.Name)
		}
		seen[item.Name] = true
		for _, include := range item.Include {
			kind, name, err := runtimeDataInclude(include)
			if err != nil {
				return err
			}
			if !slices.Contains(p.Includes, include) || p.Progress.Targets[include] != "" {
				return errors.New("restore plan does not match selected items")
			}
			p.Progress.Targets[include] = "pending"
			t := &restoreTarget{Include: include, Name: name, Token: uuid.NewString(), Owner: uuid.NewString()}
			if kind == repo.DataIncludeKindDockerVolume {
				if !restoreName.MatchString(name) || name != include {
					return fmt.Errorf("invalid volume %q", include)
				}
				t.Volume.Name = name
				t.Directory = true
			} else {
				if name == "." || !filepath.IsLocal(name) || strings.Contains(name, ":") {
					return fmt.Errorf("invalid restore path %q", include)
				}
				for m := range managed {
					if pathInside(m, name) || pathInside(name, m) {
						return fmt.Errorf("restore path %q overlaps managed configuration %q", name, m)
					}
				}
				if name == ".env" {
					return errors.New("restore would introduce unmanaged .env")
				}
				if _, err = os.Lstat(r.Root); err == nil {
					if _, err = resolveIncludeServicePath(r.Root, name); err != nil {
						return err
					}
				} else if !os.IsNotExist(err) {
					return err
				}
				info, err := os.Lstat(filepath.Join(r.Root, name))
				if err == nil {
					if !info.IsDir() && !info.Mode().IsRegular() {
						return fmt.Errorf("invalid restore target %q", name)
					}
					t.HadOld, t.Directory = true, info.IsDir()
					if err := filepath.WalkDir(filepath.Join(r.Root, name), func(path string, d os.DirEntry, err error) error {
						if err != nil {
							return err
						}
						if d.IsDir() {
							return nil
						}
						info, err := d.Info()
						if err != nil {
							return err
						}
						stat, ok := info.Sys().(*syscall.Stat_t)
						if !ok || !info.Mode().IsRegular() || stat.Nlink != 1 {
							return fmt.Errorf("linked or unsupported restore target entry %q", path)
						}
						return nil
					}); err != nil {
						return err
					}
				} else if !os.IsNotExist(err) || p.PreviousRevision != "" {
					return fmt.Errorf("restore target %q must exist: %w", name, err)
				}
				t.Stage = filepath.Join(r.Work, "data", item.Name, sanitizeStagePath(name))
			}
			for _, prior := range r.Targets {
				if prior.IsVolume() == t.IsVolume() && (pathInside(prior.Name, name) || pathInside(name, prior.Name) || t.Stage != "" && prior.Stage == t.Stage) {
					return fmt.Errorf("overlapping restore target or mount %q", include)
				}
			}
			r.Targets = append(r.Targets, t)
		}
	}
	if len(p.Progress.Targets) != len(p.Includes) {
		return errors.New("restore plan has unselected targets")
	}
	if p.Mode == backup.ModeBackupConfig {
		for _, t := range managed {
			if err := repo.CheckNoSymlinks(filepath.Dir(r.Root), filepath.Join(filepath.Base(r.Root), t.Name)); err != nil {
				return err
			}
			if !t.HadOld {
				if _, err = os.Lstat(filepath.Join(r.Root, t.Name)); !os.IsNotExist(err) {
					return fmt.Errorf("managed path %q conflicts with existing local data", t.Name)
				}
			}
			r.Targets = append(r.Targets, t)
		}
	}
	return nil
}

func (r *restoreRun) checkSnapshots(ctx context.Context) error {
	disks := restoreSpace{}
	var fs syscall.Statfs_t
	var stat syscall.Stat_t
	if err := syscall.Statfs(r.Work, &fs); err != nil {
		return err
	}
	if fs.Bsize <= 0 || fs.Bavail > ^uint64(0)/uint64(fs.Bsize) {
		return errors.New("invalid restore filesystem capacity")
	}
	if err := syscall.Stat(r.Work, &stat); err != nil {
		return err
	}
	for _, item := range r.Config.Items {
		snaps, err := r.snapshots(ctx, item.ArtifactRef)
		if err != nil {
			return err
		}
		if len(snaps) != 1 || !strings.HasPrefix(snaps[0].ID, item.ArtifactRef) || snaps[0].Hostname != r.Config.Plan.SourceNodeID || !slices.Contains(snaps[0].Tags, "composia-data:"+item.Name) || !slices.Contains(snaps[0].Tags, "composia-service:"+r.Service) {
			return fmt.Errorf("snapshot does not match restore source %q", item.Name)
		}
		entries, err := r.list(ctx, snaps[0].ID)
		if err != nil {
			return err
		}
		paths := map[string]bool{}
		for _, t := range r.Targets {
			if !t.IsVolume() && slices.Contains(item.Include, t.Include) {
				paths[sanitizeStagePath(t.Name)] = true
			}
		}
		for _, entry := range entries {
			if rel, ok := strings.CutPrefix(entry.Path, item.Name+"/paths/"); ok {
				first, _, _ := strings.Cut(rel, "/")
				if !paths[first] {
					return fmt.Errorf("unexpected service data in snapshot %q", item.Name)
				}
			}
		}
		for _, t := range r.Targets {
			if t.Include == "" || !slices.Contains(item.Include, t.Include) {
				continue
			}
			dev, free := stat.Dev, fs.Bavail*uint64(fs.Bsize)
			root := filepath.Join(item.Name, "paths", sanitizeStagePath(t.Name))
			t.Ref = snaps[0].ID + ":" + item.Name + "/paths"
			if t.IsVolume() {
				root = filepath.Join(item.Name, "volumes", t.Name)
				t.Ref = snaps[0].ID + ":" + root
				if err := t.inspectVolume(ctx, true); err != nil {
					return err
				}
				if r.Config.Plan.Action == backup.ActionMigration {
					if _, err = t.volumeOp(ctx, "empty"); err != nil {
						return fmt.Errorf("migration requires an empty target volume %q: %w", t.Name, err)
					}
				} else if t.HadOld {
					r.Config.Plan.Progress.ExistingVolumes = append(r.Config.Plan.Progress.ExistingVolumes, t.Include)
				} else if _, err = t.volumeOp(ctx, "empty"); err != nil {
					return err
				}
				if !t.HadOld || r.Config.Plan.Action == backup.ActionMigration {
					t.NewRoot, err = snapshotRoot(entries, root)
					if err != nil {
						return err
					}
				}
				dev, free, err = t.probeVolume(ctx, "probe")
				if err != nil {
					return err
				}
			} else if !t.HadOld {
				for _, entry := range entries {
					if entry.Path == root {
						t.Directory = entry.Type == "dir"
					}
				}
			}
			r.countEntries(entries, t.Ref)
			n, err := snapshotSize(entries, root, t.Directory)
			if err != nil {
				return err
			}
			if err := disks.reserve(t.Name, dev, free, n); err != nil {
				return err
			}
		}
	}
	return nil
}

type restoreSpace map[uint64]struct{ free, need uint64 }

func (disks restoreSpace) reserve(name string, dev, free, n uint64) error {
	d, ok := disks[dev]
	if !ok || d.free > free {
		d.free = free
	}
	if d.need > d.free || n > d.free-d.need {
		return fmt.Errorf("insufficient space staging %q", name)
	}
	d.need += n
	disks[dev] = d
	return nil
}

func (t *restoreTarget) probeVolume(ctx context.Context, op string) (uint64, uint64, error) {
	out, err := t.volumeOp(ctx, op)
	if err != nil {
		return 0, 0, err
	}
	var dev, free uint64
	var uid, gid, mode uint32
	if _, err = fmt.Sscanf(strings.Join(strings.Fields(out), " "), "%d %d %d %d %o", &dev, &free, &uid, &gid, &mode); err != nil || mode > 0o7777 || free > math.MaxUint64/1024 {
		return 0, 0, errors.New("invalid volume capacity or root metadata")
	}
	if t.NewRoot != "" && op == "probe" {
		t.OldRoot = fmt.Sprintf("%d %d %o", uid, gid, mode)
	}
	return dev, free * 1024, nil
}

func (r *restoreRun) preflightRollback(ctx context.Context, automatic bool) error {
	disks := restoreSpace{}
	for _, t := range r.Targets {
		if !t.IsVolume() {
			if err := r.revertPath(t, false, false); err != nil {
				return err
			}
			continue
		}
		dev, free, err := t.probeVolume(ctx, "probe-rollback")
		if err != nil {
			return err
		}
		state := r.Config.Plan.Progress.Targets[t.Include]
		if !t.HadOld || state == backup.TargetStaged || state == backup.PhaseRecovered {
			continue
		}
		ref := r.Config.Plan.Progress.RollbackRefs[t.Include]
		if err := r.checkProtected(ctx, t, ref); err != nil {
			return err
		}
		local, err := t.volumeOp(ctx, "local-old")
		if err != nil {
			return err
		}
		t.reuseOld = false
		switch local {
		case "available\n":
			if err := r.verifyOldVolume(ctx, t, ref); err == nil {
				t.reuseOld = true
				continue
			} else if automatic {
				return err
			}
		case "absent\n":
		default:
			return errors.New("unknown previous volume generation")
		}
		entries, err := r.list(ctx, ref)
		if err != nil {
			return err
		}
		n, err := snapshotSize(entries, "rollback/contents", true)
		if err != nil {
			return err
		}
		if err := disks.reserve(t.Name, dev, free, n); err != nil {
			return err
		}
	}
	return nil
}
