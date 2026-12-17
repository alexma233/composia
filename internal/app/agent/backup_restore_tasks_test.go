package agent

import (
	"context"
	"errors"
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
	backupcfg "forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
)

const (
	agentTestMainNodeID = "main"
	agentTestMainToken  = "main-token"
)

func TestLoadRestoreRuntimeConfig(t *testing.T) {
	t.Parallel()

	runtime := restoreTestRuntime("demo", "infra/rustic").GetRestore()
	runtime.Plan.Progress = &agentv1.RestoreProgress{Sequence: 4, Phase: "switched", WasRunning: true, Targets: map[string]string{"./config": "switched"}, RollbackRefs: map[string]string{"db": "abc123"}, ExistingVolumes: []string{"db"}}
	cfg, err := parseRestoreRuntimeConfig(runtime)
	if err != nil {
		t.Fatalf("loadRestoreRuntimeConfig returned error: %v", err)
	}
	if cfg.Rustic.ServiceDir != "infra/rustic" || len(cfg.Items) != 1 || cfg.Items[0].ArtifactRef != "fa123456" || cfg.Plan.Mode != backupcfg.ModeDataOnly || cfg.Plan.Action != backupcfg.ActionApply {
		t.Fatalf("unexpected restore config: %+v", cfg)
	}
	if p := cfg.Plan.Progress; p.Sequence != 4 || p.Phase != "switched" || !p.WasRunning || p.Targets["./config"] != "switched" || p.RollbackRefs["db"] != "abc123" || len(p.ExistingVolumes) != 1 || p.ExistingVolumes[0] != "db" {
		t.Fatalf("lost restore checkpoint: %+v", p)
	}
}

func TestRuntimeKindAndMigrationGuard(t *testing.T) {
	t.Parallel()
	payload := backupTestRuntime("", &agentv1.BackupRuntimeItem{Name: "data", Strategy: backupStrategyFilesCopyAfterStop})
	payload.GetBackup().RestartBlocked = true
	cfg, err := parseBackupRuntimeConfig(payload.GetBackup())
	if err != nil || !cfg.Items[0].RestartBlocked {
		t.Fatalf("missing migration restart guard: %+v, %v", cfg, err)
	}
	if _, err := parseRestoreRuntimeConfig(payload.GetRestore()); err == nil {
		t.Fatal("backup runtime accepted for restore")
	}
	restore := restoreTestRuntime("demo", "backup")
	if _, err := parseBackupRuntimeConfig(restore.GetBackup()); err == nil {
		t.Fatal("restore runtime accepted for backup")
	}
	restore.GetRestore().Plan.Action = 999
	if _, err := parseRestoreRuntimeConfig(restore.GetRestore()); err == nil {
		t.Fatal("unknown restore action accepted")
	}
}

func TestColdRuntimeItemsPreserveProjectState(t *testing.T) {
	const operation = "backup"
	for _, tc := range []struct {
		name    string
		running bool
		failure string
		items   int
		state   string
	}{
		{name: "stopped", items: 1},
		{name: "stopped_multiple", items: 2},
		{name: "stopped_failure", failure: "rustic", items: 1},
		{name: "running", running: true, items: 1},
		{name: "running_multiple", running: true, items: 2},
		{name: "running_failure", running: true, failure: "rustic", items: 1},
		{name: "paused", running: true, state: "paused", items: 1},
		{name: "restarting", running: true, state: "restarting", items: 1},
		{name: "inspection_failure", running: true, failure: "inspect", items: 1},
	} {
		t.Run(operation+"/"+tc.name, func(t *testing.T) {
			logFile := installFakeDockerScript(t, `#!/bin/sh
printf '%s\n' "$*" >> "$TEST_DOCKER_LOG_FILE"
case "$*" in
  *' ps --all --status running --status paused --status restarting -q')
    [ "$TEST_FAILURE" = inspect ] && exit 1
    case "$(cat "$TEST_STATE_FILE")" in running|paused|restarting) printf 'container-id\n' ;; esac
    ;;
  *' down') printf stopped > "$TEST_STATE_FILE" ;;
  *' up -d') printf running > "$TEST_STATE_FILE" ;;
  *' rustic backup '*|*' rustic restore '*)
    [ "$(cat "$TEST_STATE_FILE")" = stopped ] || exit 2
    [ "$TEST_FAILURE" = rustic ] && exit 1
    printf 'snapshot aaa999 saved\n'
    ;;
  *) exit 3 ;;
esac
exit 0
`)
			root := t.TempDir()
			stateFile := filepath.Join(root, "runtime-state")
			initialState := "stopped"
			if tc.running {
				initialState = "running"
			}
			finalState := initialState
			if tc.state != "" {
				initialState = tc.state
			}
			writeAgentTestFile(t, stateFile, initialState)
			t.Setenv("TEST_STATE_FILE", stateFile)
			t.Setenv("TEST_FAILURE", tc.failure)
			serviceRoot, rusticRoot := filepath.Join(root, "different-folder"), filepath.Join(root, "rustic")
			writeAgentTestFile(t, filepath.Join(serviceRoot, "composia-meta.yaml"), "name: app\ncompose_files:\n  - compose.yaml\nnodes:\n  - main\n")
			writeAgentTestFile(t, filepath.Join(rusticRoot, "composia-meta.yaml"), "name: rustic\nproject_name: rustic\ncompose_files:\n  - compose.yaml\nnodes:\n  - main\n")
			target := filepath.Join(serviceRoot, "data.txt")
			writeAgentTestFile(t, target, "original data")
			cfg := &config.AgentConfig{StateDir: filepath.Join(root, "state")}
			rustic := &backupcfg.RusticConfig{ServiceName: "rustic", ComposeService: "rustic", NodeID: "main"}
			var wantCommands []string
			for i, name := range []string{"first", "second"}[:tc.items] {
				_, _, _, err := backupRuntimeItem(context.Background(), cfg, serviceRoot, rusticRoot, "task", backupcfg.RuntimeItem{Name: name, Strategy: backupStrategyFilesCopyAfterStop, Include: []string{"./data.txt"}}, rustic, nil)
				if tc.failure == "" && err != nil || tc.failure != "" && err == nil {
					t.Fatalf("item %d: unexpected error: %v", i, err)
				}
				if tc.failure == "inspect" && !strings.Contains(err.Error(), "inspect compose project running state") {
					t.Fatalf("unexpected inspection error: %v", err)
				}
				wantCommands = append(wantCommands, "inspect")
				if tc.failure != "inspect" {
					if tc.running {
						wantCommands = append(wantCommands, "down")
					}
					wantCommands = append(wantCommands, operation)
					if tc.running {
						wantCommands = append(wantCommands, "up")
					}
				}
			}
			var commands []string
			for _, line := range strings.Split(strings.TrimSpace(readAgentTestFile(t, logFile)), "\n") {
				switch {
				case line == "compose --project-name app -f compose.yaml ps --all --status running --status paused --status restarting -q":
					commands = append(commands, "inspect")
				case line == "compose --project-name app -f compose.yaml down":
					commands = append(commands, "down")
				case line == "compose --project-name app -f compose.yaml up -d":
					commands = append(commands, "up")
				case strings.HasPrefix(line, "compose --project-name rustic -f compose.yaml run --rm -v ") && strings.Contains(line, " rustic "+operation+" "):
					commands = append(commands, operation)
				default:
					t.Fatalf("unexpected Docker command: %s", line)
				}
			}
			if strings.Join(commands, ",") != strings.Join(wantCommands, ",") {
				t.Fatalf("commands = %v, want %v", commands, wantCommands)
			}
			if got := readAgentTestFile(t, stateFile); got != finalState {
				t.Fatalf("final state = %q, want %q", got, finalState)
			}
			if tc.failure == "inspect" && readAgentTestFile(t, target) != "original data" {
				t.Fatal("inspection failure mutated service data")
			}
		})
	}
}

func TestLoadRestoreRuntimeConfigRejectsMissingItems(t *testing.T) {
	t.Parallel()

	runtime := restoreTestRuntime("demo", "infra/rustic").GetRestore()
	runtime.Items = nil
	_, err := parseRestoreRuntimeConfig(runtime)
	if err == nil || !strings.Contains(err.Error(), "did not include any items") {
		t.Fatalf("expected missing items error, got %v", err)
	}
}

func TestApplyRestoreItemRunsPGImport(t *testing.T) {
	rootDir := t.TempDir()
	serviceRoot := filepath.Join(rootDir, "postgres")
	stagingDir := filepath.Join(rootDir, "stage")
	stdinFile := filepath.Join(rootDir, "stdin.sql")
	logFile := installFakeDockerScript(t, "#!/bin/sh\ncase \"$*\" in *' config --format json') printf '{\"services\":{\"postgres\":{\"environment\":{\"POSTGRES_USER\":\"app\"}}}}' ;; *) printf '%s\n' \"$*\" >> \"$TEST_DOCKER_LOG_FILE\"; cat > \"$TEST_STDIN_FILE\" ;; esac\n")
	t.Setenv("TEST_STDIN_FILE", stdinFile)
	writeAgentTestFile(t, filepath.Join(serviceRoot, "composia-meta.yaml"), "name: postgres\nproject_name: infra-postgres\ncompose_files:\n  - compose.yaml\nnodes:\n  - main\n")
	writeAgentTestFile(t, filepath.Join(stagingDir, "db.sql"), "select 1;\n")

	err := applyRestoreItem(context.Background(), serviceRoot, stagingDir, backupcfg.RestoreItem{Name: "db", Strategy: "database.pgimport", Service: "postgres", User: "restore_user"}, nil)
	if err != nil {
		t.Fatalf("applyRestoreItem returned error: %v", err)
	}
	if got := strings.TrimSpace(readAgentTestFile(t, logFile)); got != "compose --project-name infra-postgres -f compose.yaml exec -T postgres psql -U restore_user" {
		t.Fatalf("docker args = %q", got)
	}
	if got := readAgentTestFile(t, stdinFile); got != "select 1;\n" {
		t.Fatalf("stdin = %q", got)
	}
}

func TestStageBackupItemRunsPGDumpAll(t *testing.T) {
	rootDir := t.TempDir()
	serviceRoot := filepath.Join(rootDir, "postgres")
	stagingDir := filepath.Join(rootDir, "stage")
	logFile := installFakeDockerScript(t, "#!/bin/sh\ncase \"$*\" in *' config --format json') printf '{\"services\":{\"postgres\":{\"environment\":{\"POSTGRES_USER\":\"app\"}}}}' ;; *) printf '%s\n' \"$*\" >> \"$TEST_DOCKER_LOG_FILE\"; printf 'dump sql\n' ;; esac\n")
	writeAgentTestFile(t, filepath.Join(serviceRoot, "composia-meta.yaml"), "name: postgres\nproject_name: infra-postgres\ncompose_files:\n  - compose.yaml\nnodes:\n  - main\n")

	err := stageBackupItem(context.Background(), serviceRoot, stagingDir, backupcfg.RuntimeItem{Name: "db", Strategy: "database.pgdumpall", Service: "postgres"}, nil)
	if err != nil {
		t.Fatalf("stageBackupItem returned error: %v", err)
	}
	if got := strings.TrimSpace(readAgentTestFile(t, logFile)); got != "compose --project-name infra-postgres -f compose.yaml exec -T postgres pg_dumpall -U app" {
		t.Fatalf("docker args = %q", got)
	}
	if got := readAgentTestFile(t, filepath.Join(stagingDir, "db.sql")); got != "dump sql\n" {
		t.Fatalf("dump = %q", got)
	}
}

func TestRuntimeDataIncludeOnlyStripsServicePaths(t *testing.T) {
	kind, path, err := runtimeDataInclude("./config.env.enc")
	if err != nil || kind != repo.DataIncludeKindServicePath || path != "config.env" {
		t.Fatalf("service include = %q/%q/%v", kind, path, err)
	}
	kind, path, err = runtimeDataInclude("config.env.enc")
	if err != nil || kind != repo.DataIncludeKindDockerVolume || path != "config.env.enc" {
		t.Fatalf("volume include = %q/%q/%v", kind, path, err)
	}
}

func TestApplyRestoreItemRejectsUnknownStrategy(t *testing.T) {
	t.Parallel()

	err := applyRestoreItem(context.Background(), t.TempDir(), t.TempDir(), backupcfg.RestoreItem{Name: "db", Strategy: "unknown"}, nil)
	if err == nil || !strings.Contains(err.Error(), "not implemented") {
		t.Fatalf("expected unknown strategy error, got %v", err)
	}
}

type cancelOnRestoreStop struct {
	agentv1connect.AgentReportServiceClient
	cancel context.CancelFunc
}

func (c cancelOnRestoreStop) ReportServiceInstanceStatus(ctx context.Context, req *agentv1.ReportServiceInstanceStatusRequest) (*agentv1.ReportServiceInstanceStatusResponse, error) {
	resp, err := c.AgentReportServiceClient.ReportServiceInstanceStatus(ctx, req)
	if req.RuntimeStatus == "stopped" {
		c.cancel()
	}
	return resp, err
}

func TestExecuteRestoreTaskRestoresFilesCopyItem(t *testing.T) {
	t.Run("success", func(t *testing.T) { testExecuteRestoreTask(t, false) })
	t.Run("shutdown during staging", func(t *testing.T) { testExecuteRestoreTask(t, true) })
}

func testExecuteRestoreTask(t *testing.T, shutdown bool) {
	t.Helper()
	rootDir := t.TempDir()
	cfg := &config.AgentConfig{RepoDir: filepath.Join(rootDir, "repo"), StateDir: filepath.Join(rootDir, "state")}
	if err := os.MkdirAll(cfg.RepoDir, 0o750); err != nil {
		t.Fatalf("create repo dir: %v", err)
	}
	if err := os.MkdirAll(cfg.StateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	logFile := installRestoreDocker(t)
	serviceBundle := buildBundleArchive(t, map[string]string{
		"app/composia-meta.yaml": "name: app\nnodes:\n  - main\n",
	})
	rusticBundle := buildBundleArchive(t, map[string]string{
		"rustic/composia-meta.yaml": "name: rustic\nproject_name: infra-rustic\ncompose_files:\n  - compose.yaml\nnodes:\n  - main\ninfra:\n  rustic:\n    compose_service: rustic\n",
	})

	bundleMux := http.NewServeMux()
	rpcBundleServer := connect.NewServer(rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != agentTestMainToken {
			return "", errors.New("unexpected token")
		}
		return agentTestMainNodeID, nil
	}))
	agentv1connect.RegisterBundleServiceHandler(rpcBundleServer, bundleTestServer{expectedTaskID: "task-restore", runtime: restoreTestRuntime("app", "rustic"), bundlesByServiceDir: map[string]bundleTestResponse{
		"":       {bundle: serviceBundle, serviceName: "app", relativeRoot: "app"},
		"rustic": {bundle: rusticBundle, serviceName: "rustic", relativeRoot: "rustic"},
	}})
	connecthttp.Mount(bundleMux, rpcBundleServer, connecthttp.WithReadMaxBytes(0))
	bundleHTTPServer := httptest.NewServer(bundleMux)
	defer bundleHTTPServer.Close()

	reportServer := &agentExecutionTestReportServer{}
	reportMux := http.NewServeMux()
	rpcReportServer := connect.NewServer(rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != agentTestMainToken {
			return "", errors.New("unexpected token")
		}
		return agentTestMainNodeID, nil
	}))
	agentv1connect.RegisterAgentReportServiceHandler(rpcReportServer, reportServer)
	connecthttp.Mount(reportMux, rpcReportServer, connecthttp.WithReadMaxBytes(0))
	reportHTTPServer := httptest.NewUnstartedServer(reportMux)
	reportHTTPServer.EnableHTTP2 = true
	reportHTTPServer.StartTLS()
	defer reportHTTPServer.Close()

	bundleClient := agentv1connect.NewBundleServiceClient(connect.NewClient(connecthttp.NewTransport(bundleHTTPServer.Client(), bundleHTTPServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(agentTestMainToken)))
	reportClient := agentv1connect.NewAgentReportServiceClient(connect.NewClient(connecthttp.NewTransport(reportHTTPServer.Client(), reportHTTPServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(agentTestMainToken)))
	pulledTask := &agentv1.ExecutionOffer{AttemptId: "task-restore", Type: protoAgentTaskType(task.TypeRestore), ServiceName: "app", NodeId: agentTestMainNodeID, RepoRevision: "deadbeef", Command: &agentv1.ExecutionOffer_Restore{Restore: &agentv1.RestoreCommand{ServiceDir: "app", RusticRevision: "deadbeef"}}}

	writeAgentTestFile(t, filepath.Join(cfg.RepoDir, "app", "config", "old.txt"), "old")
	seedLocalBundle(t, cfg.RepoDir, serviceBundle)
	seedLocalBundle(t, cfg.RepoDir, rusticBundle)
	if shutdown {
		pulledTask.ExecutionId = "restore-exec"
		rt := &taskExecutionRuntime{path: taskExecutionStatePath(cfg.StateDir), state: persistedTaskExecution{
			TaskID: pulledTask.AttemptId, ExecutionID: pulledTask.ExecutionId, Acknowledged: true,
		}}
		ctx, cancel := context.WithCancel(withTaskExecution(t.Context(), rt))
		defer cancel()
		if err := runAgentTask(ctx, bundleClient, cancelOnRestoreStop{reportClient, cancel}, cfg, pulledTask, nil, 0); err == nil || ctx.Err() == nil {
			t.Fatalf("expected interrupted staging: %v", err)
		}
		state, err := loadTaskExecution(rt.path)
		if err != nil || state.Completion == nil || state.Completion.Status != task.StatusFailed {
			t.Fatalf("missing terminal restore failure: %+v, %v", state.Completion, err)
		}
		if err := recoverTaskExecution(t.Context(), cfg, nil, reportClient); err != nil {
			t.Fatal(err)
		}
		commands := readAgentTestFile(t, logFile)
		if strings.Count(commands, " down") != 1 || strings.Count(commands, " up -d --wait") != 1 {
			t.Fatalf("expected one stop and one recovery: %s", commands)
		}
		return
	}
	if err := executePulledTaskWithTimeout(t.Context(), bundleClient, reportClient, cfg, pulledTask, 0); err != nil {
		t.Fatalf("executeRestoreTask returned error: %v", err)
	}
	if got := readAgentTestFile(t, logFile); !strings.Contains(got, "compose --project-name infra-rustic -f compose.yaml run --rm") || !strings.Contains(got, "restore fa123456") {
		t.Fatalf("docker log missing rustic restore command:\n%s", got)
	}
	if readAgentTestFile(t, filepath.Join(cfg.RepoDir, "app", "config", "new.txt")) != "new" {
		t.Fatal("staged data was not installed")
	}
	reportServer.mu.Lock()
	defer reportServer.mu.Unlock()
	if reportServer.taskStatus != string(task.StatusSucceeded) {
		t.Fatalf("task status = %q error=%q", reportServer.taskStatus, reportServer.taskErrorSummary)
	}
	if reportServer.stepStatuses[task.StepRender] != string(task.StatusSucceeded) || reportServer.stepStatuses[task.StepRestore] != string(task.StatusSucceeded) {
		t.Fatalf("unexpected step statuses: %+v", reportServer.stepStatuses)
	}
}

func writeAgentTestFile(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("create dir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write file %s: %v", path, err)
	}
}
