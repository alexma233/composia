package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"github.com/google/uuid"
)

func (executor *controllerTaskExecutor) migrationChild(ctx context.Context, parent task.Record, p serviceTaskParams, node string, kind task.Type, step task.StepName) (task.Record, error) {
	if err := validateTaskTargetNode(ctx, executor.db, executor.cfg, node, task.TypeDeploy); err != nil {
		return task.Record{}, err
	}
	sourceRevision, sourceFingerprint := p.AppliedRevision, p.AppliedFingerprint
	revision := parent.RepoRevision
	m := *p.Migration
	p.Migration = &m
	m.Step = string(step)
	m.VerifyReady = parent.Round > 1
	m.Resume = parent.Type == task.TypeMigrateRollback
	if node == p.SourceNodeID {
		revision, p.Fingerprint = p.AppliedRevision, p.AppliedFingerprint
		m.FinalNodes = nil
	} else {
		p.RusticDir, p.RusticRevision, p.RusticFingerprint = p.TargetRusticDir, p.TargetRusticRevision, p.TargetRusticFingerprint
		p.AppliedRevision, p.AppliedFingerprint = "", ""
	}
	if kind == task.TypeRestore {
		p.Restore = &backup.RestorePlan{Mode: backup.ModeBackupConfig, Action: backup.ActionMigration, SourceRevision: sourceRevision, SourceFingerprint: sourceFingerprint, SourceNodeID: p.SourceNodeID, PreviousRevision: m.PreviousRevision, PreviousFingerprint: m.PreviousFingerprint}
		for _, item := range m.Items {
			p.Restore.Includes = append(p.Restore.Includes, item.Include...)
		}
	}
	preflight := kind == task.TypeMigrate && !m.Resume && !m.VerifyReady
	if kind != task.TypeRestore && kind != task.TypeBackup && !preflight {
		p.RusticRevision, p.RusticFingerprint, p.RusticDir = "", "", ""
	}
	encoded, err := json.Marshal(p)
	if err != nil {
		return task.Record{}, err
	}
	id := uuid.NewString()
	child, err := executor.db.CreateTaskIfNoActiveServiceInstanceTask(ctx, task.Record{TaskID: id, ParentTaskID: parent.TaskID, ServiceName: parent.ServiceName, NodeID: node, Type: kind, Source: parent.Source, RepoRevision: revision, ParamsJSON: string(encoded), LogPath: filepath.Join(executor.cfg.LogDir, "tasks", id+".log")})
	if err != nil {
		return task.Record{}, err
	}
	notifyTaskQueue(executor.taskQueue)
	if err := waitTask(ctx, executor.db, executor.taskResults, id, 6*time.Hour, time.Second); err != nil {
		return task.Record{}, fmt.Errorf("%s on %s: %w", kind, node, err)
	}
	detail, err := executor.db.GetTask(ctx, child.TaskID)
	return detail.Record, err
}

func (executor *controllerTaskExecutor) executeMigrateTask(ctx context.Context, record task.Record) error {
	return executor.runMigration(ctx, record, false)
}

func (executor *controllerTaskExecutor) executeMigrateRollbackTask(ctx context.Context, record task.Record) error {
	return executor.runMigration(ctx, record, true)
}

func (executor *controllerTaskExecutor) runMigration(ctx context.Context, record task.Record, resume bool) error {
	p, err := taskParams(record.ParamsJSON)
	if err != nil || p.Migration == nil || p.AppliedRevision == "" || p.Fingerprint == "" || p.SourceNodeID == "" || p.TargetNodeID == "" || resume && record.AttemptOfTaskID == "" {
		return executor.failControllerTask(ctx, record, task.StepFinalize, errors.New("migration has no verified plan; inspect both nodes manually"))
	}
	m := p.Migration
	service, err := repo.FindServiceAtRevision(executor.cfg.RepoDir, record.RepoRevision, p.ServiceDir, executor.availableNodeIDs)
	if err != nil {
		return executor.failControllerTask(ctx, record, task.StepFinalize, err)
	}
	retry := record.Round > 1
	if !resume {
		service.TargetNodes = m.FinalNodes
	}
	completed := map[task.StepName]bool{}
	if retry {
		attempts, err := executor.db.OperationAttempts(ctx, record.OperationID, record.Round-1)
		if err != nil {
			return executor.failControllerTask(ctx, record, task.StepFinalize, err)
		}
		for _, attempt := range attempts {
			steps, err := executor.db.ListTaskSteps(ctx, attempt.TaskID)
			if err != nil {
				return executor.failControllerTask(ctx, record, task.StepFinalize, err)
			}
			for _, s := range steps {
				if s.Status == task.StatusSucceeded {
					completed[s.StepName] = true
				}
			}
		}
		if ok, err := executor.db.VerifiedMigrationTarget(ctx, record.OperationID); err != nil {
			return executor.failControllerTask(ctx, record, task.StepFinalize, err)
		} else if !ok {
			return executor.failControllerTask(ctx, record, task.StepFinalize, errors.New("migration retry requires a verified deployment"))
		}
	}
	save := func() error {
		raw, err := json.Marshal(p)
		if err != nil {
			return err
		}
		return executor.db.UpdateTaskParamsJSON(ctx, record.TaskID, string(raw))
	}
	saveChild := func(child task.Record, step task.StepName) error {
		cp, err := taskParams(child.ParamsJSON)
		if err != nil {
			return err
		}
		switch step {
		case task.StepInit, task.StepComposeDown:
			if cp.Evidence == nil || step == task.StepComposeDown && cp.Evidence.Digest == "" {
				return errors.New("source migration evidence missing")
			}
			m.Source = *cp.Evidence
		case task.StepBackup:
			backups, err := executor.db.ListBackupsForTask(ctx, child.TaskID)
			if err != nil {
				return err
			}
			for _, name := range p.DataNames {
				found := false
				for _, b := range backups {
					if b.DataName == name && b.Status == string(task.StatusSucceeded) && b.ArtifactRef != "" && b.SourceRevision == p.AppliedRevision && b.SourceFingerprint == p.AppliedFingerprint && b.NodeID == p.SourceNodeID {
						p.RestoreItems = append(p.RestoreItems, restoreTaskItem{DataName: name, ArtifactRef: b.ArtifactRef, SourceTaskID: child.TaskID})
						found = true
						break
					}
				}
				if !found {
					return fmt.Errorf("missing pinned backup for %q", name)
				}
			}
		case task.StepRestore:
			if cp.Evidence == nil || cp.Evidence.Digest == "" || cp.Restore == nil || cp.Restore.Progress.Phase != backup.PhaseSwitched {
				return errors.New("migration restore outcome uncertain; preserve both copies")
			}
			m.TargetDigest = cp.Evidence.Digest
		default:
			return nil
		}
		return save()
	}
	run := func(step task.StepName, fn func() error) error {
		if completed[step] && step != task.StepRender && step != task.StepCloudflareTunnelSync {
			return nil
		}
		err := executor.runControllerStep(ctx, record, step, func() error {
			if _, _, err := migrationRevision(ctx, executor.cfg, p, retry); err != nil {
				return err
			}
			return fn()
		})
		if err != nil {
			if _, lookup := executor.db.GetTaskChild(ctx, record.TaskID, task.TypeDeploy); lookup == nil || retry || resume {
				source, _ := executor.db.GetServiceInstanceSnapshot(ctx, record.ServiceName, p.SourceNodeID)
				target, _ := executor.db.GetServiceInstanceSnapshot(ctx, record.ServiceName, p.TargetNodeID)
				err = fmt.Errorf("%w; source=%s (%s), target=%s (%s): startup or writes possible, preserve both sides and inspect runtime and ingress manually", err, p.SourceNodeID, source.RuntimeStatus, p.TargetNodeID, target.RuntimeStatus)
			}
			return executor.failControllerTask(ctx, record, step, err)
		}
		return nil
	}
	child := func(node string, kind task.Type, step task.StepName) error {
		return run(step, func() error {
			c, err := executor.migrationChild(ctx, record, p, node, kind, step)
			if err != nil {
				return err
			}
			return saveChild(c, step)
		})
	}
	source, target := p.SourceNodeID, p.TargetNodeID
	if !retry && !resume {
		if err := executor.validateMigration(ctx, record, p, service); err != nil {
			return executor.failControllerTask(ctx, record, task.StepInit, err)
		}
		if err := child(source, task.TypeMigrate, task.StepInit); err != nil {
			return err
		}
		if err := child(target, task.TypeMigrate, task.StepRender); err != nil {
			return err
		}
		if err := executor.validateMigration(ctx, record, p, service); err != nil {
			return executor.failControllerTask(ctx, record, task.StepComposeDown, err)
		}
		if err := child(source, task.TypeStop, task.StepComposeDown); err != nil {
			return err
		}
		if len(m.Items) > 0 {
			if err := child(source, task.TypeBackup, task.StepBackup); err != nil {
				return err
			}
			if err := child(target, task.TypeRestore, task.StepRestore); err != nil {
				return err
			}
		}
		if err := child(target, task.TypeDeploy, task.StepComposeUp); err != nil {
			return err
		}
	} else {
		if err := child(target, task.TypeMigrate, task.StepRender); err != nil {
			return err
		}
		if resume {
			if err := child(source, task.TypeRestart, task.StepComposeUp); err != nil {
				return err
			}
		}
	}
	if !resume {
		if err := verifyMigrationPublication(ctx, executor.db, executor.cfg, record, p, retry); err != nil {
			return executor.failControllerTask(ctx, record, task.StepFinalize, err)
		}
	}
	if repo.CaddyManaged(service) {
		publish := target
		if resume {
			publish = source
		}
		if err := child(publish, task.TypeCaddySync, task.StepCaddySync); err != nil {
			return err
		}
		if !resume {
			if err := child(source, task.TypeCaddySync, task.StepCaddyReload); err != nil {
				return err
			}
		}
	}
	if service.Meta.Network != nil && service.Meta.Network.DNS != nil && len(service.Meta.Network.DNS.Entries()) > 0 {
		if err := run(task.StepDNSUpdate, func() error { return executor.syncServiceDNSForService(ctx, service, record.LogPath) }); err != nil {
			return err
		}
	}
	if repo.CloudflareTunnelManaged(service) {
		if err := run(task.StepCloudflareTunnelSync, func() error {
			revision, _, err := migrationRevision(ctx, executor.cfg, p, retry)
			if err != nil {
				return err
			}
			current := record
			current.RepoRevision = revision
			return executor.syncTaskCloudflareTunnels(ctx, current, "", service.TargetNodes)
		}); err != nil {
			return err
		}
	}
	if !resume {
		if err := run(task.StepPersistRepo, func() error { return executor.persistMigratedTargetNodes(ctx, record, p) }); err != nil {
			return err
		}
	}
	if err := executor.runControllerStep(ctx, record, task.StepFinalize, func() error {
		return appendTaskLogRaw(record.LogPath, "migration workflow completed; source data retained\n")
	}); err != nil {
		return executor.failControllerTask(ctx, record, task.StepFinalize, err)
	}
	if err := executor.db.CompleteTask(ctx, record.TaskID, task.StatusSucceeded, time.Now().UTC(), ""); err != nil {
		return err
	}
	notifyTaskResult(executor.taskResults, record.TaskID)
	return nil
}

func (executor *controllerTaskExecutor) validateMigration(ctx context.Context, record task.Record, p serviceTaskParams, service repo.Service) error {
	if _, err := migrationItems(service); err != nil {
		return err
	}
	if _, _, err := migrationRevision(ctx, executor.cfg, p, false); err != nil {
		return err
	}
	source, err := requireCurrentVersion(ctx, executor.db, record.ServiceName, p.SourceNodeID, desiredVersion{p.ServiceDir, p.AppliedFingerprint})
	if err != nil {
		return err
	}
	if source.AppliedRevision != p.AppliedRevision {
		return store.ErrAppliedVersionChanged
	}
	target, err := executor.db.GetServiceInstanceSnapshot(ctx, record.ServiceName, p.TargetNodeID)
	if err != nil {
		return err
	}
	if target.ApplicationUnknown || target.AppliedRevision != p.Migration.PreviousRevision || target.AppliedFingerprint != p.Migration.PreviousFingerprint || target.RuntimeStatus == store.ServiceRuntimeRunning {
		return store.ErrAppliedVersionChanged
	}
	for _, node := range []string{p.SourceNodeID, p.TargetNodeID} {
		if err := validateTaskTargetNode(ctx, executor.db, executor.cfg, node, task.TypeDeploy); err != nil {
			return err
		}
		if len(p.DataNames) > 0 {
			if node == p.TargetNodeID {
				p.RusticDir, p.RusticRevision, p.RusticFingerprint = p.TargetRusticDir, p.TargetRusticRevision, p.TargetRusticFingerprint
			}
			if err := validatePinnedRustic(ctx, executor.db, node, p); err != nil {
				return err
			}
		}
	}
	if service.Meta.Network != nil && service.Meta.Network.DNS != nil {
		for _, entry := range service.Meta.Network.DNS.Entries() {
			if executor.cfg.DNS == nil || executor.dnsProviders == nil {
				return errors.New("controller DNS is not configured")
			}
			provider := entry.Provider
			if provider == "" {
				provider, err = executor.cfg.ResolveDNSProvider(entry.Hostname)
				if err != nil {
					return err
				}
			}
			if _, err := executor.dnsProviders.ForService(executor.cfg, provider); err != nil {
				return err
			}
			if _, err := desiredDNSRecordSets(service, entry, executor.cfg, entry.Hostname); err != nil {
				return err
			}
		}
	}
	if repo.CloudflareTunnelManaged(service) {
		if !cloudflareTunnelIntegrationCapability(executor.cfg).Enabled {
			return errors.New("migration requires a configured Cloudflare Tunnel provider")
		}
		if _, err := cloudflareTunnelServicesAtRevision(executor.cfg, executor.availableNodeIDs, record.RepoRevision, map[string][]string{service.Name: service.TargetNodes}); err != nil {
			return err
		}
	}
	return nil
}
