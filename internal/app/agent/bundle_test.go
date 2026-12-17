package agent

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
)

func TestDownloadServiceBundleExtractsIntoRepoDir(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	cfg := &config.AgentConfig{RepoDir: filepath.Join(rootDir, "repo"), StateDir: filepath.Join(rootDir, "state")}
	if err := os.MkdirAll(cfg.RepoDir, 0o750); err != nil {
		t.Fatalf("create repo dir: %v", err)
	}
	if err := os.MkdirAll(cfg.StateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}

	bundle := buildBundleArchive(t, map[string]string{"demo/composia-meta.yaml": "name: demo\n"})
	mux := http.NewServeMux()
	rpcServer := connect.NewServer(rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != "main-token" { //nolint:goconst
			return "", errString("unexpected token")
		}
		return "main", nil //nolint:goconst
	}))
	agentv1connect.RegisterBundleServiceHandler(rpcServer, bundleTestServer{bundle: bundle})
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := agentv1connect.NewBundleServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor("main-token")))
	result, err := downloadServiceBundle(context.Background(), client, cfg, "task-1", "", func() error { return nil })
	if err != nil {
		t.Fatalf("download service bundle: %v", err)
	}
	if result.RelativeRoot != "demo" || result.RootPath != filepath.Join(cfg.RepoDir, "demo") {
		t.Fatalf("unexpected bundle result: %+v", result)
	}

	content, err := os.ReadFile(filepath.Join(cfg.RepoDir, "demo", "composia-meta.yaml"))
	if err != nil {
		t.Fatalf("read extracted file: %v", err)
	}
	if string(content) != "name: demo\n" {
		t.Fatalf("unexpected extracted content %q", string(content))
	}
}

func TestDownloadServiceBundleReplacesExistingDirectoryAtomically(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	cfg := &config.AgentConfig{RepoDir: filepath.Join(rootDir, "repo"), StateDir: filepath.Join(rootDir, "state")}
	if err := os.MkdirAll(filepath.Join(cfg.RepoDir, "demo"), 0o750); err != nil {
		t.Fatalf("create repo dir: %v", err)
	}
	if err := os.MkdirAll(cfg.StateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cfg.RepoDir, "demo", "composia-meta.yaml"), []byte("name: old\n"), 0o600); err != nil {
		t.Fatalf("write old file: %v", err)
	}

	bundle := buildBundleArchive(t, map[string]string{"demo/composia-meta.yaml": "name: new\n", "demo/docker-compose.yaml": "services: {}\n"})
	mux := http.NewServeMux()
	rpcServer := connect.NewServer(rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != "main-token" {
			return "", errString("unexpected token")
		}
		return "main", nil
	}))
	agentv1connect.RegisterBundleServiceHandler(rpcServer, bundleTestServer{bundle: bundle})
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := agentv1connect.NewBundleServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor("main-token")))
	if _, err := downloadServiceBundle(t.Context(), client, cfg, "task-1", "", func() error { return errors.New("fence rejected") }); err == nil {
		t.Fatal("installed without a durable fence")
	}
	if old := readAgentTestFile(t, filepath.Join(cfg.RepoDir, "demo", "composia-meta.yaml")); old != "name: old\n" {
		t.Fatal("changed files before authorization")
	}
	if _, err := downloadServiceBundle(context.Background(), client, cfg, "task-1", "", func() error { return nil }); err != nil {
		t.Fatalf("download service bundle: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(cfg.RepoDir, "demo", "composia-meta.yaml"))
	if err != nil {
		t.Fatalf("read replaced file: %v", err)
	}
	if string(content) != "name: new\n" {
		t.Fatalf("unexpected replaced content %q", string(content))
	}
}

func TestDownloadServiceBundlePreservesExistingDirectoryOnInvalidArchive(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	cfg := &config.AgentConfig{RepoDir: filepath.Join(rootDir, "repo"), StateDir: filepath.Join(rootDir, "state")}
	if err := os.MkdirAll(filepath.Join(cfg.RepoDir, "demo"), 0o750); err != nil {
		t.Fatalf("create repo dir: %v", err)
	}
	if err := os.MkdirAll(cfg.StateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cfg.RepoDir, "demo", "composia-meta.yaml"), []byte("name: old\n"), 0o600); err != nil {
		t.Fatalf("write old file: %v", err)
	}

	invalidBundle := buildBundleArchive(t, map[string]string{"other/composia-meta.yaml": "name: other\n"})
	mux := http.NewServeMux()
	rpcServer := connect.NewServer(rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != "main-token" {
			return "", errString("unexpected token")
		}
		return "main", nil
	}))
	agentv1connect.RegisterBundleServiceHandler(rpcServer, bundleTestServer{bundle: invalidBundle})
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := agentv1connect.NewBundleServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor("main-token")))
	if _, err := downloadServiceBundle(context.Background(), client, cfg, "task-1", "", func() error { return nil }); err == nil {
		t.Fatalf("expected invalid bundle download to fail")
	}
	content, err := os.ReadFile(filepath.Join(cfg.RepoDir, "demo", "composia-meta.yaml"))
	if err != nil {
		t.Fatalf("read preserved file: %v", err)
	}
	if string(content) != "name: old\n" {
		t.Fatalf("expected old content to remain, got %q", string(content))
	}
}

func TestDownloadServiceBundleIgnoresPAXHeaders(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	cfg := &config.AgentConfig{RepoDir: filepath.Join(rootDir, "repo"), StateDir: filepath.Join(rootDir, "state")}
	if err := os.MkdirAll(cfg.RepoDir, 0o750); err != nil {
		t.Fatalf("create repo dir: %v", err)
	}
	if err := os.MkdirAll(cfg.StateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}

	bundle := buildBundleArchiveWithPAXHeader(t, map[string]string{"demo/composia-meta.yaml": "name: demo\n"})
	mux := http.NewServeMux()
	rpcServer := connect.NewServer(rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != "main-token" {
			return "", errString("unexpected token")
		}
		return "main", nil
	}))
	agentv1connect.RegisterBundleServiceHandler(rpcServer, bundleTestServer{bundle: bundle})
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := agentv1connect.NewBundleServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor("main-token")))
	result, err := downloadServiceBundle(context.Background(), client, cfg, "task-1", "", func() error { return nil })
	if err != nil {
		t.Fatalf("download service bundle with PAX header: %v", err)
	}
	if result.RootPath != filepath.Join(cfg.RepoDir, "demo") {
		t.Fatalf("unexpected bundle result: %+v", result)
	}
}

func TestExtractTarStreamRejectsSymlink(t *testing.T) {
	t.Parallel()

	archive := buildTarArchiveWithHeaders(t, []*tar.Header{
		{Name: "demo/link", Typeflag: tar.TypeSymlink, Linkname: "../outside", Mode: 0o777},
	})
	if err := extractTarStream(bytes.NewReader(archive), t.TempDir()); err == nil {
		t.Fatalf("expected symlink tar entry to fail")
	}
}

func TestExtractTarStreamRejectsHardlink(t *testing.T) {
	t.Parallel()

	archive := buildTarArchiveWithHeaders(t, []*tar.Header{
		{Name: "demo/file", Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len("content"))},
		{Name: "demo/hardlink", Typeflag: tar.TypeLink, Linkname: "demo/file", Mode: 0o644},
	})
	if err := extractTarStream(bytes.NewReader(archive), t.TempDir()); err == nil {
		t.Fatalf("expected hardlink tar entry to fail")
	}
}

func TestDownloadServiceBundleSendsServiceDirOverride(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	cfg := &config.AgentConfig{RepoDir: filepath.Join(rootDir, "repo"), StateDir: filepath.Join(rootDir, "state")}
	if err := os.MkdirAll(cfg.RepoDir, 0o750); err != nil {
		t.Fatalf("create repo dir: %v", err)
	}
	if err := os.MkdirAll(cfg.StateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}

	bundle := buildBundleArchive(t, map[string]string{"bravo/composia-meta.yaml": "name: bravo\n"})
	mux := http.NewServeMux()
	rpcServer := connect.NewServer(rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != "main-token" {
			return "", errString("unexpected token")
		}
		return "main", nil
	}))
	agentv1connect.RegisterBundleServiceHandler(rpcServer, bundleTestServer{bundle: bundle, expectedServiceDir: "bravo", responseServiceName: "bravo", responseRelativeRoot: "bravo"})
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := agentv1connect.NewBundleServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor("main-token")))
	result, err := downloadServiceBundle(context.Background(), client, cfg, "task-1", "bravo", func() error { return nil })
	if err != nil {
		t.Fatalf("download overridden service bundle: %v", err)
	}
	if result.RelativeRoot != "bravo" || result.RootPath != filepath.Join(cfg.RepoDir, "bravo") {
		t.Fatalf("unexpected overridden bundle result: %+v", result)
	}
}

func TestDownloadServiceBundleRejectsEscapingRelativeRoot(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	cfg := &config.AgentConfig{RepoDir: filepath.Join(rootDir, "repo"), StateDir: filepath.Join(rootDir, "state")}
	if err := os.MkdirAll(cfg.RepoDir, 0o750); err != nil {
		t.Fatalf("create repo dir: %v", err)
	}
	if err := os.MkdirAll(cfg.StateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}

	bundle := buildBundleArchive(t, map[string]string{"outside/composia-meta.yaml": "name: outside\n"})
	mux := http.NewServeMux()
	rpcServer := connect.NewServer(rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != "main-token" {
			return "", errString("unexpected token")
		}
		return "main", nil
	}))
	agentv1connect.RegisterBundleServiceHandler(rpcServer, bundleTestServer{bundle: bundle, responseRelativeRoot: "../outside"})
	connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	client := agentv1connect.NewBundleServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor("main-token")))
	if _, err := downloadServiceBundle(context.Background(), client, cfg, "task-1", "", func() error { return nil }); err == nil || !strings.Contains(err.Error(), "escapes repo root") {
		t.Fatalf("expected escaping relative_root error, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(rootDir, "outside")); !os.IsNotExist(err) {
		t.Fatalf("expected outside path to stay absent, got stat err=%v", err)
	}
}

func TestLocalServiceRootRejectsEscapingServiceDir(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	if err := os.MkdirAll(repoDir, 0o750); err != nil {
		t.Fatalf("create repo dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(rootDir, "outside"), 0o750); err != nil {
		t.Fatalf("create outside dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(rootDir, "outside", "composia-meta.yaml"), []byte("name: outside\n"), 0o600); err != nil {
		t.Fatalf("write outside meta: %v", err)
	}

	if _, err := localServiceRoot(repoDir, "outside", "../outside"); err == nil || !strings.Contains(err.Error(), "escapes repo root") {
		t.Fatalf("expected escaping service_dir error, got %v", err)
	}
}

func buildTarArchiveWithHeaders(t *testing.T, headers []*tar.Header) []byte {
	t.Helper()
	buffer := bytes.Buffer{}
	tarWriter := tar.NewWriter(&buffer)
	for _, header := range headers {
		if err := tarWriter.WriteHeader(header); err != nil {
			t.Fatalf("write tar header: %v", err)
		}
		if header.Typeflag == tar.TypeReg && header.Size > 0 {
			if _, err := tarWriter.Write(bytes.Repeat([]byte("x"), int(header.Size))); err != nil {
				t.Fatalf("write tar content: %v", err)
			}
		}
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatalf("close tar writer: %v", err)
	}
	return buffer.Bytes()
}

type bundleTestServer struct {
	agentv1connect.UnimplementedBundleServiceHandler
	bundle               []byte
	bundlesByServiceDir  map[string]bundleTestResponse
	runtime              *agentv1.GetServiceTaskRuntimeResponse
	expectedTaskID       string
	expectedServiceDir   string
	responseServiceName  string
	responseRelativeRoot string
}

type bundleTestResponse struct {
	bundle       []byte
	serviceName  string
	relativeRoot string
}

func (server bundleTestServer) testArchive(serviceDir string) []byte {
	if len(server.bundlesByServiceDir) == 0 {
		return server.bundle
	}
	if result, ok := server.bundlesByServiceDir[serviceDir]; ok {
		return result.bundle
	}
	return server.bundlesByServiceDir[""].bundle
}

func bundleTestEntries(data []byte) (map[string]string, error) {
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer func() { _ = reader.Close() }()
	entries := map[string]string{}
	archive := tar.NewReader(reader)
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return entries, nil
		}
		if err != nil {
			return nil, err
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		content, err := io.ReadAll(archive)
		if err != nil {
			return nil, err
		}
		entries[header.Name] = string(content)
	}
}

func seedLocalBundle(t *testing.T, repoDir string, data []byte) {
	t.Helper()
	entries, err := bundleTestEntries(data)
	if err != nil {
		t.Fatal(err)
	}
	for path, content := range entries {
		writeAgentTestFile(t, filepath.Join(repoDir, path), content)
	}
}

func (server bundleTestServer) GetServiceManifest(_ context.Context, req *agentv1.GetServiceManifestRequest) (*agentv1.GetServiceManifestResponse, error) {
	entries, err := bundleTestEntries(server.testArchive(req.GetServiceDir()))
	if err != nil {
		return nil, err
	}
	response := &agentv1.GetServiceManifestResponse{RepoRevision: "deadbeef", RelativeRoot: req.GetServiceDir()}
	for path, content := range entries {
		name := strings.TrimPrefix(path, req.GetServiceDir()+"/")
		response.Files = append(response.Files, testManifestFile(name, content, 0o600))
	}
	return response, nil
}

func (server bundleTestServer) GetServiceTaskRuntime(context.Context, *agentv1.GetServiceTaskRuntimeRequest) (*agentv1.GetServiceTaskRuntimeResponse, error) {
	if server.runtime == nil {
		return nil, errString("missing runtime fixture")
	}
	return server.runtime, nil
}

func backupTestRuntime(profile string, item *agentv1.BackupRuntimeItem) *agentv1.GetServiceTaskRuntimeResponse {
	item.Provider = "rustic"
	return &agentv1.GetServiceTaskRuntimeResponse{
		RepoRevision: "deadbeef", ServiceDir: "demo",
		Runtime: &agentv1.GetServiceTaskRuntimeResponse_Backup{Backup: &agentv1.BackupRuntime{
			Rustic: &agentv1.RusticRuntime{ServiceName: "backup", ServiceDir: "backup", ComposeService: "rustic", Profile: profile, DataProtectDir: "/data-protect", NodeId: "main"},
			Items:  []*agentv1.BackupRuntimeItem{item},
		}},
	}
}

func restoreTestRuntime(serviceDir, rusticDir string) *agentv1.GetServiceTaskRuntimeResponse {
	return &agentv1.GetServiceTaskRuntimeResponse{
		RepoRevision: "deadbeef", ServiceDir: serviceDir,
		Runtime: &agentv1.GetServiceTaskRuntimeResponse_Restore{Restore: &agentv1.RestoreRuntime{
			Plan:   &agentv1.RestoreRuntimePlan{Mode: agentv1.RestoreMode_RESTORE_MODE_DATA_ONLY, Action: agentv1.RestoreAction_RESTORE_ACTION_APPLY, SourceNodeId: "main", PreviousRevision: "deadbeef", Includes: []string{"./config"}},
			Rustic: &agentv1.RusticRuntime{ServiceName: rusticDir, ServiceDir: rusticDir, ComposeService: "rustic", NodeId: "main"},
			Items:  []*agentv1.RestoreRuntimeItem{{Name: "config", Strategy: "files.copy", Include: []string{"./config"}, ArtifactRef: "fa123456"}},
		}},
	}
}

func (server bundleTestServer) GetServiceBundle(_ context.Context, req *agentv1.GetServiceBundleRequest, stream agentv1connect.BundleServiceGetServiceBundleServerStream) error {
	expectedTaskID := server.expectedTaskID
	if expectedTaskID == "" {
		expectedTaskID = "task-1"
	}
	if req.GetAttemptId() != expectedTaskID {
		return errString("unexpected task id")
	}
	if server.expectedServiceDir != "" && req.GetServiceDir() != server.expectedServiceDir {
		return errString("unexpected service dir")
	}
	bundle := server.bundle
	serviceName := server.responseServiceName
	relativeRoot := server.responseRelativeRoot
	if len(server.bundlesByServiceDir) > 0 {
		response, ok := server.bundlesByServiceDir[req.GetServiceDir()]
		if !ok {
			return errString("unexpected service dir")
		}
		bundle = response.bundle
		serviceName = response.serviceName
		relativeRoot = response.relativeRoot
	}
	if serviceName == "" {
		serviceName = "demo"
	}
	if relativeRoot == "" {
		relativeRoot = "demo"
	}
	firstChunk := &agentv1.GetServiceBundleResponse{ServiceName: serviceName, RepoRevision: "deadbeef", RelativeRoot: relativeRoot, Data: bundle[:len(bundle)/2]}
	secondChunk := &agentv1.GetServiceBundleResponse{Data: bundle[len(bundle)/2:]}
	if err := stream.Send(firstChunk); err != nil {
		return err
	}
	return stream.Send(secondChunk)
}

func buildBundleArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	buffer := bytes.Buffer{}
	gzipWriter := gzip.NewWriter(&buffer)
	tarWriter := tar.NewWriter(gzipWriter)
	for name, content := range files {
		body := []byte(content)
		header := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))}
		if err := tarWriter.WriteHeader(header); err != nil {
			t.Fatalf("write tar header: %v", err)
		}
		if _, err := tarWriter.Write(body); err != nil {
			t.Fatalf("write tar content: %v", err)
		}
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatalf("close tar writer: %v", err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatalf("close gzip writer: %v", err)
	}
	return buffer.Bytes()
}

func buildBundleArchiveWithPAXHeader(t *testing.T, files map[string]string) []byte {
	t.Helper()
	buffer := bytes.Buffer{}
	gzipWriter := gzip.NewWriter(&buffer)
	tarWriter := tar.NewWriter(gzipWriter)
	paxHeader := &tar.Header{Typeflag: tar.TypeXGlobalHeader, PAXRecords: map[string]string{"comment": "bundle metadata"}}
	if err := tarWriter.WriteHeader(paxHeader); err != nil {
		t.Fatalf("write pax tar header: %v", err)
	}
	for name, content := range files {
		body := []byte(content)
		header := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))}
		if err := tarWriter.WriteHeader(header); err != nil {
			t.Fatalf("write tar header: %v", err)
		}
		if _, err := tarWriter.Write(body); err != nil {
			t.Fatalf("write tar content: %v", err)
		}
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatalf("close tar writer: %v", err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatalf("close gzip writer: %v", err)
	}
	return buffer.Bytes()
}

func TestRunComposeUpUsesProjectNameAndServiceDir(t *testing.T) {
	rootDir := t.TempDir()
	binDir := filepath.Join(rootDir, "bin")
	serviceDir := filepath.Join(rootDir, "service")
	argsFile := filepath.Join(rootDir, "args.txt")
	pwdFile := filepath.Join(rootDir, "pwd.txt")
	if err := os.MkdirAll(binDir, 0o750); err != nil {
		t.Fatalf("create bin dir: %v", err)
	}
	if err := os.MkdirAll(serviceDir, 0o750); err != nil {
		t.Fatalf("create service dir: %v", err)
	}
	dockerPath := filepath.Join(binDir, "docker")
	script := "#!/bin/sh\npwd > \"$TEST_PWD_FILE\"\nprintf '%s ' \"$@\" > \"$TEST_ARGS_FILE\"\n" //nolint:goconst
	if err := os.WriteFile(dockerPath, []byte(script), 0o755); err != nil {                      //nolint:gosec
		t.Fatalf("write fake docker script: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_ARGS_FILE", argsFile)
	t.Setenv("TEST_PWD_FILE", pwdFile)

	compose := composeCommandConfig{ProjectName: "demo-project"}
	if err := runComposeUp(context.Background(), serviceDir, compose, func(string) error { return nil }); err != nil {
		t.Fatalf("run compose up: %v", err)
	}

	argsContent, err := os.ReadFile(argsFile) //nolint:gosec
	if err != nil {
		t.Fatalf("read args file: %v", err)
	}
	if string(argsContent) != "compose --project-name demo-project up -d " {
		t.Fatalf("unexpected docker args %q", string(argsContent))
	}
	pwdContent, err := os.ReadFile(pwdFile) //nolint:gosec
	if err != nil {
		t.Fatalf("read pwd file: %v", err)
	}
	if string(bytes.TrimSpace(pwdContent)) != serviceDir {
		t.Fatalf("expected docker cwd %q, got %q", serviceDir, string(bytes.TrimSpace(pwdContent)))
	}
}

func TestRunComposeDownUsesProjectNameAndServiceDir(t *testing.T) {
	rootDir := t.TempDir()
	binDir := filepath.Join(rootDir, "bin")
	serviceDir := filepath.Join(rootDir, "service")
	argsFile := filepath.Join(rootDir, "args.txt")
	pwdFile := filepath.Join(rootDir, "pwd.txt")
	if err := os.MkdirAll(binDir, 0o750); err != nil {
		t.Fatalf("create bin dir: %v", err)
	}
	if err := os.MkdirAll(serviceDir, 0o750); err != nil {
		t.Fatalf("create service dir: %v", err)
	}
	dockerPath := filepath.Join(binDir, "docker")
	script := "#!/bin/sh\npwd > \"$TEST_PWD_FILE\"\nprintf '%s ' \"$@\" > \"$TEST_ARGS_FILE\"\n"
	if err := os.WriteFile(dockerPath, []byte(script), 0o755); err != nil { //nolint:gosec
		t.Fatalf("write fake docker script: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_ARGS_FILE", argsFile)
	t.Setenv("TEST_PWD_FILE", pwdFile)

	compose := composeCommandConfig{ProjectName: "demo-project"}
	if err := runComposeDown(context.Background(), serviceDir, compose, func(string) error { return nil }); err != nil {
		t.Fatalf("run compose down: %v", err)
	}

	argsContent, err := os.ReadFile(argsFile) //nolint:gosec
	if err != nil {
		t.Fatalf("read args file: %v", err)
	}
	if string(argsContent) != "compose --project-name demo-project down " {
		t.Fatalf("unexpected docker args %q", string(argsContent))
	}
	pwdContent, err := os.ReadFile(pwdFile) //nolint:gosec
	if err != nil {
		t.Fatalf("read pwd file: %v", err)
	}
	if string(bytes.TrimSpace(pwdContent)) != serviceDir {
		t.Fatalf("expected docker cwd %q, got %q", serviceDir, string(bytes.TrimSpace(pwdContent)))
	}
}

func TestRunComposePullUsesProjectNameAndServiceDir(t *testing.T) {
	rootDir := t.TempDir()
	binDir := filepath.Join(rootDir, "bin")
	serviceDir := filepath.Join(rootDir, "service")
	argsFile := filepath.Join(rootDir, "args.txt")
	envFile := filepath.Join(rootDir, "env.txt")
	pwdFile := filepath.Join(rootDir, "pwd.txt")
	if err := os.MkdirAll(binDir, 0o750); err != nil {
		t.Fatalf("create bin dir: %v", err)
	}
	if err := os.MkdirAll(serviceDir, 0o750); err != nil {
		t.Fatalf("create service dir: %v", err)
	}
	dockerPath := filepath.Join(binDir, "docker")
	script := "#!/bin/sh\npwd > \"$TEST_PWD_FILE\"\nprintf '%s ' \"$@\" > \"$TEST_ARGS_FILE\"\nprintf 'TERM=%s\\nCLICOLOR_FORCE=%s\\nFORCE_COLOR=%s\\nCOMPOSE_ANSI=%s\\nCOMPOSE_STATUS_STDOUT=%s\\nCOMPOSE_PROGRESS=%s\\n' \"$TERM\" \"$CLICOLOR_FORCE\" \"$FORCE_COLOR\" \"$COMPOSE_ANSI\" \"$COMPOSE_STATUS_STDOUT\" \"$COMPOSE_PROGRESS\" > \"$TEST_ENV_FILE\"\n"
	if err := os.WriteFile(dockerPath, []byte(script), 0o755); err != nil { //nolint:gosec
		t.Fatalf("write fake docker script: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_ARGS_FILE", argsFile)
	t.Setenv("TEST_ENV_FILE", envFile)
	t.Setenv("TEST_PWD_FILE", pwdFile)

	compose := composeCommandConfig{ProjectName: "demo-project"}
	if err := runComposePull(context.Background(), serviceDir, compose, func(string) error { return nil }); err != nil {
		t.Fatalf("run compose pull: %v", err)
	}

	argsContent, err := os.ReadFile(argsFile) //nolint:gosec
	if err != nil {
		t.Fatalf("read args file: %v", err)
	}
	if string(argsContent) != "compose --project-name demo-project pull " {
		t.Fatalf("unexpected docker args %q", string(argsContent))
	}
	pwdContent, err := os.ReadFile(pwdFile) //nolint:gosec
	if err != nil {
		t.Fatalf("read pwd file: %v", err)
	}
	if string(bytes.TrimSpace(pwdContent)) != serviceDir {
		t.Fatalf("expected docker cwd %q, got %q", serviceDir, string(bytes.TrimSpace(pwdContent)))
	}
	envContent, err := os.ReadFile(envFile) //nolint:gosec
	if err != nil {
		t.Fatalf("read env file: %v", err)
	}
	for _, expected := range []string{
		"TERM=xterm-256color",
		"CLICOLOR_FORCE=1",
		"FORCE_COLOR=1",
		"COMPOSE_ANSI=always",
		"COMPOSE_STATUS_STDOUT=1",
		"COMPOSE_PROGRESS=tty",
	} {
		if !strings.Contains(string(envContent), expected) {
			t.Fatalf("expected %q in env, got %q", expected, string(envContent))
		}
	}
}

func TestRunComposeUpStreamsLogsBeforeCommandExit(t *testing.T) {
	rootDir := t.TempDir()
	binDir := filepath.Join(rootDir, "bin")
	serviceDir := filepath.Join(rootDir, "service")
	if err := os.MkdirAll(binDir, 0o750); err != nil {
		t.Fatalf("create bin dir: %v", err)
	}
	if err := os.MkdirAll(serviceDir, 0o750); err != nil {
		t.Fatalf("create service dir: %v", err)
	}

	dockerPath := filepath.Join(binDir, "docker")
	script := "#!/bin/sh\n[ -t 1 ] || exit 42\n[ \"$(stty size)\" = \"40 160\" ] || exit 43\nprintf 'starting compose up\\r'\nsleep 0.3\nprintf 'compose up finished\\n' >&2\n"
	if err := os.WriteFile(dockerPath, []byte(script), 0o755); err != nil { //nolint:gosec
		t.Fatalf("write fake docker script: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	logsCh := make(chan string, 8)
	errCh := make(chan error, 1)
	go func() {
		errCh <- runComposeUp(context.Background(), serviceDir, composeCommandConfig{ProjectName: "demo-project"}, func(output string) error {
			logsCh <- output
			return nil
		})
	}()

	select {
	case output := <-logsCh:
		if !strings.Contains(output, "starting compose up") {
			t.Fatalf("expected first streamed chunk, got %q", output)
		}
		if !strings.Contains(output, "\r") {
			t.Fatalf("expected raw carriage return from PTY, got %q", output)
		}
	case err := <-errCh:
		t.Fatalf("run compose up finished before streaming logs: %v", err)
	case <-time.After(time.Second):
		t.Fatal("expected task logs before command exit")
	}

	if err := <-errCh; err != nil {
		t.Fatalf("run compose up: %v", err)
	}
}

func TestLoadComposeCommandConfigNormalizesFallbackServiceName(t *testing.T) {
	rootDir := t.TempDir()
	serviceDir := filepath.Join(rootDir, "service")
	if err := os.MkdirAll(serviceDir, 0o750); err != nil {
		t.Fatalf("create service dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(serviceDir, "composia-meta.yaml"), []byte("name: Renovate\nnodes:\n  - main\n"), 0o600); err != nil {
		t.Fatalf("write service meta: %v", err)
	}

	compose, meta, err := loadComposeCommandConfig(serviceDir)
	if err != nil {
		t.Fatalf("load compose command config: %v", err)
	}
	if compose.ProjectName != "renovate" {
		t.Fatalf("expected normalized project name, got %q", compose.ProjectName)
	}
	if meta.Name != "Renovate" {
		t.Fatalf("expected loaded meta name Renovate, got %q", meta.Name)
	}
	if len(compose.Files) != 0 {
		t.Fatalf("expected no compose files, got %+v", compose.Files)
	}
}

func TestLoadComposeCommandConfigLoadsComposeFiles(t *testing.T) {
	rootDir := t.TempDir()
	serviceDir := filepath.Join(rootDir, "service")
	if err := os.MkdirAll(serviceDir, 0o750); err != nil {
		t.Fatalf("create service dir: %v", err)
	}
	meta := "name: demo\nproject_name: demo-stack\ncompose_files:\n  - compose.yaml.enc\n  - compose.prod.yaml\nnodes:\n  - main\n"
	if err := os.WriteFile(filepath.Join(serviceDir, "composia-meta.yaml"), []byte(meta), 0o600); err != nil {
		t.Fatalf("write service meta: %v", err)
	}

	compose, _, err := loadComposeCommandConfig(serviceDir)
	if err != nil {
		t.Fatalf("load compose command config: %v", err)
	}
	if compose.ProjectName != "demo-stack" {
		t.Fatalf("expected configured project name, got %q", compose.ProjectName)
	}
	if got := strings.Join(compose.Files, ","); got != "compose.yaml,compose.prod.yaml" {
		t.Fatalf("unexpected compose files %q", got)
	}
}

type errString string //nolint:errname

func (value errString) Error() string {
	return string(value)
}
