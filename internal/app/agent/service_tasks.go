package agent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func installTaskBundle(ctx context.Context, bundleClient agentv1connect.BundleServiceClient, client agentv1connect.AgentReportServiceClient, cfg *config.AgentConfig, pulledTask *agentv1.AgentTask, logUploader *taskLogUploader) (*bundleResult, error) {
	var bundle *bundleResult
	if err := executeTaskStep(ctx, client, logUploader, pulledTask.GetTaskId(), task.StepRender, func() error {
		var err error
		bundle, err = downloadServiceBundle(ctx, bundleClient, cfg, pulledTask.GetTaskId(), "", func() error {
			return reportTaskStepStateWithTimeout(ctx, client, &agentv1.ReportTaskStepStateRequest{TaskId: pulledTask.GetTaskId(), StepName: protoAgentTaskStepName(task.StepRender), Status: protoAgentTaskStatus(task.StatusRunning), BeforeInstall: true}, taskReportTimeout)
		})
		if err != nil {
			return err
		}
		return uploadTaskLog(ctx, logUploader, "render step completed after bundle download\n")
	}); err != nil {
		return nil, err
	}
	return bundle, nil
}

func executeDeployTask(ctx context.Context, bundleClient agentv1connect.BundleServiceClient, client agentv1connect.AgentReportServiceClient, cfg *config.AgentConfig, pulledTask *agentv1.AgentTask, logUploader *taskLogUploader) error {
	params, err := decodeTaskParams(pulledTask.GetParamsJson())
	if err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	if err := uploadTaskLog(ctx, logUploader, fmt.Sprintf("starting remote deploy task for service=%s node=%s repo_revision=%s\n", pulledTask.GetServiceName(), pulledTask.GetNodeId(), pulledTask.GetRepoRevision())); err != nil {
		return err
	}
	bundle, err := installTaskBundle(ctx, bundleClient, client, cfg, pulledTask, logUploader)
	if err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	serviceMeta, err := loadServiceTaskMeta(bundle.RootPath)
	if err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	if !serviceMeta.IsConfigInfra() {
		if err := executeTaskStep(ctx, client, logUploader, pulledTask.GetTaskId(), task.StepComposeUp, func() error {
			compose, _, err := loadComposeCommandConfig(bundle.RootPath)
			if err != nil {
				return err
			}
			return runComposeUpForServiceTask(ctx, bundle.RootPath, compose, params, func(output string) error {
				return uploadTaskLog(ctx, logUploader, output)
			})
		}); err != nil {
			return failServiceTask(ctx, client, cfg, pulledTask, err)
		}
	}
	if !serviceMeta.IsConfigInfra() {
		reportServiceImageStatesBestEffort(ctx, client, pulledTask, bundle.RootPath, false, logUploader)
	}
	if err := reportServiceStatus(ctx, client, cfg, pulledTask.GetServiceName(), store.ServiceRuntimeRunning); err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	if repo.CaddyManaged(repo.Service{Meta: serviceMeta}) {
		if err := executeCaddySyncStep(ctx, client, cfg, pulledTask, logUploader, bundle.RootPath); err != nil {
			return failTask(ctx, client, pulledTask.GetTaskId(), err)
		}
	}
	return finishAgentServiceOperation(ctx, client, cfg, pulledTask.GetTaskId(), params.CaddyReloadDir, logUploader)
}

func executeUpdateTask(ctx context.Context, bundleClient agentv1connect.BundleServiceClient, client agentv1connect.AgentReportServiceClient, cfg *config.AgentConfig, pulledTask *agentv1.AgentTask, logUploader *taskLogUploader) error {
	params, err := decodeTaskParams(pulledTask.GetParamsJson())
	if err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	if err := uploadTaskLog(ctx, logUploader, fmt.Sprintf("starting remote update task for service=%s node=%s repo_revision=%s\n", pulledTask.GetServiceName(), pulledTask.GetNodeId(), pulledTask.GetRepoRevision())); err != nil {
		return err
	}
	bundle, err := installTaskBundle(ctx, bundleClient, client, cfg, pulledTask, logUploader)
	if err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	serviceMeta, err := loadServiceTaskMeta(bundle.RootPath)
	if err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	if !serviceMeta.IsConfigInfra() {
		var compose composeCommandConfig
		upload := func(output string) error { return uploadTaskLog(ctx, logUploader, output) }
		if err := executeTaskStep(ctx, client, logUploader, pulledTask.GetTaskId(), task.StepPull, func() error {
			var err error
			compose, _, err = loadComposeCommandConfig(bundle.RootPath)
			if err != nil {
				return err
			}
			return runComposePull(ctx, bundle.RootPath, compose, upload)
		}); err != nil {
			return failTask(ctx, client, pulledTask.GetTaskId(), err)
		}
		if err := executeTaskStep(ctx, client, logUploader, pulledTask.GetTaskId(), task.StepComposeUp, func() error {
			return runComposeUpForServiceTask(ctx, bundle.RootPath, compose, params, upload)
		}); err != nil {
			return failServiceTask(ctx, client, cfg, pulledTask, err)
		}
		reportServiceImageStatesBestEffort(ctx, client, pulledTask, bundle.RootPath, false, logUploader)
	}
	if err := reportServiceStatus(ctx, client, cfg, pulledTask.GetServiceName(), store.ServiceRuntimeRunning); err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	if repo.CaddyManaged(repo.Service{Meta: serviceMeta}) {
		if err := executeCaddySyncStep(ctx, client, cfg, pulledTask, logUploader, bundle.RootPath); err != nil {
			return failTask(ctx, client, pulledTask.GetTaskId(), err)
		}
	}
	return finishAgentServiceOperation(ctx, client, cfg, pulledTask.GetTaskId(), params.CaddyReloadDir, logUploader)
}

func executeImageCheckTask(ctx context.Context, bundleClient agentv1connect.BundleServiceClient, client agentv1connect.AgentReportServiceClient, cfg *config.AgentConfig, pulledTask *agentv1.AgentTask, logUploader *taskLogUploader) error {
	if err := uploadTaskLog(ctx, logUploader, fmt.Sprintf("starting image check task for service=%s node=%s repo_revision=%s\n", pulledTask.GetServiceName(), pulledTask.GetNodeId(), pulledTask.GetRepoRevision())); err != nil {
		return err
	}
	var serviceRoot string
	var serviceMeta repo.ServiceMeta
	var checked *checkedServiceContainers
	if err := executeTaskStep(ctx, client, logUploader, pulledTask.GetTaskId(), task.StepRender, func() error {
		var err error
		serviceRoot, _, err = resolveRepoRelativePath(cfg.RepoDir, pulledTask.GetServiceDir(), "service_dir")
		if err != nil {
			return err
		}
		serviceMeta, checked, err = checkServiceConsistency(ctx, bundleClient, client, pulledTask, serviceRoot)
		return err
	}); err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	if err := executeTaskStep(ctx, client, logUploader, pulledTask.GetTaskId(), task.StepImageCheck, func() error {
		if serviceMeta.IsConfigInfra() {
			return uploadTaskLog(ctx, logUploader, "service declares infra.config; skipping image check\n")
		}
		observations, err := observeServiceImages(ctx, serviceRoot, checked)
		if err != nil {
			return err
		}
		if err := reportServiceImageObservations(ctx, client, pulledTask, observations, logUploader); err != nil {
			return err
		}
		params, err := decodeTaskParams(pulledTask.GetParamsJson())
		if err != nil {
			return err
		}
		if len(params.DiscoveryNodes) > 0 {
			serviceMeta.Nodes = params.DiscoveryNodes
		}
		if !isImageDiscoveryNode(serviceMeta, pulledTask.GetNodeId()) {
			return uploadTaskLog(ctx, logUploader, "running image states reported; remote discovery runs on the first target node\n")
		}
		return reportServiceImageUpdateChecks(ctx, client, pulledTask, serviceRoot, serviceMeta, logUploader)
	}); err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	if err := uploadTaskLog(ctx, logUploader, "image check task finished successfully\n"); err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	return reportTaskCompletion(ctx, client, pulledTask.GetTaskId(), task.StatusSucceeded, "")
}

func isImageDiscoveryNode(meta repo.ServiceMeta, nodeID string) bool {
	return len(meta.Nodes) > 0 && strings.TrimSpace(meta.Nodes[0]) == nodeID
}

func executeStopTask(ctx context.Context, bundleClient agentv1connect.BundleServiceClient, client agentv1connect.AgentReportServiceClient, cfg *config.AgentConfig, pulledTask *agentv1.AgentTask, logUploader *taskLogUploader) error {
	params, err := decodeTaskParams(pulledTask.GetParamsJson())
	if err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	serviceRoot, err := prepareLocalServiceTask(ctx, client, cfg, pulledTask, logUploader)
	if err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	serviceMeta, err := loadServiceTaskMeta(serviceRoot)
	if err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	if strings.TrimSpace(serviceMeta.Name) != pulledTask.GetServiceName() || (params.StopProject != "" && repo.ComposeProjectName(serviceMeta.ProjectName, serviceMeta.Name) != params.StopProject) {
		return failTask(ctx, client, pulledTask.GetTaskId(), errors.New("local service identity does not match the stop task"))
	}
	if err := uploadTaskLog(ctx, logUploader, fmt.Sprintf("starting remote stop task for service=%s dir=%s\n", pulledTask.GetServiceName(), serviceRoot)); err != nil {
		return err
	}
	if !serviceMeta.IsConfigInfra() {
		if err := executeTaskStep(ctx, client, logUploader, pulledTask.GetTaskId(), task.StepComposeDown, func() error {
			compose, _, err := loadComposeCommandConfig(serviceRoot)
			if err != nil {
				return err
			}
			return runComposeDown(ctx, serviceRoot, compose, func(output string) error {
				return uploadTaskLog(ctx, logUploader, output)
			})
		}); err != nil {
			return failServiceTask(ctx, client, cfg, pulledTask, err)
		}
	}
	if err := reportServiceStatus(ctx, client, cfg, pulledTask.GetServiceName(), store.ServiceRuntimeStopped); err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	name, err := caddyGeneratedFileName(pulledTask.GetServiceDir())
	if err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	if _, err := os.Stat(filepath.Join(cfg.CaddyGeneratedDir(), name)); !errors.Is(err, os.ErrNotExist) {
		if err := executeTaskStep(ctx, client, logUploader, pulledTask.GetTaskId(), task.StepCaddySync, func() error {
			return removeServiceCaddyFile(ctx, cfg, pulledTask.GetServiceDir(), func(output string) error {
				return uploadTaskLog(ctx, logUploader, output)
			})
		}); err != nil {
			return failTask(ctx, client, pulledTask.GetTaskId(), err)
		}
	}
	return finishAgentServiceOperation(ctx, client, cfg, pulledTask.GetTaskId(), params.CaddyReloadDir, logUploader)
}

func finishAgentServiceOperation(ctx context.Context, client agentv1connect.AgentReportServiceClient, cfg *config.AgentConfig, taskID, reloadDir string, logUploader *taskLogUploader) error {
	if reloadDir != "" {
		if err := executeCaddyReloadStep(ctx, client, cfg, taskID, reloadDir, logUploader); err != nil {
			return failTask(ctx, client, taskID, err)
		}
	}
	_ = uploadTaskLog(ctx, logUploader, "agent service steps completed\n")
	return reportTaskCompletion(ctx, client, taskID, task.StatusSucceeded, "")
}

func executeRestartTask(ctx context.Context, bundleClient agentv1connect.BundleServiceClient, client agentv1connect.AgentReportServiceClient, cfg *config.AgentConfig, pulledTask *agentv1.AgentTask, logUploader *taskLogUploader) error {
	var serviceRoot string
	if err := executeTaskStep(ctx, client, logUploader, pulledTask.GetTaskId(), task.StepRender, func() error {
		var err error
		serviceRoot, err = checkTaskServiceFiles(ctx, bundleClient, client, cfg.RepoDir, pulledTask, pulledTask.GetServiceDir())
		return err
	}); err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	serviceMeta, err := loadServiceTaskMeta(serviceRoot)
	if err != nil {
		return failServiceTask(ctx, client, cfg, pulledTask, err)
	}
	if err := uploadTaskLog(ctx, logUploader, fmt.Sprintf("starting remote restart task for service=%s dir=%s\n", pulledTask.GetServiceName(), serviceRoot)); err != nil {
		return err
	}
	if serviceMeta.IsConfigInfra() {
		err := fmt.Errorf("service %q declares infra.config and cannot be restarted", pulledTask.GetServiceName())
		return failServiceTask(ctx, client, cfg, pulledTask, err)
	}
	compose, _, err := loadComposeCommandConfig(serviceRoot)
	if err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	if err := executeTaskStep(ctx, client, logUploader, pulledTask.GetTaskId(), task.StepComposeDown, func() error {
		return runComposeDown(ctx, serviceRoot, compose, func(output string) error {
			return uploadTaskLog(ctx, logUploader, output)
		})
	}); err != nil {
		return failServiceTask(ctx, client, cfg, pulledTask, err)
	}
	if err := executeTaskStep(ctx, client, logUploader, pulledTask.GetTaskId(), task.StepComposeUp, func() error {
		return runComposeUp(ctx, serviceRoot, compose, func(output string) error {
			return uploadTaskLog(ctx, logUploader, output)
		})
	}); err != nil {
		return failServiceTask(ctx, client, cfg, pulledTask, err)
	}
	if err := reportServiceStatus(ctx, client, cfg, pulledTask.GetServiceName(), store.ServiceRuntimeRunning); err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	if err := uploadTaskLog(ctx, logUploader, "restart task finished successfully\n"); err != nil {
		return failTask(ctx, client, pulledTask.GetTaskId(), err)
	}
	return reportTaskCompletion(ctx, client, pulledTask.GetTaskId(), task.StatusSucceeded, "")
}

func prepareLocalServiceTask(ctx context.Context, client agentv1connect.AgentReportServiceClient, cfg *config.AgentConfig, pulledTask *agentv1.AgentTask, logUploader *taskLogUploader) (string, error) {
	var root string
	err := executeTaskStep(ctx, client, logUploader, pulledTask.GetTaskId(), task.StepRender, func() error {
		var err error
		root, err = localServiceRoot(cfg.RepoDir, pulledTask, nil)
		return err
	})
	return root, err
}

func loadServiceTaskMeta(serviceDir string) (repo.ServiceMeta, error) {
	return repo.LoadServiceMeta(filepath.Join(serviceDir, "composia-meta.yaml"))
}

func localServiceRoot(repoDir string, pulledTask *agentv1.AgentTask, bundle *bundleResult) (string, error) {
	if bundle != nil && bundle.RootPath != "" {
		return bundle.RootPath, nil
	}
	if pulledTask.GetServiceDir() == "" {
		return "", errors.New("task is missing service_dir")
	}
	serviceRoot, _, err := resolveRepoRelativePath(repoDir, pulledTask.GetServiceDir(), "service_dir")
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(serviceRoot, "composia-meta.yaml")); err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("service bundle for %q is not present on agent", pulledTask.GetServiceName())
		}
		return "", fmt.Errorf("stat service bundle for %q: %w", pulledTask.GetServiceName(), err)
	}
	return serviceRoot, nil
}

func reportServiceStatus(ctx context.Context, client agentv1connect.AgentReportServiceClient, cfg *config.AgentConfig, serviceName, runtimeStatus string) error {
	_, err := client.ReportServiceInstanceStatus(ctx, &agentv1.ReportServiceInstanceStatusRequest{
		ServiceName:   serviceName,
		NodeId:        cfg.NodeID,
		RuntimeStatus: runtimeStatus,
		ReportedAt:    timestamppb.Now(),
		TaskId:        taskExecutionTaskID(ctx),
		ExecutionId:   taskExecutionID(ctx),
	})
	if err != nil {
		log.Printf("report service instance status failed: service=%s status=%s error=%v", serviceName, runtimeStatus, err)
	}
	return nil
}
