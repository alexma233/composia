package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

type migrationBundleServer struct{ bundleTestServer }

func (s migrationBundleServer) GetServiceManifest(ctx context.Context, req *agentv1.GetServiceManifestRequest) (*agentv1.GetServiceManifestResponse, error) {
	m, err := s.bundleTestServer.GetServiceManifest(ctx, req)
	for _, f := range m.GetFiles() {
		f.Mode = 0644
	}
	return m, err
}

func TestMigrationTargetPreflightAndReadiness(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.AgentConfig{RepoDir: dir, StateDir: t.TempDir(), NodeID: "edge"}
	archive := buildBundleArchive(t, map[string]string{"demo/composia-meta.yaml": "name: demo\nnodes: [edge]\n", "demo/docker-compose.yaml": "services: {}\n"})
	rpc := connect.NewServer()
	agentv1connect.RegisterBundleServiceHandler(rpc, migrationBundleServer{bundleTestServer{bundle: archive}})
	agentv1connect.RegisterAgentReportServiceHandler(rpc, &agentExecutionTestReportServer{})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpc)
	server := httptest.NewServer(mux)
	defer server.Close()
	client := connect.NewClient(connecthttp.NewTransport(server.Client(), server.URL))
	bundles := agentv1connect.NewBundleServiceClient(client)
	reports := agentv1connect.NewAgentReportServiceClient(client)
	t.Setenv("HASH", strings.Repeat("a", 64))
	t.Setenv("HEALTH", "healthy")
	t.Setenv("READ_ONLY", "false")
	log := installFakeDockerScript(t, `#!/bin/sh
printf '%s\n' "$*" >> "$TEST_DOCKER_LOG_FILE"
case "$*" in
 'compose version --short') echo 5.5.1;;
 *' config --format json') printf '{"services":{"app":{"volumes":[{"type":"bind","source":"%s/config","read_only":%s}]}}}' "$PWD" "$READ_ONLY";;
 *' config --hash '*) echo "app $HASH";;
 'ps -aq') ;;
 *' up -d --wait --wait-timeout 300') ;;
 'container ls '*) echo id;;
 'container inspect id') printf '[{"Config":{"Labels":{"com.docker.compose.project":"demo","com.docker.compose.service":"app","com.docker.compose.config-hash":"%s"}},"State":{"Status":"running","Health":{"Status":"%s"}}}]' "$HASH" "$HEALTH";;
 *) exit 1;; esac`)
	pulled := &agentv1.ExecutionOffer{AttemptId: "task-1", Type: protoAgentTaskType(task.TypeMigrate), ServiceDir: "demo", ServiceName: "demo", RepoRevision: "deadbeef", NodeId: "edge"}
	params := controllerTaskParams{SourceNodeID: "main", TargetNodeID: "edge", Migration: &backup.Migration{Step: string(task.StepRender)}}
	run := func() error {
		raw, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		pulled.ParamsJson = string(raw)
		return runAgentTask(t.Context(), bundles, reports, cfg, pulled, nil, 0)
	}
	if err := run(); err == nil || !strings.Contains(err.Error(), "writable bind mount") {
		t.Fatalf("writable service directory preflight: %v", err)
	}
	t.Setenv("READ_ONLY", "true")
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "demo")); !os.IsNotExist(err) {
		t.Fatal("preflight installed target")
	}
	data := filepath.Join(dir, "demo", "unmanaged")
	writeAgentTestFile(t, data, "retain")
	if err := run(); err == nil || readAgentTestFile(t, data) != "retain" {
		t.Fatal("accepted unmanaged target directory")
	}
	if err := os.Remove(data); err != nil {
		t.Fatal(err)
	}
	params.Migration.Step = string(task.StepComposeUp)
	pulled.Type = protoAgentTaskType(task.TypeDeploy)
	if err := run(); err != nil {
		t.Fatal(err)
	}
	params.Migration.Step = string(task.StepRender)
	params.Migration.VerifyReady = true
	pulled.Type = protoAgentTaskType(task.TypeMigrate)
	t.Setenv("HEALTH", "unhealthy")
	if err := run(); err == nil {
		t.Fatal("accepted unhealthy publication target")
	}
	if calls := readAgentTestFile(t, log); strings.Count(calls, " up -d --wait") != 1 || strings.Contains(calls, " down") {
		t.Fatalf("unexpected lifecycle: %s", calls)
	}
}
