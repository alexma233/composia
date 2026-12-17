package controller

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"filippo.io/age"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	secretutil "forgejo.alexma.top/alexma233/composia/internal/platform/secret"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func TestRepoServicesDecryptAndEncryptFiles(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithService(t, repoDir, "alpha", "main")
	secretsCfg := writeAgeTestConfig(t, rootDir)
	ciphertext, err := secretutil.Encrypt("TOKEN=before\n", secretsCfg)
	if err != nil {
		t.Fatalf("encrypt initial secret: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "alpha", ".secret.env.enc"), ciphertext, 0o600); err != nil {
		t.Fatalf("write encrypted secret: %v", err)
	}
	runGit(t, repoDir, "add", ".")
	runGit(t, repoDir, "commit", "-m", "add encrypted secret")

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
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})
	repoMu := &sync.Mutex{}
	cfg := &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}, Secrets: secretsCfg}
	rpcQueryServer := connect.NewServer(interceptor)
	controllerv1connect.RegisterRepoQueryServiceHandler(rpcQueryServer, &repoQueryServer{db: db, cfg: cfg, availableNodeIDs: map[string]struct{}{"main": {}}, repoMu: repoMu})
	rpcCommandServer := connect.NewServer(interceptor)
	controllerv1connect.RegisterRepoCommandServiceHandler(rpcCommandServer, &repoCommandServer{db: db, cfg: cfg, availableNodeIDs: map[string]struct{}{"main": {}}, repoMu: repoMu})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcQueryServer, connecthttp.WithReadMaxBytes(0))
	connecthttp.Mount(mux, rpcCommandServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	queryClient := controllerv1connect.NewRepoQueryServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	commandClient := controllerv1connect.NewRepoCommandServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	ctx, info := connect.NewClientContext(ctx)
	getResp, err := queryClient.GetRepoFile(ctx, &controllerv1.GetRepoFileRequest{Path: "alpha/.secret.env.enc"})
	if err != nil {
		t.Fatalf("get secret: %v", err)
	}
	if getResp.GetContent() != "TOKEN=before\n" {
		t.Fatalf("unexpected decrypted content %q", getResp.GetContent())
	}
	if info.ResponseHeader().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("unexpected encrypted response cache policy %q", info.ResponseHeader().Get("Cache-Control"))
	}
	headRevision := mustCurrentRevision(t, repoDir)
	updateResp, err := commandClient.UpdateRepoFile(ctx, &controllerv1.UpdateRepoFileRequest{Path: "alpha/.secret.env.enc", Content: "TOKEN=after\n", BaseRevision: headRevision})
	if err != nil {
		t.Fatalf("update service secret env: %v", err)
	}
	if updateResp.GetCommitId() == "" {
		t.Fatalf("expected commit id in update response")
	}
	if updateResp.GetSyncStatus() != store.RepoSyncStatusLocalOnly {
		t.Fatalf("expected local_only sync status, got %q", updateResp.GetSyncStatus())
	}
	plaintext, err := secretutil.DecryptFile(filepath.Join(repoDir, "alpha", ".secret.env.enc"), secretsCfg)
	if err != nil {
		t.Fatalf("decrypt updated secret: %v", err)
	}
	if plaintext != "TOKEN=after\n" {
		t.Fatalf("unexpected updated plaintext %q", plaintext)
	}
	stored, err := os.ReadFile(filepath.Join(repoDir, "alpha", ".secret.env.enc")) //nolint:gosec
	if err != nil || strings.Contains(string(stored), "TOKEN=after") {
		t.Fatalf("repo file contains plaintext: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repoDir, "alpha", ".secret.env")); !os.IsNotExist(err) {
		t.Fatalf("expected no plaintext secret in repo worktree, got err=%v", err)
	}
}

func TestRepoServicesRequireSecretsConfigForEncryptedFiles(t *testing.T) {
	t.Parallel()

	repoDir := filepath.Join(t.TempDir(), "repo")
	createGitRepoWithContent(t, repoDir, map[string]string{"secret.enc": "ciphertext"})
	cfg := &config.ControllerConfig{RepoDir: repoDir}
	queryClient := newRepoQueryServiceClient(t, &repoQueryServer{cfg: cfg})
	commandClient := newRepoCommandServiceClient(t, &repoCommandServer{cfg: cfg, repoMu: &sync.Mutex{}})

	_, err := queryClient.GetRepoFile(context.Background(), &controllerv1.GetRepoFileRequest{Path: "secret.enc"})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("encrypted read error = %v", err)
	}
	_, err = commandClient.UpdateRepoFile(context.Background(), &controllerv1.UpdateRepoFileRequest{Path: "secret.enc", Content: "plain", BaseRevision: mustCurrentRevision(t, repoDir)})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("encrypted write error = %v", err)
	}
	_, err = commandClient.UpdateRepoFile(context.Background(), &controllerv1.UpdateRepoFileRequest{Path: "secret.enc/.", Content: "plain", BaseRevision: mustCurrentRevision(t, repoDir)})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("normalized encrypted write error = %v", err)
	}
}

func TestRepoCommandEncryptsWithoutRecipientFile(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithService(t, repoDir, "alpha", "main")
	secretsCfg := writeAgeTestConfigWithoutRecipient(t, rootDir)
	ciphertext, err := secretutil.Encrypt("TOKEN=before\n", secretsCfg)
	if err != nil {
		t.Fatalf("encrypt initial secret without recipient file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "alpha", ".secret.env.enc"), ciphertext, 0o600); err != nil {
		t.Fatalf("write encrypted secret: %v", err)
	}
	runGit(t, repoDir, "add", ".")
	runGit(t, repoDir, "commit", "-m", "add encrypted secret")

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
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})
	repoMu := &sync.Mutex{}
	rpcServer := connect.NewServer(interceptor)
	controllerv1connect.RegisterRepoCommandServiceHandler(rpcServer, &repoCommandServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}, Secrets: secretsCfg}, availableNodeIDs: map[string]struct{}{"main": {}}, repoMu: repoMu})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewRepoCommandServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	updateResp, err := client.UpdateRepoFile(ctx, &controllerv1.UpdateRepoFileRequest{Path: "alpha/.secret.env.enc", Content: "TOKEN=after\n", BaseRevision: mustCurrentRevision(t, repoDir)})
	if err != nil {
		t.Fatalf("update service secret env without recipient file: %v", err)
	}
	if updateResp.GetCommitId() == "" {
		t.Fatalf("expected commit id in update response")
	}
	plaintext, err := secretutil.DecryptFile(filepath.Join(repoDir, "alpha", ".secret.env.enc"), secretsCfg)
	if err != nil {
		t.Fatalf("decrypt updated secret: %v", err)
	}
	if plaintext != "TOKEN=after\n" {
		t.Fatalf("unexpected updated plaintext %q", plaintext)
	}
}

func TestRepoCommandEncryptedUpdateRejectsActiveServiceTask(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	createGitRepoWithService(t, repoDir, "alpha", "main")
	secretsCfg := writeAgeTestConfig(t, rootDir)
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
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-alpha", Type: task.TypeDeploy, Source: task.SourceCLI, ServiceName: "alpha", NodeID: "main", Status: task.StatusPending}); err != nil {
		t.Fatalf("create active task: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})
	repoMu := &sync.Mutex{}
	rpcServer := connect.NewServer(interceptor)
	controllerv1connect.RegisterRepoCommandServiceHandler(rpcServer, &repoCommandServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, Nodes: []config.NodeConfig{{ID: "main"}}, Secrets: secretsCfg}, availableNodeIDs: map[string]struct{}{"main": {}}, repoMu: repoMu})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewRepoCommandServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	_, err = client.UpdateRepoFile(ctx, &controllerv1.UpdateRepoFileRequest{Path: "alpha/.secret.env.enc", Content: "TOKEN=x\n", BaseRevision: mustCurrentRevision(t, repoDir)})
	if err == nil {
		t.Fatalf("expected active task conflict")
	}
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("expected failed precondition, got %v", err)
	}
}

func writeAgeTestConfig(t *testing.T, rootDir string) *config.ControllerSecretsConfig {
	t.Helper()
	identity, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatalf("generate age identity: %v", err)
	}
	identityPath := filepath.Join(rootDir, "age.key")
	recipientPath := filepath.Join(rootDir, "age.recipients")
	if err := os.WriteFile(identityPath, []byte(identity.String()+"\n"), 0o600); err != nil {
		t.Fatalf("write age identity: %v", err)
	}
	if err := os.WriteFile(recipientPath, []byte(identity.Recipient().String()+"\n"), 0o600); err != nil {
		t.Fatalf("write age recipient: %v", err)
	}
	armorEnabled := true
	return &config.ControllerSecretsConfig{Provider: "age", IdentityFile: identityPath, RecipientFile: recipientPath, Armor: &armorEnabled}
}

func writeAgeTestConfigWithoutRecipient(t *testing.T, rootDir string) *config.ControllerSecretsConfig {
	t.Helper()
	identity, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatalf("generate age identity: %v", err)
	}
	identityPath := filepath.Join(rootDir, "age.key")
	if err := os.WriteFile(identityPath, []byte(identity.String()+"\n"), 0o600); err != nil {
		t.Fatalf("write age identity: %v", err)
	}
	armorEnabled := true
	return &config.ControllerSecretsConfig{Provider: "age", IdentityFile: identityPath, Armor: &armorEnabled}
}

func mustCurrentRevision(t *testing.T, repoDir string) string {
	t.Helper()
	revision, err := repo.CurrentRevision(repoDir)
	if err != nil {
		t.Fatalf("read current revision: %v", err)
	}
	return revision
}

func TestCreateRepoFileRejectsEncryptedSiblingConflictsInBothDirections(t *testing.T) {
	t.Parallel()
	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"plain/.env":       "keep\n",
		"plain/config.ini": "keep\n",
	})
	secrets := writeAgeTestConfig(t, rootDir)
	client := newRepoCommandServiceClient(t, &repoCommandServer{cfg: &config.ControllerConfig{RepoDir: repoDir, Secrets: secrets}, repoMu: &sync.Mutex{}})
	ctx := context.Background()
	const secret = "test-value-not-for-errors"
	for _, name := range []string{".env", "config.ini"} {
		base := mustCurrentRevision(t, repoDir)
		path := "encrypted/" + name + ".enc"
		created, err := client.CreateRepoFile(ctx, &controllerv1.CreateRepoFileRequest{Path: path, Content: secret, BaseRevision: base})
		if err != nil {
			t.Fatalf("create encrypted file: %v", err)
		}
		if stored, err := repo.ReadFile(repoDir, path); err != nil || strings.Contains(stored.Content, secret) {
			t.Fatalf("secret was not stored as ciphertext: %v", err)
		}
		for _, conflict := range []string{"plain/" + name + ".enc", "encrypted/" + name} {
			_, err := client.CreateRepoFile(ctx, &controllerv1.CreateRepoFileRequest{Path: conflict, Content: secret, BaseRevision: created.GetCommitId()})
			if connect.CodeOf(err) != connect.CodeFailedPrecondition || strings.Contains(err.Error(), secret) {
				t.Fatalf("expected a safe sibling conflict for %q, got %v", conflict, err)
			}
			if _, err := os.Lstat(filepath.Join(repoDir, conflict)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("conflicting path %q was created: %v", conflict, err)
			}
		}
		if mustCurrentRevision(t, repoDir) != created.GetCommitId() {
			t.Fatal("failed sibling creation moved HEAD")
		}
	}
}
