package cli

import (
	"fmt"
	"strings"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
)

func (application *app) runTaskList(args []string) error {
	fs := newCommandFlagSet("task list")
	actionable := fs.Bool("actionable", false, "active operations and actionable failures, ignoring pagination")
	var statuses stringListFlag
	var services stringListFlag
	var nodes stringListFlag
	var types stringListFlag
	var excludeStatuses stringListFlag
	var excludeServices stringListFlag
	var excludeNodes stringListFlag
	var excludeTypes stringListFlag
	fs.Var(&statuses, "status", "status filter; repeat or comma-separate")
	fs.Var(&services, "service", "service name filter; repeat or comma-separate")
	fs.Var(&nodes, "node", "node ID filter; repeat or comma-separate")
	fs.Var(&types, "type", "task type filter; repeat or comma-separate")
	fs.Var(&excludeStatuses, "exclude-status", "status exclusion; repeat or comma-separate")
	fs.Var(&excludeServices, "exclude-service", "service exclusion; repeat or comma-separate")
	fs.Var(&excludeNodes, "exclude-node", "node exclusion; repeat or comma-separate")
	fs.Var(&excludeTypes, "exclude-type", "type exclusion; repeat or comma-separate")
	pageValues, _ := parsePageFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 0, commandUsageText("task list")); err != nil {
		return err
	}
	pageSize, page, err := pageValues()
	if err != nil {
		return err
	}
	response, err := application.client.tasks.ListTasks(application.ctx, &controllerv1.ListTasksRequest{
		ActionableOnly:     *actionable,
		Status:             taskStatusesFromTexts([]string(statuses)),
		ServiceName:        []string(services),
		NodeId:             []string(nodes),
		Type:               taskTypesFromTexts([]string(types)),
		ExcludeStatus:      taskStatusesFromTexts([]string(excludeStatuses)),
		ExcludeServiceName: []string(excludeServices),
		ExcludeNodeId:      []string(excludeNodes),
		ExcludeType:        taskTypesFromTexts([]string(excludeTypes)),
		PageSize:           pageSize,
		Page:               page,
	})
	if err != nil {
		return err
	}
	return application.printTaskList(response)
}

func (application *app) printTaskList(response *controllerv1.ListTasksResponse) error {
	if application.isJSONOutput() {
		return application.printMessage(response)
	}
	rows := make([][]string, 0, len(response.GetTasks()))
	for _, task := range response.GetTasks() {
		rows = append(rows, []string{
			task.GetTaskId(),
			taskTypeText(task.GetType()),
			taskStatusText(task.GetStatus()),
			task.GetServiceName(),
			task.GetNodeId(),
			formatProtoTimestamp(task.GetCreatedAt()),
			uintText(task.GetRound()), uintText(task.GetTotalCount()), uintText(task.GetSucceededCount()), uintText(task.GetFailedCount()),
			boolText(task.GetRetry().GetEnabled()), boolText(task.GetResumeSource().GetEnabled()), boolText(task.GetAcknowledgeMigration().GetEnabled()),
		})
	}
	if err := application.writeTable([]string{"TASK", "TYPE", "STATUS", "SERVICE", "NODE", "CREATED", "ROUND", "TOTAL", "OK", "FAILED", "RETRY", "RESUME SOURCE", "ACK MIGRATION"}, rows); err != nil {
		return err
	}
	return application.writeCount("total_count", response.GetTotalCount())
}

func (application *app) runTaskGet(args []string) error {
	if err := requireArgs(args, 1, "composia task get <task>"); err != nil {
		return err
	}
	response, err := application.client.tasks.GetTask(application.ctx, &controllerv1.GetTaskRequest{TaskId: args[0]})
	if err != nil {
		return err
	}
	if application.isJSONOutput() {
		return application.printMessage(response)
	}
	return application.printTaskDetail(response)
}

func (application *app) runTaskLogs(args []string) error {
	if err := requireArgs(args, 1, "composia task logs <task>"); err != nil {
		return err
	}
	return application.streamTaskLogs(application.ctx, args[0])
}

func (application *app) runTaskAgain(args []string) error {
	fs := newCommandFlagSet("task run-again")
	waitOptions := addWaitFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 1, "composia task run-again [--wait] [--follow] [--timeout duration] <task>"); err != nil {
		return err
	}
	response, err := application.client.tasks.RunTaskAgain(application.ctx, &controllerv1.RunTaskAgainRequest{TaskId: fs.Arg(0)})
	if err != nil {
		return err
	}
	return application.printTaskActionWithWait(response, waitOptions)
}

func (application *app) runTaskFailLost(args []string) error {
	fs := newCommandFlagSet("task fail-lost")
	errorSummary := fs.String("error-summary", "", "operator reconciliation summary")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 1, "composia task fail-lost [--error-summary text] <task>"); err != nil {
		return err
	}
	response, err := application.client.tasks.FailLostTaskExecution(application.ctx, &controllerv1.FailLostTaskExecutionRequest{TaskId: fs.Arg(0), ErrorSummary: *errorSummary})
	if err != nil {
		return err
	}
	return application.printTaskAction(response)
}

func (application *app) runTaskWait(args []string) error {
	fs := newCommandFlagSet("task wait")
	waitOptions := addWaitFlags(fs)
	*waitOptions.wait = true
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 1, "composia task wait [--follow] [--timeout duration] [--interval duration] <task>"); err != nil {
		return err
	}
	return application.waitTask(fs.Arg(0), waitOptions)
}

func (application *app) runTaskResolve(action string, args []string) error {
	fs := newCommandFlagSet("task " + action)
	var comment string
	if action == "approve" || action == "reject" {
		fs.StringVar(&comment, "comment", "", "operator comment")
	}
	var yes *bool
	if action != "reject" {
		yes = addYesFlag(fs)
	}
	var wait waitOptions
	if action != "reject" && action != "acknowledge-migration-reconciled" {
		wait = addWaitFlags(fs)
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 1, commandUsageText("task "+action)); err != nil {
		return err
	}
	id := fs.Arg(0)
	detail, err := application.client.tasks.GetTask(application.ctx, &controllerv1.GetTaskRequest{TaskId: id})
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
	var response *controllerv1.TaskActionResponse
	if action == "resume-source" {
		response, err = application.client.tasks.CreateMigrationRollback(application.ctx, &controllerv1.CreateMigrationRollbackRequest{TaskId: id, DeploySource: true})
	} else {
		response, err = application.client.tasks.ResolveTaskConfirmation(application.ctx, &controllerv1.ResolveTaskConfirmationRequest{TaskId: id, Decision: taskDecisionFromText(action), Comment: comment})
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

func (application *app) printTaskDetail(task *controllerv1.GetTaskResponse) error {
	if err := application.writeKV([][2]string{
		{"task_id", task.GetTaskId()},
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
		{"execution_state", task.GetExecutionState()},
		{"lease_expires_at", formatProtoTimestamp(task.GetLeaseExpiresAt())},
		{"created_at", formatProtoTimestamp(task.GetCreatedAt())},
		{"started_at", formatProtoTimestamp(task.GetStartedAt())},
		{"finished_at", formatProtoTimestamp(task.GetFinishedAt())},
		{"repo_revision", task.GetRepoRevision()},
		{"result_revision", task.GetResultRevision()},
		{"attempt_of_task_id", task.GetAttemptOfTaskId()},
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
	attempts := task.GetAttempts()
	for _, node := range task.GetNodes() {
		attempts = append(attempts, node.GetAttempts()...)
	}
	var rows [][]string
	if len(attempts) > 0 {
		for _, a := range attempts {
			rows = append(rows, []string{a.GetTaskId(), a.GetNodeId(), uintText(a.GetRound()), taskStatusText(a.GetStatus()), a.GetExecutionState(), a.GetRepoRevision(), a.GetResultRevision(), a.GetErrorSummary()})
		}
		if err := application.writeTable([]string{"ATTEMPT", "NODE", "ROUND", "STATUS", "EXECUTION", "REVISION", "RESULT", "ERROR"}, rows); err != nil {
			return err
		}
	} else {
		attempts = []*controllerv1.GetTaskResponse{task}
	}
	rows = nil
	for _, a := range attempts {
		for _, step := range a.GetSteps() {
			rows = append(rows, stepRow(a.GetTaskId(), step))
			for _, child := range step.GetSteps() {
				rows = append(rows, stepRow(step.GetTaskId(), child))
			}
		}
	}
	if len(rows) == 0 {
		return nil
	}
	return application.writeTable([]string{"TASK", "STEP", "STATUS", "STARTED", "FINISHED", "DELEGATED TASK"}, rows)
}

func stepRow(id string, step *controllerv1.TaskStepSummary) []string {
	return []string{id, taskStepNameText(step.GetStepName()), taskStatusText(step.GetStatus()), formatProtoTimestamp(step.GetStartedAt()), formatProtoTimestamp(step.GetFinishedAt()), step.GetTaskId()}
}
