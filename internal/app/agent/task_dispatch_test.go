package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
)

func TestTaskWorkflowCoverage(t *testing.T) {
	t.Parallel()
	for value := range controllerv1.TaskType_name {
		if value == 0 {
			continue
		}
		kind := task.Type(rpcutil.EnumName(controllerv1.TaskType(value), controllerv1.TaskType_name))
		t.Run(string(kind), func(t *testing.T) {
			local := agentWorkflows[kind] != nil
			if local == task.IsControllerOwnedType(kind) {
				t.Fatalf("expected exactly one owner for %s", kind)
			}
			if local && protoAgentTaskType(kind) == 0 {
				t.Fatalf("agent cannot receive %s", kind)
			}
		})
	}
}

type lostAckReports struct {
	agentv1connect.AgentReportServiceClient
	results []agentv1.AgentTaskStatus
}

func (r *lostAckReports) ReportStep(context.Context, *agentv1.ReportStepRequest) (*agentv1.ReportStepResponse, error) {
	return &agentv1.ReportStepResponse{}, nil
}

func (r *lostAckReports) ReportExecution(_ context.Context, req *agentv1.ReportExecutionRequest) (*agentv1.ReportExecutionResponse, error) {
	r.results = append(r.results, req.Status)
	if len(r.results) == 1 {
		return nil, errors.New("lost acknowledgment")
	}
	return &agentv1.ReportExecutionResponse{}, nil
}

func TestAgentReplaysOutcomeNotWork(t *testing.T) {
	logFile := installFakeDocker(t)
	for _, tc := range []struct {
		params string
		status task.Status
	}{
		{`{"target":"images_all"}`, task.StatusSucceeded},
		{"{", task.StatusFailed},
	} {
		t.Run(string(tc.status), func(t *testing.T) {
			cfg := &config.AgentConfig{StateDir: t.TempDir()}
			job := &agentv1.ExecutionOffer{AttemptId: "prune", ExecutionId: "one", Type: protoAgentTaskType(task.TypePrune), ParamsJson: tc.params}
			rt := &taskExecutionRuntime{path: taskExecutionStatePath(cfg.StateDir), state: persistedTaskExecution{TaskID: job.AttemptId, ExecutionID: job.ExecutionId, Acknowledged: true}}
			reports := &lostAckReports{}
			err := runAgentTask(withTaskExecution(t.Context(), rt), nil, reports, cfg, job, nil, 0)
			if err == nil || len(reports.results) != 1 || reports.results[0] != protoAgentTaskStatus(tc.status) {
				t.Fatalf("first result: %v, %v", reports.results, err)
			}
			if err := recoverTaskExecution(t.Context(), cfg, nil, reports); err != nil {
				t.Fatal(err)
			}
			if len(reports.results) != 2 || reports.results[0] != reports.results[1] {
				t.Fatalf("replayed a different outcome: %v", reports.results)
			}
			if tc.status == task.StatusSucceeded && strings.Count(readAgentTestFile(t, logFile), "prune") != 1 {
				t.Fatal("repeated Docker mutation")
			}
		})
	}
}
