package agent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"connectrpc.com/connect/v2"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/observation"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (run *agentExecution) install(ctx context.Context, cmd *agentv1.InstallCommand) error {
	job := run.job
	if cmd.ServiceDir == "" {
		return errors.New("installation requires a service directory")
	}
	update := job.Type == agentv1.AgentTaskType_AGENT_TASK_TYPE_UPDATE
	kind := task.TypeDeploy
	if update {
		kind = task.TypeUpdate
	}
	upload := func(output string) error { return uploadTaskLog(ctx, run.logs, output) }
	if err := upload(fmt.Sprintf("starting remote %s task for service=%s node=%s repo_revision=%s\n", kind, job.ServiceName, job.NodeId, job.RepoRevision)); err != nil {
		return err
	}
	var bundle *bundleResult
	if err := run.Step(task.StepRender, func() error {
		var err error
		bundle, err = downloadServiceBundle(ctx, run.bundles, run.cfg, run.TaskID, "", func() error {
			return reportTaskStepStateWithTimeout(ctx, run.reports, &agentv1.ReportStepRequest{AttemptId: run.TaskID, StepName: protoAgentTaskStepName(task.StepRender), Status: protoAgentTaskStatus(task.StatusRunning), BeforeInstall: true}, taskReportTimeout)
		})
		if err != nil {
			return err
		}
		return upload("render step completed after bundle download\n")
	}); err != nil {
		return err
	}
	meta, err := loadServiceTaskMeta(bundle.RootPath)
	if err != nil {
		return err
	}
	if !meta.IsConfigInfra() {
		var compose composeCommandConfig
		if update {
			if err := run.Step(task.StepPull, func() error {
				compose, _, err = loadComposeCommandConfig(bundle.RootPath)
				if err != nil {
					return err
				}
				return runComposePull(ctx, bundle.RootPath, compose, upload)
			}); err != nil {
				return err
			}
		}
		if err := run.Step(task.StepComposeUp, func() error {
			if !update {
				compose, _, err = loadComposeCommandConfig(bundle.RootPath)
				if err != nil {
					return err
				}
			}
			return runComposeUpForServiceTask(ctx, bundle.RootPath, compose, cmd.ComposeRecreateMode, upload)
		}); err != nil {
			return run.runtimeFailure(ctx, err)
		}
		reportServiceImageStatesBestEffort(ctx, run.reports, job, bundle.RootPath, false, run.logs)
	}
	if err := run.confirmInstall(ctx); err != nil {
		return err
	}
	if repo.CaddyManaged(repo.Service{Meta: meta}) {
		if err := run.Step(task.StepCaddySync, func() error {
			return syncServiceCaddyFile(ctx, run.cfg, cmd.ServiceDir, bundle.RootPath, upload)
		}); err != nil {
			return err
		}
	}
	return run.finishService(ctx, cmd.CaddyReloadDir)
}

func (run *agentExecution) runtimeFailure(ctx context.Context, err error) error {
	_ = reportServiceStatus(ctx, run.reports, run.cfg, run.job.ServiceName, observation.ServiceRuntimeError)
	return err
}

func (run *agentExecution) checkImages(ctx context.Context, cmd *agentv1.ImageCheckCommand) error {
	job := run.job
	if err := uploadTaskLog(ctx, run.logs, fmt.Sprintf("starting image check task for service=%s node=%s repo_revision=%s\n", job.ServiceName, job.NodeId, job.RepoRevision)); err != nil {
		return err
	}
	var root string
	var meta repo.ServiceMeta
	var checked *checkedServiceContainers
	if err := run.Step(task.StepRender, func() error {
		var err error
		root, _, err = resolveRepoRelativePath(run.cfg.RepoDir, cmd.ServiceDir, "service_dir")
		if err != nil {
			return err
		}
		meta, checked, err = run.checkServiceConsistency(ctx, cmd.ServiceDir, root)
		return err
	}); err != nil {
		return err
	}
	if err := run.Step(task.StepImageCheck, func() error {
		if meta.IsConfigInfra() {
			return uploadTaskLog(ctx, run.logs, "service declares infra.config; skipping image check\n")
		}
		observations, err := observeServiceImages(ctx, root, checked)
		if err != nil {
			return err
		}
		if err := reportServiceImageObservations(ctx, run.reports, job, observations, run.logs); err != nil {
			return err
		}
		discover := isImageDiscoveryNode(meta, job.NodeId)
		if cmd.Discover != nil {
			discover = cmd.GetDiscover()
		}
		if !discover {
			return uploadTaskLog(ctx, run.logs, "running image states reported; remote discovery runs on the first target node\n")
		}
		return run.reportImageChecks(ctx, root, meta, cmd)
	}); err != nil {
		return err
	}
	return uploadTaskLog(ctx, run.logs, "image check task finished successfully\n")
}

func isImageDiscoveryNode(meta repo.ServiceMeta, nodeID string) bool {
	return len(meta.Nodes) > 0 && strings.TrimSpace(meta.Nodes[0]) == nodeID
}

func (run *agentExecution) stop(ctx context.Context, cmd *agentv1.StopCommand) error {
	job := run.job
	root, err := run.localRoot(ctx, cmd.ServiceDir)
	if err != nil {
		return err
	}
	meta, err := loadServiceTaskMeta(root)
	if err != nil {
		return err
	}
	if strings.TrimSpace(meta.Name) != job.ServiceName || (cmd.Project != "" && repo.ComposeProjectName(meta.ProjectName, meta.Name) != cmd.Project) {
		return errors.New("local service identity does not match the stop task")
	}
	upload := func(output string) error { return uploadTaskLog(ctx, run.logs, output) }
	if err := upload(fmt.Sprintf("starting remote stop task for service=%s dir=%s\n", job.ServiceName, root)); err != nil {
		return err
	}
	if !meta.IsConfigInfra() {
		if err := run.Step(task.StepComposeDown, func() error {
			compose, _, err := loadComposeCommandConfig(root)
			if err != nil {
				return err
			}
			return runComposeDown(ctx, root, compose, upload)
		}); err != nil {
			return run.runtimeFailure(ctx, err)
		}
	}
	_ = reportServiceStatus(ctx, run.reports, run.cfg, job.ServiceName, observation.ServiceRuntimeStopped)
	name, err := caddyGeneratedFileName(cmd.ServiceDir)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(run.cfg.CaddyGeneratedDir(), name)); !errors.Is(err, os.ErrNotExist) {
		if err := run.Step(task.StepCaddySync, func() error {
			return removeServiceCaddyFile(ctx, run.cfg, cmd.ServiceDir, upload)
		}); err != nil {
			return err
		}
	}
	return run.finishService(ctx, cmd.CaddyReloadDir)
}

func (run *agentExecution) finishService(ctx context.Context, dir string) error {
	if dir != "" {
		if err := run.reloadCaddyStep(ctx, dir); err != nil {
			return err
		}
	}
	return uploadTaskLog(ctx, run.logs, "agent service steps completed\n")
}

func (run *agentExecution) restart(ctx context.Context, cmd *agentv1.ServiceDirectory) error {
	job := run.job
	var root string
	if err := run.Step(task.StepRender, func() error {
		var err error
		root, err = run.checkTaskServiceFiles(ctx, job.RepoRevision, cmd.ServiceDir)
		return err
	}); err != nil {
		return err
	}
	meta, err := loadServiceTaskMeta(root)
	if err != nil {
		return run.runtimeFailure(ctx, err)
	}
	upload := func(output string) error { return uploadTaskLog(ctx, run.logs, output) }
	if err := upload(fmt.Sprintf("starting remote restart task for service=%s dir=%s\n", job.ServiceName, root)); err != nil {
		return err
	}
	if meta.IsConfigInfra() {
		return run.runtimeFailure(ctx, fmt.Errorf("service %q declares infra.config and cannot be restarted", job.ServiceName))
	}
	compose, _, err := loadComposeCommandConfig(root)
	if err != nil {
		return err
	}
	if err := run.Step(task.StepComposeDown, func() error {
		return runComposeDown(ctx, root, compose, upload)
	}); err != nil {
		return run.runtimeFailure(ctx, err)
	}
	if err := run.Step(task.StepComposeUp, func() error {
		return runComposeUp(ctx, root, compose, upload)
	}); err != nil {
		return run.runtimeFailure(ctx, err)
	}
	_ = reportServiceStatus(ctx, run.reports, run.cfg, job.ServiceName, observation.ServiceRuntimeRunning)
	return upload("restart task finished successfully\n")
}

func (run *agentExecution) localRoot(ctx context.Context, dir string) (string, error) {
	var root string
	err := run.Step(task.StepRender, func() error {
		var err error
		root, err = localServiceRoot(run.cfg.RepoDir, run.job.ServiceName, dir)
		return err
	})
	return root, err
}

func loadServiceTaskMeta(serviceDir string) (repo.ServiceMeta, error) {
	return repo.LoadServiceMeta(filepath.Join(serviceDir, "composia-meta.yaml"))
}

func localServiceRoot(repoDir, serviceName, dir string) (string, error) {
	if dir == "" {
		return "", errors.New("task is missing service_dir")
	}
	serviceRoot, _, err := resolveRepoRelativePath(repoDir, dir, "service_dir")
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(serviceRoot, "composia-meta.yaml")); err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("service bundle for %q is not present on agent", serviceName)
		}
		return "", fmt.Errorf("stat service bundle for %q: %w", serviceName, err)
	}
	return serviceRoot, nil
}

// A config-only installation has no Compose step. Retry its receipt, never the installation.
func (run *agentExecution) confirmInstall(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, taskReportTimeout)
	defer cancel()
	for {
		err := reportServiceStatus(ctx, run.reports, run.cfg, run.job.ServiceName, observation.ServiceRuntimeRunning)
		if err == nil {
			return nil
		}
		switch connect.CodeOf(err) {
		case connect.CodeUnavailable, connect.CodeDeadlineExceeded, connect.CodeAborted, connect.CodeResourceExhausted:
			if sleepWithContext(ctx, 500*time.Millisecond) {
				continue
			}
			return fmt.Errorf("confirm service installation: %w", ctx.Err())
		default:
			return fmt.Errorf("confirm service installation: %w", err)
		}
	}
}

func reportServiceStatus(ctx context.Context, client agentv1connect.AgentReportServiceClient, cfg *config.AgentConfig, serviceName, runtimeStatus string) error {
	_, err := client.ReportServiceInstanceStatus(ctx, &agentv1.ReportServiceInstanceStatusRequest{
		ServiceName:   serviceName,
		NodeId:        cfg.NodeID,
		RuntimeStatus: runtimeStatus,
		ReportedAt:    timestamppb.Now(),
		AttemptId:     taskExecutionTaskID(ctx),
		ExecutionId:   taskExecutionID(ctx),
	})
	if err != nil {
		log.Printf("report service instance status failed: service=%s status=%s error=%v", serviceName, runtimeStatus, err)
	}
	return err
}
