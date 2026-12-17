package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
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
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func TestNodeQueryServiceListNodes(t *testing.T) {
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

	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "node-2"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{
		NodeID:      "main",
		HeartbeatAt: time.Date(2026, 4, 4, 12, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil //nolint:goconst
	})

	rpcServer := connect.NewServer(interceptor)

	controllerv1connect.RegisterNodeQueryServiceHandler(rpcServer, &nodeQueryServer{
		db: db,
		cfg: &config.ControllerConfig{
			Nodes: []config.NodeConfig{
				{ID: "main", DisplayName: "Main", Enabled: boolPtr(true)},
				{ID: "node-2"},
			},
		},
	})

	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewNodeQueryServiceClient(connect.NewClient(connecthttp.NewTransport(
		httpServer.Client(),
		httpServer.URL,
		connecthttp.WithReadMaxBytes(0),
	), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken),
	))

	response, err := client.ListNodes(context.Background(), &controllerv1.ListNodesRequest{})
	if err != nil {
		t.Fatalf("list nodes: %v", err)
	}
	if len(response.GetNodes()) != 2 {
		t.Fatalf("expected 2 nodes, got %d", len(response.GetNodes()))
	}
	if response.GetNodes()[0].GetNodeId() != "main" || !response.GetNodes()[0].GetIsOnline() {
		t.Fatalf("unexpected first node: %+v", response.GetNodes()[0])
	}
	if response.GetNodes()[0].GetDisplayName() != "Main" {
		t.Fatalf("expected explicit display name Main, got %q", response.GetNodes()[0].GetDisplayName())
	}
	if response.GetNodes()[1].GetDisplayName() != "node-2" {
		t.Fatalf("expected fallback display name node-2, got %q", response.GetNodes()[1].GetDisplayName())
	}
	if response.GetNodes()[1].GetEnabled() != true {
		t.Fatalf("expected nil enabled to default true")
	}
	if response.GetNodes()[1].GetIsOnline() {
		t.Fatalf("expected node-2 to be offline")
	}
}

func TestNodeQueryServiceGetNodeReturnsMinimalSummary(t *testing.T) {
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

	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := syncDeclaredServicesForTests(ctx, db, "caddy"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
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

	controllerv1connect.RegisterNodeQueryServiceHandler(rpcServer, &nodeQueryServer{db: db, cfg: &config.ControllerConfig{Nodes: []config.NodeConfig{{ID: "main", DisplayName: "Main"}}}})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewNodeQueryServiceClient(connect.NewClient(connecthttp.NewTransport(
		httpServer.Client(),
		httpServer.URL,
		connecthttp.WithReadMaxBytes(0),
	), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken),
	))

	response, err := client.GetNode(ctx, &controllerv1.GetNodeRequest{NodeId: "main"})
	if err != nil {
		t.Fatalf("get node: %v", err)
	}
	if response.GetNode().GetNodeId() != "main" || response.GetNode().GetDisplayName() != "Main" {
		t.Fatalf("unexpected node response: %+v", response.GetNode())
	}
	if !response.GetNode().GetIsOnline() {
		t.Fatalf("expected node to be online")
	}
}

func TestNodeMaintenanceServiceReloadNodeCaddyCreatesTask(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"edge-proxy/composia-meta.yaml": "name: edge-proxy\nnodes:\n  - main\ninfra:\n  caddy:\n    compose_service: caddy\n    config_dir: /etc/caddy\n",
	})
	if err := os.MkdirAll(logDir, 0o750); err != nil {
		t.Fatalf("create log dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create task log dir: %v", err)
	}

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := syncDeclaredServicesForTests(ctx, db, "edge-proxy"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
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
	controllerv1connect.RegisterNodeMaintenanceServiceHandler(rpcServer, &nodeMaintenanceServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}}, taskQueue: newTaskQueueNotifier()})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewNodeMaintenanceServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	response, err := client.ReloadNodeCaddy(ctx, &controllerv1.ReloadNodeCaddyRequest{NodeId: "main"})
	if err != nil {
		t.Fatalf("reload node caddy: %v", err)
	}
	if response.GetAttemptId() == "" {
		t.Fatalf("expected attempt_id in response")
	}
	detail, err := db.GetTask(ctx, response.GetAttemptId())
	if err != nil {
		t.Fatalf("get created task: %v", err)
	}
	if detail.Record.Type != task.TypeCaddyReload {
		t.Fatalf("expected caddy_reload task type, got %q", detail.Record.Type)
	}
	if detail.Record.ServiceName != "edge-proxy" || detail.Record.NodeID != "main" {
		t.Fatalf("unexpected created task record: %+v", detail.Record)
	}
	if detail.Record.TriggeredBy != "test-client" { //nolint:goconst
		t.Fatalf("expected triggered_by test-client, got %q", detail.Record.TriggeredBy)
	}
}

func TestNodeMaintenanceServiceSyncNodeCaddyFilesCreatesSyncTask(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"demo/composia-meta.yaml": "name: demo\nnodes:\n  - main\nnetwork:\n  caddy:\n    enabled: true\n    source: ./demo.caddy\n",
		"demo/demo.caddy":         "demo.example.com { reverse_proxy 127.0.0.1:8080 }\n",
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
	controllerv1connect.RegisterNodeMaintenanceServiceHandler(rpcServer, &nodeMaintenanceServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}}, taskQueue: newTaskQueueNotifier()})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewNodeMaintenanceServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	response, err := client.SyncNodeCaddyFiles(ctx, &controllerv1.SyncNodeCaddyFilesRequest{NodeId: "main", ServiceName: "demo"})
	if err != nil {
		t.Fatalf("sync node caddy files: %v", err)
	}
	detail, err := db.GetTask(ctx, response.GetAttemptId())
	if err != nil {
		t.Fatalf("get created task: %v", err)
	}
	if detail.Record.Type != task.TypeCaddySync {
		t.Fatalf("expected caddy_sync task type, got %q", detail.Record.Type)
	}
	params := mustTaskParams(t, detail.Record.ParamsJSON)
	if params.ServiceDir != "demo" || len(params.ServiceDirs) != 1 || params.ServiceDirs[0] != "demo" || params.FullRebuild { //nolint:goconst
		t.Fatalf("unexpected caddy sync params: %+v", params)
	}
	revision, err := repo.CurrentRevision(repoDir)
	if err != nil {
		t.Fatalf("read current revision: %v", err)
	}
	if detail.Record.RepoRevision != revision {
		t.Fatalf("unexpected caddy sync repo revision %q", detail.Record.RepoRevision)
	}
}

func TestNodeMaintenanceServiceSyncNodeCaddyFilesFullRebuildCreatesMultiServiceTask(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"alpha/composia-meta.yaml":   "name: alpha\nnodes:\n  - main\nnetwork:\n  caddy:\n    enabled: true\n    source: ./alpha.caddy\n",
		"alpha/alpha.caddy":          "alpha.example.com { reverse_proxy 127.0.0.1:8080 }\n",
		"bravo/composia-meta.yaml":   "name: bravo\nnodes:\n  - main\nnetwork:\n  caddy:\n    enabled: true\n    source: ./bravo.caddy\n",
		"bravo/bravo.caddy":          "bravo.example.com { reverse_proxy 127.0.0.1:9090 }\n",
		"charlie/composia-meta.yaml": "name: charlie\nnodes:\n  - main\n",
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
	if err := syncDeclaredServicesForTests(ctx, db, "alpha", "bravo", "charlie"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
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
	controllerv1connect.RegisterNodeMaintenanceServiceHandler(rpcServer, &nodeMaintenanceServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}}, taskQueue: newTaskQueueNotifier()})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewNodeMaintenanceServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	response, err := client.SyncNodeCaddyFiles(ctx, &controllerv1.SyncNodeCaddyFilesRequest{NodeId: "main", FullRebuild: true})
	if err != nil {
		t.Fatalf("sync node caddy files full rebuild: %v", err)
	}
	detail, err := db.GetTask(ctx, response.GetAttemptId())
	if err != nil {
		t.Fatalf("get created task: %v", err)
	}
	if detail.Record.Type != task.TypeCaddySync {
		t.Fatalf("expected caddy_sync task type, got %q", detail.Record.Type)
	}
	params := mustTaskParams(t, detail.Record.ParamsJSON)
	if params.ServiceDir != "" || !params.FullRebuild || len(params.ServiceDirs) != 2 || params.ServiceDirs[0] != "alpha" || params.ServiceDirs[1] != "bravo" {
		t.Fatalf("unexpected full rebuild caddy sync params: %+v", params)
	}
	if detail.Record.ServiceName != "" {
		t.Fatalf("unexpected caddy sync service name %q", detail.Record.ServiceName)
	}
}

func TestNodeMaintenanceServicePruneNodeDockerCreatesTaskLogAndNotifiesQueue(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	if err := os.MkdirAll(repoDir, 0o750); err != nil {
		t.Fatalf("create repo dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create task log dir: %v", err)
	}

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 4, 12, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})
	notifier := newTaskQueueNotifier()
	waitCh := notifier.Subscribe()
	defer notifier.Unsubscribe(waitCh)
	rpcServer := connect.NewServer(interceptor)
	controllerv1connect.RegisterNodeMaintenanceServiceHandler(rpcServer, &nodeMaintenanceServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}}, taskQueue: notifier})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewNodeMaintenanceServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	response, err := client.PruneNodeDocker(ctx, &controllerv1.PruneNodeDockerRequest{NodeId: "main", Target: "images_all"})
	if err != nil {
		t.Fatalf("prune node docker: %v", err)
	}
	detail, err := db.GetTask(ctx, response.GetAttemptId())
	if err != nil {
		t.Fatalf("get created task: %v", err)
	}
	if detail.Record.Type != task.TypePrune {
		t.Fatalf("expected prune task type, got %q", detail.Record.Type)
	}
	expectedLogPath := filepath.Join(logDir, "tasks", response.GetAttemptId()+".log")
	if detail.Record.LogPath != expectedLogPath {
		t.Fatalf("expected prune task log path %q, got %q", expectedLogPath, detail.Record.LogPath)
	}
	if _, err := os.Stat(expectedLogPath); err != nil {
		t.Fatalf("expected prune task log file to exist: %v", err)
	}
	select {
	case <-waitCh:
	default:
		t.Fatalf("expected prune task creation to notify task queue")
	}
	if detail.Record.ParamsJSON != `{"target":"images_all"}` {
		t.Fatalf("unexpected prune params %q", detail.Record.ParamsJSON)
	}
}

func TestNodeMaintenanceServicePruneNodeDockerRejectsMissingOrUnknownTarget(t *testing.T) {
	t.Parallel()

	server := &nodeMaintenanceServer{}
	for _, target := range []string{"", "   ", "image", "../../images"} {
		_, err := server.PruneNodeDocker(context.Background(), &controllerv1.PruneNodeDockerRequest{NodeId: "main", Target: target})
		if err == nil {
			t.Fatalf("expected prune target %q to fail", target)
		}
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("expected invalid argument for target %q, got %v", target, err)
		}
	}
}

func TestNodeMaintenanceServicePruneNodeRusticCreatesRusticPruneTask(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"backup/composia-meta.yaml": "name: backup\nnodes:\n  - main\ninfra:\n  rustic:\n    compose_service: rustic\n",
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
	if err := syncDeclaredServicesForTests(ctx, db, "backup"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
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
	controllerv1connect.RegisterNodeMaintenanceServiceHandler(rpcServer, &nodeMaintenanceServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}, Rustic: &config.ControllerRusticConfig{MainNodes: []string{"main"}}}, taskQueue: newTaskQueueNotifier()})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewNodeMaintenanceServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	response, err := client.PruneNodeRustic(ctx, &controllerv1.PruneNodeRusticRequest{ServiceName: "demo", DataName: "db"})
	if err != nil {
		t.Fatalf("prune node rustic: %v", err)
	}
	detail, err := db.GetTask(ctx, response.GetAttemptId())
	if err != nil {
		t.Fatalf("get created task: %v", err)
	}
	if detail.Record.Type != task.TypeRusticPrune {
		t.Fatalf("expected rustic_prune task type, got %q", detail.Record.Type)
	}
	if detail.Record.ServiceName != "backup" || detail.Record.NodeID != "main" {
		t.Fatalf("unexpected created task record: %+v", detail.Record)
	}
	if detail.Record.RepoRevision == "" {
		t.Fatalf("expected repo revision on rustic prune task, got %+v", detail.Record)
	}
	if !strings.Contains(detail.Record.ParamsJSON, `"service_dir":"backup"`) || !strings.Contains(detail.Record.ParamsJSON, `"service_name":"demo"`) || !strings.Contains(detail.Record.ParamsJSON, `"data_name":"db"`) {
		t.Fatalf("unexpected rustic prune params %q", detail.Record.ParamsJSON)
	}
}

func TestNodeMaintenanceServiceInitNodeRusticCreatesRusticInitTask(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"backup/composia-meta.yaml": "name: backup\nnodes:\n  - main\ninfra:\n  rustic:\n    compose_service: rustic\n",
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
	if err := syncDeclaredServicesForTests(ctx, db, "backup"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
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
	controllerv1connect.RegisterNodeMaintenanceServiceHandler(rpcServer, &nodeMaintenanceServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}, Rustic: &config.ControllerRusticConfig{MainNodes: []string{"main"}}}, taskQueue: newTaskQueueNotifier()})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewNodeMaintenanceServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	response, err := client.InitNodeRustic(ctx, &controllerv1.InitNodeRusticRequest{})
	if err != nil {
		t.Fatalf("init node rustic: %v", err)
	}
	detail, err := db.GetTask(ctx, response.GetAttemptId())
	if err != nil {
		t.Fatalf("get created task: %v", err)
	}
	if detail.Record.Type != task.TypeRusticInit {
		t.Fatalf("expected rustic_init task type, got %q", detail.Record.Type)
	}
	if detail.Record.ServiceName != "backup" || detail.Record.NodeID != "main" {
		t.Fatalf("unexpected created task record: %+v", detail.Record)
	}
	if detail.Record.RepoRevision == "" {
		t.Fatalf("expected repo revision on rustic init task, got %+v", detail.Record)
	}
	if !strings.Contains(detail.Record.ParamsJSON, `"service_dir":"backup"`) {
		t.Fatalf("unexpected rustic init params %q", detail.Record.ParamsJSON)
	}
}

func TestNodeMaintenanceServiceForgetNodeRusticCreatesRusticForgetTask(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"backup/composia-meta.yaml": "name: backup\nnodes:\n  - main\ninfra:\n  rustic:\n    compose_service: rustic\n",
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
	if err := syncDeclaredServicesForTests(ctx, db, "backup"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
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
	controllerv1connect.RegisterNodeMaintenanceServiceHandler(rpcServer, &nodeMaintenanceServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}, Rustic: &config.ControllerRusticConfig{MainNodes: []string{"main"}}}, taskQueue: newTaskQueueNotifier()})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewNodeMaintenanceServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	response, err := client.ForgetNodeRustic(ctx, &controllerv1.ForgetNodeRusticRequest{ServiceName: "demo", DataName: "db"})
	if err != nil {
		t.Fatalf("forget node rustic: %v", err)
	}
	detail, err := db.GetTask(ctx, response.GetAttemptId())
	if err != nil {
		t.Fatalf("get created task: %v", err)
	}
	if detail.Record.Type != task.TypeRusticForget {
		t.Fatalf("expected rustic_forget task type, got %q", detail.Record.Type)
	}
	if detail.Record.ServiceName != "backup" || detail.Record.NodeID != "main" {
		t.Fatalf("unexpected created task record: %+v", detail.Record)
	}
	if detail.Record.RepoRevision == "" {
		t.Fatalf("expected repo revision on rustic forget task, got %+v", detail.Record)
	}
	if !strings.Contains(detail.Record.ParamsJSON, `"service_dir":"backup"`) || !strings.Contains(detail.Record.ParamsJSON, `"service_name":"demo"`) || !strings.Contains(detail.Record.ParamsJSON, `"data_name":"db"`) {
		t.Fatalf("unexpected rustic forget params %q", detail.Record.ParamsJSON)
	}
}

func boolPtr(value bool) *bool {
	return &value
}

func TestValidateDockerPruneTargetAcceptsExplicitSystemCommands(t *testing.T) {
	t.Parallel()

	for _, target := range []string{"all", "system", "system_all", "system_all_volumes"} {
		if got, err := validateDockerPruneTarget(target); err != nil || got != target {
			t.Errorf("validateDockerPruneTarget(%q) = %q, %v", target, got, err)
		}
	}
}

func TestCaddySyncAdmissionMatchesAcrossRPCs(t *testing.T) {
	t.Parallel()
	for _, phase := range []string{"switched", "cutover", "rolling_back"} {
		t.Run(phase, func(t *testing.T) {
			ctx := t.Context()
			db := openControllerTestDB(t)
			defer func() { _ = db.Close() }()
			cfg := &config.ControllerConfig{RepoDir: t.TempDir(), LogDir: t.TempDir(), Nodes: []config.NodeConfig{{ID: "main"}}}
			createGitRepoWithContent(t, cfg.RepoDir, map[string]string{
				"demo/composia-meta.yaml": "name: demo\nnodes: [main]\nnetwork:\n  caddy:\n    enabled: true\n    source: ./demo.caddy\n",
				"demo/demo.caddy":         "demo.example.com { reverse_proxy 127.0.0.1:8080 }\n",
			})
			if err := os.MkdirAll(filepath.Join(cfg.LogDir, "tasks"), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
				t.Fatal(err)
			}
			if err := syncDeclaredServicesForTests(ctx, db, "demo"); err != nil {
				t.Fatal(err)
			}
			if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			_, err := seedAttempt(ctx, db, task.Attempt{Type: task.TypeRestore, Source: task.SourceCLI, ServiceName: "demo", NodeID: "main", Status: task.StatusAwaitingConfirmation, ParamsJSON: `{"restore":{"mode":"data_only","progress":{"phase":"` + phase + `"}}}`})
			if err != nil {
				t.Fatal(err)
			}
			services := &serviceCommandServer{cfg: cfg, db: db, availableNodeIDs: configuredNodeIDs(cfg)}
			nodes := &nodeMaintenanceServer{cfg: cfg, db: db, taskQueue: newTaskQueueNotifier()}
			_, err = services.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{ServiceName: "demo", NodeIds: []string{"main"}, Action: controllerv1.ServiceAction_SERVICE_ACTION_CADDY_SYNC})
			if connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("service sync: %v", err)
			}
			_, err = nodes.SyncNodeCaddyFiles(ctx, &controllerv1.SyncNodeCaddyFilesRequest{NodeId: "main", ServiceName: "demo"})
			if connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("single-service node sync: %v", err)
			}
			if _, err = nodes.SyncNodeCaddyFiles(ctx, &controllerv1.SyncNodeCaddyFilesRequest{NodeId: "main", FullRebuild: true}); err != nil {
				t.Fatalf("node rebuild: %v", err)
			}
		})
	}
}
