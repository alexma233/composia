package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	backupcfg "forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
)

func (run *agentExecution) backup(ctx context.Context, params *agentv1.BackupCommand) error {
	pulledTask, cfg := run.job, run.cfg
	client, logUploader := run.reports, run.logs
	if len(params.DataNames) == 0 {
		return errors.New("backup task is missing data_names")
	}
	var serviceRoot, rusticRoot string
	var runtimeConfig *backupcfg.RuntimeConfig
	if err := run.Step(task.StepRender, func() error {
		payload, err := run.getServiceTaskRuntime(ctx, params.ServiceDir)
		if err != nil {
			return err
		}
		runtimeConfig, err = parseBackupRuntimeConfig(payload.GetBackup())
		if err != nil {
			return err
		}
		if runtimeConfig.Rustic.NodeID != pulledTask.NodeId {
			return errors.New("backup provider does not match the task node")
		}
		serviceRoot, rusticRoot, err = run.checkBackupFiles(ctx, params.ServiceDir, params.RusticRevision, runtimeConfig.Rustic.ServiceDir)
		if err != nil {
			return err
		}
		if m := params.Migration; m != nil {
			if len(runtimeConfig.Items) != len(m.Items) || m.Source.GetDigest() == "" {
				return errors.New("incomplete migration backup plan")
			}
			r, err := run.inspectMigration(ctx, params.ServiceDir, params.RusticRevision, m)
			if err != nil {
				return err
			}
			r.RusticRoot, r.Config.Rustic = rusticRoot, runtimeConfig.Rustic
			r.Provider, _, err = loadComposeCommandConfig(rusticRoot)
			if err != nil {
				return err
			}
			if id, err := r.migrationRepository(ctx); err != nil || id != m.Source.RepositoryId {
				return errors.New("migration backup repository changed")
			}
			for i, item := range runtimeConfig.Items {
				if item.Strategy != backupStrategyFilesCopy && item.Strategy != backupStrategyFilesCopyAfterStop {
					return fmt.Errorf("unsupported migration item %q", item.Name)
				}
				// Migration owns the stopped source; cold backup must never restart it.
				runtimeConfig.Items[i].Strategy = backupStrategyFilesCopy
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if err := uploadTaskLog(ctx, logUploader, fmt.Sprintf("starting remote backup task for service=%s data_names=%s\n", pulledTask.GetServiceName(), strings.Join(params.DataNames, ","))); err != nil {
		return err
	}
	if err := run.Step(task.StepBackup, func() error {
		for _, item := range runtimeConfig.Items {
			artifactRef, startedAt, finishedAt, err := backupRuntimeItem(ctx, cfg, serviceRoot, rusticRoot, pulledTask.GetAttemptId(), item, runtimeConfig.Rustic, logUploader)
			if err != nil {
				_ = reportBackupResult(ctx, client, pulledTask.GetAttemptId(), pulledTask.GetServiceName(), item.Name, "", task.StatusFailed, startedAt, time.Now().UTC(), err.Error())
				return err
			}
			if err := uploadTaskLog(ctx, logUploader, fmt.Sprintf("backup completed for %s artifact=%s\n", item.Name, artifactRef)); err != nil {
				return err
			}
			if err := reportBackupResult(ctx, client, pulledTask.GetAttemptId(), pulledTask.GetServiceName(), item.Name, artifactRef, task.StatusSucceeded, startedAt, finishedAt, ""); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return uploadTaskLog(ctx, logUploader, "backup task finished successfully\n")
}

func (run *agentExecution) restore(ctx context.Context, cmd *agentv1.RestoreCommand) error {
	var restore *restoreRun
	if err := run.Step(task.StepRender, func() error {
		payload, err := run.getServiceTaskRuntime(ctx, cmd.ServiceDir)
		if err != nil {
			return err
		}
		rc, err := parseRestoreRuntimeConfig(payload.GetRestore())
		if err != nil {
			return err
		}
		if (rc.Plan.Action == backupcfg.ActionMigration) != (run.job.ParentAttemptId != "") {
			return errors.New("restore plan does not match migration delegation")
		}
		restore, err = run.prepareRestore(ctx, cmd, rc)
		return err
	}); err != nil {
		return err
	}
	return run.Step(task.StepRestore, func() error {
		return restore.execute(ctx, run.cfg)
	})
}

func rusticConfig(provider *agentv1.RusticRuntime) (*backupcfg.RusticConfig, error) {
	if provider == nil {
		return nil, errors.New("runtime config is missing rustic provider")
	}
	if provider.ServiceDir == "" {
		return nil, errors.New("runtime config is missing rustic service_dir")
	}
	if provider.NodeId == "" {
		return nil, errors.New("runtime config is missing rustic node_id")
	}
	return &backupcfg.RusticConfig{
		ServiceName: provider.ServiceName, ServiceDir: provider.ServiceDir, NodeID: provider.NodeId,
		ComposeService: provider.ComposeService, Profile: provider.Profile, DataProtectDir: provider.DataProtectDir,
	}, nil
}

func parseBackupRuntimeConfig(runtime *agentv1.BackupRuntime) (*backupcfg.RuntimeConfig, error) {
	rustic, err := rusticConfig(runtime.GetRustic())
	if err != nil {
		return nil, err
	}
	if len(runtime.Items) == 0 {
		return nil, errors.New("backup runtime config did not include any items")
	}
	cfg := &backupcfg.RuntimeConfig{Rustic: rustic}
	for _, item := range runtime.Items {
		if item.GetName() == "" {
			return nil, errors.New("backup runtime item is missing a name")
		}
		cfg.Items = append(cfg.Items, backupcfg.RuntimeItem{
			Name: item.Name, Strategy: item.Strategy, Service: item.Service, User: item.User, Include: item.Include,
			Provider: item.Provider, Tags: item.Tags, RestartBlocked: runtime.RestartBlocked,
		})
	}
	return cfg, nil
}

func parseRestoreRuntimeConfig(runtime *agentv1.RestoreRuntime) (*backupcfg.RestoreConfig, error) {
	rustic, err := rusticConfig(runtime.GetRustic())
	if err != nil {
		return nil, err
	}
	if len(runtime.Items) == 0 {
		return nil, errors.New("restore runtime config did not include any items")
	}
	plan := runtime.Plan
	mode := rpcutil.EnumName(plan.GetMode(), agentv1.RestoreMode_name)
	action := rpcutil.EnumName(plan.GetAction(), agentv1.RestoreAction_name)
	if mode == "" || action == "" {
		return nil, errors.New("restore requires a pinned restore plan")
	}
	progress := plan.Progress
	cfg := &backupcfg.RestoreConfig{Rustic: rustic, Plan: &backupcfg.RestorePlan{
		Mode: mode, Action: action, SourceNodeID: plan.SourceNodeId, PreviousRevision: plan.PreviousRevision, Includes: plan.Includes,
		Progress: backupcfg.RestoreProgress{
			Sequence: progress.GetSequence(), Phase: progress.GetPhase(), WasRunning: progress.GetWasRunning(),
			Targets: progress.GetTargets(), RollbackRefs: progress.GetRollbackRefs(), ExistingVolumes: progress.GetExistingVolumes(),
		},
	}}
	for _, item := range runtime.Items {
		if item.GetName() == "" {
			return nil, errors.New("restore runtime item is missing a name")
		}
		cfg.Items = append(cfg.Items, backupcfg.RestoreItem{
			Name: item.Name, Strategy: item.Strategy, Service: item.Service, User: item.User, Include: item.Include,
			Provider: item.Provider, ArtifactRef: item.ArtifactRef,
		})
	}
	return cfg, nil
}

func (run *agentExecution) getServiceTaskRuntime(ctx context.Context, serviceDir string) (*agentv1.GetServiceTaskRuntimeResponse, error) {
	if serviceDir == "" || run.job.RepoRevision == "" {
		return nil, errors.New("runtime parameters require a pinned revision and directory")
	}
	response, err := run.bundles.GetServiceTaskRuntime(ctx, &agentv1.GetServiceTaskRuntimeRequest{AttemptId: run.TaskID, ExecutionId: taskExecutionID(ctx)})
	if err != nil {
		return nil, err
	}
	if response.GetRepoRevision() != run.job.RepoRevision || response.GetServiceDir() != serviceDir {
		return nil, errors.New("runtime parameters do not match the task revision and directory")
	}
	return response, nil
}

func (run *agentExecution) checkBackupFiles(ctx context.Context, serviceDir, rusticRevision, rusticDir string) (string, string, error) {
	root, err := run.checkTaskServiceFiles(ctx, run.job.RepoRevision, serviceDir)
	if err != nil {
		return "", "", err
	}
	if rusticDir == serviceDir {
		return root, root, nil
	}
	if rusticRevision == "" {
		rusticRevision = run.job.RepoRevision
	}
	rusticRoot, err := run.checkTaskServiceFiles(ctx, rusticRevision, rusticDir)
	return root, rusticRoot, err
}

func backupRuntimeItem(ctx context.Context, cfg *config.AgentConfig, serviceRoot, rusticRoot, taskID string, item backupcfg.RuntimeItem, rustic *backupcfg.RusticConfig, logUploader *taskLogUploader) (artifactRef string, startedAt time.Time, finishedAt time.Time, retErr error) {
	startedAt = time.Now().UTC()
	stagingDir, err := dataProtectStageDir(cfg.StateDir, fmt.Sprintf("backup-%s-%s-", taskID, item.Name))
	if err != nil {
		return "", startedAt, time.Time{}, err
	}
	defer func() { _ = os.RemoveAll(stagingDir) }()

	rusticSourceDir, err := rusticDataProtectPath(stagingDir, cfg, rustic)
	if err != nil {
		return "", startedAt, time.Time{}, err
	}

	if item.Strategy == backupStrategyFilesCopyAfterStop {
		compose, _, loadErr := loadComposeCommandConfig(serviceRoot)
		if loadErr != nil {
			return "", startedAt, time.Time{}, loadErr
		}
		running, err := composeProjectRunning(ctx, serviceRoot, compose)
		if err != nil {
			return "", startedAt, time.Time{}, err
		}
		// ponytail: preserve project-level state; partial projects still use the existing down/up lifecycle.
		if running && item.RestartBlocked {
			return "", startedAt, time.Time{}, errors.New("cold backup cannot restart a guarded migration source")
		}
		if running {
			if err := uploadTaskLog(ctx, logUploader, fmt.Sprintf("stopping compose project %s for cold backup item %s\n", compose.ProjectName, item.Name)); err != nil {
				return "", startedAt, time.Time{}, err
			}
			if err := runComposeDown(ctx, serviceRoot, compose, func(output string) error { return uploadTaskLog(ctx, logUploader, output) }); err != nil {
				return "", startedAt, time.Time{}, err
			}
			defer func() {
				if restartErr := runComposeUp(ctx, serviceRoot, compose, func(output string) error { return uploadTaskLog(ctx, logUploader, output) }); restartErr != nil {
					if retErr == nil {
						retErr = fmt.Errorf("restart compose project after cold backup: %w", restartErr)
						return
					}
					_ = uploadTaskLog(ctx, logUploader, fmt.Sprintf("restart compose project after cold backup failed: %v\n", restartErr))
				}
			}()
		}
	}

	var extraVolumes []string
	switch item.Strategy {
	case backupStrategyFilesCopy, backupStrategyFilesCopyAfterStop:
		extraVolumes, err = buildBackupVolumeFlags(serviceRoot, rusticSourceDir, item)
		if err != nil {
			return "", startedAt, time.Time{}, err
		}
	case backupStrategyPostgresDumpAll:
		if err := stageBackupItem(ctx, serviceRoot, stagingDir, item, logUploader); err != nil {
			return "", startedAt, time.Time{}, err
		}
	default:
		return "", startedAt, time.Time{}, fmt.Errorf("backup strategy %q is not implemented yet", item.Strategy)
	}

	artifactRef, err = runRusticBackup(ctx, rusticRoot, rustic, rusticSourceDir, item, logUploader, extraVolumes)
	if err != nil {
		return "", startedAt, time.Time{}, err
	}
	return artifactRef, startedAt, time.Now().UTC(), nil
}

func restorePostgres(ctx context.Context, cfg *config.AgentConfig, serviceRoot, rusticRoot, taskID string, item backupcfg.RestoreItem, rustic *backupcfg.RusticConfig, logUploader *taskLogUploader) error {
	stagingDir, err := dataProtectStageDir(cfg.StateDir, fmt.Sprintf("restore-%s-%s-", taskID, item.Name))
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stagingDir) }()
	rusticTargetDir, err := rusticDataProtectPath(stagingDir, cfg, rustic)
	if err != nil {
		return err
	}
	if err := runRusticRestore(ctx, rusticRoot, rustic, item.ArtifactRef, rusticTargetDir, logUploader, nil); err != nil {
		return err
	}
	if err := repo.CheckNoSymlinks(stagingDir, filepath.Join(item.Name, item.Name+".sql")); err != nil {
		return err
	}
	return applyRestoreItem(ctx, serviceRoot, filepath.Join(stagingDir, item.Name), item, logUploader)
}

func preflightPostgres(ctx context.Context, serviceRoot, rusticRoot string, cfg *backupcfg.RestoreConfig) error {
	if len(cfg.Items) != 1 || cfg.Items[0].Strategy != "database.pgimport" {
		return errors.New("PostgreSQL import requires one database item")
	}
	item := cfg.Items[0]
	rustic, _, err := loadComposeCommandConfig(rusticRoot)
	if err != nil {
		return err
	}
	compose, _, err := loadComposeCommandConfig(serviceRoot)
	if err != nil {
		return err
	}
	user, err := resolvePostgresUser(ctx, serviceRoot, compose, item.Service, item.User)
	if err != nil {
		return err
	}
	args := postgresImportArgs(item.Service, user)
	probe := exec.CommandContext(ctx, "docker", buildComposeArgs(compose, append(args, "-X", "-c", "SELECT 1")...)...) //nolint:gosec
	probe.Dir = serviceRoot
	if err := probe.Run(); err != nil {
		return fmt.Errorf("check PostgreSQL restore target %q: %w", item.Service, err)
	}
	args = buildRusticComposeRunArgs(rustic, cfg.Rustic.ComposeService, cfg.Rustic.Profile, nil, "ls", item.ArtifactRef)
	probe = exec.CommandContext(ctx, "docker", args...) //nolint:gosec
	probe.Dir = rusticRoot
	if err := probe.Run(); err != nil {
		return fmt.Errorf("read restore snapshot for %q: %w", item.Name, err)
	}
	return nil
}

func applyRestoreItem(ctx context.Context, serviceRoot, stagingDir string, item backupcfg.RestoreItem, logUploader *taskLogUploader) error {
	switch item.Strategy {
	case "database.pgimport":
		compose, _, err := loadComposeCommandConfig(serviceRoot)
		if err != nil {
			return err
		}
		dumpPath := filepath.Join(stagingDir, item.Name+".sql")
		user, err := resolvePostgresUser(ctx, serviceRoot, compose, item.Service, item.User)
		if err != nil {
			return err
		}
		return runComposePGImport(ctx, serviceRoot, compose, item.Service, user, dumpPath, func(output string) error { return uploadTaskLog(ctx, logUploader, output) })
	default:
		return fmt.Errorf("restore strategy %q is not implemented yet", item.Strategy)
	}
}

func stageBackupItem(ctx context.Context, serviceRoot, stagingDir string, item backupcfg.RuntimeItem, logUploader *taskLogUploader) error {
	switch item.Strategy {
	case backupStrategyPostgresDumpAll:
		compose, _, err := loadComposeCommandConfig(serviceRoot)
		if err != nil {
			return err
		}
		targetPath := filepath.Join(stagingDir, item.Name+".sql")
		user, err := resolvePostgresUser(ctx, serviceRoot, compose, item.Service, item.User)
		if err != nil {
			return err
		}
		if err := runComposePGDumpAll(ctx, serviceRoot, compose, item.Service, user, targetPath, func(output string) error { return uploadTaskLog(ctx, logUploader, output) }); err != nil {
			return err
		}
		return nil
	default:
		return fmt.Errorf("backup strategy %q is not implemented yet", item.Strategy)
	}
}

func resolveIncludeServicePath(serviceRoot, includePath string) (string, error) {
	if !filepath.IsLocal(includePath) || filepath.Clean(includePath) == "." || includePath != filepath.Clean(includePath) {
		return "", fmt.Errorf("include %q must stay below the service root", includePath)
	}
	if err := repo.CheckNoSymlinks(serviceRoot, includePath); err != nil {
		return "", fmt.Errorf("check include %q: %w", includePath, err)
	}
	return filepath.Join(serviceRoot, includePath), nil
}

func buildBackupVolumeFlags(serviceRoot, containerStagingDir string, item backupcfg.RuntimeItem) ([]string, error) {
	var flags []string
	for _, include := range item.Include {
		kind, normalized, err := runtimeDataInclude(include)
		if err != nil {
			return nil, err
		}
		if kind == repo.DataIncludeKindServicePath {
			sourcePath, err := resolveIncludeServicePath(serviceRoot, normalized)
			if err != nil {
				return nil, err
			}
			if _, err := os.Stat(sourcePath); err != nil {
				if os.IsNotExist(err) {
					return nil, fmt.Errorf("backup source %q does not exist", sourcePath)
				}
				return nil, fmt.Errorf("stat backup source %q: %w", sourcePath, err)
			}
			targetPath := filepath.Join(containerStagingDir, "paths", sanitizeStagePath(normalized))
			flags = append(flags, "-v", sourcePath+":"+targetPath+":ro")
		} else {
			targetPath := filepath.Join(containerStagingDir, "volumes", sanitizeStagePath(normalized))
			flags = append(flags, "-v", normalized+":"+targetPath+":ro")
		}
	}
	return flags, nil
}

func sanitizeStagePath(value string) string {
	replacer := strings.NewReplacer("/", "_", `\\`, "_", ":", "_")
	return replacer.Replace(strings.TrimPrefix(strings.TrimPrefix(value, "./"), "/"))
}

func runtimeDataInclude(include string) (repo.DataIncludeKind, string, error) {
	kind, normalized, err := repo.ClassifyDataInclude(include)
	if err == nil && kind == repo.DataIncludeKindServicePath {
		normalized = repo.RuntimeFilePath(normalized)
	}
	return kind, normalized, err
}
