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
		return err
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

func executeRestoreTask(ctx context.Context, bundleClient agentv1connect.BundleServiceClient, client agentv1connect.AgentReportServiceClient, cfg *config.AgentConfig, pulledTask *agentv1.AgentTask, logUploader *taskLogUploader) error {
	var serviceRoot, rusticRoot string
	var runtimeConfig *backupcfg.RestoreConfig
	if err := executeTaskStep(ctx, client, logUploader, pulledTask.GetTaskId(), task.StepRender, func() error {
		payload, err := getServiceTaskRuntime(ctx, bundleClient, pulledTask)
		if err != nil {
			return err
		}
		runtimeConfig, err = parseRestoreRuntimeConfig(payload)
		if err != nil {
			return err
		}
		serviceRoot, rusticRoot, err = checkBackupServiceFiles(ctx, bundleClient, client, cfg, pulledTask, runtimeConfig.Rustic.ServiceDir)
		if err != nil {
			return err
		}
		return preflightRestore(ctx, serviceRoot, rusticRoot, runtimeConfig)
	}); err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	if err := uploadTaskLog(ctx, logUploader, fmt.Sprintf("starting remote restore task for service=%s node=%s\n", pulledTask.GetServiceName(), pulledTask.GetNodeId())); err != nil {
		return err
	}
	if err := executeTaskStep(ctx, client, logUploader, pulledTask.GetTaskId(), task.StepRestore, func() error {
		for _, item := range runtimeConfig.Items {
			if err := restoreRuntimeItem(ctx, cfg, serviceRoot, rusticRoot, pulledTask.GetTaskId(), item, runtimeConfig.Rustic, logUploader); err != nil {
				return err
			}
			if err := uploadTaskLog(ctx, logUploader, fmt.Sprintf("restore completed for %s\n", item.Name)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	if err := uploadTaskLog(ctx, logUploader, "restore task finished successfully\n"); err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	return reportTaskCompletion(ctx, client, pulledTask.GetTaskId(), task.StatusSucceeded, "")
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

func restoreRuntimeItem(ctx context.Context, cfg *config.AgentConfig, serviceRoot, rusticRoot, taskID string, item backupcfg.RestoreItem, rustic *backupcfg.RusticConfig, logUploader *taskLogUploader) (retErr error) {
	stagingDir, err := dataProtectStageDir(cfg.StateDir, fmt.Sprintf("restore-%s-%s-", taskID, item.Name))
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stagingDir) }()
	rusticTargetDir, err := rusticDataProtectPath(stagingDir, cfg, rustic)
	if err != nil {
		return err
	}

	var extraVolumes []string
	switch item.Strategy {
	case backupStrategyFilesCopy, backupStrategyFilesCopyAfterStop:
		if item.Strategy == backupStrategyFilesCopyAfterStop {
			compose, _, loadErr := loadComposeCommandConfig(serviceRoot)
			if loadErr != nil {
				return loadErr
			}
			running, err := composeProjectRunning(ctx, serviceRoot, compose)
			if err != nil {
				return err
			}
			if running {
				if err := uploadTaskLog(ctx, logUploader, fmt.Sprintf("stopping compose project %s for cold restore item %s\n", compose.ProjectName, item.Name)); err != nil {
					return err
				}
				if err := runComposeDown(ctx, serviceRoot, compose, func(output string) error { return uploadTaskLog(ctx, logUploader, output) }); err != nil {
					return err
				}
				defer func() {
					if restartErr := runComposeUp(ctx, serviceRoot, compose, func(output string) error { return uploadTaskLog(ctx, logUploader, output) }); restartErr != nil {
						if retErr == nil {
							retErr = fmt.Errorf("restart compose project after cold restore: %w", restartErr)
							return
						}
						_ = uploadTaskLog(ctx, logUploader, fmt.Sprintf("restart compose project after cold restore failed: %v\n", restartErr))
					}
				}()
			}
		}
		extraVolumes, err = prepareRestoreVolumeFlags(ctx, serviceRoot, stagingDir, rusticTargetDir, item)
		if err != nil {
			return err
		}
		if err := runRusticRestore(ctx, rusticRoot, rustic, item.ArtifactRef, rusticTargetDir, logUploader, extraVolumes); err != nil {
			return err
		}
		return nil
	case "database.pgimport":
		if err := runRusticRestore(ctx, rusticRoot, rustic, item.ArtifactRef, rusticTargetDir, logUploader, extraVolumes); err != nil {
			return err
		}
		return applyRestoreItem(ctx, serviceRoot, filepath.Join(stagingDir, item.Name), item, logUploader)
	default:
		return fmt.Errorf("restore strategy %q is not implemented yet", item.Strategy)
	}
}

// All items must be viable before the first cold stop or destructive write.
func preflightRestore(ctx context.Context, serviceRoot, rusticRoot string, cfg *backupcfg.RestoreConfig) error {
	rustic, _, err := loadComposeCommandConfig(rusticRoot)
	if err != nil {
		return err
	}
	seen := make(map[string]struct{})
	for _, item := range cfg.Items {
		if item.ArtifactRef == "" {
			return fmt.Errorf("restore item %q has no snapshot", item.Name)
		}
		switch item.Strategy {
		case backupStrategyFilesCopy, backupStrategyFilesCopyAfterStop:
			targets, err := restoreTargets(serviceRoot, item, seen)
			if err != nil {
				return err
			}
			for _, target := range targets {
				if target.info != nil {
					continue
				}
				// A fresh node may not have the volume yet. Probe the same mount without clearing it.
				if err := exec.CommandContext(ctx, "docker", "run", "--rm", "-v", target.source+":/target:ro", "alpine:3.20", "true").Run(); err != nil { //nolint:gosec
					return fmt.Errorf("mount restore volume %q: %w", target.source, err)
				}
			}
		case "database.pgimport":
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
		default:
			return fmt.Errorf("unsupported restore strategy %q", item.Strategy)
		}
		args := buildRusticComposeRunArgs(rustic, cfg.Rustic.ComposeService, cfg.Rustic.Profile, nil, "ls", item.ArtifactRef)
		probe := exec.CommandContext(ctx, "docker", args...) //nolint:gosec
		probe.Dir = rusticRoot
		if err := probe.Run(); err != nil {
			return fmt.Errorf("read restore snapshot for %q: %w", item.Name, err)
		}
	}
	return nil
}

type restoreTarget struct {
	source   string
	mount    string
	relative string
	info     os.FileInfo
}

func restoreTargets(serviceRoot string, item backupcfg.RestoreItem, seen map[string]struct{}) ([]restoreTarget, error) {
	if len(item.Include) == 0 {
		return nil, fmt.Errorf("restore item %q has no targets", item.Name)
	}
	targets := make([]restoreTarget, 0, len(item.Include))
	for _, include := range item.Include {
		kind, name, err := runtimeDataInclude(include)
		if err != nil {
			return nil, err
		}
		target := restoreTarget{source: name, mount: filepath.Join("volumes", sanitizeStagePath(name))}
		if kind == repo.DataIncludeKindServicePath {
			target.relative = name
			target.mount = filepath.Join("paths", sanitizeStagePath(name))
			target.source, err = resolveIncludeServicePath(serviceRoot, name)
			if err != nil {
				return nil, err
			}
			target.info, err = os.Lstat(target.source)
			if os.IsNotExist(err) {
				return nil, fmt.Errorf("restore target %q must exist for direct restore", target.source)
			}
			if err != nil {
				return nil, fmt.Errorf("stat restore target %q: %w", target.source, err)
			}
			if !target.info.IsDir() && !target.info.Mode().IsRegular() {
				return nil, fmt.Errorf("restore target %q must be a file or directory", target.source)
			}
		}
		key := filepath.Join(string(kind), name)
		for other := range seen {
			if pathInside(other, key) || pathInside(key, other) {
				return nil, fmt.Errorf("overlapping restore target %q", include)
			}
		}
		seen[key] = struct{}{}
		for _, existing := range targets {
			if existing.mount == target.mount {
				return nil, fmt.Errorf("duplicate restore mount %q", target.mount)
			}
		}
		targets = append(targets, target)
	}
	return targets, nil
}

func prepareRestoreVolumeFlags(ctx context.Context, serviceRoot, stagingDir, containerStagingDir string, item backupcfg.RestoreItem) ([]string, error) {
	// Keep cleanup inside the original service directory even if a parent changes after preflight.
	root, err := os.OpenRoot(serviceRoot)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	targets, err := restoreTargets(serviceRoot, item, make(map[string]struct{}))
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(stagingDir, item.Name, "paths"), 0o750); err != nil {
		return nil, fmt.Errorf("create direct restore paths dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(stagingDir, item.Name, "volumes"), 0o750); err != nil {
		return nil, fmt.Errorf("create direct restore volumes dir: %w", err)
	}

	flags := make([]string, 0, 2*len(targets))
	for _, target := range targets {
		targetPath, info := target.source, target.info
		if info != nil {
			if err := root.RemoveAll(target.relative); err != nil {
				return nil, fmt.Errorf("clear restore target %q: %w", targetPath, err)
			}
			if info.IsDir() {
				if err := root.Mkdir(target.relative, info.Mode().Perm()); err != nil {
					return nil, fmt.Errorf("recreate restore target %q: %w", targetPath, err)
				}
			} else {
				file, err := root.OpenFile(target.relative, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
				if err != nil {
					return nil, fmt.Errorf("recreate restore target file %q: %w", targetPath, err)
				}
				if err := file.Close(); err != nil {
					return nil, fmt.Errorf("close restore target file %q: %w", targetPath, err)
				}
			}
		} else if err := clearDockerVolume(ctx, target.source); err != nil {
			return nil, err
		}
		flags = append(flags, "-v", target.source+":"+filepath.Join(containerStagingDir, item.Name, target.mount))
	}
	return flags, nil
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
