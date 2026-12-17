//nolint:goconst
package controller

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"github.com/libdns/libdns"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestExecutionOfferProjectsOnlyNodeInputs(t *testing.T) {
	t.Parallel()
	deadline := time.Now().UTC().Add(time.Minute)
	p := task.Plan{
		ServiceDir: "app", CaddyReloadDir: "edge", ComposeRecreateMode: "force_recreate",
		Preparation: &task.Update{CommitMessage: "private-commit", BackupData: []string{"private-selection"}},
		Fingerprint: "private-fingerprint", RusticFingerprint: "private-provider", ImageCheckBatchID: "private-batch",
		RestoreItems:   []task.RestoreItem{{DataName: "data", ArtifactRef: "private-artifact"}},
		DiscoveryNodes: []string{"main", "edge"}, ImageNames: []string{"db"}, SemverAllow: []string{"patch"},
		ForgeCandidates: map[string][]string{"db": {"v2"}}, ForgeCandidateSources: map[string]map[string][]string{"db": {"1": {"v3"}}},
	}
	grant := func(kind task.Type, node string) *agentv1.ExecutionOffer {
		t.Helper()
		offer, err := executionOffer(task.Attempt{Type: kind, NodeID: node, Plan: p, Execution: task.Execution{LeaseExpiresAt: &deadline}})
		if err != nil {
			t.Fatal(err)
		}
		wire, err := proto.Marshal(offer)
		if err != nil || strings.Contains(string(wire), "private-") {
			t.Fatalf("invalid or overbroad %s grant: %v, %v", kind, offer, err)
		}
		return offer
	}
	if cmd := grant(task.TypeUpdate, "main").GetInstall(); cmd.GetServiceDir() != "app" || cmd.ComposeRecreateMode != "force_recreate" || cmd.CaddyReloadDir != "edge" {
		t.Fatalf("unexpected installation inputs: %v", cmd)
	}
	check := grant(task.TypeImageCheck, "main").GetImageCheck()
	if !check.GetDiscover() || !slices.Equal(check.ImageNames, []string{"db"}) || !slices.Equal(check.SemverAllow, []string{"patch"}) || !slices.Equal(check.Candidates["db"].GetMerged(), []string{"v2"}) || !slices.Equal(check.Candidates["db"].GetBySource()["1"].GetTags(), []string{"v3"}) {
		t.Fatalf("lost image discovery inputs: %v", check)
	}
	if observer := grant(task.TypeImageCheck, "edge").GetImageCheck(); observer.Discover == nil || observer.GetDiscover() || len(observer.Candidates) != 0 {
		t.Fatalf("observer received discovery work: %v", observer)
	}
}

func TestExecutionOfferMaintenanceAndMutations(t *testing.T) {
	t.Parallel()
	deadline := time.Now().UTC().Add(time.Minute)
	grant := func(kind task.Type, raw string) *agentv1.ExecutionOffer {
		t.Helper()
		offer, err := executionOffer(task.Attempt{Type: kind, Plan: mustTaskParams(t, raw), Execution: task.Execution{LeaseExpiresAt: &deadline}})
		if err != nil {
			t.Fatal(err)
		}
		return offer
	}
	if got := grant(task.TypePrune, `{"target":"system_all_volumes"}`).GetPrune().GetTarget(); got != agentv1.PruneTarget_PRUNE_TARGET_SYSTEM_ALL_VOLUMES {
		t.Fatalf("unexpected prune target: %v", got)
	}
	forget := grant(task.TypeRusticForget, `{"service_dir":"backup","service_name":"app","data_name":"db","repo_wide":true}`).GetRustic()
	if forget.GetServiceDir() != "backup" || forget.ServiceName != "app" || forget.DataName != "db" || !forget.RepoWide {
		t.Fatalf("lost forget scope: %v", forget)
	}
	const mutation = `{"action":"remove","resource":"wrong","id":"x","force":true,"remove_volumes":true}`
	for _, kind := range []task.Type{task.TypeDockerStart, task.TypeDockerStop, task.TypeDockerRestart, task.TypeDockerRemoveContainer, task.TypeDockerRemoveImage, task.TypeDockerRemoveNetwork, task.TypeDockerRemoveVolume} {
		cmd := grant(kind, mutation).GetDocker()
		if cmd.GetId() != "x" || cmd.RemoveVolumes != (kind == task.TypeDockerRemoveContainer) || cmd.Force != (kind == task.TypeDockerRemoveContainer || kind == task.TypeDockerRemoveImage) {
			t.Fatalf("invalid flags for %s: %v", kind, cmd)
		}
	}
}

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
	inputPlan := task.Plan{ServiceDir: "demo", Fingerprint: "demo-fingerprint", CaddyReloadDir: "edge"}
	logPath := filepath.Join(t.TempDir(), "logs", "task.log")
	if _, err := seedAttempt(ctx, db, task.Attempt{
		TaskID:       "task-remote",
		Type:         task.TypeDeploy,
		Source:       task.SourceWeb,
		ServiceName:  "demo",
		NodeID:       "main",
		CreatedAt:    time.Date(2026, 4, 4, 17, 0, 0, 0, time.UTC),
		Plan:         inputPlan,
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
	reportServer := &agentReportServer{db: db, cfg: cfg, availableNodeIDs: nodes, taskQueue: newTaskQueueNotifier()}
	rpcReportServer := connect.NewServer(interceptor)
	agentv1connect.RegisterAgentReportServiceHandler(rpcReportServer, reportServer)
	connecthttp.Mount(mux, rpcReportServer, connecthttp.WithReadMaxBytes(0))
	rpcTaskServer := connect.NewServer(interceptor)
	agentv1connect.RegisterAgentExecutionServiceHandler(rpcTaskServer, &agentTaskServer{db: db})
	connecthttp.Mount(mux, rpcTaskServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewUnstartedServer(mux)
	httpServer.EnableHTTP2 = true
	httpServer.StartTLS()
	defer httpServer.Close()

	taskClient := agentv1connect.NewAgentExecutionServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor("main-token")))
	reportClient := agentv1connect.NewAgentReportServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor("main-token")))

	if _, err := taskClient.PullNextExecution(ctx, &agentv1.PullNextExecutionRequest{NodeId: "main", ExecutionProtocol: 5}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("legacy agent could claim work: %v", err)
	}
	pulled, err := taskClient.PullNextExecution(ctx, &agentv1.PullNextExecutionRequest{NodeId: "main", ExecutionProtocol: task.ExecutionProtocol})
	if err != nil {
		t.Fatalf("pull next task: %v", err)
	}
	if pulled.GetOffer().GetAttemptId() != "task-remote" || pulled.Offer.OperationId != "task-remote" || pulled.Offer.Round != 1 {
		t.Fatalf("unexpected pulled task: %+v", pulled)
	}
	if cmd := pulled.GetOffer().GetInstall(); cmd.GetServiceDir() != "demo" || cmd.GetCaddyReloadDir() != "edge" {
		t.Fatalf("unexpected install command: %v", cmd)
	}
	executionID := pulled.GetOffer().GetExecutionId()
	if _, err := taskClient.AcknowledgeExecution(ctx, &agentv1.AcknowledgeExecutionRequest{AttemptId: "task-remote", ExecutionId: executionID}); err != nil {
		t.Fatalf("acknowledge task: %v", err)
	}

	if _, err := reportClient.ReportStep(ctx, &agentv1.ReportStepRequest{AttemptId: "task-remote", ExecutionId: executionID, BeforeInstall: true, StepName: controllerv1.TaskStepName_TASK_STEP_NAME_RENDER, Status: controllerv1.TaskStatus_TASK_STATUS_RUNNING}); err != nil {
		t.Fatal(err)
	}
	startedAt := timestamppb.New(time.Date(2026, 4, 4, 17, 1, 0, 0, time.UTC))
	finishedAt := timestamppb.New(time.Date(2026, 4, 4, 17, 2, 0, 0, time.UTC))
	for _, step := range []controllerv1.TaskStepName{controllerv1.TaskStepName_TASK_STEP_NAME_RENDER, controllerv1.TaskStepName_TASK_STEP_NAME_CADDY_SYNC, controllerv1.TaskStepName_TASK_STEP_NAME_CADDY_RELOAD} {
		if _, err := reportClient.ReportStep(ctx, &agentv1.ReportStepRequest{AttemptId: "task-remote", ExecutionId: executionID, StepName: step, Status: controllerv1.TaskStatus_TASK_STATUS_SUCCEEDED, StartedAt: startedAt, FinishedAt: finishedAt}); err != nil {
			t.Fatalf("report task step state: %v", err)
		}
	}
	logStream, err := reportClient.UploadTaskLogs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := logStream.Send(&agentv1.UploadTaskLogsRequest{AttemptId: "task-remote", ExecutionId: executionID, Seq: 1, SentAt: finishedAt, Content: "hello from agent\n"}); err != nil {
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

	replayStream, err := reportClient.UploadTaskLogs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := replayStream.Send(&agentv1.UploadTaskLogsRequest{AttemptId: "task-remote", ExecutionId: executionID, Seq: 1, SentAt: finishedAt, Content: "hello from agent\n"}); err != nil {
		t.Fatalf("send replayed task logs: %v", err)
	}
	replayAck, err := replayStream.Receive()
	if err != nil {
		t.Fatalf("receive replay ack: %v", err)
	}
	if replayAck.GetLastConfirmedSeq() != 1 {
		t.Fatalf("expected replay ack seq 1, got %d", replayAck.GetLastConfirmedSeq())
	}
	if err := replayStream.Send(&agentv1.UploadTaskLogsRequest{AttemptId: "task-remote", ExecutionId: executionID, Seq: 2, SentAt: finishedAt, Content: "second line\n"}); err != nil {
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
	if _, err := reportClient.ReportServiceInstanceStatus(ctx, &agentv1.ReportServiceInstanceStatusRequest{ServiceName: "demo", NodeId: "main", AttemptId: "task-remote", ExecutionId: executionID, RuntimeStatus: store.ServiceRuntimeRunning, ReportedAt: finishedAt}); err != nil {
		t.Fatalf("report service instance status: %v", err)
	}
	completion := &agentv1.ReportExecutionRequest{AttemptId: "task-remote", ExecutionId: executionID, Status: controllerv1.TaskStatus_TASK_STATUS_SUCCEEDED, FinishedAt: finishedAt}
	if _, err := reportClient.ReportExecution(ctx, completion); err != nil {
		t.Fatalf("report task state: %v", err)
	}
	publishing, err := db.GetTask(ctx, "task-remote")
	if err != nil || publishing.Record.Status != task.StatusRunning || publishing.Record.ExecutionState != task.ExecutionCompleted || publishing.Record.FinishedAt != nil {
		t.Fatalf("expected active Deploy after agent completion, got %+v, %v", publishing.Record, err)
	}
	if event, err := db.NextTaskOutboxEvent(ctx, time.Now()); !errors.Is(err, store.ErrNoOutboxEvent) {
		t.Fatalf("unexpected delivery before publication: %+v, %v", event, err)
	}
	if err := executor.advance(ctx); err != nil {
		t.Fatalf("publish service: %v", err)
	}
	if err := executor.advance(ctx); err != nil {
		t.Fatalf("repeat dispatch: %v", err)
	}
	completedEvent, err := db.NextTaskOutboxEvent(ctx, time.Now())
	if err != nil || completedEvent.EventType != "task_completed" {
		t.Fatalf("expected final task notification event, got %+v, %v", completedEvent, err)
	}
	if err := executor.processTaskOutboxEvent(ctx, completedEvent); err != nil {
		t.Fatal(err)
	}
	if _, err := reportClient.ReportExecution(ctx, completion); err != nil {
		t.Fatalf("replay agent completion: %v", err)
	}

	detail, err := db.GetTask(ctx, "task-remote")
	if err != nil {
		t.Fatalf("get task detail: %v", err)
	}
	if detail.Record.Status != task.StatusSucceeded {
		t.Fatalf("expected succeeded task, got %q", detail.Record.Status)
	}
	tasks, count, err := db.ListOperations(ctx, nil, nil, nil, nil, nil, nil, nil, nil, 1, 10)
	if err != nil || count != 1 || len(tasks) != 1 || tasks[0].OperationID != "task-remote" {
		t.Fatalf("expected only the Deploy task, got %+v, %v", tasks, err)
	}
	steps := make([]task.StepName, 0, len(detail.Steps))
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

func TestAgentPullNextExecutionLongPollWaitsForNewTask(t *testing.T) {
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
	agentv1connect.RegisterAgentExecutionServiceHandler(rpcTaskServer, &agentTaskServer{db: db, taskQueue: notifier, maxWait: 700 * time.Millisecond, retryInterval: 500 * time.Millisecond})
	connecthttp.Mount(mux, rpcTaskServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewUnstartedServer(mux)
	httpServer.EnableHTTP2 = true
	httpServer.StartTLS()
	defer httpServer.Close()

	taskClient := agentv1connect.NewAgentExecutionServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor("main-token")))
	pullCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	responseCh := make(chan *agentv1.PullNextExecutionResponse, 1)
	errCh := make(chan error, 1)
	go func() {
		response, err := taskClient.PullNextExecution(pullCtx, &agentv1.PullNextExecutionRequest{NodeId: "main", ExecutionProtocol: task.ExecutionProtocol})
		if err != nil {
			errCh <- err
			return
		}
		responseCh <- response
	}()

	waitForTaskQueueSubscriber(t, notifier)
	inputPlan := task.Plan{ServiceDir: "demo", Fingerprint: "demo-fingerprint"}
	if _, err := seedAttempt(ctx, db, task.Attempt{
		TaskID:       "task-long-poll",
		Type:         task.TypeDeploy,
		Source:       task.SourceCLI,
		ServiceName:  "demo",
		NodeID:       "main",
		Plan:         inputPlan,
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
		if response.GetOffer().GetAttemptId() != "task-long-poll" {
			t.Fatalf("unexpected long-poll response: %+v", response)
		}
	case <-time.After(900 * time.Millisecond):
		t.Fatalf("timed out waiting for long-poll response")
	}
}

func TestAgentPullNextExecutionDoesNotWaitForAnotherNodeTask(t *testing.T) {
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
	if _, err := seedAttempt(ctx, db, task.Attempt{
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
	inputPlan := task.Plan{ServiceDir: "bravo", Fingerprint: "bravo-fingerprint"}
	if _, err := seedAttempt(ctx, db, task.Attempt{
		TaskID:       "task-pending",
		Type:         task.TypeDeploy,
		Source:       task.SourceCLI,
		ServiceName:  "bravo",
		NodeID:       "node-2",
		Plan:         inputPlan,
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
	agentv1connect.RegisterAgentExecutionServiceHandler(rpcTaskServer, &agentTaskServer{db: db, taskQueue: notifier, maxWait: time.Second, retryInterval: 700 * time.Millisecond})
	connecthttp.Mount(mux, rpcTaskServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewUnstartedServer(mux)
	httpServer.EnableHTTP2 = true
	httpServer.StartTLS()
	defer httpServer.Close()

	taskClient := agentv1connect.NewAgentExecutionServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor("node-2-token")))
	pullCtx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()

	responseCh := make(chan *agentv1.PullNextExecutionResponse, 1)
	errCh := make(chan error, 1)
	go func() {
		response, err := taskClient.PullNextExecution(pullCtx, &agentv1.PullNextExecutionRequest{NodeId: "node-2", ExecutionProtocol: task.ExecutionProtocol})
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
		if response.GetOffer().GetAttemptId() != "task-pending" {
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

func TestAgentReportExecutionSkipsCaddyReloadWhenServiceDoesNotUseCaddy(t *testing.T) {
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
	inputPlan := task.Plan{ServiceDir: "demo"}
	logPath := filepath.Join(t.TempDir(), "logs", "task.log")
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-no-caddy", Type: task.TypeDeploy, Source: task.SourceCLI, ServiceName: "demo", NodeID: "main", Plan: inputPlan, RepoRevision: revision, LogPath: logPath}); err != nil {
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
	reports := &agentReportServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}}, availableNodeIDs: map[string]struct{}{"main": {}}, taskQueue: newTaskQueueNotifier()}
	agentv1connect.RegisterAgentReportServiceHandler(rpcReportServer, reports)
	connecthttp.Mount(mux, rpcReportServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewUnstartedServer(mux)
	httpServer.EnableHTTP2 = true
	httpServer.StartTLS()
	defer httpServer.Close()

	reportClient := agentv1connect.NewAgentReportServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor("main-token")))
	finishedAt := timestamppb.New(time.Date(2026, 4, 4, 18, 2, 0, 0, time.UTC))
	if _, err := reportClient.ReportExecution(ctx, &agentv1.ReportExecutionRequest{AttemptId: "task-no-caddy", ExecutionId: acceptNodeTask(t, ctx, db, "main").ExecutionID, Status: controllerv1.TaskStatus_TASK_STATUS_SUCCEEDED, FinishedAt: finishedAt}); err != nil {
		t.Fatalf("report task state: %v", err)
	}

	executor := &controllerTaskExecutor{db: db, cfg: reports.cfg, availableNodeIDs: reports.availableNodeIDs}
	if err := executor.advance(ctx); err != nil {
		t.Fatal(err)
	}
	reloadTasks, totalCount, err := db.ListOperations(ctx, []string{string(task.StatusPending)}, []string{"edge"}, []string{"main"}, []string{string(task.TypeCaddyReload)}, nil, nil, nil, nil, 1, 10)
	if err != nil {
		t.Fatalf("list caddy reload tasks: %v", err)
	}
	if totalCount != 0 || len(reloadTasks) != 0 {
		t.Fatalf("expected no queued caddy reload task, got total=%d tasks=%+v", totalCount, reloadTasks)
	}
	if op, err := db.CurrentOperation(ctx, "task-no-caddy"); err != nil || op.Status != task.StatusSucceeded {
		t.Fatalf("expected publication to complete: %+v %v", op, err)
	}
}

func TestStopRejectsMissingCaddyStepWithoutSpawningAnotherTask(t *testing.T) {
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
	inputPlan := task.Plan{ServiceDir: "demo"}
	logPath := filepath.Join(t.TempDir(), "logs", "task.log")
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-stop-caddy", Type: task.TypeStop, Source: task.SourceCLI, ServiceName: "demo", NodeID: "main", Plan: inputPlan, RepoRevision: revision, LogPath: logPath}); err != nil {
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
	reports := &agentReportServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}}, availableNodeIDs: map[string]struct{}{"main": {}}, taskQueue: newTaskQueueNotifier()}
	agentv1connect.RegisterAgentReportServiceHandler(rpcReportServer, reports)
	connecthttp.Mount(mux, rpcReportServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewUnstartedServer(mux)
	httpServer.EnableHTTP2 = true
	httpServer.StartTLS()
	defer httpServer.Close()

	reportClient := agentv1connect.NewAgentReportServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor("main-token")))
	finishedAt := timestamppb.New(time.Date(2026, 4, 4, 18, 2, 0, 0, time.UTC))
	if _, err := reportClient.ReportExecution(ctx, &agentv1.ReportExecutionRequest{AttemptId: "task-stop-caddy", ExecutionId: acceptNodeTask(t, ctx, db, "main").ExecutionID, Status: controllerv1.TaskStatus_TASK_STATUS_SUCCEEDED, FinishedAt: finishedAt}); err != nil {
		t.Fatalf("report task state: %v", err)
	}

	executor := &controllerTaskExecutor{db: db, cfg: reports.cfg, availableNodeIDs: reports.availableNodeIDs}
	if err := executor.advance(ctx); err != nil {
		t.Fatal(err)
	}
	reloadTasks, totalCount, err := db.ListOperations(ctx, []string{string(task.StatusPending)}, []string{"edge"}, []string{"main"}, []string{string(task.TypeCaddyReload)}, nil, nil, nil, nil, 1, 10)
	if err != nil {
		t.Fatalf("list caddy reload tasks: %v", err)
	}
	if totalCount != 0 || len(reloadTasks) != 0 {
		t.Fatal("spawned a legacy Caddy reload")
	}
	op, err := db.GetOperation(ctx, "task-stop-caddy")
	if err != nil || op.Status != task.StatusFailed || !strings.Contains(op.ErrorSummary, "reload was not completed") {
		t.Fatalf("expected failed publication: %+v %v", op, err)
	}
}
