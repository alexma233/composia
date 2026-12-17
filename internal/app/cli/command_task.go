package cli

import (
	"fmt"
	"strings"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"github.com/spf13/cobra"
)

func (application *app) taskCommand() *cobra.Command {
	cmd := group("task", "Inspect task status, logs, confirmations, and reruns", application.taskListCommand(), application.taskFailLostCommand())
	for _, action := range []*cobra.Command{
		application.taskGetCommand(),
		application.taskLogsCommand(),
		application.taskWaitCommand(),
		application.taskAgainCommand(),
		application.taskResolveCommand("approve <task>", "Confirm validation and discard the temporary restore point"),
		application.taskResolveCommand("rollback <task>", "Roll back a restore, losing subsequent writes"),
		application.taskResolveCommand("resume-source <operation>", "Resume a verified source after an early migration failure"),
		application.taskResolveCommand("acknowledge-migration-reconciled <operation>", "Release the source guard after manual reconciliation without starting anything"),
		application.taskResolveCommand("reject <task>", "Reject a legacy confirmation (not a restore)"),
	} {
		action.ValidArgsFunction = application.complete(application.completeTaskIDs)
		cmd.AddCommand(action)
	}
	return cmd
}

func (application *app) taskListCommand() *cobra.Command {
	cmd := command("list", "List operations and standalone tasks", cobra.NoArgs)
	fs := cmd.Flags()
	actionable := fs.Bool("actionable", false, "active operations and actionable failures, ignoring pagination")
	statuses, excludeStatuses := addFilterFlags(cmd, "status")
	services, excludeServices := addFilterFlags(cmd, "service")
	nodes, excludeNodes := addFilterFlags(cmd, "node")
	types, excludeTypes := addFilterFlags(cmd, "type")
	pageSize, page := addPageFlags(cmd)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.tasks.ListOperations(application.ctx, &controllerv1.ListOperationsRequest{
			ActionableOnly:     *actionable,
			Status:             taskStatusesFromTexts(*statuses),
			ServiceName:        *services,
			NodeId:             *nodes,
			Type:               taskTypesFromTexts(*types),
			ExcludeStatus:      taskStatusesFromTexts(*excludeStatuses),
			ExcludeServiceName: *excludeServices,
			ExcludeNodeId:      *excludeNodes,
			ExcludeType:        taskTypesFromTexts(*excludeTypes),
			PageSize:           *pageSize,
			Page:               *page,
		})
		if err != nil {
			return err
		}
		return application.printTaskList(response)
	}
	return cmd
}

func (application *app) printTaskList(response *controllerv1.ListOperationsResponse) error {
	if application.isJSONOutput() {
		return application.printMessage(response)
	}
	rows := make([][]string, 0, len(response.GetOperations()))
	for _, task := range response.GetOperations() {
		rows = append(rows, []string{
			task.GetOperationId(),
			taskTypeText(task.GetType()),
			taskStatusText(task.GetStatus()),
			task.GetServiceName(),
			task.GetNodeId(),
			formatProtoTimestamp(task.GetCreatedAt()),
			uintText(task.GetRound()), uintText(task.GetTotalCount()), uintText(task.GetSucceededCount()), uintText(task.GetFailedCount()),
			boolText(task.GetRetry().GetEnabled()), boolText(task.GetResumeSource().GetEnabled()), boolText(task.GetAcknowledgeMigration().GetEnabled()),
		})
	}
	if err := application.writeTable([]string{"OPERATION", "TYPE", "STATUS", "SERVICE", "NODE", "CREATED", "ROUND", "TOTAL", "OK", "FAILED", "RETRY", "RESUME SOURCE", "ACK MIGRATION"}, rows); err != nil {
		return err
	}
	return application.writeCount("total_count", response.GetTotalCount())
}

func (application *app) taskGetCommand() *cobra.Command {
	cmd := command("get <task>", "Show one task", cobra.ExactArgs(1))

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.tasks.GetOperation(application.ctx, &controllerv1.GetOperationRequest{Id: args[0]})
		if err != nil {
			return err
		}
		if application.isJSONOutput() {
			return application.printMessage(response)
		}
		return application.printTaskDetail(response)
	}
	return cmd
}

func (application *app) taskLogsCommand() *cobra.Command {
	cmd := command("logs <task>", "Stream task logs", cobra.ExactArgs(1))

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return application.streamTaskLogs(application.ctx, args[0], nil)
	}
	return cmd
}

func (application *app) taskAgainCommand() *cobra.Command {
	cmd := command("run-again <task>", "Retry only eligible failed targets of an operation", cobra.ExactArgs(1))
	waitOptions := addWaitFlags(cmd)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.tasks.RetryOperation(application.ctx, &controllerv1.RetryOperationRequest{OperationId: args[0]})
		if err != nil {
			return err
		}
		return application.printTaskActionWithWait(response, waitOptions)
	}
	return cmd
}

func (application *app) taskFailLostCommand() *cobra.Command {
	cmd := command("fail-lost <execution>", "Fail a lost execution after reconciliation", cobra.ExactArgs(1))
	fs := cmd.Flags()
	errorSummary := fs.String("error-summary", "", "operator reconciliation summary")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.tasks.FailLostExecution(application.ctx, &controllerv1.FailLostExecutionRequest{ExecutionId: args[0], ErrorSummary: *errorSummary})
		if err != nil {
			return err
		}
		return application.printTaskAction(response)
	}
	return cmd
}

func (application *app) taskWaitCommand() *cobra.Command {
	cmd := command("wait <task>", "Wait for a task", cobra.ExactArgs(1))
	waitOptions := addWaitFlags(cmd)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return application.waitTask(args[0], waitOptions)
	}
	return cmd
}

func (application *app) taskResolveCommand(use, short string) *cobra.Command {
	cmd := command(use, short, cobra.ExactArgs(1))
	action := cmd.Name()
	fs := cmd.Flags()
	var comment string
	if action == "approve" || action == "reject" {
		fs.StringVar(&comment, "comment", "", "operator comment")
	}
	var yes *bool
	if action != "reject" {
		yes = addYesFlag(cmd)
	}
	var wait waitOptions
	if action != "reject" && action != "acknowledge-migration-reconciled" {
		wait = addWaitFlags(cmd)
	}

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return application.resolveTask(action, args[0], comment, yes, wait)
	}
	return cmd
}

func (application *app) resolveTask(action, id, comment string, yes *bool, wait waitOptions) error {
	detail, err := application.client.tasks.GetOperation(application.ctx, &controllerv1.GetOperationRequest{Id: id})
	if err != nil {
		return err
	}
	migration := detail.GetMigration()
	var warning string
	switch action {
	case "resume-source":
		if !migration.GetResumeSource().GetEnabled() {
			return fmt.Errorf("source resume is unavailable for %q", id)
		}
		warning = fmt.Sprintf("Resume %q on source %q and restore ingress after readiness. The target will not be changed.", detail.GetServiceName(), migration.GetSourceNodeId())
	case "acknowledge-migration-reconciled":
		if !migration.GetAcknowledgeMigration().GetEnabled() {
			return fmt.Errorf("migration reconciliation is unavailable for %q", id)
		}
		warning = fmt.Sprintf("Confirm that you stopped %q on target %q, reconciled all writes and selected source %q in Git. This only releases the source guard; incorrect acknowledgment risks dual writes and data loss.", detail.GetServiceName(), migration.GetTargetNodeId(), migration.GetSourceNodeId())
	case "rollback":
		if detail.GetType() != controllerv1.TaskType_TASK_TYPE_RESTORE {
			return fmt.Errorf("task %q is not a restore", id)
		}
		warning = fmt.Sprintf("Roll back restore %q on %q. New writes since restore will be lost.", id, detail.GetNodeId())
	case "approve", "reject":
		if detail.GetType() == controllerv1.TaskType_TASK_TYPE_RESTORE {
			if action == "reject" {
				return fmt.Errorf("restore %q requires approve or rollback", id)
			}
			warning = fmt.Sprintf("Confirm validation of restore %q on %q and delete its temporary rollback point.", id, detail.GetNodeId())
		}
	}
	if warning != "" {
		if err := application.confirmRecovery(warning, yes); err != nil {
			return err
		}
	}
	var response *controllerv1.OperationActionResponse
	if action == "resume-source" {
		response, err = application.client.tasks.CreateMigrationRollback(application.ctx, &controllerv1.CreateMigrationRollbackRequest{OperationId: id, DeploySource: true})
	} else {
		response, err = application.client.tasks.ResolveOperationConfirmation(application.ctx, &controllerv1.ResolveOperationConfirmationRequest{OperationId: id, Decision: taskDecisionFromText(action), Comment: comment})
	}
	if err != nil {
		return err
	}
	return application.printTaskActionWithWait(response, wait)
}

func (application *app) confirmRecovery(warning string, yes *bool) error {
	if yes != nil && *yes {
		_, err := fmt.Fprintln(application.errOut, warning)
		return err
	}
	return application.confirmDestructive(warning, yes)
}

func (application *app) printTaskDetail(task *controllerv1.Operation) error {
	if err := application.writeKV([][2]string{
		{"operation_id", task.GetOperationId()},
		{"round", uintText(task.GetRound())},
		{"total", uintText(task.GetTotalCount())},
		{"succeeded", uintText(task.GetSucceededCount())},
		{"failed", uintText(task.GetFailedCount())},
		{"retry_enabled", boolText(task.GetRetry().GetEnabled())},
		{"retry_reason", capabilityReasonText(task.GetRetry().GetReasonCode())},
		{"original_revision", task.GetOriginalRevision()},
		{"type", taskTypeText(task.GetType())},
		{"source", taskSourceText(task.GetSource())},
		{"service_name", task.GetServiceName()},
		{"node_id", task.GetNodeId()},
		{"status", taskStatusText(task.GetStatus())},
		{"created_at", formatProtoTimestamp(task.GetCreatedAt())},
		{"started_at", formatProtoTimestamp(task.GetStartedAt())},
		{"finished_at", formatProtoTimestamp(task.GetFinishedAt())},
		{"repo_revision", task.GetRepoRevision()},
		{"triggered_by", task.GetTriggeredBy()},
		{"error_summary", task.GetErrorSummary()},
	}); err != nil {
		return err
	}
	if restore := task.GetRestore(); restore != nil {
		if err := application.writeKV([][2]string{
			{"restore_mode", restore.GetMode()},
			{"action", restore.GetAction()},
			{"phase", restore.GetPhase()},
			{"backup_ids", strings.Join(restore.GetBackupIds(), ",")},
			{"targets", fmt.Sprint(restore.GetTargets())},
			{"source_revision", restore.GetSourceRevision()},
			{"previous_revision", restore.GetPreviousRevision()},
			{"was_running", boolText(restore.GetWasRunning())},
		}); err != nil {
			return err
		}
	}
	if m := task.GetMigration(); m != nil {
		if err := application.writeKV([][2]string{
			{"source_node", m.GetSourceNodeId()},
			{"source_runtime", m.GetSourceRuntime()},
			{"source_was_running", boolText(m.GetSourceWasRunning())},
			{"target_node", m.GetTargetNodeId()},
			{"target_runtime", m.GetTargetRuntime()},
			{"config_only", boolText(m.GetConfigOnly())},
			{"target_may_have_writes", boolText(m.GetTargetMayHaveWrites())},
			{"source_guarded", boolText(m.GetSourceGuarded())},
			{"resume_source_enabled", boolText(m.GetResumeSource().GetEnabled())},
			{"acknowledge_migration_enabled", boolText(m.GetAcknowledgeMigration().GetEnabled())},
			{"reconciled_by", m.GetReconciledBy()},
		}); err != nil {
			return err
		}
	}
	var attempts, executions, rows [][]string
	appendAttempt := func(a *controllerv1.Attempt) {
		attempts = append(attempts, []string{a.AttemptId, a.NodeId, uintText(a.Round), taskStatusText(a.Status), rpcutil.EnumName(a.Phase, controllerv1.AttemptPhase_name), a.RepoRevision, a.ResultRevision, a.PreviousAttemptId, a.ErrorSummary})
		for _, e := range a.Executions {
			executions = append(executions, []string{a.AttemptId, e.ExecutionId, rpcutil.EnumName(e.State, controllerv1.ExecutionState_name), formatProtoTimestamp(e.LeaseExpiresAt), taskStatusText(e.Result)})
		}
	}
	for _, a := range task.Attempts {
		appendAttempt(a)
		for _, step := range a.Steps {
			rows = append(rows, stepRow(a.AttemptId, step))
			if child := step.Delegated; child != nil {
				appendAttempt(child)
				for _, nested := range child.Steps {
					rows = append(rows, stepRow(child.AttemptId, nested))
				}
			}
		}
	}
	if len(attempts) > 0 {
		if err := application.writeTable([]string{"ATTEMPT", "NODE", "ROUND", "STATUS", "PHASE", "REVISION", "RESULT", "PREVIOUS", "ERROR"}, attempts); err != nil {
			return err
		}
	}
	if len(executions) > 0 {
		if err := application.writeTable([]string{"ATTEMPT", "EXECUTION", "STATE", "LEASE EXPIRES", "RESULT"}, executions); err != nil {
			return err
		}
	}
	if len(rows) == 0 {
		return nil
	}
	return application.writeTable([]string{"ATTEMPT", "STEP", "STATUS", "STARTED", "FINISHED", "DELEGATED ATTEMPT"}, rows)
}

func stepRow(id string, step *controllerv1.Step) []string {
	return []string{id, taskStepNameText(step.GetStepName()), taskStatusText(step.GetStatus()), formatProtoTimestamp(step.GetStartedAt()), formatProtoTimestamp(step.GetFinishedAt()), step.GetDelegated().GetAttemptId()}
}
