package agent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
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
}

type agentWorkflow func(*agentExecution, context.Context) error

// Reject a missing or mismatched oneof before even reporting the first step.
func command[T any](get func(*agentv1.ExecutionOffer) *T, execute func(*agentExecution, context.Context, *T) error) agentWorkflow {
	return func(run *agentExecution, ctx context.Context) error {
		input := get(run.job)
		if input == nil {
			return fmt.Errorf("missing or mismatched command for %s", run.job.Type)
		}
		return execute(run, ctx, input)
	}
}

var (
	installWorkflow = command((*agentv1.ExecutionOffer).GetInstall, (*agentExecution).install)
	rusticWorkflow  = command((*agentv1.ExecutionOffer).GetRustic, (*agentExecution).rustic)
	dockerWorkflow  = command((*agentv1.ExecutionOffer).GetDocker, (*agentExecution).docker)
	agentWorkflows  = map[task.Type]agentWorkflow{
		task.TypeDeploy:                installWorkflow,
		task.TypeUpdate:                installWorkflow,
		task.TypeStop:                  command((*agentv1.ExecutionOffer).GetStop, (*agentExecution).stop),
		task.TypeRestart:               command((*agentv1.ExecutionOffer).GetRestart, (*agentExecution).restart),
		task.TypeBackup:                command((*agentv1.ExecutionOffer).GetBackup, (*agentExecution).backup),
		task.TypeRestore:               command((*agentv1.ExecutionOffer).GetRestore, (*agentExecution).restore),
		task.TypeImageCheck:            command((*agentv1.ExecutionOffer).GetImageCheck, (*agentExecution).checkImages),
		task.TypeCaddySync:             command((*agentv1.ExecutionOffer).GetCaddySync, (*agentExecution).syncCaddy),
		task.TypeCaddyReload:           command((*agentv1.ExecutionOffer).GetCaddyReload, (*agentExecution).reloadCaddy),
		task.TypePrune:                 command((*agentv1.ExecutionOffer).GetPrune, (*agentExecution).prune),
		task.TypeRusticInit:            rusticWorkflow,
		task.TypeRusticForget:          rusticWorkflow,
		task.TypeRusticPrune:           rusticWorkflow,
		task.TypeDockerStart:           dockerWorkflow,
		task.TypeDockerStop:            dockerWorkflow,
		task.TypeDockerRestart:         dockerWorkflow,
		task.TypeDockerRemoveContainer: dockerWorkflow,
		task.TypeDockerRemoveNetwork:   dockerWorkflow,
		task.TypeDockerRemoveVolume:    dockerWorkflow,
		task.TypeDockerRemoveImage:     dockerWorkflow,
	}
)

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
	job := run.job
	kind := task.Type(rpcutil.EnumName(job.GetType(), agentv1.AgentTaskType_name))
	if job.GetCommand() == nil {
		return errors.New("missing execution command")
	}
	step := agentTaskStepNameToTask(job.ParentStep)
	if cmd := job.GetMigration(); cmd != nil {
		if job.ParentAttemptId == "" || cmd.Checks == nil || cmd.ServiceDir == "" || !migrationStepMatches(kind, step) {
			return fmt.Errorf("invalid migration command for %s at %s", kind, step)
		}
		return run.migrate(ctx, cmd)
	}
	if job.ParentAttemptId != "" || job.ParentStep != 0 {
		// Only data protection children reuse a regular workflow during delegation.
		backup := kind == task.TypeBackup && step == task.StepBackup && job.GetBackup() != nil
		restore := kind == task.TypeRestore && step == task.StepRestore && job.GetRestore().GetMigrationRepositoryId() != ""
		if job.ParentAttemptId == "" || (!backup && !restore) {
			return fmt.Errorf("invalid delegated command for %s at %s", kind, step)
		}
	} else if job.GetBackup().GetMigration() != nil || job.GetRestore().GetMigrationRepositoryId() != "" {
		return errors.New("migration requires a delegated step")
	}
	workflow := agentWorkflows[kind]
	if workflow == nil {
		return fmt.Errorf("task type %s is not implemented", job.Type)
	}
	return workflow(run, ctx)
}

func migrationStepMatches(kind task.Type, step task.StepName) bool {
	switch kind {
	case task.TypeMigrate:
		return step == task.StepInit || step == task.StepRender
	case task.TypeStop:
		return step == task.StepComposeDown
	case task.TypeRestart, task.TypeDeploy:
		return step == task.StepComposeUp
	case task.TypeCaddySync:
		return step == task.StepCaddySync || step == task.StepCaddyReload
	default:
		return false
	}
}
