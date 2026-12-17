package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
)

type agentExecution struct {
	task.Workflow
	bundles agentv1connect.BundleServiceClient
	reports agentv1connect.AgentReportServiceClient
	cfg     *config.AgentConfig
	job     *agentv1.ExecutionOffer
	logs    *taskLogUploader
	params  controllerTaskParams
}

var agentWorkflows = map[task.Type]func(*agentExecution, context.Context) error{
	task.TypeDeploy:                (*agentExecution).install,
	task.TypeUpdate:                (*agentExecution).install,
	task.TypeStop:                  (*agentExecution).stop,
	task.TypeRestart:               (*agentExecution).restart,
	task.TypeBackup:                (*agentExecution).backup,
	task.TypeRestore:               (*agentExecution).restore,
	task.TypeImageCheck:            (*agentExecution).checkImages,
	task.TypeCaddySync:             (*agentExecution).syncCaddy,
	task.TypeCaddyReload:           (*agentExecution).reloadCaddy,
	task.TypePrune:                 (*agentExecution).prune,
	task.TypeRusticInit:            (*agentExecution).rustic,
	task.TypeRusticForget:          (*agentExecution).rustic,
	task.TypeRusticPrune:           (*agentExecution).rustic,
	task.TypeDockerStart:           (*agentExecution).docker,
	task.TypeDockerStop:            (*agentExecution).docker,
	task.TypeDockerRestart:         (*agentExecution).docker,
	task.TypeDockerRemoveContainer: (*agentExecution).docker,
	task.TypeDockerRemoveNetwork:   (*agentExecution).docker,
	task.TypeDockerRemoveVolume:    (*agentExecution).docker,
	task.TypeDockerRemoveImage:     (*agentExecution).docker,
}

func executePulledTaskWithTimeout(ctx context.Context, bundles agentv1connect.BundleServiceClient, reports agentv1connect.AgentReportServiceClient, cfg *config.AgentConfig, job *agentv1.ExecutionOffer, timeout time.Duration) error {
	logs := newTaskLogUploader(reports, job.GetAttemptId(), job.GetExecutionId())
	defer func() {
		if err := logs.Close(); err != nil {
			log.Printf("close task log uploader: %v", err)
		}
	}()
	return runAgentTask(ctx, bundles, reports, cfg, job, logs, timeout)
}

func runAgentTask(ctx context.Context, bundles agentv1connect.BundleServiceClient, reports agentv1connect.AgentReportServiceClient, cfg *config.AgentConfig, job *agentv1.ExecutionOffer, logs *taskLogUploader, timeout time.Duration) error {
	work := ctx
	if timeout > 0 {
		var cancel context.CancelFunc
		work, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	run := &agentExecution{bundles: bundles, reports: reports, cfg: cfg, job: job, logs: logs}
	run.TaskID = job.GetAttemptId()
	run.Save = func(step task.Step, cause error) error {
		return run.reportStep(work, step, cause)
	}
	err := run.dispatch(work)
	if err == nil {
		// A lost acknowledgment must replay the stored success, never issue a second, conflicting result.
		return reportTaskCompletion(ctx, reports, run.TaskID, task.StatusSucceeded, "")
	}
	if ctx.Err() != nil {
		// Only an unfinished restore needs journal recovery. Replaying cleanup can stop a healthy service.
		if rt := taskExecutionFromContext(ctx); rt != nil && (rt.state.Restore == nil || errors.Is(err, errRestoreRecovered)) {
			return errors.Join(err, rt.storeCompletion(completion{Status: task.StatusFailed, ErrorSummary: err.Error(), FinishedAt: time.Now().UTC()}))
		}
		return err
	}
	summary := err.Error()
	if errors.Is(work.Err(), context.DeadlineExceeded) {
		summary = fmt.Sprintf("task exceeded execution timeout of %s", timeout)
		err = fmt.Errorf("%s: %w", summary, err)
	}
	if reportErr := reportTaskCompletion(context.WithoutCancel(ctx), reports, run.TaskID, task.StatusFailed, summary); reportErr != nil {
		return fmt.Errorf("%w (report failed: %w)", err, reportErr)
	}
	return err
}

func (run *agentExecution) dispatch(ctx context.Context) error {
	params, err := decodeTaskParams(run.job.ParamsJson)
	if err != nil {
		return err
	}
	run.params = params
	kind := task.Type(rpcutil.EnumName(run.job.Type, agentv1.AgentTaskType_name))
	if params.Migration != nil {
		switch kind {
		case task.TypeMigrate, task.TypeStop, task.TypeRestart, task.TypeDeploy, task.TypeCaddySync:
			return run.migrate(ctx)
		case task.TypeBackup, task.TypeRestore:
			// These keep their own data-protection checks while delegated.
		default:
			return fmt.Errorf("invalid migration task type %s", kind)
		}
	}
	workflow := agentWorkflows[kind]
	if workflow == nil {
		return fmt.Errorf("task type %s is not implemented", run.job.Type)
	}
	return workflow(run, ctx)
}

type pruneTaskParams struct {
	Target string `json:"target"`
}

type rusticMaintenanceTaskParams struct {
	ServiceDir  string `json:"service_dir,omitempty"`
	ServiceName string `json:"service_name,omitempty"`
	DataName    string `json:"data_name,omitempty"`
	RepoWide    bool   `json:"repo_wide,omitempty"`
}

func parsePruneParams(pulledTask *agentv1.ExecutionOffer) pruneTaskParams {
	paramsJSON := pulledTask.GetParamsJson()
	if paramsJSON == "" {
		return pruneTaskParams{Target: "all"}
	}
	var params pruneTaskParams
	if err := json.Unmarshal([]byte(paramsJSON), &params); err != nil {
		return pruneTaskParams{Target: "all"}
	}
	if params.Target == "" {
		params.Target = "all"
	}
	return params
}

func parseRusticMaintenanceParams(pulledTask *agentv1.ExecutionOffer) (rusticMaintenanceTaskParams, error) {
	paramsJSON := pulledTask.GetParamsJson()
	if paramsJSON == "" {
		return rusticMaintenanceTaskParams{}, nil
	}
	var params rusticMaintenanceTaskParams
	if err := json.Unmarshal([]byte(paramsJSON), &params); err != nil {
		return rusticMaintenanceTaskParams{}, fmt.Errorf("decode rustic maintenance task params: %w", err)
	}
	return params, nil
}

func decodeTaskParams(paramsJSON string) (controllerTaskParams, error) {
	if paramsJSON == "" {
		return controllerTaskParams{}, nil
	}
	var params controllerTaskParams
	if err := json.Unmarshal([]byte(paramsJSON), &params); err != nil {
		return controllerTaskParams{}, fmt.Errorf("decode task params: %w", err)
	}
	return params, nil
}

type controllerTaskParams struct {
	Migration             *backup.Migration              `json:"migration,omitempty"`
	SourceNodeID          string                         `json:"source_node_id,omitempty"`
	TargetNodeID          string                         `json:"target_node_id,omitempty"`
	StopProject           string                         `json:"stop_project,omitempty"`
	RusticRevision        string                         `json:"rustic_revision,omitempty"`
	DiscoveryNodes        []string                       `json:"discovery_nodes,omitempty"`
	ServiceDirs           []string                       `json:"service_dirs,omitempty"`
	ImageNames            []string                       `json:"image_names,omitempty"`
	ImageCheckBatchID     string                         `json:"image_check_batch_id,omitempty"`
	SemverAllow           []string                       `json:"semver_allow,omitempty"`
	ForgeCandidates       map[string][]string            `json:"forge_candidates,omitempty"`
	ForgeCandidateSources map[string]map[string][]string `json:"forge_candidate_sources,omitempty"`
	FullRebuild           bool                           `json:"full_rebuild,omitempty"`
	ComposeRecreateMode   string                         `json:"compose_recreate_mode,omitempty"`
	CaddyReloadDir        string                         `json:"caddy_reload_dir,omitempty"`
}
