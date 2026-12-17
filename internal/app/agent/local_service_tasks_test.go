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
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

type localTaskBundleServer struct {
	bundleTestServer
	t *testing.T
}

func (server localTaskBundleServer) GetServiceBundle(context.Context, *agentv1.GetServiceBundleRequest, agentv1connect.BundleServiceGetServiceBundleServerStream) error {
	server.t.Error("non-deployment task attempted to install a bundle")
	return errors.New("bundle installation forbidden")
}

func TestNonDeploymentTasksPreserveLocalFiles(t *testing.T) {
	for _, operation := range []struct {
		kind       task.Type
		checkFiles bool
	}{
		{task.TypeBackup, true},
		{task.TypeRestore, true},
		{task.TypeCaddySync, true},
		{task.TypeStop, false},
		{task.TypeRestart, true},
		{task.TypeRusticInit, false},
		{task.TypeRusticForget, false},
		{task.TypeRusticPrune, false},
	} {
		scenarios := []string{"match", "drift", "missing", "related-drift"}
		if operation.kind == task.TypeRestart {
			scenarios = append(scenarios, "compose.override.yaml", "compose.yml")
		}
		if operation.kind == task.TypeRestore {
			scenarios = append(scenarios, "running")
		}
		for _, scenario := range scenarios {
			if scenario == "related-drift" && (!operation.checkFiles || operation.kind == task.TypeRestart) {
				continue
			}
			t.Run(string(operation.kind)+"/"+scenario, func(t *testing.T) {
				root := t.TempDir()
				cfg := &config.AgentConfig{RepoDir: filepath.Join(root, "repo"), StateDir: root, NodeID: "main"}
				primary := buildBundleArchive(t, map[string]string{
					"demo/composia-meta.yaml":  "name: demo\nnodes: [main]\ninfra:\n  rustic:\n    compose_service: rustic\nnetwork:\n  caddy:\n    enabled: true\n    source: Caddyfile\n",
					"demo/docker-compose.yaml": "services: {}\n",
					"demo/settings.conf":       "managed config\n",
					"demo/Caddyfile":           "demo.local { respond ok }\n",
				})
				if operation.kind == task.TypeRestore {
					meta := "name: demo\nnodes: [main]\n"
					if scenario == "match" {
						meta += "infra:\n  config: {}\n"
					}
					primary = buildBundleArchive(t, map[string]string{
						"demo/composia-meta.yaml": meta,
						"demo/settings.conf":      "managed config\n",
					})
					writeAgentTestFile(t, filepath.Join(cfg.RepoDir, "demo", "config", "old.txt"), "old")
				}
				related := buildBundleArchive(t, map[string]string{
					"backup/composia-meta.yaml":  "name: backup\nnodes: [main]\ninfra:\n  rustic:\n    compose_service: rustic\n",
					"backup/docker-compose.yaml": "services: {}\n",
				})
				seedLocalBundle(t, cfg.RepoDir, primary)
				seedLocalBundle(t, cfg.RepoDir, related)
				meta := filepath.Join(cfg.RepoDir, "demo", "composia-meta.yaml")
				if scenario == "missing" {
					if err := os.Remove(meta); err != nil {
						t.Fatal(err)
					}
				}
				if scenario == "drift" {
					writeAgentTestFile(t, filepath.Join(cfg.RepoDir, "demo/settings.conf"), "local edit\n")
				}
				if strings.HasPrefix(scenario, "compose.") {
					writeAgentTestFile(t, filepath.Join(cfg.RepoDir, "demo", scenario), "services: {}\n")
				}
				if scenario == "related-drift" {
					writeAgentTestFile(t, filepath.Join(cfg.RepoDir, "backup/docker-compose.yaml"), "local edit\n")
				}
				unmanaged := filepath.Join(cfg.RepoDir, "demo", "runtime-data")
				writeAgentTestFile(t, unmanaged, "must survive\n")
				before, err := os.Stat(unmanaged)
				if err != nil {
					t.Fatal(err)
				}
				dirBefore, err := os.Stat(filepath.Dir(unmanaged))
				if err != nil {
					t.Fatal(err)
				}
				generated := filepath.Join(cfg.CaddyGeneratedDir(), "previous.caddy")
				writeAgentTestFile(t, generated, "existing generated config\n")
				logFile := installFakeDockerScript(t, "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$TEST_DOCKER_LOG_FILE\"\nprintf 'snapshot abc12345 saved.\\n'\n")
				bundles := localTaskBundleServer{t: t, bundleTestServer: bundleTestServer{bundlesByServiceDir: map[string]bundleTestResponse{"": {bundle: primary}, "backup": {bundle: related}}}}
				pulled := &agentv1.ExecutionOffer{AttemptId: "check", Type: protoAgentTaskType(operation.kind), ServiceName: "demo", RepoRevision: "deadbeef", NodeId: "main"}
				switch operation.kind {
				case task.TypeBackup:
					bundles.runtime = backupTestRuntime("", &agentv1.BackupRuntimeItem{Name: "data", Strategy: "files.copy", Include: []string{"demo-data"}})
					pulled.Command = &agentv1.ExecutionOffer_Backup{Backup: &agentv1.BackupCommand{ServiceDir: "demo", RusticRevision: "deadbeef", DataNames: []string{"data"}}}
				case task.TypeRestore:
					bundles.runtime = restoreTestRuntime("demo", "backup")
					logFile = installRestoreDocker(t)
					pulled.Command = &agentv1.ExecutionOffer_Restore{Restore: &agentv1.RestoreCommand{ServiceDir: "demo", RusticRevision: "deadbeef"}}
				case task.TypeCaddySync:
					pulled.Command = &agentv1.ExecutionOffer_CaddySync{CaddySync: &agentv1.CaddySyncCommand{ServiceDirs: []string{"demo", "backup"}, FullRebuild: true}}
				case task.TypeStop:
					pulled.Command = &agentv1.ExecutionOffer_Stop{Stop: &agentv1.StopCommand{ServiceDir: "demo"}}
				case task.TypeRestart:
					pulled.Command = &agentv1.ExecutionOffer_Restart{Restart: &agentv1.ServiceDirectory{ServiceDir: "demo"}}
				default:
					pulled.Command = &agentv1.ExecutionOffer_Rustic{Rustic: &agentv1.RusticCommand{ServiceDir: "demo"}}
				}
				reports := &imageCheckReportServer{}
				mux := http.NewServeMux()
				rpcServer := connect.NewServer()
				agentv1connect.RegisterBundleServiceHandler(rpcServer, bundles)
				connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
				rpcServer = connect.NewServer()
				agentv1connect.RegisterAgentReportServiceHandler(rpcServer, reports)
				connecthttp.Mount(mux, rpcServer, connecthttp.WithReadMaxBytes(0))
				server := httptest.NewServer(mux)
				defer server.Close()
				bundleClient := agentv1connect.NewBundleServiceClient(connect.NewClient(connecthttp.NewTransport(server.Client(), server.URL, connecthttp.WithReadMaxBytes(0))))
				reportClient := agentv1connect.NewAgentReportServiceClient(connect.NewClient(connecthttp.NewTransport(server.Client(), server.URL, connecthttp.WithReadMaxBytes(0))))
				err = runAgentTask(t.Context(), bundleClient, reportClient, cfg, pulled, nil, 0)
				wantFailure := scenario == "missing" || (operation.checkFiles && scenario != "match" && scenario != "running")
				if (err != nil) != wantFailure {
					t.Fatalf("unexpected task result: %v", err)
				}
				after, err := os.Stat(unmanaged)
				if err != nil {
					t.Fatal(err)
				}
				dirAfter, err := os.Stat(filepath.Dir(unmanaged))
				if err != nil {
					t.Fatal(err)
				}
				if !os.SameFile(before, after) || !os.SameFile(dirBefore, dirAfter) || readAgentTestFile(t, unmanaged) != "must survive\n" {
					t.Fatal("task replaced local files or directory")
				}
				if scenario == "missing" {
					if _, err := os.Stat(meta); !errors.Is(err, os.ErrNotExist) {
						t.Fatal("task installed missing metadata")
					}
				}
				for _, name := range []string{".composia-backup.json", ".composia-restore.json"} {
					if _, err := os.Stat(filepath.Join(cfg.RepoDir, "demo", name)); !errors.Is(err, os.ErrNotExist) {
						t.Fatal("runtime parameters were written into the service directory")
					}
				}
				if wantFailure {
					if commands, _ := os.ReadFile(logFile); len(commands) != 0 { //nolint:gosec // The path belongs to the test's temporary directory.
						t.Fatalf("preflight failure executed Docker: %s", commands)
					}
					if readAgentTestFile(t, generated) != "existing generated config\n" {
						t.Fatal("preflight failure changed generated files")
					}
				}
				if operation.checkFiles {
					reports.mu.Lock()
					defer reports.mu.Unlock()
					if len(reports.consistency) == 0 {
						t.Fatal("missing file check report")
					}
					last := reports.consistency[len(reports.consistency)-1]
					want := "consistent"
					if wantFailure {
						want = "drifted"
					}
					if last.GetFiles().GetStatus() != want || last.GetCompose().GetStatus() != "unknown" {
						t.Fatalf("unexpected file-only result: %v", last)
					}
					if scenario == "running" {
						if reports.runtimeStatus != "running" {
							t.Fatalf("restore did not resume the running project: %q", reports.runtimeStatus)
						}
					} else if reports.runtimeStatus != "" && operation.kind != task.TypeRestart {
						t.Fatal("file-only task changed runtime status")
					}
				}
				if scenario == "drift" && !strings.Contains(readAgentTestFile(t, filepath.Join(cfg.RepoDir, "demo/settings.conf")), "local edit") {
					t.Fatal("local edit was overwritten")
				}
			})
		}
	}
}
