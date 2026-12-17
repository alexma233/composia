package controller

import (
	"context"
	"encoding/json"
	"errors"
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
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func TestRegisterAccessHandlersKeepsSystemAndServiceBackupCapabilitiesConsistent(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"rustic/composia-meta.yaml": "name: rustic\nnodes:\n  - main\ninfra:\n  rustic:\n    compose_service: rustic\n    profile: default\n    data_protect_dir: /data-protect\n",
		"alpha/composia-meta.yaml":  "name: alpha\nnodes:\n  - main\ndata_protect:\n  data:\n    - name: config\n      backup:\n        strategy: files.copy\n        include:\n          - ./config\nbackup:\n  data:\n    - name: config\n",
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
	if err := syncDeclaredServicesForTests(ctx, db, "alpha", "rustic"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	seedAppliedService(t, db, repoDir, "alpha")
	seedAppliedService(t, db, repoDir, "rustic")
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 19, 12, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})
	cfg := &config.ControllerConfig{RepoDir: repoDir, StateDir: stateDir, LogDir: filepath.Join(rootDir, "logs"), Nodes: []config.NodeConfig{{ID: "main"}}}
	catalog := newCatalogWorkspace(db, cfg)
	mux := http.NewServeMux()
	registerAccessHandlers(mux, newControllerRuntime(db, ""), catalog, interceptor)
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	systemClient := controllerv1connect.NewSystemServiceClient(connect.NewClient(connecthttp.NewTransport(
		httpServer.Client(),
		rpcutil.JoinBaseURL(httpServer.URL, rpcutil.ControllerAPIBasePath),
		connecthttp.WithReadMaxBytes(0),
	), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken),
	))
	serviceClient := controllerv1connect.NewServiceQueryServiceClient(connect.NewClient(connecthttp.NewTransport(
		httpServer.Client(),
		rpcutil.JoinBaseURL(httpServer.URL, rpcutil.ControllerAPIBasePath),
		connecthttp.WithReadMaxBytes(0),
	), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken),
	))

	configResponse, err := systemClient.GetCurrentConfig(ctx, &controllerv1.GetCurrentConfigRequest{})
	if err != nil {
		t.Fatalf("get current config: %v", err)
	}
	if !configResponse.GetBackup().GetHasRustic() {
		t.Fatalf("expected backup.has_rustic to be true, got %+v", configResponse.GetBackup())
	}

	capabilitiesResponse, err := systemClient.GetCapabilities(ctx, &controllerv1.GetCapabilitiesRequest{})
	if err != nil {
		t.Fatalf("get capabilities: %v", err)
	}
	if !capabilitiesResponse.GetGlobal().GetBackup().GetEnabled() {
		t.Fatalf("expected global backup capability enabled, got %+v", capabilitiesResponse.GetGlobal().GetBackup())
	}

	workspaceResponse, err := serviceClient.GetServiceWorkspace(ctx, &controllerv1.GetServiceWorkspaceRequest{Folder: "alpha", IncludeSnapshot: true, IncludeIndex: true})
	if err != nil {
		t.Fatalf("get service workspace: %v", err)
	}
	panels := workspaceResponse.GetSnapshot()
	if !panels.GetHead().GetCleanWorktree() || len(panels.GetIndex().GetWorkspaces()) != 2 || len(panels.GetFiles().GetEntries()) != 1 ||
		panels.History == nil || panels.Actionable == nil || panels.Backups == nil || panels.Images == nil {
		t.Fatalf("incomplete workspace snapshot: %v", panels)
	}
	if instances := panels.GetInstances().GetInstances(); len(instances) != 1 || instances[0].GetVersion().GetStatus() != versionCurrent || !instances[0].GetActions().GetBackup().GetEnabled() {
		t.Fatalf("inconsistent workspace instances: %v", instances)
	}
	if !workspaceResponse.GetWorkspace().GetActions().GetBackup().GetEnabled() {
		t.Fatalf("expected alpha backup action enabled, got %+v", workspaceResponse.GetWorkspace().GetActions().GetBackup())
	}
}

func TestControllerJSONWireCompatibility(t *testing.T) {
	const addr = "127.0.0.1:9999"
	mux := http.NewServeMux()
	cfg := &config.ControllerConfig{ListenAddr: addr}
	auth := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", errors.New("bad token")
		}
		return "test-client", nil
	})
	registerAccessHandlers(mux, newControllerRuntime(nil, ""), newCatalogWorkspace(nil, cfg), auth)
	const procedure = "/api/controller/composia.controller.v1.SystemService/GetCurrentConfig"
	for _, tc := range []struct {
		token      string
		status     int
		key, value string
	}{
		{testAccessToken, http.StatusOK, "listenAddr", addr},
		{"", http.StatusUnauthorized, "code", "unauthenticated"},
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, procedure, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Connect-Protocol-Version", "1")
		req.Header.Set("X-Composia-Source", "web")
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Fatalf("status = %d, want %d: %s", w.Code, tc.status, w.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body[tc.key] != tc.value {
			t.Fatalf("%s = %v, want %q", tc.key, body[tc.key], tc.value)
		}
	}
}
