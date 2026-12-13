package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

func executeMigrationStep(ctx context.Context, bundles agentv1connect.BundleServiceClient, reports agentv1connect.AgentReportServiceClient, cfg *config.AgentConfig, pulled *agentv1.AgentTask, p controllerTaskParams, logs *taskLogUploader) error {
	id := pulled.TaskId
	step := task.StepName(p.Migration.Step)
	if pulled.Type == agentv1.AgentTaskType_AGENT_TASK_TYPE_CADDY_SYNC {
		if err := executeTaskStep(ctx, reports, logs, id, task.StepCaddySync, func() error {
			root, err := localServiceRoot(cfg.RepoDir, pulled, nil)
			if err != nil {
				return err
			}
			if err := checkServiceFiles(ctx, bundles, pulled, root); err != nil {
				return err
			}
			upload := func(line string) error { return uploadTaskLog(ctx, logs, line) }
			if step == task.StepCaddyReload {
				return removeServiceCaddyFile(ctx, cfg, pulled.ServiceDir, upload)
			}
			return syncServiceCaddyFile(ctx, cfg, pulled.ServiceDir, root, upload)
		}); err != nil {
			return failTask(ctx, reports, id, err)
		}
		return finishAgentServiceOperation(ctx, reports, cfg, id, p.CaddyReloadDir, logs)
	}
	var r *restoreRun
	render := task.StepRender
	if step == task.StepInit {
		render = task.StepInit
	}
	if err := executeTaskStep(ctx, reports, logs, id, render, func() error {
		var err error
		r, err = inspectMigration(ctx, bundles, reports, cfg, pulled, p, logs)
		return err
	}); err != nil {
		return failTask(ctx, reports, id, err)
	}
	if step == task.StepComposeDown || step == task.StepComposeUp {
		if err := executeTaskStep(ctx, reports, logs, id, step, func() error {
			if step == task.StepComposeDown {
				running, err := composeProjectRunning(ctx, r.Root, r.After)
				if err != nil {
					return err
				}
				if running != p.Migration.Source.WasRunning {
					return errors.New("source running state changed since preflight")
				}
				if err := runComposeDown(ctx, r.Root, r.After, func(line string) error { return uploadTaskLog(ctx, logs, line) }); err != nil {
					return err
				}
				digest, err := r.migrationDigest(ctx)
				if err != nil {
					return err
				}
				evidence := p.Migration.Source
				evidence.Digest = digest
				return r.reportMigration(ctx, step, evidence)
			}
			if err := verifyServiceFiles(r.Root, r.Selected); err != nil {
				return err
			}
			if err := r.exclusive(ctx, ""); err != nil {
				return err
			}
			cmd := exec.CommandContext(ctx, "docker", buildComposeArgs(r.After, "up", "-d", "--wait", "--wait-timeout", "300")...)
			cmd.Dir = r.Root
			if err := runCommandWithPTYLiveLogs(cmd, func(line string) error { return uploadTaskLog(ctx, logs, line) }); err != nil {
				return fmt.Errorf("migration startup or readiness failed; partial startup and writes possible: %w", err)
			}
			return r.migrationReady(ctx)
		}); err != nil {
			return failTask(ctx, reports, id, err)
		}
		if step == task.StepComposeUp {
			reportServiceImageStatesBestEffort(ctx, reports, pulled, r.Root, false, logs)
		}
	}
	return reportTaskCompletion(ctx, reports, id, task.StatusSucceeded, "")
}

func (r *restoreRun) migrationReady(ctx context.Context) error {
	checked, err := checkServiceContainers(ctx, r.Root, r.After)
	if err != nil {
		return err
	}
	if len(checked.byService) == 0 {
		return errors.New("no running migration containers")
	}
	for service, containers := range checked.byService {
		for _, c := range containers {
			if c.State.Status != "running" || c.State.Health != nil && c.State.Health.Status != "healthy" {
				return fmt.Errorf("migration service %q is not ready", service)
			}
		}
	}
	return nil
}

func (r *restoreRun) reportMigration(ctx context.Context, step task.StepName, e backup.MigrationEvidence) error {
	return reportTaskStepStateWithTimeout(ctx, r.reports, &agentv1.ReportTaskStepStateRequest{TaskId: r.ID, StepName: protoAgentTaskStepName(step), Status: protoAgentTaskStatus(task.StatusRunning), MigrationEvidence: &agentv1.MigrationEvidence{WasRunning: e.WasRunning, RepositoryId: e.RepositoryID, VolumeBytes: e.VolumeBytes, Digest: e.Digest}}, taskReportTimeout)
}

func (r *restoreRun) migrationDigest(ctx context.Context) (string, error) {
	if err := r.exclusive(ctx, ""); err != nil {
		return "", err
	}
	h := sha256.New()
	targets := slices.Clone(r.Targets)
	slices.SortFunc(targets, func(a, b *restoreTarget) int { return strings.Compare(a.Name, b.Name) })
	for _, t := range targets {
		if !t.IsVolume() {
			continue
		}
		out, err := t.volumeOp(ctx, "digest")
		if err != nil {
			return "", err
		}
		sum, _, _ := strings.Cut(out, " ")
		if len(sum) != 64 || !snapshotID.MatchString(sum) {
			return "", errors.New("invalid volume digest")
		}
		fmt.Fprintf(h, "%q:%q:%s\n", t.Name, t.Volume.CreatedAt, sum)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func checkMigrationDirectory(root string, files []*agentv1.ServiceManifestFile) error {
	if len(files) > 0 {
		if err := verifyServiceFiles(root, files); err != nil {
			return err
		}
	}
	if _, err := os.Lstat(root + ".bak"); !errors.Is(err, os.ErrNotExist) {
		return errors.New("existing migration bundle backup; inspect the target manually")
	}
	if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root && d.IsDir() {
			return nil
		}
		for _, file := range files {
			target := filepath.Join(root, file.Path)
			if d.IsDir() && pathInside(path, target) || path == target && d.Type().IsRegular() {
				return nil
			}
		}
		return fmt.Errorf("unmanaged migration target entry %q would be replaced", path)
	})
}

func inspectMigration(ctx context.Context, bundles agentv1connect.BundleServiceClient, reports agentv1connect.AgentReportServiceClient, cfg *config.AgentConfig, pulled *agentv1.AgentTask, p controllerTaskParams, logs *taskLogUploader) (*restoreRun, error) {
	m := p.Migration
	source := p.SourceNodeID == pulled.NodeId
	step := task.StepName(m.Step)
	root, rel, err := resolveRepoRelativePath(cfg.RepoDir, pulled.ServiceDir, "service_dir")
	if err != nil {
		return nil, err
	}
	if err := repo.CheckNoSymlinks(cfg.RepoDir, rel); err != nil {
		return nil, err
	}
	rc := &backup.RestoreConfig{Items: m.Items, Plan: &backup.RestorePlan{Action: backup.ActionMigration, Mode: backup.ModeDataOnly}}
	for _, item := range m.Items {
		if !restoreName.MatchString(item.Name) {
			return nil, fmt.Errorf("invalid migration restore item name %q", item.Name)
		}
		rc.Plan.Includes = append(rc.Plan.Includes, item.Include...)
	}
	r := &restoreRun{restoreJournal: &restoreJournal{ID: pulled.TaskId, Service: pulled.ServiceName, Root: root, Config: rc}, logs: logs, reports: reports}
	manifest, err := bundles.GetServiceManifest(ctx, &agentv1.GetServiceManifestRequest{TaskId: r.ID, ExecutionId: taskExecutionID(ctx), ServiceDir: rel})
	if err != nil {
		return nil, err
	}
	if manifest.RepoRevision != pulled.RepoRevision || manifest.RelativeRoot != rel {
		return nil, errors.New("migration manifest mismatch")
	}
	r.Selected = manifest.Files
	dir := root
	var stage string
	if !source && !m.VerifyReady {
		if m.TargetDigest != "" {
			r.Previous = r.Selected
		} else if m.PreviousRevision != "" {
			prev, err := bundles.GetServiceManifest(ctx, &agentv1.GetServiceManifestRequest{TaskId: r.ID, ExecutionId: taskExecutionID(ctx), ServiceDir: rel, RestorePrevious: true})
			if err != nil {
				return nil, err
			}
			if prev.RepoRevision != m.PreviousRevision || prev.RelativeRoot != rel {
				return nil, errors.New("previous migration configuration mismatch")
			}
			r.Previous = prev.Files
		}
		if err := checkMigrationDirectory(root, r.Previous); err != nil {
			return nil, err
		}
		if len(r.Previous) > 0 {
			r.Before, _, err = loadComposeCommandConfig(root)
			if err != nil {
				return nil, err
			}
		}
		if err := os.MkdirAll(filepath.Dir(root), 0750); err != nil {
			return nil, err
		}
		stage, err = os.MkdirTemp(filepath.Dir(root), ".migration-*")
		if err != nil {
			return nil, err
		}
		defer func() { _ = os.RemoveAll(stage) }()
		staged := *cfg
		staged.RepoDir = stage
		bundle, err := downloadServiceBundle(ctx, bundles, &staged, r.ID, "", func() error { return nil })
		if err != nil {
			return nil, err
		}
		if bundle.RelativeRoot != rel {
			return nil, errors.New("migration bundle directory mismatch")
		}
		dir = bundle.RootPath
	}
	if err := verifyServiceFiles(dir, r.Selected); err != nil {
		return nil, err
	}
	r.After, _, err = loadComposeCommandConfig(dir)
	if err != nil {
		return nil, err
	}
	if step == task.StepInit || step == task.StepRender {
		if err := checkComposeVersion(ctx, dir); err != nil {
			return nil, err
		}
	}
	if err := r.planPaths(dir); err != nil {
		return nil, err
	}
	if err := r.inspectCompose(ctx, dir); err != nil {
		return nil, err
	}
	if p.CaddyReloadDir != "" {
		caddy, _, err := resolveRepoRelativePath(cfg.RepoDir, p.CaddyReloadDir, "caddy service_dir")
		if err != nil {
			return nil, err
		}
		if err = repo.CheckNoSymlinks(cfg.RepoDir, p.CaddyReloadDir); err != nil {
			return nil, err
		}
		if _, err = loadCaddyInfraMeta(caddy); err != nil {
			return nil, err
		}
		service, err := loadServiceCaddyMeta(dir)
		if err != nil {
			return nil, err
		}
		path, err := resolveServiceCaddySourcePath(dir, service.Source)
		if err != nil {
			return nil, err
		}
		if _, err := os.Stat(path); err != nil {
			return nil, err
		}
	}
	if m.VerifyReady {
		for _, t := range r.Targets {
			if err := t.inspectVolume(ctx, false); err != nil {
				return nil, err
			}
		}
		if err := r.exclusive(ctx, r.After.ProjectName); err != nil {
			return nil, err
		}
		return r, r.migrationReady(ctx)
	}
	preflight := (step == task.StepInit || step == task.StepRender) && !m.Resume
	var evidence backup.MigrationEvidence
	if preflight && len(m.Items) > 0 {
		payload, err := getServiceTaskRuntime(ctx, bundles, pulled)
		if err != nil {
			return nil, err
		}
		runtime, err := parseBackupRuntimeConfig(payload)
		if err != nil {
			return nil, err
		}
		if len(runtime.Items) != len(m.Items) || runtime.Rustic.NodeID != pulled.NodeId || runtime.Rustic.ServiceDir == rel {
			return nil, errors.New("invalid migration storage provider or items")
		}
		rc.Rustic = runtime.Rustic
		r.RusticRoot, err = checkTaskServiceFiles(ctx, bundles, reports, cfg.RepoDir, &agentv1.AgentTask{TaskId: r.ID, RepoRevision: p.RusticRevision}, rc.Rustic.ServiceDir)
		if err != nil {
			return nil, err
		}
		if pathInside(root, r.RusticRoot) || pathInside(r.RusticRoot, root) {
			return nil, errors.New("migration and Rustic directories overlap")
		}
		r.Provider, _, err = loadComposeCommandConfig(r.RusticRoot)
		if err != nil {
			return nil, err
		}
		if r.Provider.ProjectName == r.After.ProjectName || r.Provider.ProjectName == r.Before.ProjectName {
			return nil, errors.New("migration would overlap Rustic")
		}
		evidence.RepositoryID, err = r.migrationRepository(ctx)
		if err != nil {
			return nil, err
		}
		if !source && m.Source.RepositoryID != evidence.RepositoryID {
			return nil, errors.New("source and target Rustic repositories differ")
		}
	}
	allow := ""
	if source && (step == task.StepInit || step == task.StepComposeDown) {
		allow = r.After.ProjectName
	}
	if err := r.exclusive(ctx, allow); err != nil {
		return nil, err
	}
	if allow != "" {
		evidence.WasRunning, err = composeProjectRunning(ctx, dir, r.After)
		if err != nil {
			return nil, err
		}
		if evidence.WasRunning {
			if _, err := checkServiceContainers(ctx, dir, r.After); err != nil {
				return nil, err
			}
		}
	}
	evidence.VolumeBytes = map[string]uint64{}
	disks := restoreSpace{}
	for _, t := range r.Targets {
		if !t.IsVolume() {
			return nil, fmt.Errorf("migration requires a plain local named volume: %q", t.Name)
		}
		if err := t.inspectVolume(ctx, !source && preflight); err != nil {
			return nil, err
		}
		dev, free, err := t.probeVolume(ctx, "probe")
		if err != nil {
			return nil, err
		}
		if source && preflight {
			size, err := t.volumeOp(ctx, "size")
			if err != nil {
				return nil, err
			}
			n, err := strconv.ParseUint(strings.TrimSpace(size), 10, 64)
			if err != nil || n == 0 {
				return nil, fmt.Errorf("invalid migration size for %q", t.Name)
			}
			evidence.VolumeBytes[t.Name] = n
		}
		if !source && m.TargetDigest == "" {
			if _, err := t.volumeOp(ctx, "empty"); err != nil {
				return nil, fmt.Errorf("migration requires an empty target volume %q: %w", t.Name, err)
			}
			if preflight {
				n := m.Source.VolumeBytes[t.Name]
				if n == 0 {
					return nil, fmt.Errorf("missing source size for %q", t.Name)
				}
				if err := disks.reserve(t.Name, dev, free, n); err != nil {
					return nil, err
				}
			}
		}
	}
	if err := r.exclusive(ctx, allow); err != nil {
		return nil, err
	}
	if step == task.StepInit {
		return r, r.reportMigration(ctx, step, evidence)
	}
	want := m.TargetDigest
	if source {
		want = m.Source.Digest
	}
	if want != "" {
		digest, err := r.migrationDigest(ctx)
		if err != nil {
			return nil, err
		}
		if digest != want {
			return nil, errors.New("migration data changed; refusing to start")
		}
	}
	if step == task.StepComposeUp && !source {
		if err := checkMigrationDirectory(root, r.Previous); err != nil {
			return nil, err
		}
		if err := replaceDirectory(root, dir, func() error {
			return reportTaskStepStateWithTimeout(ctx, reports, &agentv1.ReportTaskStepStateRequest{TaskId: r.ID, StepName: protoAgentTaskStepName(task.StepRender), Status: protoAgentTaskStatus(task.StatusRunning), BeforeInstall: true}, taskReportTimeout)
		}); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func (r *restoreRun) migrationRepository(ctx context.Context) (string, error) {
	raw, err := r.rustic(ctx, nil, "cat", "config")
	if err != nil {
		return "", err
	}
	var config struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &config) != nil || len(config.ID) != 64 || !snapshotID.MatchString(config.ID) {
		return "", errors.New("cannot verify Rustic repository identity")
	}
	return config.ID, nil
}
