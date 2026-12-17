package controller

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	secretutil "forgejo.alexma.top/alexma233/composia/internal/platform/secret"
)

func TestServiceManifestAuthorizationAndRevision(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	repoDir := filepath.Join(root, "repo")
	createGitRepoWithService(t, repoDir, "demo", "main")
	secrets := writeAgeTestConfig(t, root)
	ciphertext, err := secretutil.Encrypt("PASSWORD=secret\n", secrets)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "demo", ".env.enc"), ciphertext, 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoDir, "add", ".")
	runGit(t, repoDir, "commit", "-m", "secret")
	revision := currentRevision(t, repoDir)
	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := t.Context()
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "other"}); err != nil {
		t.Fatal(err)
	}
	if err := syncDeclaredServicesForTests(ctx, db, "demo"); err != nil {
		t.Fatal(err)
	}
	fp := seedAppliedRevision(t, db, &config.ControllerConfig{RepoDir: repoDir, Secrets: secrets}, "demo", revision)
	for _, record := range []task.Attempt{
		{TaskID: "finished", Type: task.TypeImageCheck, Status: task.StatusSucceeded},
		{TaskID: "check", Type: task.TypeImageCheck, Status: task.StatusPending},
	} {
		record.ServiceName, record.NodeID, record.RepoRevision = "demo", "main", revision
		record.ParamsJSON = `{"service_dir":"demo","fingerprint":"` + fp + `"}`
		record.CreatedAt = time.Now().UTC()
		record.Source = task.SourceCLI
		if _, err := seedAttempt(ctx, db, record); err != nil {
			t.Fatal(err)
		}
	}
	rpcServer := connect.NewServer(rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) { return token, nil }))
	agentv1connect.RegisterBundleServiceHandler(rpcServer, &bundleServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, Secrets: secrets, Nodes: []config.NodeConfig{{ID: "main"}, {ID: "other"}}}})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()
	client := agentv1connect.NewBundleServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor("main")))
	execution := acceptNodeTask(t, ctx, db, "main").ExecutionID
	request := func(taskID string) (*agentv1.GetServiceManifestResponse, error) {
		return client.GetServiceManifest(ctx, &agentv1.GetServiceManifestRequest{AttemptId: taskID, ExecutionId: execution})
	}
	stream, err := client.GetServiceBundle(ctx, &agentv1.GetServiceBundleRequest{AttemptId: "check", ExecutionId: execution})
	if err == nil {
		for err == nil {
			_, err = stream.Receive()
		}
		if errors.Is(err, io.EOF) {
			err = nil
		}
		_ = stream.Close()
	}
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("legacy image check could download a replacement bundle: %v", err)
	}
	response, err := request("check")
	if err != nil {
		t.Fatal(err)
	}
	if response.GetRepoRevision() != revision || response.GetRelativeRoot() != "demo" {
		t.Fatalf("unexpected response: %+v", response)
	}
	found := false
	for _, file := range response.GetFiles() {
		if file.GetPath() == ".env.enc" {
			t.Fatal("manifest included encrypted source instead of deployed plaintext")
		}
		if file.GetPath() == ".env" {
			found = file.GetMode() == 0o600 && file.GetSha256() == fmt.Sprintf("%x", sha256.Sum256([]byte("PASSWORD=secret\n")))
		}
	}
	if !found {
		t.Fatal("manifest is missing the rendered secret digest")
	}
	for _, tc := range []struct {
		id   string
		code connect.Code
	}{{"finished", connect.CodeFailedPrecondition}, {"", connect.CodeInvalidArgument}} {
		if _, err := request(tc.id); connect.CodeOf(err) != tc.code {
			t.Fatalf("task %q: %v", tc.id, err)
		}
	}
	other := agentv1connect.NewBundleServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor("other")))
	if _, err := other.GetServiceManifest(ctx, &agentv1.GetServiceManifestRequest{AttemptId: "check", ExecutionId: execution}); err == nil {
		t.Fatal("another node could read secret hashes")
	}
	if _, err := client.GetServiceManifest(ctx, &agentv1.GetServiceManifestRequest{AttemptId: "check", ExecutionId: "stale"}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("stale execution accepted: %v", err)
	}

	if err := os.WriteFile(filepath.Join(repoDir, "unrelated.txt"), []byte("unrelated"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoDir, "add", ".")
	runGit(t, repoDir, "commit", "-m", "unrelated change")
	if _, err := request("check"); err != nil {
		t.Fatalf("unrelated revision change blocked image check: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "demo", "new.conf"), []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoDir, "add", ".")
	runGit(t, repoDir, "commit", "-m", "service change")
	if pinned, err := request("check"); err != nil || pinned.GetRepoRevision() != revision {
		t.Fatalf("pending configuration disrupted an applied check: %v", err)
	}
	if err := db.CompleteTask(ctx, "check", task.StatusSucceeded, time.Now().UTC(), ""); err != nil {
		t.Fatal(err)
	}
	current, err := serviceFingerprint(ctx, &config.ControllerConfig{RepoDir: repoDir, Secrets: secrets}, currentRevision(t, repoDir), "demo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "deploy", Type: task.TypeDeploy, Source: task.SourceCLI, ServiceName: "demo", NodeID: "main", Status: task.StatusPending, RepoRevision: currentRevision(t, repoDir), ParamsJSON: `{"service_dir":"demo","fingerprint":"` + current + `"}`}); err != nil {
		t.Fatal(err)
	}
	execution = acceptNodeTask(t, ctx, db, "main").ExecutionID
	if _, err := request("deploy"); err != nil {
		t.Fatalf("active service task could not fetch manifest: %v", err)
	}
}
