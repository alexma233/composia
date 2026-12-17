package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/observation"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

func (r *restoreRun) save(ctx context.Context) error {
	if err := persistExecutionJSON(filepath.Join(r.Work, "journal"), r.restoreJournal); err != nil {
		return err
	}
	if rt := taskExecutionFromContext(ctx); rt != nil {
		rt.mu.Lock()
		defer rt.mu.Unlock()
		rt.state.Restore = r.restoreJournal
		return persistTaskExecution(rt.path, rt.state)
	}
	return nil
}

func (r *restoreRun) checkpoint(ctx context.Context, phase string) error {
	p := &r.Config.Plan.Progress
	p.Sequence++
	p.Phase = phase
	return r.saveAndSend(ctx)
}

func (r *restoreRun) saveAndSend(ctx context.Context) error {
	if err := r.save(ctx); err != nil {
		return err
	}
	return r.send(ctx)
}

func (r *restoreRun) send(ctx context.Context) error {
	p := r.Config.Plan.Progress
	req := &agentv1.ReportStepRequest{AttemptId: r.ID, StepName: protoAgentTaskStepName(task.StepRestore), Status: protoAgentTaskStatus(task.StatusRunning), RestoreProgress: &agentv1.RestoreProgress{Sequence: p.Sequence, Phase: p.Phase, WasRunning: p.WasRunning, Targets: p.Targets, RollbackRefs: p.RollbackRefs, ExistingVolumes: p.ExistingVolumes}}
	if err := reportTaskStepStateWithTimeout(ctx, r.reports, req, taskReportTimeout); err != nil {
		return fmt.Errorf("persist restore checkpoint %s: %w", p.Phase, err)
	}
	return nil
}

var errRestoreRecovered = errors.New("restore failed; original state recovered")

func (r *restoreRun) execute(ctx context.Context, cfg *config.AgentConfig) error {
	p := r.Config.Plan
	switch p.Action {
	case backup.ActionImport:
		return restorePostgres(ctx, cfg, r.Root, r.RusticRoot, r.ID, r.Config.Items[0], r.Config.Rustic, r.logs)
	case backup.ActionConfirm, backup.ActionRollback:
		if p.Progress.Phase == backup.PhaseCleaning {
			return r.clean(ctx)
		}
		if p.Action == backup.ActionRollback {
			if err := r.rollback(ctx, false); err != nil {
				return err
			}
		}
		if err := r.checkpoint(ctx, backup.PhaseCleaning); err != nil {
			return err
		}
		return r.clean(ctx)
	}
	if err := r.checkpoint(ctx, backup.PhaseStaging); err != nil {
		return errors.Join(err, os.RemoveAll(r.Work))
	}
	if err := r.stage(ctx); err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		if cleanupErr := r.abortStage(cleanupCtx); cleanupErr != nil {
			return errors.Join(err, cleanupErr)
		}
		return fmt.Errorf("%w: %w", errRestoreRecovered, err)
	}
	if err := r.checkpoint(ctx, backup.PhaseCutover); err != nil {
		// The server may have committed the journal but lost the response. Never discard an ambiguous phase.
		if retryErr := r.saveAndSend(ctx); retryErr != nil {
			return fmt.Errorf("cutover authorization uncertain; project stopped and staging retained: %w", errors.Join(err, retryErr))
		}
	}
	if err := r.switchAll(ctx); err != nil {
		if p.Action == backup.ActionMigration {
			return fmt.Errorf("migration target stopped; cutover incomplete, artifacts retained: %w", err)
		}
		if recovery := r.rollback(ctx, true); recovery != nil {
			return errors.Join(err, fmt.Errorf("cutover uncertain; keep stopped and inspect retained data: %w", recovery))
		}
		return fmt.Errorf("%w: %w", errRestoreRecovered, err)
	}
	if err := r.checkpoint(ctx, backup.PhaseSwitched); err != nil {
		return fmt.Errorf("switched checkpoint uncertain; keep stopped: %w", err)
	}
	if p.Action == backup.ActionMigration {
		digest, err := r.migrationDigest(ctx)
		if err != nil {
			return err
		}
		if err := r.reportMigration(ctx, task.StepRestore, backup.MigrationEvidence{Digest: digest}); err != nil {
			return err
		}
		return r.clean(ctx)
	}
	if r.Before.ProjectName == "" && r.After.ProjectName != "" {
		r.reportRuntime(ctx, observation.ServiceRuntimeStopped)
	}
	return r.resume(ctx, false)
}

func (r *restoreRun) reportRuntime(ctx context.Context, status string) {
	_ = reportServiceStatus(ctx, r.reports, &config.AgentConfig{NodeID: r.Config.Rustic.NodeID}, r.Service, status)
}

func (r *restoreRun) stop(ctx context.Context, compose composeCommandConfig) error {
	if compose.ProjectName != "" {
		if err := r.exclusive(ctx, compose.ProjectName); err != nil {
			return err
		}
		r.Stopped = true
		if err := r.save(ctx); err != nil && !r.Starting {
			return err
		}
		if err := runComposeDown(ctx, r.Root, compose, func(line string) error { return uploadTaskLog(ctx, r.logs, line) }); err != nil {
			r.reportRuntime(ctx, observation.ServiceRuntimeError)
			return err
		}
		r.reportRuntime(ctx, observation.ServiceRuntimeStopped)
	}
	return r.exclusive(ctx, "")
}

func (r *restoreRun) resume(ctx context.Context, previous bool) error {
	if !r.Config.Plan.Progress.WasRunning || !r.Stopped {
		return nil
	}
	compose, files := r.After, r.Selected
	if previous {
		compose, files = r.Before, r.Previous
	}
	if compose.ProjectName == "" {
		return nil
	}
	if err := verifyServiceFiles(r.Root, files); err != nil {
		return err
	}
	r.Starting = true
	if err := r.save(ctx); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "docker", buildComposeArgs(compose, "up", "-d", "--wait")...) //nolint:gosec
	cmd.Dir = r.Root
	if err := cmd.Run(); err != nil {
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		if stopErr := r.stop(stopCtx, compose); stopErr != nil {
			r.reportRuntime(stopCtx, observation.ServiceRuntimeError)
			return fmt.Errorf("restore startup failed; partial startup or writes possible, stop uncertain: %w", errors.Join(err, stopErr))
		}
		return fmt.Errorf("restore startup failed; stopped partial project; writes may have occurred: %w", err)
	}
	r.reportRuntime(ctx, observation.ServiceRuntimeRunning)
	return nil
}

func (r *restoreRun) stage(ctx context.Context) error {
	if len(r.Previous) > 0 {
		if err := verifyServiceFiles(r.Root, r.Previous); err != nil {
			return err
		}
	}
	if r.Config.Plan.Action == backup.ActionMigration {
		if err := checkMigrationDirectory(r.Root, r.Previous); err != nil {
			return err
		}
		if err := r.exclusive(ctx, ""); err != nil {
			return err
		}
	} else if err := r.stop(ctx, r.Before); err != nil {
		return err
	}
	p := r.Config.Plan
	staged := map[string]bool{}
	for _, t := range r.Targets {
		if t.IsVolume() {
			if err := t.inspectVolume(ctx, false); err != nil {
				return err
			}
			if t.HadOld && p.Action != backup.ActionMigration {
				if err := r.protectVolume(ctx, t); err != nil {
					return err
				}
			} else if _, err := t.volumeOp(ctx, "empty"); err != nil {
				return err
			}
			if err := t.stageVolume(ctx, r, t.Ref); err != nil {
				return err
			}
		} else {
			if t.Include != "" && !staged[t.Ref] {
				dir := filepath.Dir(t.Stage)
				if err := os.MkdirAll(dir, 0o700); err != nil {
					return err
				}
				if err := r.stageSnapshot(ctx, dir+":/composia-stage", t.Ref, "/composia-stage"); err != nil {
					return err
				}
				staged[t.Ref] = true
			}
			var err error
			if t.Stage != "" {
				t.NewDigest, err = restoreDigest(t.Stage, t.Directory)
				if err != nil {
					return err
				}
			}
			if t.HadOld {
				t.OldDigest, err = restoreDigest(filepath.Join(r.Root, t.Name), t.Directory)
				if err != nil {
					return err
				}
			}
		}
		if t.Include != "" {
			p.Progress.Targets[t.Include] = backup.TargetStaged
			if err := r.checkpoint(ctx, backup.PhaseStaging); err != nil {
				return err
			}
		}
	}
	if len(r.Previous) > 0 {
		if err := verifyServiceFiles(r.Root, r.Previous); err != nil {
			return err
		}
	}
	return r.exclusive(ctx, "")
}

func (r *restoreRun) switchAll(ctx context.Context) error {
	p := r.Config.Plan
	for _, t := range r.Targets {
		if t.Include != "" {
			p.Progress.Targets[t.Include] = "switching"
			if err := r.checkpoint(ctx, backup.PhaseCutover); err != nil {
				return err
			}
		}
		if t.IsVolume() {
			op := "switch"
			if !t.HadOld || p.Action == backup.ActionMigration {
				op = "switch-empty"
				if err := r.exclusive(ctx, ""); err != nil {
					return err
				}
			}
			if _, err := t.volumeOp(ctx, op); err != nil {
				return err
			}
		} else if err := r.installPath(t); err != nil {
			return err
		}
		if t.Include != "" {
			p.Progress.Targets[t.Include] = backup.PhaseSwitched
			if err := r.checkpoint(ctx, backup.PhaseCutover); err != nil {
				return err
			}
		}
	}
	if p.Action == backup.ActionMigration {
		// Only the old manifest can prove ownership of a now-empty parent directory.
		for _, t := range r.Targets {
			if t.IsVolume() || t.Stage != "" {
				continue
			}
			for dir := filepath.Dir(t.Name); dir != "."; dir = filepath.Dir(dir) {
				if err := syscall.Rmdir(filepath.Join(r.Root, dir)); err != nil && !errors.Is(err, syscall.ENOENT) && !errors.Is(err, syscall.ENOTEMPTY) {
					return err
				}
			}
		}
	}
	if err := verifyServiceFiles(r.Root, r.Selected); err != nil {
		return err
	}
	for _, t := range r.Targets {
		if t.IsVolume() {
			if _, err := t.volumeOp(ctx, "clean"); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *restoreRun) abortStage(ctx context.Context) error {
	if err := r.exclusive(ctx, ""); err != nil {
		return fmt.Errorf("restore staging interrupted; service state uncertain: %w", err)
	}
	for _, t := range r.Targets {
		if t.IsVolume() {
			if _, err := t.volumeOp(ctx, "clean"); err != nil {
				return err
			}
		}
	}
	return errors.Join(r.resume(ctx, true), r.clean(ctx))
}

func (r *restoreRun) clean(ctx context.Context) error {
	if err := repo.CheckNoSymlinks(filepath.Dir(r.Work), filepath.Base(r.Work)); err != nil {
		return err
	}
	for _, t := range r.Targets {
		if t.IsVolume() && t.HadOld && r.Config.Plan.Action != backup.ActionMigration {
			if err := r.forgetRollback(ctx, t); err != nil {
				return err
			}
		}
	}
	entries, err := os.ReadDir(r.Work)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	// A cleaning retry still needs the journal until all other material is gone.
	for _, entry := range entries {
		if entry.Name() != "journal" {
			if err := os.RemoveAll(filepath.Join(r.Work, entry.Name())); err != nil {
				return err
			}
		}
	}
	if err := os.Remove(filepath.Join(r.Work, "journal")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Remove(r.Work)
}

// Automatic recovery is limited to known, byte-identical states before the first startup attempt.
func (r *restoreRun) rollback(ctx context.Context, automatic bool) error {
	p := r.Config.Plan
	if p.Progress.Phase == backup.PhaseRecovered {
		return r.resume(ctx, true)
	}
	if automatic {
		if r.Starting || p.Progress.Phase != backup.PhaseCutover {
			return errors.New("writes possible after startup")
		}
		if err := r.saveAndSend(ctx); err != nil {
			return err
		}
	}
	if err := r.preflightRollback(ctx, automatic); err != nil {
		return err
	}
	if !automatic && p.Progress.Phase == backup.PhaseSwitched {
		if err := r.stop(ctx, r.After); err != nil {
			return err
		}
	}
	if err := r.exclusive(ctx, ""); err != nil {
		return err
	}
	for _, t := range r.Targets {
		if t.IsVolume() {
			if err := t.inspectVolume(ctx, false); err != nil {
				return err
			}
			if automatic && p.Progress.Targets[t.Include] != backup.TargetStaged && p.Progress.Targets[t.Include] != backup.PhaseRecovered {
				// A complete generation can be proven even if the final per-volume ACK was lost.
				if err := r.diff(ctx, []string{"-v", t.Name + ":/composia-volume:ro,nocopy"}, t.Ref, "/composia-volume", "--glob", "!.composia-"+t.Token); err != nil {
					return fmt.Errorf("cannot exclude subsequent writes to volume %q: %w", t.Name, err)
				}
			}
		} else if err := r.revertPath(t, automatic, false); err != nil {
			return err
		}
	}
	if !automatic {
		if err := r.checkpoint(ctx, backup.PhaseRollingBack); err != nil {
			return err
		}
	}
	for _, t := range r.Targets {
		if t.IsVolume() && p.Progress.Targets[t.Include] != backup.PhaseRecovered && p.Progress.Targets[t.Include] != backup.TargetStaged {
			if err := r.stageRollback(ctx, t); err != nil {
				return err
			}
		}
	}
	if err := r.exclusive(ctx, ""); err != nil {
		return err
	}
	for _, t := range r.Targets {
		if t.IsVolume() {
			if p.Progress.Targets[t.Include] == backup.PhaseRecovered {
				continue
			}
			if p.Progress.Targets[t.Include] != backup.TargetStaged {
				op := "rollback-remote"
				if t.reuseOld {
					op = "rollback-old"
				}
				if _, err := t.volumeOp(ctx, op); err != nil {
					return err
				}
			}
			if _, err := t.volumeOp(ctx, "clean"); err != nil {
				return err
			}
		} else if err := r.revertPath(t, automatic, true); err != nil {
			return err
		}
		if t.Include != "" {
			p.Progress.Targets[t.Include] = backup.PhaseRecovered
			if err := r.checkpoint(ctx, p.Progress.Phase); err != nil {
				return err
			}
		}
	}
	if len(r.Previous) > 0 {
		if err := verifyServiceFiles(r.Root, r.Previous); err != nil {
			return err
		}
	}
	if err := r.checkpoint(ctx, backup.PhaseRecovered); err != nil {
		return err
	}
	if err := r.resume(ctx, true); err != nil {
		return err
	}
	if automatic {
		return r.clean(ctx)
	}
	return nil
}

func (r *restoreRun) verifyOldVolume(ctx context.Context, t *restoreTarget, ref string) error {
	return r.diff(ctx, []string{"-v", t.Name + ":/composia-volume:ro,nocopy"}, ref+":rollback/contents", "/composia-volume/.composia-"+t.Token+"/old")
}

func (r *restoreRun) stageRollback(ctx context.Context, t *restoreTarget) error {
	ref := r.Config.Plan.Progress.RollbackRefs[t.Include]
	if t.HadOld {
		if err := r.checkProtected(ctx, t, ref); err != nil {
			return err
		}
	}
	if t.reuseOld {
		return r.verifyOldVolume(ctx, t, ref)
	}
	if _, err := t.volumeOp(ctx, "rollback-stage"); err != nil {
		return err
	}
	if !t.HadOld {
		return nil
	}
	return r.stageSnapshot(ctx, t.Name+":/composia-volume:nocopy", ref+":rollback/contents", "/composia-volume/.composia-"+t.Token+"/rollback")
}

func recoverRestore(ctx context.Context, cfg *config.AgentConfig, reports agentv1connect.AgentReportServiceClient, j *restoreJournal) error {
	r := &restoreRun{restoreJournal: j, reports: reports}
	if j.ID != taskExecutionTaskID(ctx) || !pathInside(cfg.RepoDir, j.Root) || j.Work != filepath.Join(filepath.Dir(j.Root), ".composia-restore-"+j.ID) || j.Config == nil || j.Config.Plan == nil {
		return errors.New("invalid local restore journal")
	}
	if err := r.send(ctx); err != nil {
		return err
	}
	p := j.Config.Plan
	if j.Starting && p.Progress.Phase != backup.PhaseCleaning {
		compose := j.After
		files := j.Selected
		if p.Progress.Phase == backup.PhaseRecovered || p.Progress.Phase == backup.PhaseStaging {
			compose, files = j.Before, j.Previous
		}
		if err := verifyServiceFiles(j.Root, files); err != nil {
			return fmt.Errorf("startup interrupted; stop uncertain, local configuration changed: %w", err)
		}
		if err := r.stop(ctx, compose); err != nil {
			return fmt.Errorf("startup interrupted; writes possible; stop uncertain: %w", err)
		}
		return errors.New("startup interrupted; project stopped, writes possible, artifacts retained")
	}
	if err := verifyServiceFiles(r.RusticRoot, r.ProviderFiles); err != nil {
		return err
	}
	if p.Progress.Phase == backup.PhaseStaging {
		return r.abortStage(ctx)
	}
	if p.Action == backup.ActionApply && p.Progress.Phase == backup.PhaseCutover {
		return r.rollback(ctx, true)
	}
	return errors.New("outcome uncertain; artifacts retained for explicit recovery")
}

func restoreDigest(path string, dir bool) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(path, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() || name == path && info.IsDir() != dir {
			return fmt.Errorf("invalid restore entry %q", name)
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return fmt.Errorf("missing file identity for %q", name)
		}
		_, _ = fmt.Fprintf(h, "%q:%d:%d:%d:%d:%d:%d:", name[len(path):], info.Mode(), info.Size(), info.ModTime().UnixNano(), st.Uid, st.Gid, st.Ino)
		if info.IsDir() {
			return nil
		}
		f, err := os.Open(name) //nolint:gosec // The verified restore tree walk accepts only regular files.
		if err != nil {
			return err
		}
		_, err = io.Copy(h, f)
		return errors.Join(err, f.Close())
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (r *restoreRun) move(from, to string) error {
	base := filepath.Dir(r.Root)
	src, err := filepath.Rel(base, from)
	if err != nil {
		return err
	}
	dst, err := filepath.Rel(base, to)
	if err != nil {
		return err
	}
	if !filepath.IsLocal(src) || !filepath.IsLocal(dst) {
		return errors.New("unsafe restore rename")
	}
	if err := repo.CheckNoSymlinks(base, src); err != nil {
		return err
	}
	if err := repo.CheckNoSymlinks(base, dst); err != nil {
		return err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if _, err = root.Lstat(dst); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("restore destination %q is occupied", dst)
	}
	if err := root.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	if err := root.Rename(src, dst); err != nil {
		return err
	}
	for _, dir := range []string{filepath.Dir(src), filepath.Dir(dst)} {
		f, err := root.Open(dir)
		if err != nil {
			return err
		}
		if err := errors.Join(f.Sync(), f.Close()); err != nil {
			return err
		}
	}
	return nil
}

func (r *restoreRun) installPath(t *restoreTarget) error {
	live := filepath.Join(r.Root, t.Name)
	if t.HadOld {
		if err := r.move(live, filepath.Join(r.Work, "old", t.Name)); err != nil {
			return err
		}
	}
	if t.Stage != "" {
		return r.move(t.Stage, live)
	}
	return nil
}

func (r *restoreRun) revertPath(t *restoreTarget, automatic, apply bool) error {
	live, old := filepath.Join(r.Root, t.Name), filepath.Join(r.Work, "old", t.Name)
	if err := repo.CheckNoSymlinks(filepath.Dir(r.Root), filepath.Join(filepath.Base(r.Root), t.Name)); err != nil {
		return err
	}
	exists := func(name string) (bool, error) {
		if name == "" {
			return false, nil
		}
		_, err := os.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return err == nil, err
	}
	haveOld, err := exists(old)
	if err != nil {
		return err
	}
	haveNew, err := exists(t.Stage)
	if err != nil {
		return err
	}
	haveLive, err := exists(live)
	if err != nil {
		return err
	}
	if t.HadOld {
		source := old
		if !haveOld {
			source = live
		}
		if got, err := restoreDigest(source, t.Directory); err != nil || got != t.OldDigest {
			return fmt.Errorf("original %q unavailable or modified", t.Name)
		}
		if !haveOld {
			return nil
		}
	}
	if haveLive {
		if haveNew || t.Stage == "" {
			return fmt.Errorf("unexpected data at %q", t.Name)
		}
		if automatic {
			if got, err := restoreDigest(live, t.Directory); err != nil || got != t.NewDigest {
				return fmt.Errorf("possible subsequent writes to %q", t.Name)
			}
		}
		if apply {
			if err := r.move(live, t.Stage); err != nil {
				return err
			}
		}
	} else if automatic && !haveNew && t.Stage != "" {
		return fmt.Errorf("missing switched data %q", t.Name)
	}
	if apply && haveOld {
		return r.move(old, live)
	}
	return nil
}
