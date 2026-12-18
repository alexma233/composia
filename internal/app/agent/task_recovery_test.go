package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/backup"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

// Keep the real SQLite lease transitions and inject only the lost network responses.
type recoveryClient struct {
	agentv1connect.AgentExecutionServiceClient
	agentv1connect.AgentReportServiceClient
	db      *store.DB
	offline bool
}

func (r *recoveryClient) AcknowledgeExecution(ctx context.Context, req *agentv1.AcknowledgeExecutionRequest) (*agentv1.AcknowledgeExecutionResponse, error) {
	if err := r.db.AcknowledgeTaskExecution(ctx, req.AttemptId, req.ExecutionId, time.Now(), time.Now().Add(time.Minute)); err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err.Error())
	}
	return &agentv1.AcknowledgeExecutionResponse{}, nil
}

func (r *recoveryClient) RenewExecutionLease(ctx context.Context, req *agentv1.RenewExecutionLeaseRequest) (*agentv1.RenewExecutionLeaseResponse, error) {
	if r.offline {
		return nil, connect.NewError(connect.CodeUnavailable, "offline")
	}
	if err := r.db.RenewTaskExecution(ctx, req.AttemptId, req.ExecutionId, time.Now(), time.Now().Add(time.Minute)); err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err.Error())
	}
	return &agentv1.RenewExecutionLeaseResponse{}, nil
}

func (r *recoveryClient) ReportExecution(ctx context.Context, req *agentv1.ReportExecutionRequest) (*agentv1.ReportExecutionResponse, error) {
	if req.Status != protoAgentTaskStatus(task.StatusFailed) {
		return nil, errors.New("recovery must not replay work")
	}
	return &agentv1.ReportExecutionResponse{}, r.db.CompleteTaskExecution(ctx, req.AttemptId, req.ExecutionId, task.StatusFailed, time.Now(), req.ErrorSummary)
}

func (r *recoveryClient) ReportBackupResult(ctx context.Context, req *agentv1.ReportBackupResultRequest) (*agentv1.ReportBackupResultResponse, error) {
	if _, err := r.db.ValidateTaskExecution(ctx, req.AttemptId, req.ExecutionId, "main"); err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err.Error())
	}
	return nil, errors.New("unexpected live backup grant")
}

func lostGrant(t *testing.T, kind task.Type, params task.Plan) (*recoveryClient, task.Attempt) {
	t.Helper()
	ctx := t.Context()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncControllerConfig(ctx, []string{"main"}, map[string][]string{"app": {"main"}}); err != nil {
		t.Fatal(err)
	}
	_, err = db.StartOperation(ctx, task.Operation{Type: kind, Source: task.SourceCLI, ServiceName: "app"}, task.Attempt{NodeID: "main", Plan: params}, store.TaskAdmissionConstraints{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Add(-time.Hour)
	a, err := db.ClaimNextPendingTaskForNode(ctx, "main", now, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AcknowledgeTaskExecution(ctx, a.TaskID, a.ExecutionID, now, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if offered, lost, err := db.SweepExpiredTaskExecutions(ctx, time.Now()); err != nil || offered != 0 || lost != 1 {
		t.Fatalf("sweep: %d %d %v", offered, lost, err)
	}
	return &recoveryClient{db: db}, a
}

func TestRecoveryAfterLostRestoreACK(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"apply", "confirm", "rollback"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			client, a := lostGrant(t, task.TypeRestore, task.Plan{Restore: &backup.RestorePlan{Mode: backup.ModeDataOnly, Action: action}})
			cfg := &config.AgentConfig{StateDir: t.TempDir(), NodeID: "main"}
			path := taskExecutionStatePath(cfg.StateDir)
			if err := persistTaskExecution(path, persistedTaskExecution{TaskID: a.TaskID, ExecutionID: a.ExecutionID}); err != nil {
				t.Fatal(err)
			}
			client.offline = true
			if err := recoverTaskExecution(ctx, cfg, client, client); connect.CodeOf(err) != connect.CodeUnavailable {
				t.Fatalf("lost ACK not reconciled: %v", err)
			}
			if state, err := loadTaskExecution(path); err != nil || state.ExecutionID != a.ExecutionID {
				t.Fatalf("lost journal: %+v %v", state, err)
			}
			client.offline = false
			if err := recoverTaskExecution(ctx, cfg, client, client); err != nil {
				t.Fatal(err)
			}
			want := task.StatusAwaitingConfirmation
			if action == "apply" {
				want = task.StatusFailed
			}
			d, err := client.db.GetTask(ctx, a.TaskID)
			if err != nil || d.Record.Status != want || d.Record.ExecutionState != task.ExecutionCompleted || d.Record.ExecutionID != a.ExecutionID {
				t.Fatalf("unresolved restore: %+v %v", d.Record, err)
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("journal retained after completion")
			}
		})
	}
}

func TestReconciledBackupArchivesResultsBeforeReady(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	client, a := lostGrant(t, task.TypeBackup, task.Plan{})
	cfg := &config.AgentConfig{StateDir: t.TempDir(), NodeID: "main"}
	path := taskExecutionStatePath(cfg.StateDir)
	state := persistedTaskExecution{TaskID: a.TaskID, ExecutionID: a.ExecutionID, Acknowledged: true, BackupResults: []persistedBackupResult{{DataName: "db", ArtifactRef: "snapshot", Status: task.StatusSucceeded}}}
	if err := persistTaskExecution(path, state); err != nil {
		t.Fatal(err)
	}
	if _, err := client.db.FailLostExecution(ctx, a.ExecutionID, time.Now(), "reconciled"); err != nil {
		t.Fatal(err)
	}
	client.offline = true
	control := &nodeControl{ready: make(chan struct{}, 1)}
	if err := control.waitAndRunTask(ctx, ctx, client, nil, client, cfg); connect.CodeOf(err) != connect.CodeUnavailable || len(control.ready) != 0 {
		t.Fatalf("transient interruption: %v", err)
	}
	client.offline = false
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- control.waitAndRunTask(runCtx, ctx, client, nil, client, cfg) }()
	select {
	case <-control.ready:
	case err := <-done:
		t.Fatalf("recovery failed: %v", err)
	case <-time.After(time.Second):
		t.Fatal("agent never announced readiness")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(cfg.StateDir, "task-execution-conflict-*.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("archives: %v %v", files, err)
	}
	saved, err := loadTaskExecution(files[0])
	if err != nil || saved.ExecutionID != a.ExecutionID || len(saved.BackupResults) != 1 || saved.BackupResults[0].ArtifactRef != "snapshot" {
		t.Fatalf("lost evidence: %+v %v", saved, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stale journal still active")
	}
}

type installReceiptClient struct {
	*recoveryClient
	installs, receipts int
	published          task.StepName
	permanent          bool
}

func (r *installReceiptClient) ReportStep(ctx context.Context, req *agentv1.ReportStepRequest) (*agentv1.ReportStepResponse, error) {
	if req.BeforeInstall {
		r.installs++
		return &agentv1.ReportStepResponse{}, r.db.BeginServiceInstall(ctx, req.AttemptId, req.ExecutionId, "main")
	}
	step := agentTaskStepNameToTask(req.StepName)
	if step == task.StepCaddySync || step == task.StepCaddyReload {
		r.published = step
		if r.receipts != 2 {
			return nil, errors.New("publication preceded install confirmation")
		}
	}
	err := r.db.UpsertTaskStep(ctx, task.Step{TaskID: req.AttemptId, ExecutionID: req.ExecutionId, StepName: step, Status: task.Status(agentTaskStatusText(req.Status))})
	return &agentv1.ReportStepResponse{}, err
}

func (r *installReceiptClient) ReportServiceInstanceStatus(ctx context.Context, req *agentv1.ReportServiceInstanceStatusRequest) (*agentv1.ReportServiceInstanceStatusResponse, error) {
	r.receipts++
	if r.permanent {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "grant rejected")
	}
	if r.receipts == 1 {
		return nil, connect.NewError(connect.CodeUnavailable, "lost before commit")
	}
	err := r.db.ReportExecutionRuntime(ctx, req.AttemptId, req.ExecutionId, req.ServiceName, req.NodeId, req.RuntimeStatus, time.Now())
	return &agentv1.ReportServiceInstanceStatusResponse{}, err
}

func TestConfigInstallRequiresReceiptBeforePublication(t *testing.T) {
	for _, tc := range []struct {
		kind task.Type
		fail task.StepName
	}{
		{task.TypeDeploy, task.StepCaddySync}, {task.TypeUpdate, task.StepCaddyReload}, {task.TypeDeploy, ""},
	} {
		t.Run(string(tc.kind)+"/"+string(tc.fail), func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			db, err := store.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			if err := db.SyncControllerConfig(ctx, []string{"main"}, map[string][]string{"app": {"main"}}); err != nil {
				t.Fatal(err)
			}
			params := task.Plan{ServiceDir: "app", Fingerprint: "fp", CaddyReloadDir: "missing"}
			_, err = db.StartOperation(ctx, task.Operation{Type: tc.kind, Source: task.SourceCLI, ServiceName: "app"}, task.Attempt{NodeID: "main", RepoRevision: "deadbeef", Plan: params}, store.TaskAdmissionConstraints{})
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			a, err := db.ClaimNextPendingTaskForNode(ctx, "main", now, now.Add(time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			if err := db.AcknowledgeTaskExecution(ctx, a.TaskID, a.ExecutionID, now, now.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			files := map[string]string{"app/composia-meta.yaml": "name: app\nnodes: [main]\ninfra:\n  config: {}\nnetwork:\n  caddy:\n    enabled: true\n    source: ./app.caddy\n"}
			if tc.fail != task.StepCaddySync {
				files["app/app.caddy"] = "app.example.com {}\n"
			}
			server := connect.NewServer()
			agentv1connect.RegisterBundleServiceHandler(server, bundleTestServer{expectedTaskID: a.TaskID, bundle: buildBundleArchive(t, files), responseServiceName: "app", responseRelativeRoot: "app"})
			bundles := agentv1connect.NewBundleServiceClient(connect.NewClient(connectinprocess.New(server)))
			reports := &installReceiptClient{recoveryClient: &recoveryClient{db: db}, permanent: tc.fail == ""}
			cfg := &config.AgentConfig{NodeID: "main", RepoDir: t.TempDir(), StateDir: t.TempDir()}
			rt := &taskExecutionRuntime{path: taskExecutionStatePath(cfg.StateDir), state: persistedTaskExecution{TaskID: a.TaskID, ExecutionID: a.ExecutionID, Acknowledged: true}}
			job := &agentv1.ExecutionOffer{AttemptId: a.TaskID, ExecutionId: a.ExecutionID, Type: protoAgentTaskType(tc.kind), ServiceName: "app", NodeId: "main", RepoRevision: a.RepoRevision, Command: &agentv1.ExecutionOffer_Install{Install: &agentv1.InstallCommand{ServiceDir: "app", CaddyReloadDir: "missing"}}}
			err = runAgentTask(withTaskExecution(ctx, rt), bundles, reports, cfg, job, nil, 0)
			if err == nil || reports.installs != 1 || reports.published != tc.fail {
				t.Fatalf("installation repeated or invalid publication: %d %s %v", reports.installs, reports.published, err)
			}
			op, err := db.GetOperation(ctx, a.OperationID)
			if err != nil || op.Status != task.StatusFailed {
				t.Fatalf("unexpected outcome: %+v %v", op, err)
			}
			s, err := db.GetServiceInstanceSnapshot(ctx, "app", "main")
			if err != nil {
				t.Fatal(err)
			}
			if tc.fail == "" {
				if !s.ApplicationUnknown || reports.receipts != 1 {
					t.Fatalf("accepted rejected receipt: %+v", s)
				}
			} else if reports.receipts != 2 || s.ApplicationUnknown || s.AppliedRevision != a.RepoRevision || s.RuntimeStatus != store.ServiceRuntimeRunning {
				t.Fatalf("publication lost confirmed installation: %+v", s)
			}
		})
	}
}
