package controller

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/app/agent"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
)

func startLinkAgent(t *testing.T, ctx context.Context, handler http.Handler, grpc bool, dir string) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	server := httptest.NewUnstartedServer(handler)
	server.Config.Protocols = new(http.Protocols)
	server.Config.Protocols.SetUnencryptedHTTP2(true)
	server.Start()
	t.Setenv("PATH", dir) // Never invoke the host Docker CLI.
	path := filepath.Join(dir, "agent.yaml")
	cfg := fmt.Sprintf("agent:\n  controller_addr: %q\n  controller_grpc: %t\n  node_id: main\n  token: main\n  repo_dir: %s/repo\n  state_dir: %s/state\n", server.URL, grpc, dir, dir)
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		cancel()
		server.Close()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- agent.Run(ctx, path) }()
	return func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(2 * time.Second):
			t.Error("the node link blocked agent shutdown")
		}
		server.Close()
	}
}

func TestNodeLinkAgentReconnectDuringExecution(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := "#!/bin/sh\nif [ \"$2\" = prune ]; then echo \"$1\" >> \"$RUNS\"; fi\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o700); err != nil { //nolint:gosec // This isolated fixture must be executable.
		t.Fatal(err)
	}
	runsPath := filepath.Join(dir, "runs")
	t.Setenv("RUNS", runsPath)
	links := &nodeLinks{}
	queue := newTaskQueueNotifier()
	mux := http.NewServeMux()
	registerAgentHandlers(mux, &agentReportServer{db: db, taskQueue: queue}, links,
		rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) { return token, nil }))

	// Hold the first accepted task at its mutation boundary across a link replacement.
	started, release := make(chan struct{}), make(chan struct{})
	var blocked atomic.Bool
	stop := startLinkAgent(t, ctx, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, agentv1connect.AgentReportServiceReportStepProcedure) && blocked.CompareAndSwap(false, true) {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		mux.ServeHTTP(w, r)
	}), false, dir)
	defer stop()

	link := links.node("main")
	waitConnected := func() {
		t.Helper()
		for {
			link.mu.Lock()
			active, changed := link.stream != nil, link.changed
			link.mu.Unlock()
			if active {
				return
			}
			select {
			case <-changed:
			case <-ctx.Done():
				t.Fatal("agent did not reconnect")
			}
		}
	}
	waitConnected()
	links.revoke("main")
	for _, target := range []string{"images", "networks"} {
		if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: target, Type: task.TypePrune, Source: task.SourceCLI, NodeID: "main", Plan: task.Plan{PruneTarget: target}}); err != nil {
			t.Fatal(err)
		}
	}
	queue.Notify()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("the idle agent did not reclaim its readiness")
	}
	links.revoke("main")
	waitConnected()
	queue.Notify()
	if second, err := db.GetTask(ctx, "networks"); err != nil || second.Record.Status != task.StatusPending {
		t.Fatalf("busy agent claimed another task: %v %v", second.Record.Status, err)
	}
	close(release)
	for _, id := range []string{"images", "networks"} {
		for {
			item, err := db.GetTask(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if item.Record.Status == task.StatusSucceeded {
				break
			}
			if item.Record.Status.Terminal() || !sleepContext(ctx, 10*time.Millisecond) {
				t.Fatalf("%s did not succeed: %+v", id, item.Record)
			}
		}
	}
	runs, err := os.ReadFile(runsPath) //nolint:gosec // The path belongs to the test's temporary directory.
	if err != nil || string(runs) != "image\nnetwork\n" {
		t.Fatalf("executions: %q, %v", runs, err)
	}
}

// Only Docker is simulated. Exercise both generated Connect transports and the real runtime loop.
func TestNodeLinkAgentCancellationAndVolumeOptIn(t *testing.T) {
	for _, mode := range []string{"connect", "grpc"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			started, stopped := make(chan struct{}), make(chan struct{})
			var sizes atomic.Int32
			docker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case strings.HasSuffix(r.URL.Path, "/images/json"):
					close(started)
					select {
					case <-r.Context().Done():
						close(stopped)
					case <-ctx.Done():
					}
				case strings.HasSuffix(r.URL.Path, "/volumes"):
					_, _ = io.WriteString(w, `{"Volumes":[{"Name":"data"}]}`)
				case strings.HasSuffix(r.URL.Path, "/containers/json"):
					_, _ = io.WriteString(w, `[]`)
				case strings.HasSuffix(r.URL.Path, "/system/df"):
					sizes.Add(1)
					_, _ = io.WriteString(w, `{"Volumes":[{"Name":"data","UsageData":{"Size":0}}]}`)
				default:
					t.Errorf("unexpected Docker request: %s", r.URL.Path)
				}
			}))
			defer docker.Close()
			t.Setenv("DOCKER_HOST", "tcp://"+strings.TrimPrefix(docker.URL, "http://"))
			t.Setenv("DOCKER_API_VERSION", "1.51")
			t.Setenv("DOCKER_TLS_VERIFY", "")
			t.Setenv("DOCKER_CERT_PATH", "")
			db := openControllerTestDB(t)
			defer func() { _ = db.Close() }()
			if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
				t.Fatal(err)
			}
			if err := db.RecordHeartbeat(ctx, controllerTestHeartbeat("main")); err != nil {
				t.Fatal(err)
			}
			links := &nodeLinks{}
			query := &dockerQueryServer{db: db, cfg: &config.ControllerConfig{Nodes: []config.NodeConfig{{ID: "main"}}}, links: links}
			mux := http.NewServeMux()
			registerAgentHandlers(mux, &agentReportServer{db: db, cfg: query.cfg, taskQueue: newTaskQueueNotifier()}, links,
				rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) { return token, nil }))
			stop := startLinkAgent(t, ctx, mux, mode == "grpc", t.TempDir())
			defer stop()
			imageCtx, stopImages := context.WithCancel(ctx)
			defer stopImages()
			imageErr := make(chan error, 1)
			go func() {
				_, err := query.ListNodeImages(imageCtx, &controllerv1.ListNodeImagesRequest{NodeId: "main"})
				imageErr <- err
			}()
			select {
			case <-started:
			case err := <-imageErr:
				t.Fatalf("Docker query never started: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			link := links.node("main")
			link.mu.Lock()
			streaming := link.stream != nil
			link.mu.Unlock()
			if !streaming {
				t.Fatal("wrong transport")
			}
			for _, include := range []bool{false, true} {
				resp, err := query.ListNodeVolumes(ctx, &controllerv1.ListNodeVolumesRequest{NodeId: "main", IncludeSizes: include})
				if err != nil || resp.GetTotalCount() != 1 || len(resp.GetVolumes()) != 1 {
					t.Fatalf("independent volume query: %v, %v", resp, err)
				}
				vol := resp.GetVolumes()[0]
				if !vol.GetUsageKnown() || vol.GetSizeKnown() != include || vol.GetSizeBytes() != 0 || (sizes.Load() == 1) != include {
					t.Fatalf("unexpected volume stats: %v, calls: %d", vol, sizes.Load())
				}
			}
			stopImages()
			if err := <-imageErr; connect.CodeOf(err) != connect.CodeCanceled {
				t.Fatalf("canceled caller: %v", err)
			}
			select {
			case <-stopped:
			case <-ctx.Done():
				t.Fatal("Docker did not receive caller cancellation")
			}
		})
	}
}
