package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	secretutil "forgejo.alexma.top/alexma233/composia/internal/platform/secret"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func singleQueuedServiceActionTask(t *testing.T, response *controllerv1.RunServiceActionResponse) *controllerv1.OperationActionResponse {
	t.Helper()
	tasks := response.GetAttempts()
	if len(tasks) != 1 {
		t.Fatalf("expected exactly one queued service task, got %d", len(tasks))
	}
	return tasks[0]
}

func TestServiceQueryServiceListServices(t *testing.T) {
	t.Parallel()

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}

	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	if err := syncDeclaredServicesForTests(context.Background(), db, "alpha", "bravo"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterServiceQueryServiceHandler(rpcServer, &serviceQueryServer{db: db})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewServiceQueryServiceClient(connect.NewClient(connecthttp.NewTransport(
		httpServer.Client(),
		httpServer.URL,
		connecthttp.WithReadMaxBytes(0),
	), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken),
	))

	response, err := client.ListServices(context.Background(), &controllerv1.ListServicesRequest{PageSize: 1})
	if err != nil {
		t.Fatalf("list services: %v", err)
	}
	if len(response.GetServices()) != 1 {
		t.Fatalf("expected 1 service in paged response, got %d", len(response.GetServices()))
	}
	if response.GetServices()[0].GetName() != "alpha" {
		t.Fatalf("expected first service alpha, got %q", response.GetServices()[0].GetName())
	}
	if response.GetServices()[0].GetRuntimeStatus() != "unknown" {
		t.Fatalf("expected runtime_status unknown, got %q", response.GetServices()[0].GetRuntimeStatus())
	}
	if response.GetTotalCount() != 2 {
		t.Fatalf("expected total count 2, got %d", response.GetTotalCount())
	}
}

func TestServiceQueryServiceListServiceWorkspaces(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"alpha/composia-meta.yaml": "name: alpha\nnodes:\n  - main\n",
		"draft/composia-meta.yaml": "name: draft\n",
		"scratch/README.md":        "hello\n",
	})

	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "alpha"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterServiceQueryServiceHandler(rpcServer, &serviceQueryServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir}, availableNodeIDs: map[string]struct{}{"main": {}}})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewServiceQueryServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	response, err := client.ListServiceWorkspaces(ctx, &controllerv1.ListServiceWorkspacesRequest{})
	if err != nil {
		t.Fatalf("list service workspaces: %v", err)
	}
	if len(response.GetWorkspaces()) != 3 {
		t.Fatalf("expected 3 workspaces, got %d", len(response.GetWorkspaces()))
	}
	alpha := response.GetWorkspaces()[0]
	if alpha.GetFolder() != "alpha" || !alpha.GetHasMeta() || !alpha.GetIsDeclared() || alpha.GetServiceName() != "alpha" {
		t.Fatalf("unexpected alpha workspace: %+v", alpha)
	}
	if alpha.GetActions().GetRestart().GetEnabled() || alpha.GetActions().GetImageCheck().GetEnabled() {
		t.Fatalf("unexpected workspace capabilities: %v", alpha.GetActions())
	}
	draft := response.GetWorkspaces()[1]
	if draft.GetFolder() != "draft" || !draft.GetHasMeta() || draft.GetIsDeclared() || draft.GetRuntimeStatus() != "needs_validation" {
		t.Fatalf("unexpected draft workspace: %+v", draft)
	}
	scratch := response.GetWorkspaces()[2]
	if scratch.GetFolder() != "scratch" || scratch.GetHasMeta() || scratch.GetRuntimeStatus() != "uninitialized" {
		t.Fatalf("unexpected scratch workspace: %+v", scratch)
	}
}

func TestServiceQueryServiceGetServiceWorkspaceReturnsOneWorkspace(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"alpha/composia-meta.yaml": "name: alpha\nnodes:\n  - main\n",
	})

	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "alpha"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterServiceQueryServiceHandler(rpcServer, &serviceQueryServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir}, availableNodeIDs: map[string]struct{}{"main": {}}})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewServiceQueryServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	// An unrelated malformed workspace must not affect a single-folder read.
	if err := os.MkdirAll(filepath.Join(repoDir, "broken", "composia-meta.yaml"), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"..", ".", ".git", "alpha/../alpha", "alpha/composia-meta.yaml", "missing"} {
		if _, err := client.GetServiceWorkspace(ctx, &controllerv1.GetServiceWorkspaceRequest{Folder: folder}); connect.CodeOf(err) != connect.CodeNotFound {
			t.Fatalf("unexpected workspace %q: %v", folder, err)
		}
	}
	response, err := client.GetServiceWorkspace(ctx, &controllerv1.GetServiceWorkspaceRequest{Folder: "alpha"})
	if err != nil {
		t.Fatalf("get service workspace: %v", err)
	}
	if response.GetSnapshot() != nil || response.GetWorkspace().GetFolder() != "alpha" || response.GetWorkspace().GetServiceName() != "alpha" {
		t.Fatalf("unexpected service workspace: %+v", response.GetWorkspace())
	}
}

func TestServiceQueryServiceGetServiceReturnsMinimalSummary(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	createGitRepoWithService(t, repoDir, "alpha", "main")

	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "alpha"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-alpha", Type: task.TypeDeploy, Source: task.SourceCLI, ServiceName: "alpha", NodeID: "main", CreatedAt: time.Date(2026, 4, 4, 10, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("create task: %v", err)
	}
	if err := db.CompleteTask(ctx, "task-alpha", task.StatusSucceeded, time.Date(2026, 4, 4, 10, 5, 0, 0, time.UTC), ""); err != nil {
		t.Fatalf("complete task: %v", err)
	}
	if err := db.UpdateServiceInstanceRuntimeStatus(ctx, "alpha", "main", store.ServiceRuntimeRunning, time.Date(2026, 4, 4, 10, 5, 30, 0, time.UTC)); err != nil {
		t.Fatalf("update service instance runtime status: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterServiceQueryServiceHandler(rpcServer, &serviceQueryServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir}, availableNodeIDs: map[string]struct{}{"main": {}}})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewServiceQueryServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	response, err := client.GetService(ctx, &controllerv1.GetServiceRequest{ServiceName: "alpha"})
	if err != nil {
		t.Fatalf("get service: %v", err)
	}
	if response.GetName() != "alpha" || len(response.GetNodes()) != 1 || response.GetNodes()[0] != "main" {
		t.Fatalf("unexpected service response: %+v", response)
	}
	if len(response.GetInstances()) != 1 || response.GetInstances()[0].GetNodeId() != "main" {
		t.Fatalf("unexpected service instances: %+v", response.GetInstances())
	}
	if !response.GetEnabled() {
		t.Fatalf("expected enabled service")
	}
	if response.GetRuntimeStatus() != "running" {
		t.Fatalf("expected runtime status running, got %q", response.GetRuntimeStatus())
	}
}

func TestServiceImageUpdateChecksDefaultToFirstTargetNode(t *testing.T) {
	t.Parallel()
	repoDir := filepath.Join(t.TempDir(), "repo")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"app/composia-meta.yaml": "name: app\nnodes:\n  - main\n  - edge\n",
	})
	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "edge"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"app": {"main", "edge"}}); err != nil {
		t.Fatal(err)
	}
	checkedAt := time.Date(2026, 9, 13, 6, 0, 0, 0, time.UTC)
	if err := db.UpsertServiceImageUpdateChecks(ctx, []store.ServiceImageUpdateCheck{
		{ServiceName: "app", NodeID: "main", ImageName: "api", ImageRef: "example/api", CheckStatus: store.ImageCheckStatusOK, CheckedAt: checkedAt},
		{ServiceName: "app", NodeID: "edge", ImageName: "api", ImageRef: "example/api", CheckStatus: store.ImageCheckStatusOK, CheckedAt: checkedAt},
	}); err != nil {
		t.Fatal(err)
	}
	server := &serviceQueryServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir}, availableNodeIDs: map[string]struct{}{"main": {}, "edge": {}}}
	response, err := server.GetServiceImageUpdateChecks(ctx, &controllerv1.GetServiceImageUpdateChecksRequest{ServiceName: "app"})
	if err != nil {
		t.Fatal(err)
	}
	if len(response.GetChecks()) != 1 || response.GetChecks()[0].GetNodeId() != "main" {
		t.Fatalf("unexpected aggregate checks: %+v", response.GetChecks())
	}
}

func TestServiceCommandServiceDeployCreatesPendingTask(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithService(t, repoDir, "demo", "main")

	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create log dir: %v", err)
	}

	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "demo"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 4, 10, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterServiceCommandServiceHandler(rpcServer, newServiceCommandServer(newCatalogWorkspace(db, &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}}), nil))
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewServiceCommandServiceClient(connect.NewClient(connecthttp.NewTransport(
		httpServer.Client(),
		httpServer.URL,
		connecthttp.WithReadMaxBytes(0),
	), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken),
	))

	response, err := client.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{ServiceName: "demo", Action: controllerv1.ServiceAction_SERVICE_ACTION_DEPLOY})
	if err != nil {
		t.Fatalf("deploy service: %v", err)
	}
	queuedTask := singleQueuedServiceActionTask(t, response)
	if queuedTask.GetAttemptId() == "" {
		t.Fatalf("expected task ID in deploy response")
	}
	if queuedTask.GetStatus() != controllerv1.TaskStatus_TASK_STATUS_PENDING {
		t.Fatalf("expected pending deploy task, got %q", queuedTask.GetStatus())
	}
	if queuedTask.GetRepoRevision() == "" {
		t.Fatalf("expected repo revision in deploy response")
	}

	detail, err := db.GetTask(ctx, queuedTask.GetAttemptId())
	if err != nil {
		t.Fatalf("get created task: %v", err)
	}
	if detail.Record.ServiceName != "demo" || detail.Record.NodeID != "main" {
		t.Fatalf("unexpected created task record: %+v", detail.Record)
	}
	if detail.Record.Source != task.SourceCLI {
		t.Fatalf("expected default CLI task source, got %q", detail.Record.Source)
	}
	if detail.Record.LogPath == "" {
		t.Fatalf("expected task log path to be set")
	}
	if _, err := os.Stat(detail.Record.LogPath); err != nil {
		t.Fatalf("expected task log file to exist: %v", err)
	}
}

func TestServiceCommandServiceImageCheckCreatesPendingTask(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"demo/composia-meta.yaml": "name: demo\nnodes:\n  - main\nupdate:\n  check_schedule: none\n  images:\n    api:\n      image: ghcr.io/example/api\n      current:\n        tag: 1.0.0\n      discovery:\n        sources:\n          - type: auto\n      filter:\n        type: semver\n",
	})
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create task log dir: %v", err)
	}

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := syncDeclaredServicesForTests(ctx, db, "demo"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	seedAppliedService(t, db, repoDir, "demo")
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Now().UTC()}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}

	cfg := &config.ControllerConfig{
		RepoDir: repoDir,
		LogDir:  logDir,
		Nodes:   []config.NodeConfig{{ID: "main"}},
		Updates: &config.ControllerUpdatesConfig{Semver: &config.ControllerUpdatesSemverConfig{DefaultAllow: []string{"patch", "minor"}}},
	}
	server := &serviceCommandServer{db: db, cfg: cfg, availableNodeIDs: configuredNodeIDs(cfg)}
	response, err := server.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{ServiceName: "demo", Action: controllerv1.ServiceAction_SERVICE_ACTION_IMAGE_CHECK})
	if err != nil {
		t.Fatalf("check service images: %v", err)
	}
	detail, err := db.GetTask(ctx, singleQueuedServiceActionTask(t, response).GetAttemptId())
	if err != nil {
		t.Fatalf("get image check task: %v", err)
	}
	params := detail.Record.Plan
	if detail.Record.Type != task.TypeImageCheck || detail.Record.Source != task.SourceCLI || params.ImageCheckBatchID == "" || len(params.ImageNames) != 0 || strings.Join(params.SemverAllow, ",") != "patch,minor" {
		t.Fatalf("unexpected image check task: record=%+v params=%+v", detail.Record, params)
	}
}

func TestServiceCommandServiceDeployIgnoresUnrelatedInvalidDraft(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithService(t, repoDir, "demo", "main")
	if err := os.MkdirAll(filepath.Join(repoDir, "draft"), 0o750); err != nil {
		t.Fatalf("create draft dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "draft", "composia-meta.yaml"), []byte("name: draft\nnodes:\n  - missing\n"), 0o600); err != nil {
		t.Fatalf("write invalid draft meta: %v", err)
	}

	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create log dir: %v", err)
	}

	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "demo"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 4, 10, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterServiceCommandServiceHandler(rpcServer, newServiceCommandServer(newCatalogWorkspace(db, &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}}), nil))
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewServiceCommandServiceClient(connect.NewClient(connecthttp.NewTransport(
		httpServer.Client(),
		httpServer.URL,
		connecthttp.WithReadMaxBytes(0),
	), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken),
	))

	response, err := client.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{ServiceName: "demo", Action: controllerv1.ServiceAction_SERVICE_ACTION_DEPLOY})
	if err != nil {
		t.Fatalf("deploy service with unrelated invalid draft: %v", err)
	}
	if singleQueuedServiceActionTask(t, response).GetAttemptId() == "" {
		t.Fatalf("expected task ID in deploy response")
	}
}

func TestServiceCommandServiceDeployReturnsAllQueuedTasks(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"demo/composia-meta.yaml": "name: demo\nnodes:\n  - main\n  - edge\n",
	})

	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create log dir: %v", err)
	}

	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"demo": {"main", "edge"}}); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "edge"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	for _, nodeID := range []string{"main", "edge"} {
		if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: nodeID, HeartbeatAt: time.Date(2026, 4, 4, 10, 0, 0, 0, time.UTC)}); err != nil {
			t.Fatalf("record heartbeat for %s: %v", nodeID, err)
		}
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})
	rpcServer := connect.NewServer(interceptor)
	controllerv1connect.RegisterServiceCommandServiceHandler(rpcServer, newServiceCommandServer(newCatalogWorkspace(db, &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}, {ID: "edge"}}}), nil))
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewServiceCommandServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	response, err := client.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{ServiceName: "demo", Action: controllerv1.ServiceAction_SERVICE_ACTION_DEPLOY})
	if err != nil {
		t.Fatalf("deploy service: %v", err)
	}
	if len(response.GetAttempts()) != 2 {
		t.Fatalf("expected 2 queued deploy tasks, got %d", len(response.GetAttempts()))
	}
	seenNodes := make(map[string]struct{}, len(response.GetAttempts()))
	for _, queuedTask := range response.GetAttempts() {
		if queuedTask.GetAttemptId() == "" || queuedTask.GetStatus() != controllerv1.TaskStatus_TASK_STATUS_PENDING || queuedTask.GetRepoRevision() == "" {
			t.Fatalf("unexpected queued task: %+v", queuedTask)
		}
		detail, err := db.GetTask(ctx, queuedTask.GetAttemptId())
		if err != nil {
			t.Fatalf("get queued task %q: %v", queuedTask.GetAttemptId(), err)
		}
		seenNodes[detail.Record.NodeID] = struct{}{}
	}
	if len(seenNodes) != 2 {
		t.Fatalf("expected queued tasks for both nodes, got %+v", seenNodes)
	}
}

func TestServiceCommandServiceDeployUsesWebSourceHeader(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithService(t, repoDir, "demo", "main")

	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create log dir: %v", err)
	}

	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "demo"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 4, 10, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterServiceCommandServiceHandler(rpcServer, newServiceCommandServer(newCatalogWorkspace(db, &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}}), nil))
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	requestInterceptor, err := rpcutil.NewStaticHeadersInterceptor(map[string]string{"X-Composia-Source": "web"})
	if err != nil {
		t.Fatal(err)
	}
	client := controllerv1connect.NewServiceCommandServiceClient(connect.NewClient(connecthttp.NewTransport(
		httpServer.Client(),
		httpServer.URL,
		connecthttp.WithReadMaxBytes(0),
	), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken), requestInterceptor,
	))

	response, err := client.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{ServiceName: "demo", Action: controllerv1.ServiceAction_SERVICE_ACTION_DEPLOY})
	if err != nil {
		t.Fatalf("deploy service: %v", err)
	}

	detail, err := db.GetTask(ctx, singleQueuedServiceActionTask(t, response).GetAttemptId())
	if err != nil {
		t.Fatalf("get created task: %v", err)
	}
	if detail.Record.Source != task.SourceWeb {
		t.Fatalf("expected web task source, got %q", detail.Record.Source)
	}
}

func TestServiceCommandServiceDeployUsesOthersSourceHeader(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithService(t, repoDir, "demo", "main")

	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create log dir: %v", err)
	}

	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "demo"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 4, 10, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterServiceCommandServiceHandler(rpcServer, newServiceCommandServer(newCatalogWorkspace(db, &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}}), nil))
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	requestInterceptor, err := rpcutil.NewStaticHeadersInterceptor(map[string]string{"X-Composia-Source": "others"})
	if err != nil {
		t.Fatal(err)
	}
	client := controllerv1connect.NewServiceCommandServiceClient(connect.NewClient(connecthttp.NewTransport(
		httpServer.Client(),
		httpServer.URL,
		connecthttp.WithReadMaxBytes(0),
	), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken), requestInterceptor,
	))

	response, err := client.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{ServiceName: "demo", Action: controllerv1.ServiceAction_SERVICE_ACTION_DEPLOY})
	if err != nil {
		t.Fatalf("deploy service: %v", err)
	}

	detail, err := db.GetTask(ctx, singleQueuedServiceActionTask(t, response).GetAttemptId())
	if err != nil {
		t.Fatalf("get created task: %v", err)
	}
	if detail.Record.Source != task.SourceOthers {
		t.Fatalf("expected others task source, got %q", detail.Record.Source)
	}
}

func TestServiceCommandServiceCaddySyncCreatesPendingTask(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"demo/composia-meta.yaml": "name: demo\nnodes:\n  - main\nnetwork:\n  caddy:\n    enabled: true\n    source: ./demo.caddy\n",
		"demo/demo.caddy":         "demo.example.com { reverse_proxy 127.0.0.1:8080 }\n",
	})

	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create log dir: %v", err)
	}

	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "demo"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 4, 10, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterServiceCommandServiceHandler(rpcServer, &serviceCommandServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}}, availableNodeIDs: map[string]struct{}{"main": {}}})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()
	client := controllerv1connect.NewServiceCommandServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	response, err := client.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{ServiceName: "demo", Action: controllerv1.ServiceAction_SERVICE_ACTION_CADDY_SYNC})
	if err != nil {
		t.Fatalf("caddy sync service: %v", err)
	}
	queuedTask := singleQueuedServiceActionTask(t, response)
	if queuedTask.GetStatus() != controllerv1.TaskStatus_TASK_STATUS_PENDING {
		t.Fatalf("expected pending caddy sync task, got %q", queuedTask.GetStatus())
	}
	detail, err := db.GetTask(ctx, queuedTask.GetAttemptId())
	if err != nil {
		t.Fatalf("get caddy sync task: %v", err)
	}
	if detail.Record.Type != task.TypeCaddySync {
		t.Fatalf("expected caddy_sync task type, got %q", detail.Record.Type)
	}
	params := detail.Record.Plan
	if params.ServiceDir != "demo" || len(params.ServiceDirs) != 0 || params.FullRebuild {
		t.Fatalf("unexpected caddy sync params: %+v", params)
	}
}

func TestServiceCommandServiceDeployRejectsOfflineOrDisabledNode(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithService(t, repoDir, "demo", "main")

	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create log dir: %v", err)
	}

	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "demo"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})

	makeClient := func(nodes []config.NodeConfig) controllerv1connect.ServiceCommandServiceClient {
		rpcServer := connect.NewServer(interceptor)
		controllerv1connect.RegisterServiceCommandServiceHandler(rpcServer, newServiceCommandServer(newCatalogWorkspace(db, &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: nodes}), nil))
		mux := http.NewServeMux()
		connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
		httpServer := httptest.NewServer(mux)
		t.Cleanup(httpServer.Close)
		return controllerv1connect.NewServiceCommandServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	}

	offlineClient := makeClient([]config.NodeConfig{{ID: "main"}})
	_, err = offlineClient.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{ServiceName: "demo", Action: controllerv1.ServiceAction_SERVICE_ACTION_DEPLOY})
	if err == nil {
		t.Fatalf("expected offline node deploy to fail")
	}
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("expected failed precondition for offline node, got %v", err)
	}

	trueValue := true
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 4, 10, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}
	disabledClient := makeClient([]config.NodeConfig{{ID: "main", Enabled: boolPtr(false), Token: "main-token"}, {ID: "other", Enabled: &trueValue}})
	_, err = disabledClient.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{ServiceName: "demo", Action: controllerv1.ServiceAction_SERVICE_ACTION_DEPLOY})
	if err == nil {
		t.Fatalf("expected disabled node deploy to fail")
	}
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("expected failed precondition for disabled node, got %v", err)
	}
}

func TestServiceCommandServiceStopAndRestartCreatePendingTasks(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithService(t, repoDir, "demo", "main")

	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create log dir: %v", err)
	}

	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "demo"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	seedAppliedService(t, db, repoDir, "demo")
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 4, 11, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterServiceCommandServiceHandler(rpcServer, &serviceCommandServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}}, availableNodeIDs: map[string]struct{}{"main": {}}})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewServiceCommandServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))

	stopResponse, err := client.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{ServiceName: "demo", Action: controllerv1.ServiceAction_SERVICE_ACTION_STOP})
	if err != nil {
		t.Fatalf("stop service: %v", err)
	}
	stopTask := singleQueuedServiceActionTask(t, stopResponse)
	if stopTask.GetStatus() != controllerv1.TaskStatus_TASK_STATUS_PENDING {
		t.Fatalf("expected pending stop task, got %q", stopTask.GetStatus())
	}
	if err := db.CompleteTask(ctx, stopTask.GetAttemptId(), task.StatusSucceeded, time.Date(2026, 4, 4, 12, 0, 0, 0, time.UTC), ""); err != nil {
		t.Fatalf("complete stop task: %v", err)
	}

	restartResponse, err := client.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{ServiceName: "demo", Action: controllerv1.ServiceAction_SERVICE_ACTION_RESTART})
	if err != nil {
		t.Fatalf("restart service: %v", err)
	}
	if singleQueuedServiceActionTask(t, restartResponse).GetStatus() != controllerv1.TaskStatus_TASK_STATUS_PENDING {
		t.Fatalf("expected pending restart task, got %q", singleQueuedServiceActionTask(t, restartResponse).GetStatus())
	}
}

func TestServiceCommandServiceRejectsConfigInfraRestart(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"host-service/composia-meta.yaml": "name: host-service\nnodes:\n  - main\ninfra:\n  config: {}\nnetwork:\n  caddy:\n    enabled: true\n    source: ./host-service.caddy\n",
	})

	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create log dir: %v", err)
	}

	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "host-service"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	seedAppliedService(t, db, repoDir, "host-service")
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 4, 11, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterServiceCommandServiceHandler(rpcServer, &serviceCommandServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}}, availableNodeIDs: map[string]struct{}{"main": {}}})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewServiceCommandServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	_, err = client.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{ServiceName: "host-service", Action: controllerv1.ServiceAction_SERVICE_ACTION_RESTART})
	if err == nil {
		t.Fatalf("expected infra.config restart to fail")
	}
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("expected failed precondition, got %v", err)
	}
}

func TestServiceCommandServiceUpdateCreatesPendingTask(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithService(t, repoDir, "demo", "main")

	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create log dir: %v", err)
	}

	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "demo"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	seedAppliedService(t, db, repoDir, "demo")
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 4, 12, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterServiceCommandServiceHandler(rpcServer, &serviceCommandServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}}, availableNodeIDs: map[string]struct{}{"main": {}}})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewServiceCommandServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	response, err := client.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{ServiceName: "demo", Action: controllerv1.ServiceAction_SERVICE_ACTION_UPDATE})
	if err != nil {
		t.Fatalf("update service: %v", err)
	}
	if singleQueuedServiceActionTask(t, response).GetStatus() != controllerv1.TaskStatus_TASK_STATUS_PENDING {
		t.Fatalf("expected pending update task, got %q", singleQueuedServiceActionTask(t, response).GetStatus())
	}
}

func TestServiceCommandServiceUpdateWithImageSelectionsReturnsRepoWriteResult(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	secretsCfg := writeAgeTestConfig(t, rootDir)
	encryptedEnv, err := secretutil.Encrypt("API_VERSION=1.2.3\n", secretsCfg)
	if err != nil {
		t.Fatalf("encrypt env file: %v", err)
	}
	createGitRepoWithContent(t, repoDir, map[string]string{
		"demo/composia-meta.yaml": "name: demo\nnodes:\n  - main\nupdate:\n  images:\n    api:\n      image: ghcr.io/example/api\n      current:\n        env:\n          file: .env.enc\n          key: API_VERSION\n      discovery:\n        sources:\n          - type: auto\n      filter:\n        type: semver\n",
		"demo/.env.enc":           string(encryptedEnv),
	})

	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create log dir: %v", err)
	}

	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "demo"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	seedAppliedRevision(t, db, &config.ControllerConfig{RepoDir: repoDir, Secrets: secretsCfg}, "demo", mustCurrentRevision(t, repoDir))
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 4, 12, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}
	if err := db.UpsertServiceImageUpdateChecks(ctx, []store.ServiceImageUpdateCheck{{
		ServiceName:       "demo",
		NodeID:            "main",
		ImageName:         "api",
		ImageRef:          "ghcr.io/example/api",
		PolicyType:        "semver",
		CurrentValue:      "1.2.3@sha256:old",
		CurrentTag:        "1.2.3",
		CurrentDigest:     "sha256:old",
		CandidateTag:      "1.3.0",
		CandidateDigest:   "sha256:new",
		CandidateTagsJSON: `["1.3.0"]`,
		UpdateAvailable:   true,
		CheckStatus:       store.ImageCheckStatusOK,
		CheckedAt:         time.Date(2026, 4, 4, 11, 59, 0, 0, time.UTC),
	}}); err != nil {
		t.Fatalf("upsert image update checks: %v", err)
	}
	baseRevision, err := repo.CurrentRevision(repoDir)
	if err != nil {
		t.Fatalf("current repo revision: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})
	rpcServer := connect.NewServer(interceptor)
	controllerv1connect.RegisterServiceCommandServiceHandler(rpcServer, newServiceCommandServer(newCatalogWorkspace(db, &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}, Secrets: secretsCfg}), nil))
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewServiceCommandServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	response, err := client.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{
		ServiceName:   "demo",
		Action:        controllerv1.ServiceAction_SERVICE_ACTION_UPDATE,
		ImageUpdates:  []*controllerv1.ImageUpdateSelection{{ImageName: "api", UseDetected: true}},
		BaseRevision:  baseRevision,
		CommitMessage: "update images for demo",
	})
	if err != nil {
		t.Fatalf("update service with image selection: %v", err)
	}
	queuedTask := singleQueuedServiceActionTask(t, response)
	if queuedTask.GetStatus() != controllerv1.TaskStatus_TASK_STATUS_PENDING {
		t.Fatalf("expected pending update task, got %q", queuedTask.GetStatus())
	}
	if response.GetRepoWrite() == nil || response.GetRepoWrite().GetCommitId() == "" {
		t.Fatalf("expected repo write result, got %+v", response.GetRepoWrite())
	}
	updatedEnv, err := secretutil.DecryptFile(filepath.Join(repoDir, "demo", ".env.enc"), secretsCfg)
	if err != nil {
		t.Fatalf("read updated env file: %v", err)
	}
	if updatedEnv != "API_VERSION=1.3.0@sha256:new\n" {
		t.Fatalf("unexpected updated env file:\n%s", updatedEnv)
	}
}

func TestServiceCommandServiceUpdateDNSCreatesPendingTaskWithoutOnlineNode(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"demo/composia-meta.yaml": "name: demo\nnodes:\n  - main\nnetwork:\n  dns:\n    provider: cloudflare\n    hostname: demo.example.com\n",
	})
	logDir := filepath.Join(rootDir, "logs")
	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create log dir: %v", err)
	}
	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "demo"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})
	rpcServer := connect.NewServer(interceptor)
	controllerv1connect.RegisterServiceCommandServiceHandler(rpcServer, &serviceCommandServer{
		db: db,
		cfg: &config.ControllerConfig{
			RepoDir: repoDir,
			LogDir:  logDir,
			Nodes:   []config.NodeConfig{{ID: "main"}},
			DNS:     &config.ControllerDNSConfig{Cloudflare: &config.CloudflareDNSConfig{APIToken: "dns-token"}},
		},
		availableNodeIDs: map[string]struct{}{"main": {}},
	})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	requestInterceptor, err := rpcutil.NewStaticHeadersInterceptor(map[string]string{"X-Composia-Source": "web"})
	if err != nil {
		t.Fatal(err)
	}
	client := controllerv1connect.NewServiceCommandServiceClient(connect.NewClient(connecthttp.NewTransport(
		httpServer.Client(),
		httpServer.URL,
		connecthttp.WithReadMaxBytes(0),
	), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken), requestInterceptor,
	))

	response, err := client.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{ServiceName: "demo", Action: controllerv1.ServiceAction_SERVICE_ACTION_DNS_UPDATE})
	if err != nil {
		t.Fatalf("update service dns: %v", err)
	}
	queuedTask := singleQueuedServiceActionTask(t, response)
	if queuedTask.GetStatus() != controllerv1.TaskStatus_TASK_STATUS_PENDING {
		t.Fatalf("expected pending dns update task, got %q", queuedTask.GetStatus())
	}
	detail, err := db.GetTask(ctx, queuedTask.GetAttemptId())
	if err != nil {
		t.Fatalf("get dns update task: %v", err)
	}
	if detail.Record.Type != task.TypeDNSUpdate {
		t.Fatalf("expected dns_update task type, got %q", detail.Record.Type)
	}
	if detail.Record.Source != task.SourceWeb {
		t.Fatalf("expected web task source, got %q", detail.Record.Source)
	}
}

func TestReplaceEnvFileValueUpdatesExistingKey(t *testing.T) {
	updated, err := replaceEnvFileValue("API_VERSION=1.2.3\nOTHER=value\n", "API_VERSION", "1.3.0@sha256:new")
	if err != nil {
		t.Fatalf("replace env file value: %v", err)
	}
	if updated != "API_VERSION=1.3.0@sha256:new\nOTHER=value\n" {
		t.Fatalf("unexpected updated env:\n%s", updated)
	}
}

func TestReplaceYAMLPathImageValueUpdatesImage(t *testing.T) {
	updated, err := replaceYAMLPathImageValue("services:\n  api:\n    image: ghcr.io/example/api:1.2.3\n", "services.api.image", "ghcr.io/example/api", "1.3.0@sha256:new")
	if err != nil {
		t.Fatalf("replace yaml path image value: %v", err)
	}
	if !strings.Contains(updated, "image: ghcr.io/example/api:1.3.0@sha256:new") {
		t.Fatalf("unexpected updated yaml:\n%s", updated)
	}
}

func TestServiceCommandServiceBackupCreatesPendingTaskWithDefaultDataNames(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"alpha/composia-meta.yaml":  "name: alpha\nnodes:\n  - main\ndata_protect:\n  data:\n    - name: config\n      backup:\n        strategy: files.copy\n        include:\n          - ./config\n    - name: db\n      backup:\n        strategy: files.copy\n        include:\n          - ./db\nbackup:\n  data:\n    - name: config\n    - name: db\n      enabled: false\n",
		"rustic/composia-meta.yaml": "name: rustic\nnodes:\n  - main\ninfra:\n  rustic:\n    compose_service: rustic\n",
	})
	logDir := filepath.Join(rootDir, "logs")
	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create log dir: %v", err)
	}

	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "alpha", "rustic"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	seedAppliedService(t, db, repoDir, "rustic")
	seedAppliedService(t, db, repoDir, "alpha")
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 4, 13, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})
	rpcServer := connect.NewServer(interceptor)
	controllerv1connect.RegisterServiceCommandServiceHandler(rpcServer, &serviceCommandServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}}, availableNodeIDs: map[string]struct{}{"main": {}}})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewServiceCommandServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	response, err := client.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{ServiceName: "alpha", Action: controllerv1.ServiceAction_SERVICE_ACTION_BACKUP})
	if err != nil {
		t.Fatalf("backup service: %v", err)
	}
	queuedTask := singleQueuedServiceActionTask(t, response)
	if queuedTask.GetStatus() != controllerv1.TaskStatus_TASK_STATUS_PENDING {
		t.Fatalf("expected pending backup task, got %q", queuedTask.GetStatus())
	}
	detail, err := db.GetTask(ctx, queuedTask.GetAttemptId())
	if err != nil {
		t.Fatalf("get backup task: %v", err)
	}
	params := detail.Record.Plan
	if len(params.DataNames) != 1 || params.DataNames[0] != "config" {
		t.Fatalf("unexpected backup task params: %+v", params)
	}
}

func TestServiceCommandServiceBackupRejectsNodeWithoutRusticInfra(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"alpha/composia-meta.yaml":  "name: alpha\nnodes:\n  - main\n  - edge\ndata_protect:\n  data:\n    - name: config\n      backup:\n        strategy: files.copy\n        include:\n          - ./config\nbackup:\n  data:\n    - name: config\n",
		"rustic/composia-meta.yaml": "name: rustic\nnodes:\n  - main\ninfra:\n  rustic:\n    compose_service: rustic\n",
	})
	logDir := filepath.Join(rootDir, "logs")
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create log dir: %v", err)
	}
	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "edge"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	for _, nodeID := range []string{"main", "edge"} {
		if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: nodeID, HeartbeatAt: time.Date(2026, 4, 4, 13, 0, 0, 0, time.UTC)}); err != nil {
			t.Fatalf("record heartbeat for %s: %v", nodeID, err)
		}
	}

	if err := db.SyncDeclaredServices(ctx, map[string][]string{"alpha": {"main", "edge"}}); err != nil {
		t.Fatal(err)
	}
	seedAppliedService(t, db, repoDir, "alpha")
	server := &serviceCommands{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}, {ID: "edge"}}}, availableNodeIDs: map[string]struct{}{"main": {}, "edge": {}}}
	_, err := server.createServiceTasksWithOptions(ctx, "alpha", []string{"edge"}, task.TypeBackup, []string{"config"}, serviceTaskCreateOptions{Source: task.SourceCLI})
	if err == nil {
		t.Fatal("expected backup on node without rustic infra to fail")
	}
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "rustic infra service") {
		t.Fatalf("expected rustic target validation error, got %v", err)
	}
}

func TestServiceCommandServiceMigrateCreatesPendingControllerTask(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"rustic/composia-meta.yaml": "name: rustic\nnodes: [main, edge]\ninfra:\n  rustic:\n    compose_service: rustic\n",
		"alpha/composia-meta.yaml":  "name: alpha\nnodes:\n  - main\ndata_protect:\n  data:\n    - name: config\n      backup:\n        strategy: files.copy\n        include:\n          - app_data\n      restore:\n        strategy: files.copy\n        include:\n          - app_data\nbackup:\n  data:\n    - name: config\nmigrate:\n  data:\n    - name: config\n",
	})
	logDir := filepath.Join(rootDir, "logs")
	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create log dir: %v", err)
	}

	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"alpha": {"main"}, "rustic": {"main", "edge"}}); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "edge"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	seedAppliedService(t, db, repoDir, "rustic")
	seedAppliedService(t, db, repoDir, "alpha")
	for _, nodeID := range []string{"main", "edge"} {
		if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: nodeID, HeartbeatAt: time.Date(2026, 4, 4, 13, 0, 0, 0, time.UTC)}); err != nil {
			t.Fatalf("record heartbeat for %s: %v", nodeID, err)
		}
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})
	rpcServer := connect.NewServer(interceptor)
	controllerv1connect.RegisterServiceCommandServiceHandler(rpcServer, newServiceCommandServer(newCatalogWorkspace(db, &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}, {ID: "edge"}}}), nil))
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	requestInterceptor, err := rpcutil.NewStaticHeadersInterceptor(map[string]string{"X-Composia-Source": "web"})
	if err != nil {
		t.Fatal(err)
	}
	client := controllerv1connect.NewServiceCommandServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken), requestInterceptor))
	response, err := client.MigrateService(ctx, &controllerv1.MigrateServiceRequest{ServiceName: "alpha", SourceNodeId: "main", TargetNodeId: "edge"})
	if err != nil {
		t.Fatalf("migrate service: %v", err)
	}
	if response.GetAttemptId() == "" {
		t.Fatalf("expected migrate task ID")
	}
	detail, err := db.GetTask(ctx, response.GetAttemptId())
	if err != nil {
		t.Fatalf("get migrate task: %v", err)
	}
	if detail.Record.Type != task.TypeMigrate {
		t.Fatalf("expected migrate task type, got %q", detail.Record.Type)
	}
	if detail.Record.Source != task.SourceWeb {
		t.Fatalf("expected migrate task source web, got %q", detail.Record.Source)
	}
	params := detail.Record.Plan
	if params.SourceNodeID != "main" || params.TargetNodeID != "edge" {
		t.Fatalf("unexpected migrate params: %+v", params)
	}
	if len(params.DataNames) != 1 || params.DataNames[0] != "config" {
		t.Fatalf("unexpected migrate data names: %+v", params.DataNames)
	}
}

func TestPlanRequestedServiceImageUpdatesIncludesMutableAllDetected(t *testing.T) {
	t.Parallel()

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"app": {"main"}}); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.UpsertServiceImageUpdateChecks(ctx, []store.ServiceImageUpdateCheck{{
		ServiceName:     "app",
		NodeID:          "main",
		ImageName:       "web",
		ImageRef:        "nginx",
		PolicyType:      "digest",
		CurrentTag:      "latest",
		CurrentDigest:   "sha256:old",
		CandidateTag:    "latest",
		CandidateDigest: "sha256:new",
		UpdateAvailable: true,
		CheckStatus:     store.ImageCheckStatusOK,
		CheckedAt:       time.Date(2026, 5, 8, 4, 0, 0, 0, time.UTC),
	}}); err != nil {
		t.Fatalf("upsert image update checks: %v", err)
	}

	backupBeforeUpdate := true
	service := repo.Service{
		Name:        "app",
		TargetNodes: []string{"main"},
		Meta: repo.ServiceMeta{Update: &repo.UpdateConfig{Images: map[string]repo.ImageUpdateConfig{
			"web": {
				Image:              "nginx",
				BackupBeforeUpdate: &backupBeforeUpdate,
				Current:            repo.ImageUpdateCurrent{Tag: "latest"},
				Discovery:          repo.ImageUpdateDiscovery{Sources: []repo.ImageUpdateDiscoverySource{{Type: "digest"}}},
			},
		}}},
	}
	server := &serviceCommands{db: db, cfg: &config.ControllerConfig{}}
	planned, err := server.planRequestedServiceImageUpdates(ctx, service, []string{"main"}, nil, true)
	if err != nil {
		t.Fatalf("plan image updates: %v", err)
	}
	if len(planned) != 1 || planned[0].ImageName != "web" || planned[0].RepoBacked {
		t.Fatalf("unexpected planned mutable update: %+v", planned)
	}
	if !serviceImageUpdatesNeedBackup(server.cfg, service.Meta.Update, service.Meta.Update.Images, planned, nil, nil) {
		t.Fatalf("expected mutable all-detected update to require backup")
	}
}

func TestPlanRequestedServiceImageUpdatesRejectsEmptyAllDetected(t *testing.T) {
	t.Parallel()

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"app": {"main"}}); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	service := repo.Service{
		Name:        "app",
		TargetNodes: []string{"main"},
		Meta: repo.ServiceMeta{Update: &repo.UpdateConfig{Images: map[string]repo.ImageUpdateConfig{
			"api": {
				Image:     "ghcr.io/example/api",
				Current:   repo.ImageUpdateCurrent{Env: &repo.ImageUpdateCurrentEnv{File: ".env", Key: "API_TAG"}},
				Discovery: repo.ImageUpdateDiscovery{Sources: []repo.ImageUpdateDiscoverySource{{Type: "auto"}}},
				Filter:    &repo.ImageUpdateFilter{Type: "semver"},
			},
		}}},
	}
	server := &serviceCommands{db: db, cfg: &config.ControllerConfig{}}
	_, err := server.planRequestedServiceImageUpdates(ctx, service, []string{"main"}, nil, true)
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("expected failed precondition, got %v", err)
	}
}

func TestPlanRequestedServiceImageUpdatesRejectsNonOKCandidates(t *testing.T) {
	t.Parallel()

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"app": {"main"}}); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	service := repo.Service{
		Name: "app", TargetNodes: []string{"main"},
		Meta: repo.ServiceMeta{Update: &repo.UpdateConfig{Images: map[string]repo.ImageUpdateConfig{
			"api": {Discovery: repo.ImageUpdateDiscovery{Sources: []repo.ImageUpdateDiscoverySource{{Type: "auto"}}}},
			"web": {Discovery: repo.ImageUpdateDiscovery{Sources: []repo.ImageUpdateDiscoverySource{{Type: "digest"}}}},
		}}},
	}
	if err := db.UpsertServiceImageUpdateChecks(ctx, []store.ServiceImageUpdateCheck{
		{ServiceName: "app", NodeID: "main", ImageName: "api", ImageRef: "example/api", CandidateTag: "2.0", UpdateAvailable: true, CheckStatus: store.ImageCheckStatusError},
		{ServiceName: "app", NodeID: "main", ImageName: "web", ImageRef: "example/web", CandidateDigest: "sha256:stale", UpdateAvailable: true, CheckStatus: store.ImageCheckStatusUnknown},
	}); err != nil {
		t.Fatalf("upsert image update checks: %v", err)
	}
	server := &serviceCommands{db: db}
	if planned, err := server.planRequestedServiceImageUpdates(ctx, service, service.TargetNodes, nil, true); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("plan all detected candidates: got %+v, %v; want failed precondition", planned, err)
	}
	if planned, err := server.planRequestedServiceImageUpdates(ctx, service, service.TargetNodes, []imageUpdateSelection{{ImageName: "api", UseDetected: true}}, false); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("plan explicitly detected candidate: got %+v, %v; want failed precondition", planned, err)
	}
}

func TestPlanRequestedServiceImageUpdatesValidatesManualDockerTag(t *testing.T) {
	t.Parallel()
	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	server := &serviceCommands{db: db}
	service := repo.Service{
		Name: "app", TargetNodes: []string{"main"},
		Meta: repo.ServiceMeta{Update: &repo.UpdateConfig{Images: map[string]repo.ImageUpdateConfig{"api": {}}}},
	}
	for _, tag := range []string{"has space", "sha:tag", ".bad", strings.Repeat("x", 129)} {
		_, err := server.planRequestedServiceImageUpdates(context.Background(), service, service.TargetNodes, []imageUpdateSelection{{ImageName: "api", TargetTag: tag}}, false)
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("plan manual tag %q: %v", tag, err)
		}
	}
	planned, err := server.planRequestedServiceImageUpdates(context.Background(), service, service.TargetNodes, []imageUpdateSelection{{ImageName: "api", TargetTag: "release-2.0_rc1"}}, false)
	if err != nil || len(planned) != 1 || planned[0].Tag != "release-2.0_rc1" {
		t.Fatalf("plan valid manual tag: %+v, %v", planned, err)
	}
}

func TestRunServiceUpdateRejectsAllDetectedForTargetSubset(t *testing.T) {
	t.Parallel()
	server := &serviceCommands{}
	service := repo.Service{Name: "app", TargetNodes: []string{"main", "edge"}}
	_, _, err := server.runServiceUpdateWithImageSelections(context.Background(), service, []string{"main"}, serviceTaskCreateOptions{}, serviceUpdate{useAllDetected: true})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("expected all-detected subset rejection, got %v", err)
	}
}

func TestRunServiceUpdateRejectsDetectedSelectionForTargetSubset(t *testing.T) {
	t.Parallel()
	server := &serviceCommands{}
	service := repo.Service{Name: "app", TargetNodes: []string{"main", "edge"}}
	_, _, err := server.runServiceUpdateWithImageSelections(context.Background(), service, []string{"main"}, serviceTaskCreateOptions{}, serviceUpdate{selections: []imageUpdateSelection{{ImageName: "api", UseDetected: true}}})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("expected detected subset rejection, got %v", err)
	}
}

func createGitRepoWithService(t *testing.T, repoDir, serviceName, nodeID string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(repoDir, serviceName), 0o750); err != nil {
		t.Fatalf("create repo directory: %v", err)
	}
	metaPath := filepath.Join(repoDir, serviceName, "composia-meta.yaml")
	content := "name: " + serviceName + "\nnodes:\n  - " + nodeID + "\n"
	if err := os.WriteFile(metaPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write service meta: %v", err)
	}
	runGit(t, repoDir, "init")
	runGit(t, repoDir, "add", ".")
	runGit(t, repoDir, "commit", "-m", "initial")
}

func createGitRepoWithContent(t *testing.T, repoDir string, files map[string]string) {
	t.Helper()
	for relativePath, content := range files {
		absolutePath := filepath.Join(repoDir, relativePath)
		if err := os.MkdirAll(filepath.Dir(absolutePath), 0o750); err != nil {
			t.Fatalf("create directory for %s: %v", relativePath, err)
		}
		if err := os.WriteFile(absolutePath, []byte(content), 0o600); err != nil {
			t.Fatalf("write file %s: %v", relativePath, err)
		}
	}
	runGit(t, repoDir, "init")
	runGit(t, repoDir, "add", ".")
	runGit(t, repoDir, "commit", "-m", "initial")
}

func runGit(t *testing.T, repoDir string, args ...string) {
	t.Helper()
	commandArgs := append([]string{"-C", repoDir, "-c", "commit.gpgsign=false", "-c", "user.name=Test", "-c", "user.email=test@example.com"}, args...)
	output, err := exec.CommandContext(context.Background(), "git", commandArgs...).CombinedOutput() //nolint:gosec
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(output))
	}
}

type assertError string

func (value assertError) Error() string {
	return string(value)
}
