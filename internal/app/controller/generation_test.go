package controller

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"github.com/gorilla/websocket"
)

func newReloadFixture(t *testing.T) (*controllerRuntime, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "logs", "tasks"), 0o750); err != nil {
		t.Fatal(err)
	}
	createGitRepoWithContent(t, filepath.Join(root, "repo"), map[string]string{
		"app/composia-meta.yaml":  "name: app\nnodes: [main]\n",
		"edge/composia-meta.yaml": "name: edge\nnodes: [edge]\n",
	})
	raw := fmt.Sprintf(`controller:
  listen_addr: "127.0.0.1:0"
  repo_dir: %[1]s/repo
  state_dir: %[1]s/state
  log_dir: %[1]s/logs
  remote_config: {enabled: true}
  access_tokens:
    - {name: operator, token: cli-token}
    - {name: operator, token: web-token, web_login: true}
  nodes:
    - {id: main, token: main-token, display_name: Main}
`, root)
	db := openControllerTestDB(t)
	t.Cleanup(func() { _ = db.Close() })
	runtime := newControllerRuntime(db, filepath.Join(root, "controller.yaml"))
	writeReloadConfig(t, runtime, raw)
	cfg, err := config.LoadController(runtime.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.install(t.Context(), cfg, []byte(raw), false); err != nil {
		t.Fatal(err)
	}
	return runtime, raw
}

func writeReloadConfig(t *testing.T, runtime *controllerRuntime, raw string) {
	t.Helper()
	if err := os.WriteFile(runtime.configPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
}

func reloadSession(t *testing.T, runtime *controllerRuntime, cookie *http.Cookie, want int) *http.Cookie {
	t.Helper()
	const origin = "https://controller.example.com"
	method := http.MethodGet
	if cookie == nil {
		method = http.MethodPost
	}
	req := httptest.NewRequestWithContext(t.Context(), method, origin+webSessionPath, strings.NewReader(`{"key":"web-token"}`))
	req.Header.Set("Origin", origin)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	runtime.ServeHTTP(w, req)
	if w.Code != want {
		t.Fatalf("web session: %d, want %d", w.Code, want)
	}
	if cookie == nil {
		return w.Result().Cookies()[0]
	}
	return cookie
}

func TestControllerReloadFailureKeepsGenerationAndBothIndexes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	runtime, raw := newReloadFixture(t)
	before := runtime.current.Load()
	cookie := reloadSession(t, runtime, nil, http.StatusNoContent)
	candidate := strings.Replace(raw, "web_login: true", "web_login: false", 1) + "    - {id: edge, token: edge-token}\n"
	writeReloadConfig(t, runtime, candidate)
	if err := runtime.reload(ctx, configRevision([]byte(raw))); !errors.Is(err, errControllerConfigChanged) {
		t.Fatalf("expected a stale revision conflict, got %v", err)
	}
	if _, err := runtime.db.SQL().ExecContext(ctx, `CREATE TRIGGER reject_index BEFORE INSERT ON services
		WHEN NEW.service_name = 'edge' BEGIN SELECT RAISE(ABORT, 'rejected service index'); END`); err != nil {
		t.Fatal(err)
	}
	if err := runtime.reload(ctx, configRevision([]byte(candidate))); err == nil || !strings.Contains(err.Error(), "rejected service index") {
		t.Fatalf("expected candidate index failure, got %v", err)
	}
	content, err := os.ReadFile(runtime.configPath) //nolint:gosec // Test fixture.
	if err != nil || string(content) != raw {
		t.Fatalf("queued edit was not restored: %v", err)
	}
	if n, _, err := runtime.db.NodeCounts(ctx); err != nil || n != 1 {
		t.Fatalf("node index changed on failure: %d, %v", n, err)
	}
	if n, _, err := runtime.db.ServiceCounts(ctx); err != nil || n != 1 {
		t.Fatalf("service index changed on failure: %d, %v", n, err)
	}
	for _, invalid := range []string{
		strings.Replace(raw, "127.0.0.1:0", "127.0.0.1:1", 1),
		raw + "  git: {remote_url: example, pull_interval: 0s}\n",
		raw + "  unknown: true\n",
	} {
		writeReloadConfig(t, runtime, invalid)
		if err := runtime.reload(ctx, ""); err == nil {
			t.Fatal("accepted invalid config")
		}
	}
	if runtime.current.Load() != before {
		t.Fatal("failed reload published a generation")
	}
	reloadSession(t, runtime, cookie, http.StatusOK)
}

func TestControllerReloadUsesExactRevisionAndRereadsTokenFiles(t *testing.T) {
	t.Parallel()
	runtime, raw := newReloadFixture(t)
	ctx := t.Context()
	cookie := reloadSession(t, runtime, nil, http.StatusNoContent)
	path := filepath.Join(t.TempDir(), "key")
	writeKey := func(key string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(key), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeKey("web-token")
	raw = strings.Replace(raw, "token: web-token", "token_file: "+path, 1)
	candidate, err := config.ParseController(runtime.configPath, []byte(raw))
	if err != nil || candidate.AccessTokens[1].TokenFile != path {
		t.Fatalf("did not parse the supplied revision: %v", err)
	}
	if err := runtime.install(ctx, candidate, []byte(raw), false); !errors.Is(err, errControllerConfigChanged) {
		t.Fatalf("published a revision different from the file: %v", err)
	}
	writeReloadConfig(t, runtime, raw)
	if err := runtime.reload(ctx, ""); err != nil {
		t.Fatal(err)
	}
	reloadSession(t, runtime, cookie, http.StatusOK)
	for _, key := range []string{"replacement", "web-token"} {
		writeKey(key)
		if err := runtime.reload(ctx, ""); err != nil {
			t.Fatal(err)
		}
		reloadSession(t, runtime, cookie, http.StatusUnauthorized)
	}
}

func TestControllerReloadRetargetsWorkersAndTimers(t *testing.T) {
	t.Parallel()
	runtime, raw := newReloadFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	var workers sync.WaitGroup
	defer func() { cancel(); workers.Wait() }()
	first := runtime.current.Load()
	repoDir := first.cfg.RepoDir
	meta := "name: app\nnodes: [main]\n" + strings.Replace(updateTestImages, "  check_schedule: \"0 2 * * *\"\n", "", 1)
	if err := os.WriteFile(filepath.Join(repoDir, "app", "composia-meta.yaml"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoDir, "commit", "-am", "enable image checks")
	remote := filepath.Join(t.TempDir(), "origin.git")
	runGit(t, repoDir, "clone", "--bare", repoDir, remote)
	seedAppliedService(t, runtime.db, repoDir, "app")
	if err := runtime.db.RecordHeartbeat(ctx, controllerTestHeartbeat("main")); err != nil {
		t.Fatal(err)
	}
	workers.Go(func() { autoPullRepo(ctx, runtime) })
	workers.Go(func() { runScheduledTasks(ctx, runtime) })
	entered := make(chan *controllerTaskExecutor)
	release := make(chan struct{})
	workers.Go(func() {
		runControllerWorker(ctx, func() *controllerTaskExecutor { return runtime.current.Load().executor },
			func(executor *controllerTaskExecutor, ctx context.Context) error {
				select {
				case entered <- executor:
				case <-ctx.Done():
					return ctx.Err()
				}
				select {
				case <-release:
				case <-ctx.Done():
				}
				return ctx.Err()
			})
	})
	checkWorker := func(want *controllerTaskExecutor) {
		t.Helper()
		select {
		case actual := <-entered:
			if actual != want {
				t.Fatal("worker used the wrong snapshot")
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	checkWorker(first.executor)
	candidate := raw + "  updates: {default_check_schedule: '* * * * *'}\n  git: {remote_url: " + remote + ", pull_interval: 100ms}\n"
	writeReloadConfig(t, runtime, candidate)
	if err := runtime.reload(ctx, ""); err != nil {
		t.Fatal(err)
	}
	close(release)
	runtime.taskQueue.Notify()
	checkWorker(runtime.current.Load().executor)
	for {
		state, err := runtime.db.GetRepoSyncState(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, count, err := runtime.db.ListOperations(ctx, nil, []string{"app"}, nil, []string{string(task.TypeImageCheck)}, nil, nil, nil, nil, 1, 10)
		if err != nil {
			t.Fatal(err)
		}
		if count == 1 && state.SyncStatus == store.RepoSyncStatusSynced {
			break
		}
		if !sleepContext(ctx, 10*time.Millisecond) {
			t.Fatalf("scheduled image checks: %d; Git state: %v", count, state)
		}
	}
	writeReloadConfig(t, runtime, raw)
	if err := runtime.reload(ctx, ""); err != nil || runtime.current.Load().pullInterval != 0 {
		t.Fatalf("disable automatic pulls: %v", err)
	}
}

func TestControllerReloadKeepsWorkAndRevokesOnlyChangedCredentials(t *testing.T) {
	runtime, raw := newReloadFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if err := runtime.db.RecordHeartbeat(ctx, controllerTestHeartbeat("main")); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(t.TempDir(), "pending.log")
	if err := os.WriteFile(logPath, []byte("first\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// An in-progress synchronous edit would be failed by startup recovery.
	if _, err := seedAttempt(ctx, runtime.db, task.Attempt{TaskID: "pending-edit", Type: task.TypeUpdate, ServiceName: "app", NodeID: "main", Source: task.SourceCLI, Status: task.StatusRunning, Phase: task.PhasePreparing, LogPath: logPath}); err != nil {
		t.Fatal(err)
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- runtime.serve(ctx, listener) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(7 * time.Second):
			t.Error("shutdown did not finish")
		}
	}()
	origin := "http://" + listener.Addr().String()
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	transport := &http.Transport{Protocols: protocols}
	defer transport.CloseIdleConnections()
	httpClient := &http.Client{Transport: transport}
	client := func(path, token string) *connect.Client {
		return connect.NewClient(connecthttp.NewTransport(httpClient, origin+path), rpcutil.NewStaticBearerAuthInterceptor(token))
	}
	access := client(rpcutil.ControllerAPIBasePath, "cli-token")
	system := controllerv1connect.NewSystemServiceClient(access)
	agent := agentv1connect.NewAgentReportServiceClient(client(rpcutil.AgentAPIBasePath, "main-token"))
	links := agentv1connect.NewNodeLinkServiceClient(client(rpcutil.AgentAPIBasePath, "main-token"))
	tunnel, err := links.OpenLink(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tunnel.Close() }()
	if err := tunnel.SendHeaders(); err != nil {
		t.Fatal(err)
	}
	if _, err := tunnel.Receive(); err != nil {
		t.Fatal(err)
	}
	if err := tunnel.Send(&agentv1.OpenLinkRequest{NodeId: "main"}); err != nil {
		t.Fatal(err)
	}
	upload, err := agent.UploadTaskLogs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = upload.Close() }()
	if err := upload.SendHeaders(); err != nil {
		t.Fatal(err)
	}
	tail, err := controllerv1connect.NewOperationServiceClient(access).TailOperationLogs(ctx, &controllerv1.TailOperationLogsRequest{Id: "pending-edit"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tail.Close() }()
	if msg, err := tail.Receive(); err != nil || msg.GetContent() != "first\n" {
		t.Fatalf("start tail: %v, %v", msg, err)
	}
	connected := func() bool {
		link := runtime.links.node("main")
		link.mu.Lock()
		defer link.mu.Unlock()
		return link.stream != nil
	}
	for {
		runtime.mu.Lock()
		ready := len(runtime.calls) == 3 && connected()
		runtime.mu.Unlock()
		if ready {
			break
		}
		if !sleepContext(ctx, time.Millisecond) {
			t.Fatal("streams did not register")
		}
	}
	cookie := reloadSession(t, runtime, nil, http.StatusNoContent)
	web := controllerv1connect.NewDockerCommandServiceClient(connect.NewClient(connecthttp.NewTransport(httpClient, origin+rpcutil.ControllerAPIBasePath)))
	webCtx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set("Cookie", cookie.String())
	info.RequestHeader().Set("Origin", origin)
	exec, err := web.OpenContainerExec(webCtx, &controllerv1.OpenContainerExecRequest{NodeId: "main", ContainerId: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	if start, err := tunnel.Receive(); err != nil || start.GetRequestId() != exec.GetSessionId() {
		t.Fatalf("exec start: %v, %v", start, err)
	}
	session, err := links.OpenSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	if err := session.Send(&agentv1.OpenSessionRequest{Frame: &agentv1.OpenSessionRequest_RequestId{RequestId: exec.SessionId}}); err != nil {
		t.Fatal(err)
	}
	if frame, err := session.Receive(); err != nil || frame.GetRequest().GetOpenExec().GetContainerId() != "demo" {
		t.Fatalf("open terminal: %v %v", frame, err)
	}
	if err := session.Send(&agentv1.OpenSessionRequest{Frame: &agentv1.OpenSessionRequest_Result{Result: &agentv1.NodeResult{Value: &agentv1.NodeResult_Ready{Ready: true}}}}); err != nil {
		t.Fatal(err)
	}
	conn, resp, err := websocket.DefaultDialer.DialContext(ctx, websocketURL(origin, exec.GetWebsocketPath()), http.Header{"Origin": {origin}})
	if resp != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetReadDeadline(time.Now().Add(8 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.ReadMessage(); err != nil {
		t.Fatal(err)
	}
	before := runtime.current.Load()
	raw = strings.Replace(raw, "display_name: Main", "display_name: Renamed", 1) + "    - {id: edge, token: edge-token}\n"
	writeReloadConfig(t, runtime, raw)
	if response, err := system.ReloadControllerConfig(ctx, &controllerv1.ReloadControllerConfigRequest{}); err != nil || !response.GetAccepted() {
		t.Fatalf("reload RPC: %v, %v", response, err)
	}
	select {
	case <-before.changed:
	case <-ctx.Done():
		t.Fatal("reload never became ready")
	}
	after := runtime.current.Load()
	if before.cfg.Nodes[0].DisplayName != "Main" || after.cfg.Nodes[0].DisplayName != "Renamed" || before.executor.db != after.executor.db || before.executor.taskQueue != after.executor.taskQueue || before.executor.networkMu != after.executor.networkMu || before.catalog.workspaceState != after.catalog.workspaceState {
		t.Fatal("reload mutated an old snapshot or replaced shared resources")
	}
	if err := before.catalog.refreshDeclaredServices(ctx); err != nil {
		t.Fatal(err)
	}
	if status, err := system.GetSystemStatus(ctx, &controllerv1.GetSystemStatusRequest{}); err != nil || status.GetConfiguredNodeCount() != 2 || status.GetServiceCount() != 2 {
		t.Fatalf("updated indexes: %v, %v", status, err)
	}
	if detail, err := runtime.db.GetTask(ctx, "pending-edit"); err != nil || detail.Record.Status != task.StatusRunning {
		t.Fatalf("reload recovered an in-flight edit: %v, %v", detail.Record.Status, err)
	}
	reloadSession(t, runtime, cookie, http.StatusOK)
	if err := session.Send(&agentv1.OpenSessionRequest{Frame: &agentv1.OpenSessionRequest_Result{Result: &agentv1.NodeResult{Value: &agentv1.NodeResult_Output{Output: []byte("ok")}}}}); err != nil {
		t.Fatal(err)
	}
	if _, payload, err := conn.ReadMessage(); err != nil || string(payload) != "ok" {
		t.Fatalf("exec session lost on reload: %q, %v", payload, err)
	}
	reload := func(from, to string) {
		t.Helper()
		raw = strings.Replace(raw, from, to, 1)
		writeReloadConfig(t, runtime, raw)
		if err := requestControllerReloadAndWait(ctx, runtime.reloadRequests, ""); err != nil {
			t.Fatal(err)
		}
	}
	reload("web_login: true", "web_login: false")
	reloadSession(t, runtime, cookie, http.StatusUnauthorized)
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Fatal("revoked login retained its terminal")
	}
	if stop, err := session.Receive(); err == nil || ctx.Err() != nil {
		t.Fatalf("exec close: %v, %v", stop, err)
	}
	if err := os.WriteFile(logPath, []byte("first\nsecond\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if msg, err := tail.Receive(); err != nil || msg.GetContent() != "second\n" {
		t.Fatalf("unrelated access key lost its tail: %v, %v", msg, err)
	}
	reload("cli-token", "rotated-cli")
	if _, err := tail.Receive(); err == nil || ctx.Err() != nil {
		t.Fatalf("old access stream did not terminate: %v", err)
	}
	if _, err := system.GetSystemStatus(ctx, &controllerv1.GetSystemStatusRequest{}); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("old access key: %v", err)
	}
	reload("main-token", "rotated-agent")
	if _, err := tunnel.Receive(); err == nil || ctx.Err() != nil || connected() {
		t.Fatalf("old agent tunnel did not terminate: %v", err)
	}
	if _, err := upload.Receive(); err == nil || ctx.Err() != nil {
		t.Fatalf("blocked upload did not terminate: %v", err)
	}
	if _, err := agent.Heartbeat(ctx, &agentv1.HeartbeatRequest{}); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("old agent key: %v", err)
	}
	updated := controllerv1connect.NewSystemServiceClient(client(rpcutil.ControllerAPIBasePath, "rotated-cli"))
	if _, err := updated.GetSystemStatus(ctx, &controllerv1.GetSystemStatusRequest{}); err != nil {
		t.Fatal(err)
	}
}

func TestReloadInvalidatesPreviousGitDestination(t *testing.T) {
	runtime, raw := newReloadFixture(t)
	ctx := t.Context()
	install := func(url string) *catalogWorkspace {
		t.Helper()
		next := raw + "  git: {remote_url: " + url + ", pull_interval: 5m}\n"
		writeReloadConfig(t, runtime, next)
		if err := runtime.reload(ctx, ""); err != nil {
			t.Fatal(err)
		}
		return runtime.current.Load().catalog
	}
	first := install("https://old.example.test/app.git")
	fetched := mustCurrentRevision(t, first.cfg.RepoDir)
	current := install("https://new.example.test/app.git")
	if current.gitCtx.Err() != nil || first.gitCtx.Err() == nil {
		t.Fatal("old sync was not retired")
	}
	if _, _, err := first.applyFetchedRevision(ctx, fetched); !errors.Is(err, errControllerConfigChanged) {
		t.Fatalf("stale fetch authorized: %v", err)
	}
	if err := first.persistRepoSyncState(ctx, store.RepoSyncState{SyncStatus: store.RepoSyncStatusSynced}); !errors.Is(err, errControllerConfigChanged) {
		t.Fatalf("stale sync result recorded: %v", err)
	}
}

func TestRetiredTargetRejectsPreviouslyPlannedOperation(t *testing.T) {
	runtime, raw := newReloadFixture(t)
	ctx := t.Context()
	old := runtime.current.Load().catalog
	if err := runtime.db.RecordHeartbeat(ctx, controllerTestHeartbeat("main")); err != nil {
		t.Fatal(err)
	}
	commands := newServiceCommands(old, nil)
	plans, err := commands.planServiceTasks(ctx, "app", nil, task.TypeDeploy, nil, serviceTaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	writeReloadConfig(t, runtime, strings.Replace(raw, "id: main", "id: edge", 1))
	if err := runtime.reload(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := commands.admitServiceTasks(ctx, task.Operation{Type: task.TypeDeploy, ServiceName: "app"}, plans, ""); !errors.Is(err, store.ErrNodeRetired) {
		t.Fatalf("retired target admitted: %v", err)
	}
	if logs, err := os.ReadDir(filepath.Join(old.cfg.LogDir, "tasks")); err != nil || len(logs) != 0 {
		t.Fatalf("failed admission left a log: %v %v", logs, err)
	}
}
