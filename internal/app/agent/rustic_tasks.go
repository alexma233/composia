package agent

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	backupcfg "forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

func (run *agentExecution) rustic(ctx context.Context) error {
	root, err := run.localRoot(ctx)
	if err != nil {
		return err
	}
	meta, err := loadRusticTaskMeta(root)
	if err != nil {
		return err
	}
	upload := func(output string) error { return uploadTaskLog(ctx, run.logs, output) }
	step, action, extra := task.StepPrune, "prune", ""
	var work func() error
	switch run.job.Type {
	case agentv1.AgentTaskType_AGENT_TASK_TYPE_RUSTIC_PRUNE:
		work = func() error { return runRusticPrune(ctx, root, meta, upload) }
	case agentv1.AgentTaskType_AGENT_TASK_TYPE_RUSTIC_INIT:
		step, action = task.StepInit, "init"
		work = func() error { return runRusticInit(ctx, root, meta, upload) }
	case agentv1.AgentTaskType_AGENT_TASK_TYPE_RUSTIC_FORGET:
		params, err := parseRusticMaintenanceParams(run.job)
		if err != nil {
			return err
		}
		action, extra = "forget", fmt.Sprintf(" repo_wide=%t", params.RepoWide)
		work = func() error { return runRusticForget(ctx, root, meta, params, run.job.NodeId, upload) }
	default:
		return fmt.Errorf("unsupported rustic task %s", run.job.Type)
	}
	if err := upload(fmt.Sprintf("starting rustic %s task for service=%s compose_service=%s%s\n", action, run.job.ServiceName, meta.ComposeService, extra)); err != nil {
		return err
	}
	if err := run.Step(step, work); err != nil {
		return err
	}
	return upload(fmt.Sprintf("rustic %s task finished successfully\n", action))
}

type rusticTaskMeta struct {
	ComposeService string
	Profile        string
	InitArgs       []string
	Compose        composeCommandConfig
}

func loadRusticTaskMeta(serviceDir string) (rusticTaskMeta, error) {
	compose, meta, err := loadComposeCommandConfig(serviceDir)
	if err != nil {
		return rusticTaskMeta{}, err
	}
	return rusticTaskMeta{ComposeService: meta.RusticComposeService(), Profile: meta.RusticProfile(), InitArgs: meta.RusticInitArgs(), Compose: compose}, nil
}

func runRusticInit(ctx context.Context, serviceDir string, meta rusticTaskMeta, uploadLog func(string) error) error {
	args := buildRusticComposeRunArgs(meta.Compose, meta.ComposeService, meta.Profile, nil, append([]string{"init"}, meta.InitArgs...)...)
	command := exec.CommandContext(ctx, "docker", args...) //nolint:gosec
	command.Dir = serviceDir
	if err := runCommandWithLiveLogs(command, uploadLog); err != nil {
		return fmt.Errorf("docker compose run rustic init failed: %w", err)
	}
	return nil
}

func runRusticForget(ctx context.Context, serviceDir string, meta rusticTaskMeta, params rusticMaintenanceTaskParams, nodeID string, uploadLog func(string) error) error {
	args := buildRusticComposeRunArgs(meta.Compose, meta.ComposeService, meta.Profile, nil, "forget")
	if !params.RepoWide && nodeID != "" {
		args = append(args, "--filter-host", nodeID)
	}
	if !params.RepoWide && params.ServiceName != "" {
		args = append(args, "--filter-tags", "composia-service:"+params.ServiceName)
	}
	if !params.RepoWide && params.DataName != "" {
		args = append(args, "--filter-tags", "composia-data:"+params.DataName)
	}
	command := exec.CommandContext(ctx, "docker", args...) //nolint:gosec
	command.Dir = serviceDir
	if err := runCommandWithLiveLogs(command, uploadLog); err != nil {
		return fmt.Errorf("docker compose run rustic forget failed: %w", err)
	}
	return nil
}

func runRusticPrune(ctx context.Context, serviceDir string, meta rusticTaskMeta, uploadLog func(string) error) error {
	args := buildRusticComposeRunArgs(meta.Compose, meta.ComposeService, meta.Profile, nil, "prune")
	command := exec.CommandContext(ctx, "docker", args...) //nolint:gosec
	command.Dir = serviceDir
	if err := runCommandWithLiveLogs(command, uploadLog); err != nil {
		return fmt.Errorf("docker compose run rustic prune failed: %w", err)
	}
	return nil
}

var rusticSnapshotRegexp = regexp.MustCompile(`(?m)snapshot\s+([0-9a-fA-F]+)\b[^\n]*\bsaved\.?`)

func runRusticBackup(ctx context.Context, rusticDir string, rustic *backupcfg.RusticConfig, sourceDir string, item backupcfg.RuntimeItem, logUploader *taskLogUploader, extraVolumes []string) (string, error) {
	compose, _, err := loadComposeCommandConfig(rusticDir)
	if err != nil {
		return "", err
	}
	args := buildRusticComposeRunArgs(compose, rustic.ComposeService, rustic.Profile, extraVolumes, "backup", "--host", rustic.NodeID)
	for _, tag := range buildRusticTags(item.Tags) {
		args = append(args, "--tag", tag)
	}
	args = append(args, sourceDir, "--as-path", item.Name)
	command := exec.CommandContext(ctx, "docker", args...) //nolint:gosec
	command.Dir = rusticDir
	output, err := runCommandWithLiveLogsAndCapture(command, func(output string) error {
		return uploadTaskLog(ctx, logUploader, output)
	})
	if err != nil {
		return "", fmt.Errorf("docker compose run rustic backup failed: %w", err)
	}
	matches := rusticSnapshotRegexp.FindStringSubmatch(output)
	if len(matches) != 2 {
		return "", errors.New("could not parse rustic snapshot id from output")
	}
	return matches[1], nil
}

func runRusticRestore(ctx context.Context, rusticDir string, rustic *backupcfg.RusticConfig, artifactRef, targetDir string, logUploader *taskLogUploader, extraVolumes []string) error {
	compose, _, err := loadComposeCommandConfig(rusticDir)
	if err != nil {
		return err
	}
	args := buildRusticComposeRunArgs(compose, rustic.ComposeService, rustic.Profile, extraVolumes, "restore", artifactRef, targetDir)
	command := exec.CommandContext(ctx, "docker", args...) //nolint:gosec
	command.Dir = rusticDir
	if err := runCommandWithLiveLogs(command, func(output string) error {
		return uploadTaskLog(ctx, logUploader, output)
	}); err != nil {
		return fmt.Errorf("docker compose run rustic restore failed: %w", err)
	}
	return nil
}

func buildRusticTags(explicit []string) []string {
	if len(explicit) > 0 {
		return explicit
	}
	return nil
}
