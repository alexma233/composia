package controller

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"connectrpc.com/connect/v2/connectinprocess"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func seedAttempt(ctx context.Context, db *store.DB, a task.Attempt) (task.Attempt, error) {
	id := a.OperationID
	if id == "" {
		id = a.TaskID
	}
	return db.StartOperation(ctx, task.Operation{OperationID: id, Type: a.Type, ServiceName: a.ServiceName, Source: a.Source, TriggeredBy: a.TriggeredBy, CreatedAt: a.CreatedAt}, a, store.TaskAdmissionConstraints{})
}

func TestOperationServiceListTasks(t *testing.T) {
	t.Parallel()

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "alpha"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 4, 17, 59, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}

	if _, err := seedAttempt(ctx, db, task.Attempt{
		TaskID:      "task-1",
		Type:        task.TypeDeploy,
		Source:      task.SourceCLI,
		ServiceName: "alpha",
		NodeID:      "main",
		Status:      task.StatusSucceeded,
		CreatedAt:   time.Date(2026, 4, 4, 16, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("create first task: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{
		TaskID:      "task-2",
		Type:        task.TypeBackup,
		Source:      task.SourceCLI,
		ServiceName: "alpha",
		NodeID:      "main",
		Status:      task.StatusFailed,
		CreatedAt:   time.Date(2026, 4, 4, 16, 5, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("create second task: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterOperationServiceHandler(rpcServer, &taskServer{db: db})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewOperationServiceClient(connect.NewClient(connecthttp.NewTransport(
		httpServer.Client(),
		httpServer.URL,
		connecthttp.WithReadMaxBytes(0),
	), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken),
	))

	response, err := client.ListOperations(ctx, &controllerv1.ListOperationsRequest{ServiceName: []string{"alpha"}, PageSize: 1})
	if err != nil {
		t.Fatalf("list tasks: %v", err)
	}
	if len(response.GetOperations()) != 1 {
		t.Fatalf("expected 1 task, got %d", len(response.GetOperations()))
	}
	if response.GetOperations()[0].GetOperationId() != "task-2" {
		t.Fatalf("expected newest task task-2, got %q", response.GetOperations()[0].GetOperationId())
	}
	if response.GetTotalCount() != 2 {
		t.Fatalf("expected total count 2, got %d", response.GetTotalCount())
	}

	filtered, err := client.ListOperations(ctx, &controllerv1.ListOperationsRequest{NodeId: []string{"main"}, Type: []controllerv1.TaskType{controllerv1.TaskType_TASK_TYPE_DEPLOY}, PageSize: 10})
	if err != nil {
		t.Fatalf("list filtered tasks: %v", err)
	}
	if len(filtered.GetOperations()) != 1 || filtered.GetOperations()[0].GetOperationId() != "task-1" {
		t.Fatalf("unexpected filtered task list: %+v", filtered.GetOperations())
	}
}

func TestOperationServiceGetTaskReturnsSteps(t *testing.T) {
	t.Parallel()

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "alpha"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	createdAt := time.Date(2026, 4, 4, 16, 0, 0, 0, time.UTC)
	startedAt := createdAt.Add(1 * time.Minute)
	finishedAt := createdAt.Add(2 * time.Minute)
	if _, err := seedAttempt(ctx, db, task.Attempt{
		TaskID:      "task-origin",
		Type:        task.TypeDeploy,
		Source:      task.SourceCLI,
		ServiceName: "alpha",
		NodeID:      "main",
		Status:      task.StatusSucceeded,
		CreatedAt:   createdAt.Add(-10 * time.Minute),
	}); err != nil {
		t.Fatalf("create origin task fixture: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{
		TaskID:          "task-detail",
		Type:            task.TypeDeploy,
		Source:          task.SourceCLI,
		TriggeredBy:     "test-client",
		ServiceName:     "alpha",
		NodeID:          "main",
		Status:          task.StatusSucceeded,
		CreatedAt:       createdAt,
		StartedAt:       &startedAt,
		FinishedAt:      &finishedAt,
		RepoRevision:    "deadbeef",
		ResultRevision:  "feedface",
		AttemptOfTaskID: "task-origin",
		LogPath:         "/tmp/task-detail.log",
	}); err != nil {
		t.Fatalf("create task detail fixture: %v", err)
	}
	if err := db.UpsertTaskStep(ctx, task.Step{TaskID: "task-detail", StepName: task.StepRender, Status: task.StatusSucceeded, StartedAt: &startedAt, FinishedAt: &finishedAt}); err != nil {
		t.Fatalf("insert task step: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterOperationServiceHandler(rpcServer, &taskServer{db: db})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewOperationServiceClient(connect.NewClient(connecthttp.NewTransport(
		httpServer.Client(),
		httpServer.URL,
		connecthttp.WithReadMaxBytes(0),
	), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken),
	))

	response, err := client.GetOperation(ctx, &controllerv1.GetOperationRequest{Id: "task-detail"})
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if response.GetOperationId() != "task-detail" || response.GetRepoRevision() != "deadbeef" {
		t.Fatalf("unexpected task detail response: %+v", response)
	}
	if len(response.Attempts[0].GetSteps()) != 1 || response.Attempts[0].GetSteps()[0].GetStepName() != controllerv1.TaskStepName_TASK_STEP_NAME_RENDER {
		t.Fatalf("unexpected task step response: %+v", response.Attempts[0].GetSteps())
	}
	if response.GetTriggeredBy() != "test-client" {
		t.Fatalf("expected triggered_by test-client, got %q", response.GetTriggeredBy())
	}
	if response.Attempts[0].GetResultRevision() != "feedface" {
		t.Fatalf("expected result_revision feedface, got %q", response.Attempts[0].GetResultRevision())
	}
	if response.Attempts[0].GetPreviousAttemptId() != "task-origin" {
		t.Fatalf("expected attempt_of_task_id task-origin, got %q", response.Attempts[0].GetPreviousAttemptId())
	}
}

func TestOperationServiceTailOperationLogsStreamsExistingAndNewContent(t *testing.T) {
	t.Parallel()

	logDir := t.TempDir()
	logPath := filepath.Join(logDir, "task.log")
	if err := os.WriteFile(logPath, []byte("hello\n"), 0o600); err != nil {
		t.Fatalf("write initial log file: %v", err)
	}

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "alpha"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-log-tail", Status: task.StatusRunning, Phase: task.PhasePreparing, Type: task.TypeUpdate, Source: task.SourceCLI, ServiceName: "alpha", NodeID: "main", LogPath: logPath, CreatedAt: time.Date(2026, 4, 4, 16, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("create task log tail fixture: %v", err)
	}
	childLog := filepath.Join(logDir, "backup.log")
	if _, err := db.DelegateStep(ctx, task.Attempt{TaskID: "task-backup-log", ParentTaskID: "task-log-tail", ParentStep: task.StepBackup, Type: task.TypeBackup, Source: task.SourceCLI, ServiceName: "alpha", NodeID: "main", LogPath: childLog}); err != nil {
		t.Fatal(err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterOperationServiceHandler(rpcServer, &taskServer{db: db})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewOperationServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	streamCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream, err := client.TailOperationLogs(streamCtx, &controllerv1.TailOperationLogsRequest{Id: "task-log-tail"})
	if err != nil {
		t.Fatalf("tail task logs: %v", err)
	}
	defer func() { _ = stream.Close() }()

	msg, err := stream.Receive()
	if err != nil {
		t.Fatalf("expected first log chunk, got err=%v", err)
	}
	if msg.GetContent() != "hello\n" {
		t.Fatalf("unexpected first log chunk %q", msg.GetContent())
	}

	if err := os.WriteFile(logPath, []byte("hello\nworld\n"), 0o600); err != nil {
		t.Fatalf("append log content: %v", err)
	}
	msg, err = stream.Receive()
	if err != nil {
		t.Fatalf("expected second log chunk, got err=%v", err)
	}
	if msg.GetContent() != "world\n" {
		t.Fatalf("unexpected second log chunk %q", msg.GetContent())
	}
	if err := os.WriteFile(childLog, []byte("backup output\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	msg, err = stream.Receive()
	if err != nil || !strings.Contains(msg.GetContent(), "backup output\n") {
		t.Fatalf("expected child output in the same stream, got %q, %v", msg.GetContent(), err)
	}
	cancel()
}

func TestOperationServiceRetryOperationCreatesNewPendingTask(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithService(t, repoDir, "alpha", "main")
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create task log dir: %v", err)
	}

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "alpha"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 4, 17, 59, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}
	fp := seedAppliedService(t, db, repoDir, "alpha")
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-old", OperationID: "op-old", RepoRevision: mustCurrentRevision(t, repoDir), Plan: mustTaskParams(t, `{"service_dir":"alpha","stop_project":"alpha","fingerprint":"`+fp+`"}`), Type: task.TypeDeploy, Source: task.SourceCLI, ServiceName: "alpha", NodeID: "main", Status: task.StatusFailed, CreatedAt: time.Date(2026, 4, 4, 18, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("create old task: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})

	rpcServer := connect.NewServer(interceptor)

	cfg := &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}}
	catalog := newCatalogWorkspace(db, cfg)
	controllerv1connect.RegisterOperationServiceHandler(rpcServer, &taskServer{db: db, cfg: cfg, availableNodeIDs: catalog.availableNodeIDs, catalog: catalog})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewOperationServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	response, err := client.RetryOperation(ctx, &controllerv1.RetryOperationRequest{OperationId: "task-old"})
	if err != nil {
		t.Fatalf("run task again: %v", err)
	}
	if response.GetAttemptId() == "" || response.GetAttemptId() == "task-old" {
		t.Fatalf("expected new task ID, got %q", response.GetAttemptId())
	}
	if response.GetStatus() != controllerv1.TaskStatus_TASK_STATUS_PENDING {
		t.Fatalf("expected pending rerun task, got %q", response.GetStatus())
	}
	detail, err := db.GetTask(ctx, response.GetAttemptId())
	if err != nil {
		t.Fatalf("get rerun task: %v", err)
	}
	if detail.Record.AttemptOfTaskID != "task-old" {
		t.Fatalf("expected attempt_of_task_id task-old, got %q", detail.Record.AttemptOfTaskID)
	}
}

func TestOperationServiceRetryOperationSupportsBackup(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"alpha/composia-meta.yaml":  "name: alpha\nnodes: [main]\ndata_protect:\n  data:\n    - name: config\n      backup: {strategy: files.copy, include: [./config]}\nbackup:\n  data:\n    - name: config\n",
		"rustic/composia-meta.yaml": "name: rustic\nnodes:\n  - main\ninfra:\n  rustic:\n    compose_service: rustic\n",
	})
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create task log dir: %v", err)
	}

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "alpha", "rustic"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 4, 17, 59, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}
	rusticFP := seedAppliedService(t, db, repoDir, "rustic")
	fp := seedAppliedService(t, db, repoDir, "alpha")
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-backup", OperationID: "op-backup", Type: task.TypeBackup, Source: task.SourceCLI, ServiceName: "alpha", NodeID: "main", Status: task.StatusFailed, RepoRevision: mustCurrentRevision(t, repoDir), Plan: mustTaskParams(t, `{"service_dir":"alpha","fingerprint":"`+fp+`","rustic_dir":"rustic","rustic_fingerprint":"`+rusticFP+`","data_names":["config"]}`), CreatedAt: time.Date(2026, 4, 4, 18, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("create backup task: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})

	rpcServer := connect.NewServer(interceptor)

	cfg := &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}}
	catalog := newCatalogWorkspace(db, cfg)
	controllerv1connect.RegisterOperationServiceHandler(rpcServer, &taskServer{db: db, cfg: cfg, availableNodeIDs: catalog.availableNodeIDs, catalog: catalog})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewOperationServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	response, err := client.RetryOperation(ctx, &controllerv1.RetryOperationRequest{OperationId: "task-backup"})
	if err != nil {
		t.Fatalf("rerun backup task: %v", err)
	}
	if response.GetAttemptId() == "" || response.GetAttemptId() == "task-backup" {
		t.Fatalf("expected new backup task ID, got %q", response.GetAttemptId())
	}
	backupDetail, err := db.GetTask(ctx, response.GetAttemptId())
	if err != nil {
		t.Fatalf("get rerun backup task: %v", err)
	}
	if backupDetail.Record.Type != task.TypeBackup {
		t.Fatalf("expected rerun type backup, got %q", backupDetail.Record.Type)
	}
	if backupDetail.Record.AttemptOfTaskID != "task-backup" {
		t.Fatalf("expected attempt_of_task_id task-backup, got %q", backupDetail.Record.AttemptOfTaskID)
	}
}

func TestOperationServiceResolveOperationConfirmationApproveRequeuesMigrateTask(t *testing.T) {
	t.Parallel()

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "alpha"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	logDir := t.TempDir()
	logPath := filepath.Join(logDir, "task.log")
	startedAt := time.Date(2026, 4, 4, 19, 0, 0, 0, time.UTC)
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-migrate", Type: task.TypeMigrate, Source: task.SourceCLI, ServiceName: "alpha", Status: task.StatusAwaitingConfirmation, LogPath: logPath, CreatedAt: startedAt.Add(-time.Minute), StartedAt: &startedAt}); err != nil {
		t.Fatalf("create migrate task: %v", err)
	}
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		t.Fatalf("create log file: %v", err)
	}
	if err := db.UpsertTaskStep(ctx, task.Step{TaskID: "task-migrate", StepName: task.StepAwaitingConfirmation, Status: task.StatusAwaitingConfirmation, StartedAt: &startedAt}); err != nil {
		t.Fatalf("create awaiting step: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterOperationServiceHandler(rpcServer, &taskServer{db: db, taskQueue: newTaskQueueNotifier()})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewOperationServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	response, err := client.ResolveOperationConfirmation(ctx, &controllerv1.ResolveOperationConfirmationRequest{OperationId: "task-migrate", Decision: controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_APPROVE})
	if err != nil {
		t.Fatalf("resolve task confirmation: %v", err)
	}
	if response.GetStatus() != controllerv1.TaskStatus_TASK_STATUS_PENDING {
		t.Fatalf("expected pending status, got %q", response.GetStatus())
	}
	detail, err := db.GetTask(ctx, "task-migrate")
	if err != nil {
		t.Fatalf("get migrate task: %v", err)
	}
	if detail.Record.Status != task.StatusPending {
		t.Fatalf("expected pending task, got %q", detail.Record.Status)
	}
	if !hasTaskStepStatus(detail.Steps, task.StepAwaitingConfirmation, task.StatusSucceeded) {
		t.Fatalf("expected awaiting_confirmation step to be succeeded, got %+v", detail.Steps)
	}
	logContent, err := os.ReadFile(detail.Record.LogPath)
	if err != nil {
		t.Fatalf("read task log: %v", err)
	}
	if len(logContent) == 0 {
		t.Fatalf("expected confirmation log entry")
	}
}

func TestOperationServiceResolveOperationConfirmationRejectCancelsMigrateTask(t *testing.T) {
	t.Parallel()

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "alpha"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	logDir := t.TempDir()
	logPath := filepath.Join(logDir, "task.log")
	startedAt := time.Date(2026, 4, 4, 19, 0, 0, 0, time.UTC)
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-migrate-reject", Type: task.TypeMigrate, Source: task.SourceCLI, ServiceName: "alpha", Status: task.StatusAwaitingConfirmation, LogPath: logPath, CreatedAt: startedAt.Add(-time.Minute), StartedAt: &startedAt}); err != nil {
		t.Fatalf("create migrate task: %v", err)
	}
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		t.Fatalf("create log file: %v", err)
	}
	if err := db.UpsertTaskStep(ctx, task.Step{TaskID: "task-migrate-reject", StepName: task.StepAwaitingConfirmation, Status: task.StatusAwaitingConfirmation, StartedAt: &startedAt}); err != nil {
		t.Fatalf("create awaiting step: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterOperationServiceHandler(rpcServer, &taskServer{db: db, taskQueue: newTaskQueueNotifier()})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewOperationServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	response, err := client.ResolveOperationConfirmation(ctx, &controllerv1.ResolveOperationConfirmationRequest{OperationId: "task-migrate-reject", Decision: controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_REJECT})
	if err != nil {
		t.Fatalf("resolve task confirmation: %v", err)
	}
	if response.GetStatus() != controllerv1.TaskStatus_TASK_STATUS_CANCELLED {
		t.Fatalf("expected cancelled status, got %q", response.GetStatus())
	}
	detail, err := db.GetTask(ctx, "task-migrate-reject")
	if err != nil {
		t.Fatalf("get migrate task: %v", err)
	}
	if detail.Record.Status != task.StatusCancelled {
		t.Fatalf("expected cancelled task, got %q", detail.Record.Status)
	}
	if detail.Record.ErrorSummary != "manual verification rejected" {
		t.Fatalf("unexpected error summary %q", detail.Record.ErrorSummary)
	}
	if !hasTaskStepStatus(detail.Steps, task.StepAwaitingConfirmation, task.StatusCancelled) {
		t.Fatalf("expected awaiting_confirmation step to be cancelled, got %+v", detail.Steps)
	}
}

func TestOperationServiceCreateMigrationRollbackRejectsLegacyActions(t *testing.T) {
	t.Parallel()

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "alpha"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	logDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create task log dir: %v", err)
	}
	logPath := filepath.Join(logDir, "task.log")
	inputPlan := task.Plan{ServiceDir: "alpha", SourceNodeID: "main", TargetNodeID: "edge"}
	startedAt := time.Date(2026, 4, 4, 19, 0, 0, 0, time.UTC)
	finishedAt := startedAt.Add(time.Minute)
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-migrate-cancelled", Type: task.TypeMigrate, Source: task.SourceCLI, ServiceName: "alpha", Status: task.StatusCancelled, Plan: inputPlan, RepoRevision: "rev-1", LogPath: logPath, CreatedAt: startedAt.Add(-time.Minute), StartedAt: &startedAt, FinishedAt: &finishedAt}); err != nil {
		t.Fatalf("create migrate task: %v", err)
	}
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		t.Fatalf("create log file: %v", err)
	}
	for _, stepName := range []task.StepName{task.StepComposeDown, task.StepComposeUp, task.StepDNSUpdate} {
		if err := db.UpsertTaskStep(ctx, task.Step{TaskID: "task-migrate-cancelled", StepName: stepName, Status: task.StatusSucceeded, StartedAt: &startedAt, FinishedAt: &finishedAt}); err != nil {
			t.Fatalf("create step %s: %v", stepName, err)
		}
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterOperationServiceHandler(rpcServer, &taskServer{db: db, cfg: &config.ControllerConfig{LogDir: logDir}, taskQueue: newTaskQueueNotifier()})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewOperationServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	_, err := client.CreateMigrationRollback(ctx, &controllerv1.CreateMigrationRollbackRequest{OperationId: "task-migrate-cancelled", RollbackDns: true, DeploySource: true, StopTarget: true})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("unsafe legacy rollback accepted: %v", err)
	}
}

func TestOperationLogFailureDoesNotDispatch(t *testing.T) {
	t.Parallel()
	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := t.Context()
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first.log"), filepath.Join(dir, "second.log")
	if err := os.WriteFile(second, []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := admitOperation(ctx, db, task.Operation{OperationID: "blocked", Type: task.TypePrune, Source: task.SourceCLI},
		[]task.Attempt{{LogPath: first, NodeID: "main"}, {LogPath: second, NodeID: "edge"}}, store.TaskAdmissionConstraints{})
	if !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected log collision: %v", err)
	}
	if _, err := db.CurrentOperation(ctx, "blocked"); !errors.Is(err, store.ErrTaskNotFound) {
		t.Fatalf("unexpected dispatch: %v", err)
	}
	if _, err := os.Stat(first); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphan log: %v", err)
	}
	if content, err := fs.ReadFile(os.DirFS(dir), "second.log"); err != nil || string(content) != "existing" {
		t.Fatalf("lost existing log: %q %v", content, err)
	}
}

func TestOperationLogStreamDrainsWithoutWaitingForLostBackup(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	parent, err := seedAttempt(ctx, db, task.Attempt{OperationID: "op", TaskID: "update", Type: task.TypeUpdate, Source: task.SourceCLI, NodeID: "main", Phase: task.PhasePreparing, Plan: task.Plan{UpdateBackup: true}, Status: task.StatusRunning, LogPath: filepath.Join(dir, "op")})
	if err != nil {
		t.Fatal(err)
	}
	child, err := db.DelegateStep(ctx, task.Attempt{ParentTaskID: parent.TaskID, ParentStep: task.StepBackup, NodeID: "main", Type: task.TypeBackup, LogPath: filepath.Join(dir, "child")})
	if err != nil {
		t.Fatal(err)
	}
	grant := acceptNodeTask(t, ctx, db, "main")
	if _, lost, err := db.SweepExpiredTaskExecutions(ctx, time.Now().Add(time.Hour)); err != nil || lost != 1 {
		t.Fatalf("lost grant: %d %v", lost, err)
	}
	if err := db.CompleteTask(ctx, parent.TaskID, task.StatusFailed, time.Now(), "timeout"); err != nil {
		t.Fatal(err)
	}
	if err := appendTaskLogRaw(child.LogPath, "last child line\n"); err != nil {
		t.Fatal(err)
	}
	server := connect.NewServer()
	controllerv1connect.RegisterOperationServiceHandler(server, &taskServer{db: db})
	client := controllerv1connect.NewOperationServiceClient(connect.NewClient(connectinprocess.New(server)))
	streamCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	stream, err := client.TailOperationLogs(streamCtx, &controllerv1.TailOperationLogsRequest{Id: "op"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	line, err := stream.Receive()
	if err != nil || !strings.Contains(line.Content, "last child line") {
		t.Fatalf("missing child logs: %v %v", line, err)
	}
	if _, err := stream.Receive(); !errors.Is(err, io.EOF) {
		t.Fatalf("failed operation kept streaming: %v", err)
	}
	direct, err := client.TailOperationLogs(streamCtx, &controllerv1.TailOperationLogsRequest{Id: child.TaskID})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = direct.Close() }()
	if _, err := direct.Receive(); err != nil {
		t.Fatal(err)
	}
	if err := appendTaskLogRaw(child.LogPath, "after parent failure\n"); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteTaskExecution(ctx, child.TaskID, grant.ExecutionID, task.StatusSucceeded, time.Now(), ""); err != nil {
		t.Fatal(err)
	}
	line, err = direct.Receive()
	if err != nil || !strings.Contains(line.Content, "after parent failure") {
		t.Fatalf("direct stream closed early: %v %v", line, err)
	}
}
