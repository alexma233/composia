package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	backupcfg "forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

func executeBackupTask(ctx context.Context, bundleClient agentv1connect.BundleServiceClient, client agentv1connect.AgentReportServiceClient, cfg *config.AgentConfig, pulledTask *agentv1.AgentTask, logUploader *taskLogUploader) error {
	if len(pulledTask.GetDataNames()) == 0 {
		err := errors.New("backup task is missing data_names")
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	var serviceRoot, rusticRoot string
	var runtimeConfig *backupcfg.RuntimeConfig
	if err := executeTaskStep(ctx, client, logUploader, pulledTask.GetTaskId(), task.StepRender, func() error {
		payload, err := getServiceTaskRuntime(ctx, bundleClient, pulledTask)
		if err != nil {
			return err
		}
		runtimeConfig, err = parseBackupRuntimeConfig(payload)
		if err != nil {
			return err
		}
		serviceRoot, rusticRoot, err = checkBackupServiceFiles(ctx, bundleClient, client, cfg, pulledTask, runtimeConfig.Rustic.ServiceDir)
		if err != nil {
			return err
		}
		params, err := decodeTaskParams(pulledTask.ParamsJson)
		if err != nil {
			return err
		}
		if m := params.Migration; m != nil {
			if len(runtimeConfig.Items) != len(m.Items) || m.Source.Digest == "" {
				return errors.New("incomplete migration backup plan")
			}
			r, err := inspectMigration(ctx, bundleClient, client, cfg, pulledTask, params, logUploader)
			if err != nil {
				return err
			}
			r.RusticRoot, r.Config.Rustic = rusticRoot, runtimeConfig.Rustic
			r.Provider, _, err = loadComposeCommandConfig(rusticRoot)
			if err != nil {
				return err
			}
			if id, err := r.migrationRepository(ctx); err != nil || id != m.Source.RepositoryID {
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
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	if err := uploadTaskLog(ctx, logUploader, fmt.Sprintf("starting remote backup task for service=%s data_names=%s\n", pulledTask.GetServiceName(), strings.Join(pulledTask.GetDataNames(), ","))); err != nil {
		return err
	}
	if err := executeTaskStep(ctx, client, logUploader, pulledTask.GetTaskId(), task.StepBackup, func() error {
		for _, item := range runtimeConfig.Items {
			artifactRef, startedAt, finishedAt, err := backupRuntimeItem(ctx, cfg, serviceRoot, rusticRoot, pulledTask.GetTaskId(), item, runtimeConfig.Rustic, logUploader)
			if err != nil {
				_ = reportBackupResult(ctx, client, pulledTask.GetTaskId(), pulledTask.GetServiceName(), item.Name, "", task.StatusFailed, startedAt, time.Now().UTC(), err.Error())
				return err
			}
			if err := uploadTaskLog(ctx, logUploader, fmt.Sprintf("backup completed for %s artifact=%s\n", item.Name, artifactRef)); err != nil {
				return err
			}
			if err := reportBackupResult(ctx, client, pulledTask.GetTaskId(), pulledTask.GetServiceName(), item.Name, artifactRef, task.StatusSucceeded, startedAt, finishedAt, ""); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	if err := uploadTaskLog(ctx, logUploader, "backup task finished successfully\n"); err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	return reportTaskCompletion(ctx, client, pulledTask.GetTaskId(), task.StatusSucceeded, "")
}

func executeRestoreTask(ctx context.Context, bundles agentv1connect.BundleServiceClient, client agentv1connect.AgentReportServiceClient, cfg *config.AgentConfig, pulled *agentv1.AgentTask, logs *taskLogUploader) error {
	var restore *restoreRun
	id := pulled.GetTaskId()
	if err := executeTaskStep(ctx, client, logs, id, task.StepRender, func() error {
		payload, err := getServiceTaskRuntime(ctx, bundles, pulled)
		if err != nil {
			return err
		}
		rc, err := parseRestoreRuntimeConfig(payload)
		if err != nil {
			return err
		}
		if rc.Plan == nil {
			return errors.New("restore requires a pinned restore plan")
		}
		restore, err = prepareRestore(ctx, cfg, pulled, bundles, client, rc, logs)
		return err
	}); err != nil {
		return failTask(ctx, client, id, err)
	}
	if err := executeTaskStep(ctx, client, logs, id, task.StepRestore, func() error {
		return restore.execute(ctx, cfg)
	}); err != nil {
		return failTask(ctx, client, id, err)
	}
	return reportTaskCompletion(ctx, client, id, task.StatusSucceeded, "")
}

func parseBackupRuntimeConfig(content string) (*backupcfg.RuntimeConfig, error) {
	var cfg backupcfg.RuntimeConfig
	if err := json.Unmarshal([]byte(content), &cfg); err != nil {
		return nil, fmt.Errorf("decode backup runtime config: %w", err)
	}
	if cfg.Rustic == nil {
		return nil, errors.New("backup runtime config is missing rustic provider")
	}
	if cfg.Rustic.ServiceDir == "" {
		return nil, errors.New("backup runtime config is missing rustic service_dir")
	}
	if cfg.Rustic.NodeID == "" {
		return nil, errors.New("backup runtime config is missing rustic node_id")
	}
	if len(cfg.Items) == 0 {
		return nil, errors.New("backup runtime config did not include any items")
	}
	return &cfg, nil
}

func parseRestoreRuntimeConfig(content string) (*backupcfg.RestoreConfig, error) {
	var cfg backupcfg.RestoreConfig
	if err := json.Unmarshal([]byte(content), &cfg); err != nil {
		return nil, fmt.Errorf("decode restore runtime config: %w", err)
	}
	if cfg.Rustic == nil {
		return nil, errors.New("restore runtime config is missing rustic provider")
	}
	if cfg.Rustic.ServiceDir == "" {
		return nil, errors.New("restore runtime config is missing rustic service_dir")
	}
	if len(cfg.Items) == 0 {
		return nil, errors.New("restore runtime config did not include any items")
	}
	return &cfg, nil
}

func getServiceTaskRuntime(ctx context.Context, client agentv1connect.BundleServiceClient, pulledTask *agentv1.AgentTask) (string, error) {
	response, err := client.GetServiceTaskRuntime(ctx, &agentv1.GetServiceTaskRuntimeRequest{TaskId: pulledTask.GetTaskId(), ExecutionId: taskExecutionID(ctx)})
	if err != nil {
		return "", err
	}
	if response.GetRepoRevision() != pulledTask.GetRepoRevision() || response.GetServiceDir() != pulledTask.GetServiceDir() {
		return "", errors.New("runtime parameters do not match the task revision and directory")
	}
	return response.GetConfigJson(), nil
}

func checkBackupServiceFiles(ctx context.Context, bundles agentv1connect.BundleServiceClient, reports agentv1connect.AgentReportServiceClient, cfg *config.AgentConfig, pulledTask *agentv1.AgentTask, rusticDir string) (string, string, error) {
	root, err := checkTaskServiceFiles(ctx, bundles, reports, cfg.RepoDir, pulledTask, pulledTask.GetServiceDir())
	if err != nil {
		return "", "", err
	}
	if rusticDir == pulledTask.GetServiceDir() {
		return root, root, nil
	}
	params, err := decodeTaskParams(pulledTask.GetParamsJson())
	if err != nil {
		return "", "", err
	}
	if params.RusticRevision != "" {
		pulledTask = &agentv1.AgentTask{TaskId: pulledTask.GetTaskId(), RepoRevision: params.RusticRevision}
	}
	rusticRoot, err := checkTaskServiceFiles(ctx, bundles, reports, cfg.RepoDir, pulledTask, rusticDir)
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
