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
		execute    func(context.Context, agentv1connect.BundleServiceClient, agentv1connect.AgentReportServiceClient, *config.AgentConfig, *agentv1.AgentTask, *taskLogUploader) error
	}{
		{task.TypeBackup, true, executeBackupTask},
		{task.TypeRestore, true, executeRestoreTask},
		{task.TypeCaddySync, true, executeCaddySyncTask},
		{task.TypeStop, false, executeStopTask},
		{task.TypeRestart, true, executeRestartTask},
		{task.TypeRusticInit, false, executeRusticInitTask},
		{task.TypeRusticForget, false, executeRusticForgetTask},
		{task.TypeRusticPrune, false, executeRusticPruneTask},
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
					"demo/composia-meta.yaml":    "name: demo\nnodes: [main]\ninfra:\n  rustic:\n    compose_service: rustic\nnetwork:\n  caddy:\n    enabled: true\n    source: Caddyfile\n",
					"demo/docker-compose.yaml":   "services: {}\n",
					"demo/settings.conf":         "managed config\n",
					"demo/Caddyfile":             "demo.local { respond ok }\n",
					"demo/.composia-backup.json": `{"rustic":{"service_dir":"backup","service_name":"backup","compose_service":"rustic","node_id":"main"},"items":[{"name":"data","strategy":"files.copy","include":["demo-data"],"artifact_ref":"snapshot"}]}`,
				})
				if operation.kind == task.TypeRestore {
					meta := "name: demo\nnodes: [main]\n"
					if scenario == "match" {
						meta += "infra:\n  config: {}\n"
					}
					primary = buildBundleArchive(t, map[string]string{
						"demo/composia-meta.yaml":     meta,
						"demo/settings.conf":          "managed config\n",
						"demo/.composia-restore.json": `{"plan":{"mode":"data_only","action":"apply","source_node_id":"main","previous_revision":"deadbeef","includes":["./config"]},"rustic":{"service_dir":"backup","compose_service":"rustic","node_id":"main"},"items":[{"name":"config","strategy":"files.copy","include":["./config"],"artifact_ref":"fa123456"}]}`,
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
				pulled := &agentv1.AgentTask{TaskId: "check", Type: protoAgentTaskType(operation.kind), ServiceName: "demo", ServiceDir: "demo", RepoRevision: "deadbeef", NodeId: "main", DataNames: []string{"data"}}
				if operation.kind == task.TypeRestore {
					logFile = installRestoreDocker(t)
					pulled.ParamsJson = `{"rustic_revision":"deadbeef"}`
				}
				if operation.kind == task.TypeCaddySync {
					pulled.ParamsJson = `{"service_dirs":["demo","backup"],"full_rebuild":true}`
				}
				err = operation.execute(t.Context(), bundleClient, reportClient, cfg, pulled, nil)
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
