//nolint:goconst
package controller

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"github.com/libdns/libdns"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestAgentPullAndReportTaskFlow(t *testing.T) {
	t.Parallel()

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	repoDir := t.TempDir()
	createGitRepoWithContent(t, repoDir, map[string]string{
		"demo/composia-meta.yaml": "name: demo\nnodes:\n  - main\nnetwork:\n  dns:\n    provider: cloudflare\n    hostname: demo.example.com\n  caddy:\n    enabled: true\n    source: ./demo.caddy\n",
		"edge/composia-meta.yaml": "name: edge\nnodes:\n  - main\ninfra:\n  caddy:\n    compose_service: caddy\n    config_dir: /etc/caddy\n",
	})
	logDir := filepath.Join(t.TempDir(), "logs")
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create task log dir: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 4, 16, 59, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}
	if err := syncDeclaredServicesForTests(ctx, db, "demo", "edge"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	revision := currentRevision(t, repoDir)
	paramsJSON, err := json.Marshal(serviceTaskParams{ServiceDir: "demo", Fingerprint: "demo-fingerprint", PublishService: true, CaddyReloadDir: "edge"})
	if err != nil {
		t.Fatalf("marshal deploy task params: %v", err)
	}
	logPath := filepath.Join(t.TempDir(), "logs", "task.log")
	if _, err := db.CreateTask(ctx, task.Record{
		TaskID:       "task-remote",
		Type:         task.TypeDeploy,
		Source:       task.SourceWeb,
		ServiceName:  "demo",
		NodeID:       "main",
		CreatedAt:    time.Date(2026, 4, 4, 17, 0, 0, 0, time.UTC),
		ParamsJSON:   string(paramsJSON),
		RepoRevision: revision,
		LogPath:      logPath,
	}); err != nil {
		t.Fatalf("create task: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != "main-token" {
			return "", assertError("unexpected token")
		}
		return "main", nil
	})

	mux := http.NewServeMux()
	cfg := &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main", PublicIPv4: "203.0.113.10"}}}
	nodes := configuredNodeIDs(cfg)
	dns := &fakeDNSClient{zones: []libdns.Zone{{Name: "example.com."}}}
	executor := &controllerTaskExecutor{db: db, cfg: cfg, availableNodeIDs: nodes, dnsProviders: fakeDNSProviderFactory{client: dns}}
	reportServer := &agentReportServer{db: db, cfg: cfg, availableNodeIDs: nodes, executor: executor, logState: &taskLogAckState{confirmedBy: make(map[string]uint64)}, taskQueue: newTaskQueueNotifier(), taskResults: newTaskResultNotifier()}
	rpcReportServer := connect.NewServer(interceptor)
	agentv1connect.RegisterAgentReportServiceHandler(rpcReportServer, reportServer)
	connecthttp.Mount(mux, rpcReportServer, connecthttp.WithReadMaxBytes(0))
	rpcTaskServer := connect.NewServer(interceptor)
	agentv1connect.RegisterAgentTaskServiceHandler(rpcTaskServer, &agentTaskServer{db: db})
	connecthttp.Mount(mux, rpcTaskServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewUnstartedServer(mux)
	httpServer.EnableHTTP2 = true
	httpServer.StartTLS()
	defer httpServer.Close()

	taskClient := agentv1connect.NewAgentTaskServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor("main-token")))
	reportClient := agentv1connect.NewAgentReportServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor("main-token")))

	if _, err := taskClient.PullNextTask(ctx, &agentv1.PullNextTaskRequest{NodeId: "main", ExecutionProtocol: 1}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("legacy agent could claim work: %v", err)
	}
	pulled, err := taskClient.PullNextTask(ctx, &agentv1.PullNextTaskRequest{NodeId: "main", ExecutionProtocol: task.ExecutionProtocol})
	if err != nil {
		t.Fatalf("pull next task: %v", err)
	}
	if !pulled.GetHasTask() || pulled.GetTask().GetTaskId() != "task-remote" {
		t.Fatalf("unexpected pulled task: %+v", pulled)
	}
	if pulled.GetTask().GetServiceDir() == "" {
		t.Fatalf("expected pulled task to include service_dir")
	}
	executionID := pulled.GetTask().GetExecutionId()
	if _, err := taskClient.AcknowledgeTask(ctx, &agentv1.AcknowledgeTaskRequest{TaskId: "task-remote", ExecutionId: executionID}); err != nil {
		t.Fatalf("acknowledge task: %v", err)
	}

	if _, err := reportClient.ReportTaskStepState(ctx, &agentv1.ReportTaskStepStateRequest{TaskId: "task-remote", ExecutionId: executionID, BeforeInstall: true, StepName: agentv1.AgentTaskStepName_AGENT_TASK_STEP_NAME_RENDER, Status: agentv1.AgentTaskStatus_AGENT_TASK_STATUS_RUNNING}); err != nil {
		t.Fatal(err)
	}
	startedAt := timestamppb.New(time.Date(2026, 4, 4, 17, 1, 0, 0, time.UTC))
	finishedAt := timestamppb.New(time.Date(2026, 4, 4, 17, 2, 0, 0, time.UTC))
	for _, step := range []agentv1.AgentTaskStepName{agentv1.AgentTaskStepName_AGENT_TASK_STEP_NAME_RENDER, agentv1.AgentTaskStepName_AGENT_TASK_STEP_NAME_CADDY_SYNC, agentv1.AgentTaskStepName_AGENT_TASK_STEP_NAME_CADDY_RELOAD} {
		if _, err := reportClient.ReportTaskStepState(ctx, &agentv1.ReportTaskStepStateRequest{TaskId: "task-remote", ExecutionId: executionID, StepName: step, Status: agentv1.AgentTaskStatus_AGENT_TASK_STATUS_SUCCEEDED, StartedAt: startedAt, FinishedAt: finishedAt}); err != nil {
			t.Fatalf("report task step state: %v", err)
		}
	}
	logStream, err := reportClient.UploadTaskLogs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := logStream.Send(&agentv1.UploadTaskLogsRequest{TaskId: "task-remote", ExecutionId: executionID, Seq: 1, SentAt: finishedAt, Content: "hello from agent\n"}); err != nil {
		t.Fatalf("send task logs: %v", err)
	}
	logAck, err := logStream.Receive()
	if err != nil {
		t.Fatalf("receive log ack: %v", err)
	}
	if logAck.GetLastConfirmedSeq() != 1 {
		t.Fatalf("expected last_confirmed_seq 1, got %d", logAck.GetLastConfirmedSeq())
	}
	if err := logStream.CloseSend(); err != nil {
		t.Fatalf("close log request: %v", err)
	}
	if err := logStream.Close(); err != nil {
		t.Fatalf("close log response: %v", err)
	}
	reportServer.logState = &taskLogAckState{confirmedBy: make(map[string]uint64)}
	replayStream, err := reportClient.UploadTaskLogs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := replayStream.Send(&agentv1.UploadTaskLogsRequest{TaskId: "task-remote", ExecutionId: executionID, Seq: 1, SentAt: finishedAt, Content: "hello from agent\n"}); err != nil {
		t.Fatalf("send replayed task logs: %v", err)
	}
	replayAck, err := replayStream.Receive()
	if err != nil {
		t.Fatalf("receive replay ack: %v", err)
	}
	if replayAck.GetLastConfirmedSeq() != 1 {
		t.Fatalf("expected replay ack seq 1, got %d", replayAck.GetLastConfirmedSeq())
	}
	if err := replayStream.Send(&agentv1.UploadTaskLogsRequest{TaskId: "task-remote", ExecutionId: executionID, Seq: 2, SentAt: finishedAt, Content: "second line\n"}); err != nil {
		t.Fatalf("send second task log: %v", err)
	}
	secondAck, err := replayStream.Receive()
	if err != nil {
		t.Fatalf("receive second ack: %v", err)
	}
	if secondAck.GetLastConfirmedSeq() != 2 {
		t.Fatalf("expected second ack seq 2, got %d", secondAck.GetLastConfirmedSeq())
	}
	if err := replayStream.CloseSend(); err != nil {
		t.Fatalf("close replay request: %v", err)
	}
	if err := replayStream.Close(); err != nil {
		t.Fatalf("close replay response: %v", err)
	}
	if _, err := reportClient.ReportServiceInstanceStatus(ctx, &agentv1.ReportServiceInstanceStatusRequest{ServiceName: "demo", NodeId: "main", TaskId: "task-remote", ExecutionId: executionID, RuntimeStatus: store.ServiceRuntimeRunning, ReportedAt: finishedAt}); err != nil {
		t.Fatalf("report service instance status: %v", err)
	}
	completion := &agentv1.ReportTaskStateRequest{TaskId: "task-remote", ExecutionId: executionID, Status: agentv1.AgentTaskStatus_AGENT_TASK_STATUS_SUCCEEDED, FinishedAt: finishedAt}
	if _, err := reportClient.ReportTaskState(ctx, completion); err != nil {
		t.Fatalf("report task state: %v", err)
	}
	publishing, err := db.GetTask(ctx, "task-remote")
	if err != nil || publishing.Record.Status != task.StatusRunning || publishing.Record.ExecutionState != task.ExecutionCompleted || publishing.Record.FinishedAt != nil {
		t.Fatalf("expected active Deploy after agent completion, got %+v, %v", publishing.Record, err)
	}
	event, err := db.NextTaskOutboxEvent(ctx, time.Now().UTC())
	if err != nil || event.EventType != store.ServicePublicationEvent {
		t.Fatalf("expected deploy publication event, got %+v, %v", event, err)
	}
	if err := reportServer.processTaskOutboxEvent(ctx, event); err != nil {
		t.Fatalf("process task outbox: %v", err)
	}
	if err := reportServer.processTaskOutboxEvent(ctx, event); err != nil {
		t.Fatalf("reprocess task outbox idempotently: %v", err)
	}
	if err := db.CompleteTaskOutboxEvent(ctx, event.EventID, time.Now()); err != nil {
		t.Fatal(err)
	}
	completedEvent, err := db.NextTaskOutboxEvent(ctx, time.Now())
	if err != nil || completedEvent.EventType != "task_completed" {
		t.Fatalf("expected final task notification event, got %+v, %v", completedEvent, err)
	}
	if err := reportServer.processTaskOutboxEvent(ctx, completedEvent); err != nil {
		t.Fatal(err)
	}
	if _, err := reportClient.ReportTaskState(ctx, completion); err != nil {
		t.Fatalf("replay agent completion: %v", err)
	}

	detail, err := db.GetTask(ctx, "task-remote")
	if err != nil {
		t.Fatalf("get task detail: %v", err)
	}
	if detail.Record.Status != task.StatusSucceeded {
		t.Fatalf("expected succeeded task, got %q", detail.Record.Status)
	}
	tasks, count, err := db.ListTasks(ctx, nil, nil, nil, nil, nil, nil, nil, nil, 1, 10)
	if err != nil || count != 1 || len(tasks) != 1 || tasks[0].TaskID != "task-remote" {
		t.Fatalf("expected only the Deploy task, got %+v, %v", tasks, err)
	}
	var steps []task.StepName
	for _, step := range detail.Steps {
		if step.Status != task.StatusSucceeded {
			t.Fatalf("unexpected step status: %+v", step)
		}
		steps = append(steps, step.StepName)
	}
	if !slices.Equal(steps, []task.StepName{task.StepRender, task.StepCaddySync, task.StepCaddyReload, task.StepDNSUpdate}) {
		t.Fatalf("unexpected task steps: %+v", detail.Steps)
	}
	content, err := os.ReadFile(logPath) //nolint:gosec
	if err != nil {
		t.Fatalf("read task log: %v", err)
	}
	if !strings.HasPrefix(string(content), "hello from agent\nsecond line\nstep dns_update started\n") || strings.Count(string(content), "step dns_update succeeded\n") != 1 || !strings.HasSuffix(string(content), "deploy task finished successfully\n") {
		t.Fatalf("unexpected task log content %q", string(content))
	}
	snapshot, err := db.GetServiceSnapshot(ctx, "demo")
	if err != nil {
		t.Fatalf("get service snapshot: %v", err)
	}
	if snapshot.RuntimeStatus != store.ServiceRuntimeRunning {
		t.Fatalf("expected runtime status running, got %q", snapshot.RuntimeStatus)
	}
}

func TestReportServiceInstanceStatusRejectsMismatchedNode(t *testing.T) {
	t.Parallel()

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "other"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := syncDeclaredServicesForTests(ctx, db, "demo"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != "main-token" {
			return "", assertError("unexpected token")
		}
		return "main", nil
	})

	mux := http.NewServeMux()
	rpcReportServer := connect.NewServer(interceptor)
	agentv1connect.RegisterAgentReportServiceHandler(rpcReportServer, &agentReportServer{db: db})
	connecthttp.Mount(mux, rpcReportServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewUnstartedServer(mux)
	httpServer.EnableHTTP2 = true
	httpServer.StartTLS()
	defer httpServer.Close()

	reportClient := agentv1connect.NewAgentReportServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor("main-token")))

	_, err := reportClient.ReportServiceInstanceStatus(ctx, &agentv1.ReportServiceInstanceStatusRequest{
		ServiceName:   "demo",
		NodeId:        "other",
		RuntimeStatus: store.ServiceRuntimeRunning,
		ReportedAt:    timestamppb.New(time.Date(2026, 4, 4, 17, 2, 0, 0, time.UTC)),
	})
	if err == nil {
		t.Fatal("expected unauthenticated error")
	}
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) {
		t.Fatalf("expected connect error, got %T", err)
	}
	if connectErr.Code() != connect.CodeUnauthenticated {
		t.Fatalf("expected unauthenticated, got %v", connectErr.Code())
	}
	if got := connectErr.Message(); got != "node_id does not match bearer token" {
		t.Fatalf("unexpected error message %q", got)
	}
}

func TestAgentPullNextTaskLongPollWaitsForNewTask(t *testing.T) {
	t.Parallel()

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := syncDeclaredServicesForTests(ctx, db, "demo"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != "main-token" {
			return "", assertError("unexpected token")
		}
		return "main", nil
	})
	notifier := newTaskQueueNotifier()

	mux := http.NewServeMux()
	rpcTaskServer := connect.NewServer(interceptor)
	agentv1connect.RegisterAgentTaskServiceHandler(rpcTaskServer, &agentTaskServer{db: db, taskQueue: notifier, maxWait: 700 * time.Millisecond, retryInterval: 500 * time.Millisecond})
	connecthttp.Mount(mux, rpcTaskServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewUnstartedServer(mux)
	httpServer.EnableHTTP2 = true
	httpServer.StartTLS()
	defer httpServer.Close()

	taskClient := agentv1connect.NewAgentTaskServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor("main-token")))
	pullCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	responseCh := make(chan *agentv1.PullNextTaskResponse, 1)
	errCh := make(chan error, 1)
	go func() {
		response, err := taskClient.PullNextTask(pullCtx, &agentv1.PullNextTaskRequest{NodeId: "main", ExecutionProtocol: task.ExecutionProtocol})
		if err != nil {
			errCh <- err
			return
		}
		responseCh <- response
	}()

	waitForTaskQueueSubscriber(t, notifier)
	paramsJSON, err := json.Marshal(serviceTaskParams{ServiceDir: "demo", Fingerprint: "demo-fingerprint"})
	if err != nil {
		t.Fatalf("marshal deploy task params: %v", err)
	}
	if _, err := db.CreateTask(ctx, task.Record{
		TaskID:       "task-long-poll",
		Type:         task.TypeDeploy,
		Source:       task.SourceCLI,
		ServiceName:  "demo",
		NodeID:       "main",
		ParamsJSON:   string(paramsJSON),
		RepoRevision: "deadbeef",
		CreatedAt:    time.Date(2026, 4, 5, 10, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("create task: %v", err)
	}
	notifier.Notify()

	select {
	case err := <-errCh:
		t.Fatalf("pull next task: %v", err)
	case response := <-responseCh:
		if !response.GetHasTask() || response.GetTask().GetTaskId() != "task-long-poll" {
			t.Fatalf("unexpected long-poll response: %+v", response)
		}
	case <-time.After(900 * time.Millisecond):
		t.Fatalf("timed out waiting for long-poll response")
	}
}

func TestAgentPullNextTaskDoesNotWaitForAnotherNodeTask(t *testing.T) {
	t.Parallel()

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "node-2"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"alpha": {"main"}, "bravo": {"node-2"}}); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	runningStartedAt := time.Date(2026, 4, 5, 11, 0, 10, 0, time.UTC)
	if _, err := db.CreateTask(ctx, task.Record{
		TaskID:      "task-running",
		Type:        task.TypeDeploy,
		Source:      task.SourceCLI,
		ServiceName: "alpha",
		NodeID:      "main",
		Status:      task.StatusRunning,
		CreatedAt:   time.Date(2026, 4, 5, 11, 0, 0, 0, time.UTC),
		StartedAt:   &runningStartedAt,
	}); err != nil {
		t.Fatalf("create running task: %v", err)
	}
	paramsJSON, err := json.Marshal(serviceTaskParams{ServiceDir: "bravo", Fingerprint: "bravo-fingerprint"})
	if err != nil {
		t.Fatalf("marshal pending task params: %v", err)
	}
	if _, err := db.CreateTask(ctx, task.Record{
		TaskID:       "task-pending",
		Type:         task.TypeDeploy,
		Source:       task.SourceCLI,
		ServiceName:  "bravo",
		NodeID:       "node-2",
		ParamsJSON:   string(paramsJSON),
		RepoRevision: "cafebabe",
		CreatedAt:    time.Date(2026, 4, 5, 11, 1, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("create pending task: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != "node-2-token" { //nolint:gosec
			return "", assertError("unexpected token")
		}
		return "node-2", nil
	})
	notifier := newTaskQueueNotifier()

	mux := http.NewServeMux()
	rpcTaskServer := connect.NewServer(interceptor)
	agentv1connect.RegisterAgentTaskServiceHandler(rpcTaskServer, &agentTaskServer{db: db, taskQueue: notifier, maxWait: time.Second, retryInterval: 700 * time.Millisecond})
	connecthttp.Mount(mux, rpcTaskServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewUnstartedServer(mux)
	httpServer.EnableHTTP2 = true
	httpServer.StartTLS()
	defer httpServer.Close()

	taskClient := agentv1connect.NewAgentTaskServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor("node-2-token")))
	pullCtx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()

	responseCh := make(chan *agentv1.PullNextTaskResponse, 1)
	errCh := make(chan error, 1)
	go func() {
		response, err := taskClient.PullNextTask(pullCtx, &agentv1.PullNextTaskRequest{NodeId: "node-2", ExecutionProtocol: task.ExecutionProtocol})
		if err != nil {
			errCh <- err
			return
		}
		responseCh <- response
	}()

	select {
	case err := <-errCh:
		t.Fatalf("pull next task: %v", err)
	case response := <-responseCh:
		if !response.GetHasTask() || response.GetTask().GetTaskId() != "task-pending" {
			t.Fatalf("unexpected response while another node task is running: %+v", response)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for pending task")
	}
}

func waitForTaskQueueSubscriber(t *testing.T, notifier *taskQueueNotifier) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		notifier.mu.Lock()
		subscriberCount := len(notifier.subscribers)
		notifier.mu.Unlock()
		if subscriberCount > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for task queue subscriber")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestAgentReportTaskStateSkipsCaddyReloadWhenServiceDoesNotUseCaddy(t *testing.T) {
	t.Parallel()

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	repoDir := t.TempDir()
	createGitRepoWithContent(t, repoDir, map[string]string{
		"demo/composia-meta.yaml": "name: demo\nnodes:\n  - main\n",
		"edge/composia-meta.yaml": "name: edge\nnodes:\n  - main\ninfra:\n  caddy:\n    compose_service: caddy\n    config_dir: /etc/caddy\n",
	})
	logDir := filepath.Join(t.TempDir(), "logs")
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create task log dir: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := syncDeclaredServicesForTests(ctx, db, "demo", "edge"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	revision := currentRevision(t, repoDir)
	paramsJSON, err := json.Marshal(serviceTaskParams{ServiceDir: "demo"})
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	logPath := filepath.Join(t.TempDir(), "logs", "task.log")
	if _, err := db.CreateTask(ctx, task.Record{TaskID: "task-no-caddy", Type: task.TypeDeploy, Source: task.SourceCLI, ServiceName: "demo", NodeID: "main", ParamsJSON: string(paramsJSON), RepoRevision: revision, LogPath: logPath}); err != nil {
		t.Fatalf("create task: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != "main-token" {
			return "", assertError("unexpected token")
		}
		return "main", nil
	})
	mux := http.NewServeMux()
	rpcReportServer := connect.NewServer(interceptor)
	reports := &agentReportServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}}, availableNodeIDs: map[string]struct{}{"main": {}}, logState: &taskLogAckState{confirmedBy: make(map[string]uint64)}, taskQueue: newTaskQueueNotifier(), taskResults: newTaskResultNotifier()}
	agentv1connect.RegisterAgentReportServiceHandler(rpcReportServer, reports)
	connecthttp.Mount(mux, rpcReportServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewUnstartedServer(mux)
	httpServer.EnableHTTP2 = true
	httpServer.StartTLS()
	defer httpServer.Close()

	reportClient := agentv1connect.NewAgentReportServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor("main-token")))
	finishedAt := timestamppb.New(time.Date(2026, 4, 4, 18, 2, 0, 0, time.UTC))
	if _, err := reportClient.ReportTaskState(ctx, &agentv1.ReportTaskStateRequest{TaskId: "task-no-caddy", Status: agentv1.AgentTaskStatus_AGENT_TASK_STATUS_SUCCEEDED, FinishedAt: finishedAt}); err != nil {
		t.Fatalf("report task state: %v", err)
	}

	event, err := db.NextTaskOutboxEvent(ctx, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := reports.processTaskOutboxEvent(ctx, event); err != nil {
		t.Fatal(err)
	}
	reloadTasks, totalCount, err := db.ListTasks(ctx, []string{string(task.StatusPending)}, []string{"edge"}, []string{"main"}, []string{string(task.TypeCaddyReload)}, nil, nil, nil, nil, 1, 10)
	if err != nil {
		t.Fatalf("list caddy reload tasks: %v", err)
	}
	if totalCount != 0 || len(reloadTasks) != 0 {
		t.Fatalf("expected no queued caddy reload task, got total=%d tasks=%+v", totalCount, reloadTasks)
	}
}

func TestAgentReportTaskStateQueuesCaddyReloadAfterStop(t *testing.T) {
	t.Parallel()

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	repoDir := t.TempDir()
	createGitRepoWithContent(t, repoDir, map[string]string{
		"demo/composia-meta.yaml": "name: demo\nnodes:\n  - main\nnetwork:\n  caddy:\n    enabled: true\n    source: ./demo.caddy\n",
		"edge/composia-meta.yaml": "name: edge\nnodes:\n  - main\ninfra:\n  caddy:\n    compose_service: caddy\n    config_dir: /etc/caddy\n",
	})
	logDir := filepath.Join(t.TempDir(), "logs")
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create task log dir: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 4, 16, 59, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}
	if err := syncDeclaredServicesForTests(ctx, db, "demo", "edge"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	revision := currentRevision(t, repoDir)
	paramsJSON, err := json.Marshal(serviceTaskParams{ServiceDir: "demo"})
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	logPath := filepath.Join(t.TempDir(), "logs", "task.log")
	if _, err := db.CreateTask(ctx, task.Record{TaskID: "task-stop-caddy", Type: task.TypeStop, Source: task.SourceCLI, ServiceName: "demo", NodeID: "main", ParamsJSON: string(paramsJSON), RepoRevision: revision, LogPath: logPath}); err != nil {
		t.Fatalf("create task: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != "main-token" {
			return "", assertError("unexpected token")
		}
		return "main", nil
	})
	mux := http.NewServeMux()
	rpcReportServer := connect.NewServer(interceptor)
	reports := &agentReportServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}}, availableNodeIDs: map[string]struct{}{"main": {}}, logState: &taskLogAckState{confirmedBy: make(map[string]uint64)}, taskQueue: newTaskQueueNotifier(), taskResults: newTaskResultNotifier()}
	agentv1connect.RegisterAgentReportServiceHandler(rpcReportServer, reports)
	connecthttp.Mount(mux, rpcReportServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewUnstartedServer(mux)
	httpServer.EnableHTTP2 = true
	httpServer.StartTLS()
	defer httpServer.Close()

	reportClient := agentv1connect.NewAgentReportServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor("main-token")))
	finishedAt := timestamppb.New(time.Date(2026, 4, 4, 18, 2, 0, 0, time.UTC))
	if _, err := reportClient.ReportTaskState(ctx, &agentv1.ReportTaskStateRequest{TaskId: "task-stop-caddy", Status: agentv1.AgentTaskStatus_AGENT_TASK_STATUS_SUCCEEDED, FinishedAt: finishedAt}); err != nil {
		t.Fatalf("report task state: %v", err)
	}

	event, err := db.NextTaskOutboxEvent(ctx, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := reports.processTaskOutboxEvent(ctx, event); err != nil {
		t.Fatal(err)
	}
	reloadTasks, totalCount, err := db.ListTasks(ctx, []string{string(task.StatusPending)}, []string{"edge"}, []string{"main"}, []string{string(task.TypeCaddyReload)}, nil, nil, nil, nil, 1, 10)
	if err != nil {
		t.Fatalf("list caddy reload tasks: %v", err)
	}
	if totalCount != 1 || len(reloadTasks) != 1 {
		t.Fatalf("expected one queued caddy reload task after stop, got total=%d tasks=%+v", totalCount, reloadTasks)
	}
	reloadDetail, err := db.GetTask(ctx, reloadTasks[0].TaskID)
	if err != nil {
		t.Fatalf("get caddy reload task: %v", err)
	}
	if reloadDetail.Record.Source != task.SourceCLI {
		t.Fatalf("expected caddy reload source cli, got %q", reloadDetail.Record.Source)
	}
}
