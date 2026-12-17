package controller

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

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

func TestRepoQueryServiceGetRepoHeadReturnsMinimalSummary(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	createGitRepoWithService(t, repoDir, "alpha", "main")

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})
	rpcServer := connect.NewServer(interceptor)
	controllerv1connect.RegisterRepoQueryServiceHandler(rpcServer, &repoQueryServer{cfg: &config.ControllerConfig{RepoDir: repoDir}})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewRepoQueryServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	response, err := client.GetRepoHead(context.Background(), &controllerv1.GetRepoHeadRequest{})
	if err != nil {
		t.Fatalf("get repo head: %v", err)
	}
	if response.GetHeadRevision() == "" || response.GetBranch() == "" {
		t.Fatalf("expected head revision and branch, got %+v", response)
	}
	if response.GetHasRemote() {
		t.Fatalf("expected no remote for temp repo")
	}
	if !response.GetCleanWorktree() {
		t.Fatalf("expected clean worktree")
	}
	if response.GetSyncStatus() != store.RepoSyncStatusLocalOnly {
		t.Fatalf("expected local_only sync status, got %q", response.GetSyncStatus())
	}
}

func TestRepoQueryServiceListRepoFilesAndGetRepoFile(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"alpha/composia-meta.yaml": "name: alpha\n",
		"README.md":                "hello\n",
	})

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})
	rpcServer := connect.NewServer(interceptor)
	controllerv1connect.RegisterRepoQueryServiceHandler(rpcServer, &repoQueryServer{cfg: &config.ControllerConfig{RepoDir: repoDir}})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewRepoQueryServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	listResponse, err := client.ListRepoFiles(context.Background(), &controllerv1.ListRepoFilesRequest{})
	if err != nil {
		t.Fatalf("list repo files: %v", err)
	}
	if len(listResponse.GetEntries()) != 2 {
		t.Fatalf("expected 2 root entries, got %d", len(listResponse.GetEntries()))
	}
	if listResponse.GetEntries()[0].GetPath() != "alpha" || !listResponse.GetEntries()[0].GetIsDir() { //nolint:goconst
		t.Fatalf("unexpected first repo entry: %+v", listResponse.GetEntries()[0])
	}
	if listResponse.GetEntries()[1].GetPath() != "README.md" || listResponse.GetEntries()[1].GetSize() == 0 {
		t.Fatalf("unexpected second repo entry: %+v", listResponse.GetEntries()[1])
	}

	recursiveResponse, err := client.ListRepoFiles(context.Background(), &controllerv1.ListRepoFilesRequest{Path: "alpha", Recursive: true})
	if err != nil {
		t.Fatalf("list recursive repo files: %v", err)
	}
	if len(recursiveResponse.GetEntries()) != 1 {
		t.Fatalf("expected 1 recursive alpha entry, got %d", len(recursiveResponse.GetEntries()))
	}
	if recursiveResponse.GetEntries()[0].GetPath() != "alpha/composia-meta.yaml" {
		t.Fatalf("unexpected recursive repo entry: %+v", recursiveResponse.GetEntries()[0])
	}

	fileResponse, err := client.GetRepoFile(context.Background(), &controllerv1.GetRepoFileRequest{Path: "README.md"})
	if err != nil {
		t.Fatalf("get repo file: %v", err)
	}
	if fileResponse.GetPath() != "README.md" || fileResponse.GetContent() != "hello\n" {
		t.Fatalf("unexpected repo file response: %+v", fileResponse)
	}
	if fileResponse.GetSize() != int64(len("hello\n")) {
		t.Fatalf("unexpected repo file size: %d", fileResponse.GetSize())
	}

	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("dirty\n"), 0o600); err != nil {
		t.Fatalf("rewrite repo file: %v", err)
	}
	getHeadResponse, err := client.GetRepoHead(context.Background(), &controllerv1.GetRepoHeadRequest{})
	if err != nil {
		t.Fatalf("get repo head after dirty write: %v", err)
	}
	if getHeadResponse.GetCleanWorktree() {
		t.Fatalf("expected dirty worktree after file modification")
	}
}

func TestRepoCommandRejectsEncryptedStorageBoundaryChanges(t *testing.T) {
	server := &repoCommandServer{}
	_, err := server.MoveRepoPath(context.Background(), &controllerv1.MoveRepoPathRequest{
		SourcePath:      "secret.env",
		DestinationPath: "secret.env.enc",
		BaseRevision:    "revision",
	})
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("cross-boundary move error = %v", err)
	}
	_, err = server.CreateRepoDirectory(context.Background(), &controllerv1.CreateRepoDirectoryRequest{
		Path:         "secrets.enc/nested",
		BaseRevision: "revision",
	})
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("encrypted directory error = %v", err)
	}
}

func TestRepoCommandServiceSyncRepoFastForwardsConfiguredRemote(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir, originDir, branch := createGitRepoWithBareRemote(t, rootDir, map[string]string{"README.md": "one\n"})
	upstreamDir := filepath.Join(rootDir, "upstream")
	gitClone(t, originDir, upstreamDir)
	if err := os.WriteFile(filepath.Join(upstreamDir, "README.md"), []byte("two\n"), 0o600); err != nil {
		t.Fatalf("rewrite upstream README: %v", err)
	}
	runGit(t, upstreamDir, "add", ".")
	runGit(t, upstreamDir, "commit", "-m", "upstream")
	runGit(t, upstreamDir, "push", originDir, "HEAD:refs/heads/"+branch)

	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	queryClient := newRepoQueryServiceClient(t, &repoQueryServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, Git: &config.ControllerGitConfig{RemoteURL: originDir, Branch: branch}}, repoMu: &sync.Mutex{}})
	commandClient := newRepoCommandServiceClient(t, &repoCommandServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, Git: &config.ControllerGitConfig{RemoteURL: originDir, Branch: branch}}, repoMu: &sync.Mutex{}})
	response, err := commandClient.SyncRepo(context.Background(), &controllerv1.SyncRepoRequest{})
	if err != nil {
		t.Fatalf("sync repo: %v", err)
	}
	if response.GetSyncStatus() != store.RepoSyncStatusSynced {
		t.Fatalf("expected synced status, got %q", response.GetSyncStatus())
	}
	if response.GetLastSuccessfulPullAt() == "" {
		t.Fatalf("expected last_successful_pull_at in sync response")
	}
	content, err := os.ReadFile(filepath.Join(repoDir, "README.md")) //nolint:gosec
	if err != nil {
		t.Fatalf("read synced README: %v", err)
	}
	if string(content) != "two\n" {
		t.Fatalf("expected fast-forwarded README, got %q", string(content))
	}
	head, err := queryClient.GetRepoHead(context.Background(), &controllerv1.GetRepoHeadRequest{})
	if err != nil {
		t.Fatalf("get repo head after sync: %v", err)
	}
	if !head.GetHasRemote() || head.GetSyncStatus() != store.RepoSyncStatusSynced {
		t.Fatalf("unexpected repo head after sync: %+v", head)
	}
}

func TestRepoQueryServiceListRepoCommitsReturnsPagedSummaries(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"README.md": "one\n",
	})
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("two\n"), 0o600); err != nil {
		t.Fatalf("rewrite README: %v", err)
	}
	runGit(t, repoDir, "add", ".")
	runGit(t, repoDir, "commit", "-m", "second")

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil //nolint:goconst
	})
	rpcServer := connect.NewServer(interceptor)
	controllerv1connect.RegisterRepoQueryServiceHandler(rpcServer, &repoQueryServer{cfg: &config.ControllerConfig{RepoDir: repoDir}})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := controllerv1connect.NewRepoQueryServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	firstPage, err := client.ListRepoCommits(context.Background(), &controllerv1.ListRepoCommitsRequest{PageSize: 1})
	if err != nil {
		t.Fatalf("list first commit page: %v", err)
	}
	if len(firstPage.GetCommits()) != 1 || firstPage.GetCommits()[0].GetSubject() != "second" {
		t.Fatalf("unexpected first commit page: %+v", firstPage.GetCommits())
	}
	if firstPage.GetCommits()[0].GetCommittedAt() == "" {
		t.Fatalf("expected committed_at on first page")
	}
	if firstPage.GetNextCursor() == "" {
		t.Fatalf("expected next cursor on first page")
	}

	secondPage, err := client.ListRepoCommits(context.Background(), &controllerv1.ListRepoCommitsRequest{PageSize: 1, Cursor: firstPage.GetNextCursor()})
	if err != nil {
		t.Fatalf("list second commit page: %v", err)
	}
	if len(secondPage.GetCommits()) != 1 || secondPage.GetCommits()[0].GetSubject() != "initial" {
		t.Fatalf("unexpected second commit page: %+v", secondPage.GetCommits())
	}
}

func TestRepoCommandServiceUpdateRepoFileCommitsAndKeepsWorktreeClean(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"README.md": "hello\n",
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

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})
	rpcServer := connect.NewServer(interceptor)
	controllerv1connect.RegisterRepoCommandServiceHandler(rpcServer, &repoCommandServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir}, repoMu: &sync.Mutex{}})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	queryClient := newRepoQueryServiceClient(t, &repoQueryServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir}, repoMu: &sync.Mutex{}})
	client := controllerv1connect.NewRepoCommandServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	head, err := queryClient.GetRepoHead(context.Background(), &controllerv1.GetRepoHeadRequest{})
	if err != nil {
		t.Fatalf("get repo head: %v", err)
	}
	updated, err := client.UpdateRepoFile(context.Background(), &controllerv1.UpdateRepoFileRequest{
		Path:          "README.md",
		Content:       "updated\n",
		BaseRevision:  head.GetHeadRevision(),
		CommitMessage: "docs: update readme",
	})
	if err != nil {
		t.Fatalf("update repo file: %v", err)
	}
	if updated.GetCommitId() == "" {
		t.Fatalf("expected commit id in response")
	}
	content, err := os.ReadFile(filepath.Join(repoDir, "README.md")) //nolint:gosec
	if err != nil {
		t.Fatalf("read updated file: %v", err)
	}
	if string(content) != "updated\n" {
		t.Fatalf("unexpected updated content %q", string(content))
	}
	clean, err := repo.IsCleanWorkingTree(repoDir)
	if err != nil {
		t.Fatalf("check clean worktree: %v", err)
	}
	if !clean {
		t.Fatalf("expected clean worktree after update")
	}
	currentRevision, err := repo.CurrentRevision(repoDir)
	if err != nil {
		t.Fatalf("read current revision: %v", err)
	}
	if currentRevision != updated.GetCommitId() {
		t.Fatalf("expected HEAD %q, got %q", updated.GetCommitId(), currentRevision)
	}
	if updated.GetSyncStatus() != store.RepoSyncStatusLocalOnly {
		t.Fatalf("expected local_only sync status, got %q", updated.GetSyncStatus())
	}
}

func TestRepoCommandServiceCreateRepoDirectoryCommitsPlaceholder(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	createGitRepoWithContent(t, repoDir, map[string]string{"README.md": "hello\n"})
	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	queryClient := newRepoQueryServiceClient(t, &repoQueryServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir}, repoMu: &sync.Mutex{}})
	client := newRepoCommandServiceClient(t, &repoCommandServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir}, repoMu: &sync.Mutex{}})
	head, err := queryClient.GetRepoHead(context.Background(), &controllerv1.GetRepoHeadRequest{})
	if err != nil {
		t.Fatalf("get repo head: %v", err)
	}
	created, err := client.CreateRepoDirectory(context.Background(), &controllerv1.CreateRepoDirectoryRequest{
		Path:         "alpha/config",
		BaseRevision: head.GetHeadRevision(),
	})
	if err != nil {
		t.Fatalf("create repo directory: %v", err)
	}
	if created.GetCommitId() == "" {
		t.Fatalf("expected commit id for created directory")
	}
	if _, err := os.Stat(filepath.Join(repoDir, "alpha", "config", ".gitkeep")); err != nil {
		t.Fatalf("expected .gitkeep placeholder: %v", err)
	}
	clean, err := repo.IsCleanWorkingTree(repoDir)
	if err != nil {
		t.Fatalf("check clean worktree: %v", err)
	}
	if !clean {
		t.Fatalf("expected clean worktree after directory creation")
	}
}

func TestRepoCommandServiceMoveRepoPathRenamesTrackedFile(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	createGitRepoWithContent(t, repoDir, map[string]string{"alpha/app.env": "A=1\n"})
	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	queryClient := newRepoQueryServiceClient(t, &repoQueryServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir}, repoMu: &sync.Mutex{}})
	client := newRepoCommandServiceClient(t, &repoCommandServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir}, repoMu: &sync.Mutex{}})
	head, err := queryClient.GetRepoHead(context.Background(), &controllerv1.GetRepoHeadRequest{})
	if err != nil {
		t.Fatalf("get repo head: %v", err)
	}
	moved, err := client.MoveRepoPath(context.Background(), &controllerv1.MoveRepoPathRequest{
		SourcePath:      "alpha/app.env",
		DestinationPath: "alpha/config/app.env",
		BaseRevision:    head.GetHeadRevision(),
	})
	if err != nil {
		t.Fatalf("move repo path: %v", err)
	}
	if moved.GetCommitId() == "" {
		t.Fatalf("expected commit id for move")
	}
	if _, err := os.Stat(filepath.Join(repoDir, "alpha", "config", "app.env")); err != nil {
		t.Fatalf("expected moved file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repoDir, "alpha", "app.env")); !os.IsNotExist(err) {
		t.Fatalf("expected source file to be removed, got %v", err)
	}
}

func TestRepoCommandServiceDeleteRepoPathRemovesTrackedFile(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	createGitRepoWithContent(t, repoDir, map[string]string{"alpha/.env": "A=1\n"})
	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	queryClient := newRepoQueryServiceClient(t, &repoQueryServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir}, repoMu: &sync.Mutex{}})
	client := newRepoCommandServiceClient(t, &repoCommandServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir}, repoMu: &sync.Mutex{}})
	head, err := queryClient.GetRepoHead(context.Background(), &controllerv1.GetRepoHeadRequest{})
	if err != nil {
		t.Fatalf("get repo head: %v", err)
	}
	deleted, err := client.DeleteRepoPath(context.Background(), &controllerv1.DeleteRepoPathRequest{
		Path:         "alpha/.env",
		BaseRevision: head.GetHeadRevision(),
	})
	if err != nil {
		t.Fatalf("delete repo path: %v", err)
	}
	if deleted.GetCommitId() == "" {
		t.Fatalf("expected commit id for delete")
	}
	if _, err := os.Stat(filepath.Join(repoDir, "alpha", ".env")); !os.IsNotExist(err) {
		t.Fatalf("expected file to be deleted, got %v", err)
	}
	clean, err := repo.IsCleanWorkingTree(repoDir)
	if err != nil {
		t.Fatalf("check clean worktree: %v", err)
	}
	if !clean {
		t.Fatalf("expected clean worktree after delete")
	}
}

func TestRepoCommandServiceUpdateRepoFileReturnsPushFailureWithoutRollback(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir, originDir, branch := createGitRepoWithBareRemote(t, rootDir, map[string]string{"README.md": "hello\n"})
	pushErr := errors.New("push failed for test")

	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	queryClient := newRepoQueryServiceClient(t, &repoQueryServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, Git: &config.ControllerGitConfig{RemoteURL: originDir, Branch: branch}}, repoMu: &sync.Mutex{}})
	client := newRepoCommandServiceClient(t, &repoCommandServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, Git: &config.ControllerGitConfig{RemoteURL: originDir, Branch: branch, LocalFirst: boolPtr(false)}}, repoMu: &sync.Mutex{}, pushCurrentBranch: func(repoDir, remoteURL, branch, authUsername, authToken string) error {
		return pushErr
	}})
	head, err := queryClient.GetRepoHead(context.Background(), &controllerv1.GetRepoHeadRequest{})
	if err != nil {
		t.Fatalf("get repo head: %v", err)
	}
	updated, err := client.UpdateRepoFile(context.Background(), &controllerv1.UpdateRepoFileRequest{
		Path:         "README.md",
		Content:      "updated\n",
		BaseRevision: head.GetHeadRevision(),
	})
	if err != nil {
		t.Fatalf("update repo file with push failure: %v", err)
	}
	if updated.GetCommitId() == "" {
		t.Fatalf("expected local commit id on push failure")
	}
	if updated.GetSyncStatus() != store.RepoSyncStatusPushFailed {
		t.Fatalf("expected push_failed sync status, got %q", updated.GetSyncStatus())
	}
	if updated.GetPushError() == "" {
		t.Fatalf("expected push error in response")
	}
	if updated.GetPushError() != pushErr.Error() {
		t.Fatalf("expected push error %q, got %q", pushErr.Error(), updated.GetPushError())
	}
	currentRevision, err := repo.CurrentRevision(repoDir)
	if err != nil {
		t.Fatalf("read current revision: %v", err)
	}
	if currentRevision != updated.GetCommitId() {
		t.Fatalf("expected HEAD to stay at local commit %q, got %q", updated.GetCommitId(), currentRevision)
	}
	clean, err := repo.IsCleanWorkingTree(repoDir)
	if err != nil {
		t.Fatalf("check clean worktree: %v", err)
	}
	if !clean {
		t.Fatalf("expected clean worktree after push failure")
	}
	headAfter, err := queryClient.GetRepoHead(context.Background(), &controllerv1.GetRepoHeadRequest{})
	if err != nil {
		t.Fatalf("get repo head after push failure: %v", err)
	}
	if headAfter.GetSyncStatus() != store.RepoSyncStatusPushFailed || headAfter.GetLastSyncError() == "" {
		t.Fatalf("unexpected repo head after push failure: %+v", headAfter)
	}
}

func TestRepoCommandServiceUpdateRepoFileAllowsInvalidMetaDraft(t *testing.T) {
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

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})
	rpcServer := connect.NewServer(interceptor)
	controllerv1connect.RegisterRepoCommandServiceHandler(rpcServer, &repoCommandServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, Nodes: []config.NodeConfig{{ID: "main"}}}, availableNodeIDs: map[string]struct{}{"main": {}}, repoMu: &sync.Mutex{}})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	queryClient := newRepoQueryServiceClient(t, &repoQueryServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, Nodes: []config.NodeConfig{{ID: "main"}}}, availableNodeIDs: map[string]struct{}{"main": {}}, repoMu: &sync.Mutex{}})
	client := controllerv1connect.NewRepoCommandServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	head, err := queryClient.GetRepoHead(context.Background(), &controllerv1.GetRepoHeadRequest{})
	if err != nil {
		t.Fatalf("get repo head: %v", err)
	}
	updated, err := client.UpdateRepoFile(context.Background(), &controllerv1.UpdateRepoFileRequest{
		Path:         "alpha/composia-meta.yaml",
		Content:      "name: alpha\nnodes:\n  - missing\n",
		BaseRevision: head.GetHeadRevision(),
	})
	if err != nil {
		t.Fatalf("update repo file with invalid draft: %v", err)
	}
	if updated.GetCommitId() == "" {
		t.Fatalf("expected commit id for invalid draft save")
	}
	content, err := os.ReadFile(filepath.Join(repoDir, "alpha", "composia-meta.yaml")) //nolint:gosec
	if err != nil {
		t.Fatalf("read updated file: %v", err)
	}
	if string(content) != "name: alpha\nnodes:\n  - missing\n" {
		t.Fatalf("expected invalid draft content to be saved, got %q", string(content))
	}
	clean, err := repo.IsCleanWorkingTree(repoDir)
	if err != nil {
		t.Fatalf("check clean worktree: %v", err)
	}
	if !clean {
		t.Fatalf("expected clean worktree after invalid draft save")
	}
	validationErrors := repo.ValidateRepo(repoDir, map[string]struct{}{"main": {}})
	if len(validationErrors) == 0 {
		t.Fatalf("expected explicit repo validation to report invalid meta draft")
	}
}

func TestRepoCommandServiceUpdateRepoFileRejectsServiceWithActiveTask(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"alpha/composia-meta.yaml": "name: alpha\nnodes:\n  - main\n",
		"README.md":                "hello\n",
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
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-alpha", Type: task.TypeDeploy, Source: task.SourceCLI, ServiceName: "alpha", NodeID: "main", Status: task.StatusPending}); err != nil {
		t.Fatalf("create active task: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})
	rpcServer := connect.NewServer(interceptor)
	controllerv1connect.RegisterRepoCommandServiceHandler(rpcServer, &repoCommandServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, Nodes: []config.NodeConfig{{ID: "main"}}}, availableNodeIDs: map[string]struct{}{"main": {}}, repoMu: &sync.Mutex{}})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	queryClient := newRepoQueryServiceClient(t, &repoQueryServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, Nodes: []config.NodeConfig{{ID: "main"}}}, availableNodeIDs: map[string]struct{}{"main": {}}, repoMu: &sync.Mutex{}})
	client := controllerv1connect.NewRepoCommandServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	head, err := queryClient.GetRepoHead(context.Background(), &controllerv1.GetRepoHeadRequest{})
	if err != nil {
		t.Fatalf("get repo head: %v", err)
	}
	_, err = client.UpdateRepoFile(context.Background(), &controllerv1.UpdateRepoFileRequest{
		Path:         "alpha/composia-meta.yaml",
		Content:      "name: alpha\nnodes:\n  - main\nenabled: true\n",
		BaseRevision: head.GetHeadRevision(),
	})
	if err == nil {
		t.Fatalf("expected service conflict error")
	}
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("expected failed precondition, got %v", err)
	}
	updated, err := client.UpdateRepoFile(context.Background(), &controllerv1.UpdateRepoFileRequest{
		Path:         "README.md",
		Content:      "safe\n",
		BaseRevision: head.GetHeadRevision(),
	})
	if err != nil {
		t.Fatalf("expected unrelated repo write to succeed: %v", err)
	}
	if updated.GetCommitId() == "" {
		t.Fatalf("expected commit id for unrelated write")
	}
}

func newRepoCommandServiceClient(t *testing.T, server *repoCommandServer) controllerv1connect.RepoCommandServiceClient {
	t.Helper()
	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})
	rpcServer := connect.NewServer(interceptor)
	controllerv1connect.RegisterRepoCommandServiceHandler(rpcServer, server)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	t.Cleanup(httpServer.Close)
	return controllerv1connect.NewRepoCommandServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
}

func newRepoQueryServiceClient(t *testing.T, server *repoQueryServer) controllerv1connect.RepoQueryServiceClient {
	t.Helper()
	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})
	rpcServer := connect.NewServer(interceptor)
	controllerv1connect.RegisterRepoQueryServiceHandler(rpcServer, server)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	t.Cleanup(httpServer.Close)
	return controllerv1connect.NewRepoQueryServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
}

func createGitRepoWithBareRemote(t *testing.T, rootDir string, files map[string]string) (string, string, string) {
	t.Helper()
	repoDir := filepath.Join(rootDir, "repo")
	createGitRepoWithContent(t, repoDir, files)
	originDir := filepath.Join(rootDir, "origin.git")
	if err := os.MkdirAll(originDir, 0o750); err != nil {
		t.Fatalf("create origin dir: %v", err)
	}
	runGit(t, originDir, "init", "--bare")
	branch, err := repo.CurrentBranch(repoDir)
	if err != nil {
		t.Fatalf("read current branch: %v", err)
	}
	runGit(t, repoDir, "push", originDir, "HEAD:refs/heads/"+branch)
	return repoDir, originDir, branch
}

func gitClone(t *testing.T, sourceDir, cloneDir string) {
	t.Helper()
	output, err := exec.CommandContext(context.Background(), "git", "clone", sourceDir, cloneDir).CombinedOutput() //nolint:gosec
	if err != nil {
		t.Fatalf("git clone failed: %v\n%s", err, string(output))
	}
}

func TestUpdateRepoFileBatch(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dir := t.TempDir()
	createGitRepoWithContent(t, dir, map[string]string{"app/a": "old", ".gitignore": "blocked\n"})
	cfg := &config.ControllerConfig{RepoDir: dir, Secrets: writeAgeTestConfig(t, t.TempDir())}
	client := newRepoCommandServiceClient(t, &repoCommandServer{cfg: cfg, repoMu: &sync.Mutex{}})
	base := mustCurrentRevision(t, dir)
	write := &controllerv1.UpdateRepoFileRequest{BaseRevision: base, Files: []*controllerv1.RepoFileUpdate{
		{Path: "app/a", Content: "changed"}, {Path: "app/b.enc", Content: "value"},
	}}
	for _, last := range []string{"app/./a", "app", "blocked", "app/b"} {
		req := &controllerv1.UpdateRepoFileRequest{BaseRevision: base, Files: append(write.Files, &controllerv1.RepoFileUpdate{Path: last})}
		if _, err := client.UpdateRepoFile(ctx, req); err == nil {
			t.Fatalf("accepted invalid batch with %q", last)
		}
		if clean, err := repo.IsCleanWorkingTree(dir); err != nil || !clean || mustCurrentRevision(t, dir) != base {
			t.Fatalf("batch with %q changed HEAD or worktree: %v", last, err)
		}
	}
	write.Path = "mixed"
	if _, err := client.UpdateRepoFile(ctx, write); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatal(err)
	}
	write.Path = ""
	result, err := client.UpdateRepoFile(ctx, write)
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "HEAD^").Output() //nolint:gosec // The repository belongs to this test.
	if err != nil || strings.TrimSpace(string(out)) != base || result.GetCommitId() != mustCurrentRevision(t, dir) {
		t.Fatalf("expected one commit: %s %v", out, err)
	}
	for _, file := range write.Files {
		raw, err := repo.ReadFile(dir, file.Path)
		if err != nil || (file.Path == "app/b.enc" && raw.Content == file.Content) {
			t.Fatalf("stored %s: %v", file.Path, err)
		}
		plain, err := repoFileContent(cfg, file.Path, raw.Content)
		if err != nil || plain != file.Content {
			t.Fatalf("content mismatch for %s: %v", file.Path, err)
		}
	}
	if _, err := client.UpdateRepoFile(ctx, write); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal(err)
	}
}

func TestBatchRollbackRemovesOnlyNewDirectories(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	createGitRepoWithContent(t, dir, map[string]string{"README": "keep", ".gitignore": "ignored.txt\n"})
	if err := os.Mkdir(filepath.Join(dir, "empty"), 0o750); err != nil {
		t.Fatal(err)
	}
	server := &repoCommandServer{cfg: &config.ControllerConfig{RepoDir: dir}}
	base := mustCurrentRevision(t, dir)
	for _, last := range []string{"ghost", "ignored.txt"} {
		_, err := server.UpdateRepoFile(t.Context(), &controllerv1.UpdateRepoFileRequest{
			BaseRevision: base, Files: []*controllerv1.RepoFileUpdate{
				{Path: "empty/new/a"}, {Path: "ghost/deep/a"}, {Path: "ghost/b"}, {Path: last},
			},
		})
		if err == nil || mustCurrentRevision(t, dir) != base {
			t.Fatalf("expected unchanged HEAD after failed write of %q: %v", last, err)
		}
		for _, name := range []string{"ghost", "empty/new", "ignored.txt"} {
			if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected leftover %q: %v", name, err)
			}
		}
		if _, err := os.Stat(filepath.Join(dir, "empty")); err != nil {
			t.Fatalf("lost existing directory: %v", err)
		}
	}
}

func TestCreateRepoFileDoesNotOverwrite(t *testing.T) {
	t.Parallel()
	repoDir := filepath.Join(t.TempDir(), "repo")
	createGitRepoWithContent(t, repoDir, map[string]string{"alpha/config.yaml": "keep\n"})
	client := newRepoCommandServiceClient(t, &repoCommandServer{cfg: &config.ControllerConfig{RepoDir: repoDir}, repoMu: &sync.Mutex{}})
	ctx := context.Background()
	base := mustCurrentRevision(t, repoDir)
	for _, path := range []string{"alpha/config.yaml", "alpha"} {
		_, err := client.CreateRepoFile(ctx, &controllerv1.CreateRepoFileRequest{Path: path, Content: "do not write", BaseRevision: base})
		if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "already exists") {
			t.Fatalf("CreateRepoFile(%q): %v", path, err)
		}
	}
	got, err := repo.ReadFile(repoDir, "alpha/config.yaml")
	if err != nil || got.Content != "keep\n" || mustCurrentRevision(t, repoDir) != base {
		t.Fatalf("existing file or HEAD changed: %+v, %v", got, err)
	}
	created, err := client.CreateRepoFile(ctx, &controllerv1.CreateRepoFileRequest{Path: "alpha/[draft].yaml", BaseRevision: base})
	if err != nil || created.GetCommitId() == base || created.GetCommitId() != mustCurrentRevision(t, repoDir) {
		t.Fatalf("literal filename creation: %+v, %v", created, err)
	}
}

func TestCreateRepoServiceFolderCommitsBothFilesOrNeither(t *testing.T) {
	t.Parallel()
	repoDir := filepath.Join(t.TempDir(), "repo")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"alpha/docker-compose.yaml": "keep\n",
		"existing/README.md":        "keep\n",
		".gitignore":                "blocked/composia-meta.yaml\n",
	})
	client := newRepoCommandServiceClient(t, &repoCommandServer{cfg: &config.ControllerConfig{RepoDir: repoDir}, repoMu: &sync.Mutex{}})
	ctx := context.Background()
	base := mustCurrentRevision(t, repoDir)
	for _, path := range []string{"alpha", "existing", "blocked", "nested/rejected", ".git"} {
		if _, err := client.CreateRepoServiceFolder(ctx, &controllerv1.CreateRepoServiceFolderRequest{Path: path, BaseRevision: base}); err == nil {
			t.Fatalf("expected CreateRepoServiceFolder(%q) to fail", path)
		}
	}
	for _, path := range []string{"alpha/composia-meta.yaml", "existing/docker-compose.yaml", "blocked", "nested"} {
		if _, err := os.Lstat(filepath.Join(repoDir, path)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected scaffold entry %q: %v", path, err)
		}
	}
	if file, err := repo.ReadFile(repoDir, "alpha/docker-compose.yaml"); err != nil || file.Content != "keep\n" {
		t.Fatalf("existing compose file changed: %+v, %v", file, err)
	}
	if clean, err := repo.IsCleanWorkingTree(repoDir); err != nil || !clean || mustCurrentRevision(t, repoDir) != base {
		t.Fatalf("failed creation changed the index, worktree, or HEAD: clean=%t, %v", clean, err)
	}
	created, err := client.CreateRepoServiceFolder(ctx, &controllerv1.CreateRepoServiceFolderRequest{Path: "beta", BaseRevision: base})
	if err != nil || created.GetCommitId() != mustCurrentRevision(t, repoDir) {
		t.Fatalf("create beta scaffold: %+v, %v", created, err)
	}
	cmd := exec.Command("git", "-C", repoDir, "rev-parse", "HEAD^")
	if output, err := cmd.Output(); err != nil || strings.TrimSpace(string(output)) != base {
		t.Fatalf("scaffold did not create exactly one commit: %q, %v", output, err)
	}
	for _, path := range []string{"beta/docker-compose.yaml", "beta/composia-meta.yaml"} {
		if content, err := repo.ReadFileAtRevision(repoDir, created.GetCommitId(), path); err != nil || content != "" {
			t.Fatalf("expected %q as an empty file in the same commit: %q, %v", path, content, err)
		}
	}
}
