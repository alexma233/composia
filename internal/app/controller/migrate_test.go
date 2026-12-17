package controller

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"connectrpc.com/connect/v2/connectinprocess"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
	backupcfg "forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"github.com/libdns/libdns"
)

func TestMigratePhysicalDataSelection(t *testing.T) {
	for _, withBackup := range []bool{true, false} {
		name := "migration_only"
		if withBackup {
			name = "separate_daily_backup"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			meta := `name: app
nodes: [main]
data_protect:
  data:
    - name: dump
      backup:
        strategy: database.pgdumpall
        service: postgres
      restore:
        strategy: database.pgimport
        service: postgres
    - name: files
      backup:
        strategy: files.copy
        include: [./config]
    - name: physical
      backup:
        strategy: files.copy_after_stop
        include: [app_pgdata]
      restore:
        strategy: files.copy
        include: [app_pgdata]
migrate:
  data:
    - name: physical
    - name: dump
      enabled: false
`
			if withBackup {
				meta += "backup:\n  data:\n    - name: dump\n    - name: files\n"
			}
			cfg := &config.ControllerConfig{
				RepoDir: filepath.Join(root, "repo"), LogDir: filepath.Join(root, "logs"),
				Nodes:  []config.NodeConfig{{ID: "main"}, {ID: "edge"}},
				Backup: &config.ControllerBackupConfig{DefaultSchedule: "* * * * *"},
			}
			createGitRepoWithContent(t, cfg.RepoDir, map[string]string{
				"app/composia-meta.yaml":    meta,
				"rustic/composia-meta.yaml": "name: rustic\nnodes: [main, edge]\ninfra:\n  rustic:\n    compose_service: rustic\n",
			})
			if err := os.MkdirAll(filepath.Join(cfg.LogDir, "tasks"), 0o750); err != nil {
				t.Fatal(err)
			}
			db := openControllerTestDB(t)
			t.Cleanup(func() {
				if err := db.Close(); err != nil {
					t.Errorf("close database: %v", err)
				}
			})
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := db.SyncConfiguredNodes(ctx, []string{"main", "edge"}); err != nil {
				t.Fatal(err)
			}
			if err := db.SyncDeclaredServices(ctx, map[string][]string{"app": {"main"}, "rustic": {"main", "edge"}}); err != nil {
				t.Fatal(err)
			}
			for _, node := range []string{"main", "edge"} {
				if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: node, HeartbeatAt: time.Now().UTC()}); err != nil {
					t.Fatal(err)
				}
			}
			server := newServiceCommandServer(newCatalogWorkspace(db, cfg), nil)
			seedAppliedService(t, db, cfg.RepoDir, "rustic")
			seedAppliedService(t, db, cfg.RepoDir, "app")
			backupRequest := &controllerv1.RunServiceActionRequest{ServiceName: "app", NodeIds: []string{"main"}, Action: controllerv1.ServiceAction_SERVICE_ACTION_BACKUP, DataNames: []string{"physical"}}
			if _, err := server.RunServiceAction(ctx, backupRequest); connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("ordinary backup must reject migration-only data: %v", err)
			}
			backupRequest.DataNames = nil
			_, err := server.RunServiceAction(ctx, backupRequest)
			if withBackup && err != nil || !withBackup && connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("default backup: %v", err)
			}
			// ListTasks has no source filter, so the source is matched on the loaded records.
			checkDailyTasks := func(source task.Source) {
				t.Helper()
				records, _, err := db.ListOperations(ctx, nil, []string{"app"}, nil, []string{string(task.TypeBackup)}, nil, nil, nil, nil, 1, 50)
				if err != nil {
					t.Fatal(err)
				}
				matched := 0
				for _, summary := range records {
					attempts, err := db.OperationAttempts(ctx, summary.OperationID, 0)
					if err != nil || len(attempts) != 1 {
						t.Fatalf("expected one backup attempt: %v", err)
					}
					record := attempts[0]
					if record.Source != source {
						continue
					}
					matched++
					params := record.Plan
					if !slices.Equal(params.DataNames, []string{"dump", "files"}) {
						t.Fatalf("%s selected %v", source, params.DataNames)
					}
					if err := db.CompleteTask(ctx, record.TaskID, task.StatusSucceeded, time.Now().UTC(), ""); err != nil {
						t.Fatal(err)
					}
				}
				wantCount := 0
				if withBackup {
					wantCount = 1
				}
				if matched != wantCount {
					t.Fatalf("%s backup count = %d, want %d", source, matched, wantCount)
				}
			}
			checkDailyTasks(task.SourceCLI)
			if err := runScheduledTasksPass(ctx, server.catalog, newTaskQueueNotifier(), time.Now().UTC()); err != nil {
				t.Fatal(err)
			}
			checkDailyTasks(task.SourceSchedule)
			if err := os.WriteFile(filepath.Join(cfg.RepoDir, "rustic/composia-meta.yaml"), []byte("name: rustic\nnodes: [main, edge]\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			runGit(t, cfg.RepoDir, "commit", "-am", "edit Rustic without deploying it")
			query := &serviceQueryServer{db: db, cfg: cfg, availableNodeIDs: configuredNodeIDs(cfg)}
			service, err := query.GetService(ctx, &controllerv1.GetServiceRequest{ServiceName: "app"})
			if err != nil || !service.GetActions().GetMigrate().GetEnabled() || !service.Instances[0].GetActions().GetMigrate().GetEnabled() {
				t.Fatalf("migration should use the applied Rustic provider: %v %v", service, err)
			}
			response, err := server.MigrateService(ctx, &controllerv1.MigrateServiceRequest{ServiceName: "app", SourceNodeId: "main", TargetNodeId: "edge"})
			if err != nil {
				t.Fatal(err)
			}
			instance, err := db.GetServiceInstanceSnapshot(ctx, "app", "edge")
			if err != nil {
				t.Fatalf("migration admission must prepare the undeclared target instance: %v", err)
			}
			if instance.IsDeclared || instance.RuntimeStatus != store.ServiceRuntimeUnknown {
				t.Fatalf("target instance must stay an undeclared placeholder: %+v", instance)
			}
			declaredService, err := repo.FindService(cfg.RepoDir, configuredNodeIDs(cfg), "app")
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(declaredService.TargetNodes, []string{"main"}) {
				t.Fatalf("migration admission changed declared nodes: %v", declaredService.TargetNodes)
			}
			detail, err := db.GetTask(ctx, response.GetAttemptId())
			if err != nil {
				t.Fatal(err)
			}
			if names := detail.Record.Plan.DataNames; !slices.Equal(names, []string{"physical"}) {
				t.Fatalf("migration selected %v", names)
			}
			runGit(t, cfg.RepoDir, "commit", "--allow-empty", "-m", "advance HEAD after migration admission")
			executor := &controllerTaskExecutor{db: db, cfg: cfg, availableNodeIDs: server.availableNodeIDs, catalog: server.catalog}
			rpc := connect.NewServer(rpcutil.NewServerBearerAuthInterceptor(func(node string) (string, error) { return node, nil }))
			agentv1connect.RegisterAgentExecutionServiceHandler(rpc, &agentTaskServer{db: db, maxWait: time.Second})
			agentv1connect.RegisterBundleServiceHandler(rpc, &bundleServer{cfg: cfg, db: db})
			seen := map[task.StepName]bool{}
			for len(seen) < 6 {
				if err := executor.advance(ctx); err != nil {
					t.Fatal(err)
				}
				// Repeating a wakeup while a child is pending must not dispatch another command.
				if err := executor.advance(ctx); err != nil {
					t.Fatal(err)
				}
				records, err := db.ListTaskChildren(ctx, detail.Record.TaskID)
				if err != nil {
					t.Fatal(err)
				}
				if len(records) != len(seen)+1 {
					t.Fatalf("expected one new child, got %d after %v", len(records), seen)
				}
				for _, child := range records {
					if child.Status != task.StatusPending {
						continue
					}
					wantRevision := detail.Record.RepoRevision
					if child.NodeID == "main" {
						wantRevision = detail.Record.Plan.AppliedRevision
					}
					if child.RepoRevision != wantRevision {
						t.Fatalf("child revision %s != pinned %s", child.RepoRevision, wantRevision)
					}
					params := child.Plan
					step := task.StepName(params.Migration.Step)
					if seen[step] {
						t.Fatalf("duplicate step: %v", step)
					}
					client := connect.NewClient(connectinprocess.New(rpc), rpcutil.NewStaticBearerAuthInterceptor(child.NodeID))
					executions := agentv1connect.NewAgentExecutionServiceClient(client)
					bundles := agentv1connect.NewBundleServiceClient(client)
					pulled, err := executions.PullNextExecution(ctx, &agentv1.PullNextExecutionRequest{NodeId: child.NodeID, ExecutionProtocol: task.ExecutionProtocol})
					offer := pulled.GetOffer()
					if err != nil || offer.GetAttemptId() != child.TaskID || offer.ParentAttemptId != detail.Record.TaskID || offer.ParentStep != protoTaskStepName(step) {
						t.Fatalf("invalid migration delegation for %s: %v, %v", step, offer, err)
					}
					if child.Type != task.TypeBackup && child.Type != task.TypeRestore && offer.GetMigration().GetServiceDir() != params.ServiceDir {
						t.Fatalf("missing migration command: %v", offer)
					}
					child.ExecutionID = offer.ExecutionId
					req := &agentv1.GetServiceTaskRuntimeRequest{AttemptId: child.TaskID, ExecutionId: child.ExecutionID}
					if _, err := bundles.GetServiceTaskRuntime(ctx, req); connect.CodeOf(err) != connect.CodeFailedPrecondition {
						t.Fatalf("runtime before acknowledgment: %v", err)
					}
					if _, err := executions.AcknowledgeExecution(ctx, &agentv1.AcknowledgeExecutionRequest{AttemptId: child.TaskID, ExecutionId: child.ExecutionID}); err != nil {
						t.Fatal(err)
					}
					switch child.Type {
					case task.TypeMigrate, task.TypeStop:
						if child.Type == task.TypeStop && (!seen[task.StepInit] || !seen[task.StepRender]) {
							t.Fatal("stopped before preflight")
						}
						if child.Type == task.TypeMigrate {
							response, err := bundles.GetServiceTaskRuntime(ctx, req)
							if err != nil || len(response.GetBackup().GetItems()) != 1 {
								t.Fatalf("missing migration preflight runtime: %v, %v", response, err)
							}
							if source := offer.GetMigration().GetChecks().GetSource(); child.NodeID == "edge" && (source.GetRepositoryId() != "repo" || source.GetVolumeBytes()["app_pgdata"] != 1024 || source.GetDigest() != "") {
								t.Fatalf("unexpected target preflight evidence: %v", source)
							}
						}
						if child.NodeID == "main" {
							if err := db.RecordMigrationEvidence(ctx, child.TaskID, child.ExecutionID, child.NodeID, backupcfg.MigrationEvidence{WasRunning: true, RepositoryID: "repo", VolumeBytes: map[string]uint64{"app_pgdata": 1024}, Digest: "source"}); err != nil {
								t.Fatal(err)
							}
						}
					case task.TypeBackup:
						if !seen[task.StepComposeDown] {
							t.Fatal("backup before stop")
						}
						if got := offer.GetBackup().GetMigration().GetSource().GetDigest(); got != "source" {
							t.Fatalf("missing migration source digest: %q", got)
						}
						response, err := bundles.GetServiceTaskRuntime(ctx, req)
						if err != nil {
							t.Fatal(err)
						}
						payload := response.GetBackup()
						if !slices.Equal(offer.GetBackup().DataNames, []string{"physical"}) || len(payload.GetItems()) != 1 || payload.Items[0].Name != "physical" || payload.Items[0].Strategy != "files.copy_after_stop" || payload.Items[0].Provider != backupProviderRustic || !slices.Equal(payload.Items[0].Include, []string{"app_pgdata"}) {
							t.Fatalf("unexpected migration backup: params=%+v payload=%+v", params, payload)
						}
						if err := db.UpsertBackupRecord(ctx, store.BackupDetail{BackupID: child.TaskID, TaskID: child.TaskID, ServiceName: "app", NodeID: "main", DataName: "physical", Status: string(task.StatusSucceeded), ArtifactRef: "snapshot-physical", SourceRevision: params.AppliedRevision, SourceFingerprint: params.AppliedFingerprint}); err != nil {
							t.Fatal(err)
						}
					case task.TypeRestore:
						response, err := bundles.GetServiceTaskRuntime(ctx, req)
						if err != nil {
							t.Fatal(err)
						}
						payload := response.GetRestore()
						if offer.GetRestore().GetMigrationRepositoryId() != "repo" || len(payload.GetItems()) != 1 || payload.Items[0].Name != "physical" || payload.Items[0].Strategy != "files.copy" || payload.Items[0].ArtifactRef != "snapshot-physical" {
							t.Fatalf("unexpected migration restore: %+v", payload)
						}
						if payload.Plan.Mode != agentv1.RestoreMode_RESTORE_MODE_BACKUP_CONFIG || payload.Plan.Action != agentv1.RestoreAction_RESTORE_ACTION_MIGRATION {
							t.Fatalf("wrong restore plan: %v", payload.Plan)
						}
						for i, phase := range []string{"staging", "cutover", "switched"} {
							state := []string{"pending", "staged", "switched"}[i]
							if err := db.RecordRestoreProgress(ctx, child.TaskID, child.ExecutionID, child.NodeID, backupcfg.RestoreProgress{Sequence: uint32(i + 1), Phase: phase, Targets: map[string]string{"app_pgdata": state}}); err != nil {
								t.Fatal(err)
							}
						}
						if err := db.RecordMigrationEvidence(ctx, child.TaskID, child.ExecutionID, child.NodeID, backupcfg.MigrationEvidence{Digest: "target"}); err != nil {
							t.Fatal(err)
						}
					case task.TypeDeploy:
						if err := db.BeginServiceInstall(ctx, child.TaskID, child.ExecutionID, child.NodeID); err != nil {
							t.Fatal(err)
						}
						if err := db.BeginMigrationStartup(ctx, child.TaskID, child.ExecutionID, child.NodeID); err != nil {
							t.Fatal(err)
						}
						if child.NodeID != "edge" || !seen[task.StepRestore] {
							t.Fatalf("target deployment must follow restore: %+v", child)
						}
						if child.PublishesService() || offer.GetMigration().GetChecks().GetTargetDigest() != "target" || !slices.Equal(params.Migration.FinalNodes, []string{"edge"}) {
							t.Fatalf("migration must own publication and deploy the final topology: %+v", params)
						}
						if err := db.UpsertTaskStep(ctx, task.Step{TaskID: child.TaskID, StepName: task.StepRender, Status: task.StatusSucceeded}); err != nil {
							t.Fatal(err)
						}
					default:
						t.Fatalf("unexpected child type: %s", child.Type)
					}
					seen[step] = true
					if err := db.CompleteTaskExecution(ctx, child.TaskID, child.ExecutionID, task.StatusSucceeded, time.Now().UTC(), ""); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := executor.advance(ctx); err != nil {
				t.Fatal(err)
			}
			finished, err := db.GetTask(ctx, detail.Record.TaskID)
			if err != nil || finished.Record.Status != task.StatusSucceeded || finished.Record.ResultRevision == "" {
				t.Fatalf("migration did not complete automatically: %+v, %v", finished.Record, err)
			}
			fp := detail.Record.Plan.Fingerprint
			if _, err := requireCurrentVersion(ctx, db, "app", "edge", desiredVersion{"app", fp}); err != nil {
				t.Fatal(err)
			}
			page, err := (&taskServer{db: db}).GetOperation(ctx, &controllerv1.GetOperationRequest{Id: detail.Record.OperationID})
			if err != nil || !slices.ContainsFunc(page.Attempts[0].GetSteps(), func(step *controllerv1.Step) bool {
				return step.GetStepName() == protoTaskStepName(task.StepComposeUp) && len(step.GetDelegated().GetSteps()) == 1 && step.GetDelegated().GetSteps()[0].GetStepName() == protoTaskStepName(task.StepRender)
			}) {
				t.Fatalf("target deployment steps not visible on migration: %+v, %v", page, err)
			}
			_, count, err := db.ListOperations(ctx, nil, nil, nil, nil, nil, nil, nil, nil, 1, 10)
			want := uint32(1)
			if withBackup {
				want += 2
			}
			if err != nil || count != want {
				t.Fatalf("migration children must not appear in task history: count=%d, want %d, err=%v", count, want, err)
			}
		})
	}
}

// TestMigrateServiceTargetInstancePreparation covers the migration admission contract for a
// target node that the service is not declared on yet.
func TestMigrateServiceTargetInstancePreparation(t *testing.T) {
	t.Run("fresh target is prepared as undeclared instance", func(t *testing.T) {
		db, cfg := newMigrateAdmissionFixture(t)
		ctx := context.Background()
		server := newServiceCommandServer(newCatalogWorkspace(db, cfg), nil)
		query := &serviceQueryServer{db: db, cfg: cfg, availableNodeIDs: server.availableNodeIDs}
		checkConfigOnly := func(enabled bool) {
			t.Helper()
			svc, err := query.GetService(ctx, &controllerv1.GetServiceRequest{ServiceName: "app"})
			if err != nil || !svc.GetActions().GetMigrateConfigOnly() || svc.GetActions().GetMigrate().GetEnabled() != enabled {
				t.Fatalf("configuration-only migration capability: %v, %v", svc, err)
			}
		}
		checkConfigOnly(true)
		response, err := server.MigrateService(ctx, &controllerv1.MigrateServiceRequest{ServiceName: "app", SourceNodeId: "main", TargetNodeId: "edge"})
		if err != nil {
			t.Fatal(err)
		}
		if response.GetAttemptId() == "" {
			t.Fatal("migration task was not created")
		}
		checkConfigOnly(false)
		instance, err := db.GetServiceInstanceSnapshot(ctx, "app", "edge")
		if err != nil {
			t.Fatalf("target instance was not prepared: %v", err)
		}
		if instance.IsDeclared || instance.RuntimeStatus != store.ServiceRuntimeUnknown {
			t.Fatalf("prepared target instance must stay undeclared and unknown: %+v", instance)
		}
		service, err := repo.FindService(cfg.RepoDir, configuredNodeIDs(cfg), "app")
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(service.TargetNodes, []string{"main"}) {
			t.Fatalf("admission changed declared nodes: %v", service.TargetNodes)
		}
		childTasks, _, err := db.ListOperations(ctx, nil, []string{"app"}, []string{"edge"}, nil, nil, nil, nil, nil, 1, 50)
		if err != nil {
			t.Fatal(err)
		}
		if len(childTasks) != 0 {
			t.Fatalf("admission created target node tasks: %+v", childTasks)
		}
	})

	t.Run("existing target instance state is preserved", func(t *testing.T) {
		db, cfg := newMigrateAdmissionFixture(t)
		ctx := context.Background()
		if err := db.SyncDeclaredServices(ctx, map[string][]string{"app": {"main", "edge"}}); err != nil {
			t.Fatal(err)
		}
		if err := db.UpdateServiceInstanceRuntimeStatus(ctx, "app", "edge", store.ServiceRuntimeStopped, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		// The node is dropped from the declaration again: a known, undeclared instance remains.
		if err := db.SyncDeclaredServices(ctx, map[string][]string{"app": {"main"}}); err != nil {
			t.Fatal(err)
		}
		before, err := db.GetServiceInstanceSnapshot(ctx, "app", "edge")
		if err != nil {
			t.Fatal(err)
		}
		if before.IsDeclared || before.RuntimeStatus != store.ServiceRuntimeStopped {
			t.Fatalf("fixture is not in the expected state: %+v", before)
		}

		server := newServiceCommandServer(newCatalogWorkspace(db, cfg), nil)
		if _, err := server.MigrateService(ctx, &controllerv1.MigrateServiceRequest{ServiceName: "app", SourceNodeId: "main", TargetNodeId: "edge"}); err != nil {
			t.Fatal(err)
		}
		after, err := db.GetServiceInstanceSnapshot(ctx, "app", "edge")
		if err != nil {
			t.Fatal(err)
		}
		if after != before {
			t.Fatalf("admission overwrote the existing target instance: %+v -> %+v", before, after)
		}
	})

	t.Run("conflicting admission leaves no target instance", func(t *testing.T) {
		db, cfg := newMigrateAdmissionFixture(t)
		ctx := context.Background()
		if _, err := db.StartOperation(ctx, task.Operation{Type: task.TypeDeploy, Source: task.SourceCLI, ServiceName: "app"}, task.Attempt{
			Type: task.TypeDeploy, Source: task.SourceCLI, ServiceName: "app", NodeID: "main", Status: task.StatusPending,
		}, store.TaskAdmissionConstraints{}); err != nil {
			t.Fatal(err)
		}

		server := newServiceCommandServer(newCatalogWorkspace(db, cfg), nil)
		if _, err := server.MigrateService(ctx, &controllerv1.MigrateServiceRequest{ServiceName: "app", SourceNodeId: "main", TargetNodeId: "edge"}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("expected admission conflict, got %v", err)
		}
		if _, err := db.GetServiceInstanceSnapshot(ctx, "app", "edge"); !errors.Is(err, store.ErrServiceNotFound) {
			t.Fatalf("rejected admission leaked a target instance: %v", err)
		}
	})
}

func newMigrateAdmissionFixture(t *testing.T) (*store.DB, *config.ControllerConfig) {
	t.Helper()
	root := t.TempDir()
	cfg := &config.ControllerConfig{
		RepoDir: filepath.Join(root, "repo"), LogDir: filepath.Join(root, "logs"),
		Nodes: []config.NodeConfig{{ID: "main"}, {ID: "edge"}},
	}
	createGitRepoWithContent(t, cfg.RepoDir, map[string]string{
		"app/composia-meta.yaml": "name: app\nnodes: [main]\n",
	})
	if err := os.MkdirAll(filepath.Join(cfg.LogDir, "tasks"), 0o750); err != nil {
		t.Fatal(err)
	}
	db := openControllerTestDB(t)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	})
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "edge"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"app": {"main"}}); err != nil {
		t.Fatal(err)
	}
	for _, nodeID := range []string{"main", "edge"} {
		if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: nodeID, HeartbeatAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	seedAppliedService(t, db, cfg.RepoDir, "app")
	return db, cfg
}

func acceptNodeTask(t *testing.T, ctx context.Context, db *store.DB, node string) task.Attempt {
	t.Helper()
	now := time.Now().UTC()
	child, err := db.ClaimNextPendingTaskForNode(ctx, node, now, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AcknowledgeTaskExecution(ctx, child.TaskID, child.ExecutionID, now, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	accepted, err := db.ValidateTaskExecution(ctx, child.TaskID, child.ExecutionID, node)
	if err != nil {
		t.Fatal(err)
	}
	return accepted
}

type uncertainDNS struct {
	fakeDNSClient
	writes int
}

func (client *uncertainDNS) SetRecords(ctx context.Context, zone string, records []libdns.Record) ([]libdns.Record, error) {
	client.writes++
	_, _ = client.fakeDNSClient.SetRecords(ctx, zone, records)
	return nil, errors.New("DNS response lost")
}

func TestMigrationContinuation(t *testing.T) {
	for _, scenario := range []string{"external edit after stop", "retry completion", "restart after finalize", "restart before claim", "DNS result lost"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			db, cfg := newMigrateAdmissionFixture(t)
			catalog := newCatalogWorkspace(db, cfg)
			api := &taskServer{db: db, cfg: cfg, availableNodeIDs: catalog.availableNodeIDs, catalog: catalog}
			executor := &controllerTaskExecutor{db: db, cfg: cfg, availableNodeIDs: api.availableNodeIDs, catalog: catalog}
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			dns := &uncertainDNS{fakeDNSClient: fakeDNSClient{zones: []libdns.Zone{{Name: "example.com."}}}}
			if scenario == "DNS result lost" {
				cfg.Nodes[1].PublicIPv4 = "203.0.113.11"
				cfg.DNS = &config.ControllerDNSConfig{}
				executor.dnsProviders = fakeDNSProviderFactory{client: dns}
				must(os.WriteFile(filepath.Join(cfg.RepoDir, "app", repo.MetaFileName), []byte("name: app\nnodes: [main]\nnetwork:\n  dns:\n    - provider: cloudflare\n      hostname: app.example.com\n      record_type: A\n"), 0o600))
				runGit(t, cfg.RepoDir, "commit", "-am", "add DNS")
				seedAppliedService(t, db, cfg.RepoDir, "app")
			}
			result, err := (*serviceCommandServer)(api.serviceCommands()).MigrateService(ctx, &controllerv1.MigrateServiceRequest{ServiceName: "app", SourceNodeId: "main", TargetNodeId: "edge"})
			must(err)
			if scenario == "restart before claim" {
				must(db.RecoverControllerAttempts(ctx, time.Now()))
				parent, err := db.GetTask(ctx, result.AttemptId)
				must(err)
				if parent.Record.Status != task.StatusFailed {
					t.Fatalf("migration survived restart: %v", parent.Record.Status)
				}
				if _, err := db.ClaimNextPendingTaskOfType(ctx, task.TypeMigrate, time.Now()); !errors.Is(err, store.ErrNoPendingTask) {
					t.Fatalf("migration still claimable: %v", err)
				}
				return
			}
			for _, node := range []string{"main", "edge", "main", "edge"} {
				must(executor.advance(ctx))
				child := acceptNodeTask(t, ctx, db, node)
				switch child.Type {
				case task.TypeMigrate:
					if node == "main" {
						must(db.RecordMigrationEvidence(ctx, child.TaskID, child.ExecutionID, node, backupcfg.MigrationEvidence{WasRunning: true}))
					}
				case task.TypeStop:
					must(db.RecordMigrationEvidence(ctx, child.TaskID, child.ExecutionID, node, backupcfg.MigrationEvidence{WasRunning: true, Digest: "stopped"}))
				case task.TypeDeploy:
					must(db.BeginServiceInstall(ctx, child.TaskID, child.ExecutionID, node))
					must(db.BeginMigrationStartup(ctx, child.TaskID, child.ExecutionID, node))
				default:
					t.Fatalf("unexpected child: %s", child.Type)
				}
				must(db.CompleteTaskExecution(ctx, child.TaskID, child.ExecutionID, task.StatusSucceeded, time.Now(), ""))
				if child.Type == task.TypeStop && scenario == "external edit after stop" {
					must(os.WriteFile(filepath.Join(cfg.RepoDir, "app", repo.MetaFileName), []byte("name: app\nnodes: [main]\nproject_name: changed\n"), 0o600))
					runGit(t, cfg.RepoDir, "commit", "-am", "external edit")
					if err := executor.advance(ctx); err == nil || !strings.Contains(err.Error(), "migration service changed") {
						t.Fatalf("expected conflict before deployment: %v", err)
					}
					runGit(t, cfg.RepoDir, "revert", "--no-edit", "HEAD")
					parent, err := db.GetTask(ctx, result.AttemptId)
					must(err)
					if !hasTaskStepStatus(parent.Steps, task.StepComposeDown, task.StatusSucceeded) {
						t.Fatal("lost completed stop")
					}
					_, err = api.migrationAction(ctx, parent.Record, true)
					must(err)
					return
				}
			}
			if scenario == "DNS result lost" {
				_, err = db.SQL().ExecContext(ctx, `CREATE TRIGGER reject_terminal BEFORE INSERT ON task_outbox
					WHEN NEW.event_type='task_completed' BEGIN SELECT RAISE(ABORT,'outbox unavailable'); END`)
				must(err)
				err = executor.advance(ctx)
				if err == nil || !strings.Contains(err.Error(), "DNS response lost") || !strings.Contains(err.Error(), "outbox unavailable") {
					t.Fatalf("expected both failures: %v", err)
				}
				_, err = db.SQL().ExecContext(ctx, "DROP TRIGGER reject_terminal")
				must(err)
				err = executor.advance(ctx)
				if err == nil || !strings.Contains(err.Error(), "uncertain") || dns.writes != 1 {
					t.Fatalf("repeated write: %d, %v", dns.writes, err)
				}
				op, err := db.GetOperation(ctx, result.OperationId)
				must(err)
				if op.Status != task.StatusFailed {
					t.Fatalf("migration state: %v", op.Status)
				}
				return
			}
			_, err = db.SQL().ExecContext(ctx, `CREATE TRIGGER fail_completion BEFORE UPDATE OF status ON tasks
				WHEN OLD.type='migrate' AND OLD.parent_task_id IS NULL AND NEW.status='succeeded'
				BEGIN SELECT RAISE(ABORT, 'transient write failure'); END`)
			must(err)
			if err := executor.advance(ctx); err == nil || !strings.Contains(err.Error(), "transient write failure") {
				t.Fatalf("expected completion failure: %v", err)
			}
			_, err = db.SQL().ExecContext(ctx, "DROP TRIGGER fail_completion")
			must(err)
			revision := mustCurrentRevision(t, cfg.RepoDir)
			if scenario == "restart after finalize" {
				must(db.RecoverControllerAttempts(ctx, time.Now()))
			}
			must(executor.advance(ctx))
			parent, err := db.GetTask(ctx, result.AttemptId)
			must(err)
			if parent.Record.Status != task.StatusSucceeded || parent.Record.ResultRevision != revision || mustCurrentRevision(t, cfg.RepoDir) != revision {
				t.Fatalf("expected only the final status write: %+v", parent.Record)
			}
		})
	}
}

func TestMigrationRejectsUnsafeData(t *testing.T) {
	db, cfg := newMigrateAdmissionFixture(t)
	server := newServiceCommandServer(newCatalogWorkspace(db, cfg), nil)
	for _, bad := range []string{"./data", "database.pgdumpall", "disabled"} {
		meta := `name: app
nodes: [main]
data_protect:
  data:
    - name: good
      backup: {strategy: files.copy, include: [app_data]}
      restore: {strategy: files.copy_after_stop, include: [app_data]}
    - name: unsafe
      backup: {strategy: files.copy, include: [./data]}
      restore: {strategy: files.copy, include: [./data]}
migrate:
  data:
    - name: good
    - name: unsafe
`
		if bad == "database.pgdumpall" {
			meta = strings.Replace(meta, "files.copy, include: [./data]", "database.pgdumpall, service: pg", 1)
			meta = strings.Replace(meta, "files.copy, include: [./data]", "database.pgimport, service: pg", 1)
		}
		if bad == "disabled" {
			meta = strings.Split(meta, "migrate:")[0]
		}
		if err := os.WriteFile(filepath.Join(cfg.RepoDir, "app", repo.MetaFileName), []byte(meta), 0o600); err != nil {
			t.Fatal(err)
		}
		runGit(t, cfg.RepoDir, "commit", "-am", bad)
		seedAppliedService(t, db, cfg.RepoDir, "app")
		_, err := server.MigrateService(t.Context(), &controllerv1.MigrateServiceRequest{ServiceName: "app", SourceNodeId: "main", TargetNodeId: "edge"})
		if connect.CodeOf(err) != connect.CodeFailedPrecondition || bad != "disabled" && !strings.Contains(err.Error(), "unsafe") {
			t.Fatalf("migration %s: %v", bad, err)
		}
	}
}

func TestMigrationPublicationRecovery(t *testing.T) {
	for _, scenario := range []string{"retry", "repush", "acknowledge", "manual-git", "failed-start", "interrupted", "resume", "pending-retry", "pending-resume"} {
		t.Run(scenario, func(t *testing.T) {
			choice := strings.TrimPrefix(scenario, "pending-")
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			db, cfg := newMigrateAdmissionFixture(t)
			cfg.Nodes = append(cfg.Nodes, config.NodeConfig{ID: "other"})
			path := filepath.Join(cfg.RepoDir, "app", repo.MetaFileName)
			writeTopology := func(nodes string) {
				t.Helper()
				if err := os.WriteFile(path, []byte("name: app\nnodes: ["+nodes+"]\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				runGit(t, cfg.RepoDir, "commit", "-am", nodes)
				if err := refreshDeclaredServices(ctx, db, cfg, configuredNodeIDs(cfg)); err != nil {
					t.Fatal(err)
				}
			}
			writeTopology("main, other")
			fp, err := serviceFingerprint(ctx, cfg, mustCurrentRevision(t, cfg.RepoDir), "app")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.SQL().ExecContext(ctx, `UPDATE service_instances SET applied_revision=?,applied_fingerprint=?,applied_service_dir='app' WHERE service_name='app'`, mustCurrentRevision(t, cfg.RepoDir), fp); err != nil {
				t.Fatal(err)
			}
			catalog := newCatalogWorkspace(db, cfg)
			api := &taskServer{db: db, cfg: cfg, availableNodeIDs: catalog.availableNodeIDs, catalog: catalog}
			executor := &controllerTaskExecutor{db: db, cfg: cfg, availableNodeIDs: api.availableNodeIDs, catalog: catalog}
			reports := &agentReportServer{db: db, cfg: cfg}
			response, err := (*serviceCommandServer)(api.serviceCommands()).MigrateService(ctx, &controllerv1.MigrateServiceRequest{ServiceName: "app", SourceNodeId: "main", TargetNodeId: "edge"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.StartOperation(ctx, task.Operation{Type: task.TypeDeploy, Source: task.SourceAutoDeploy, ServiceName: "app"}, task.Attempt{ServiceName: "app", NodeID: "other", Type: task.TypeDeploy, Source: task.SourceAutoDeploy}, store.TaskAdmissionConstraints{}); err == nil {
				t.Fatal("migration owner did not lock the service")
			}
			parent, err := db.ClaimNextPendingTaskOfType(ctx, task.TypeMigrate, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			p := parent.Plan
			if !slices.Equal(p.Migration.FinalNodes, []string{"edge", "other"}) || len(p.Migration.Items) != 0 {
				t.Fatal("wrong final topology or config-only plan")
			}
			p.Migration.Source = backupcfg.MigrationEvidence{WasRunning: true, Digest: "stopped"}
			if _, err := db.SQL().ExecContext(ctx, `UPDATE task_migration_checkpoints SET source_json='{"was_running":true,"digest":"stopped"}' WHERE task_id=?`, parent.TaskID); err != nil {
				t.Fatal(err)
			}
			simulate := func(kind task.Type, node string, step task.StepName) task.Attempt {
				t.Helper()
				if _, err := db.DelegateStep(ctx, task.Attempt{ServiceName: "app", NodeID: node, ParentTaskID: parent.TaskID, ParentStep: step, Type: kind, RepoRevision: parent.RepoRevision, Plan: p, Source: task.SourceCLI}); err != nil {
					t.Fatal(err)
				}
				child := acceptNodeTask(t, ctx, db, node)
				if kind == task.TypeStop && choice == "retry" {
					writeTopology("other, main")
					if err := reports.authorizeMigrationStep(ctx, child, task.StepComposeDown); err == nil {
						t.Fatal("authorized stop after an external service edit while queued")
					}
					writeTopology("main, other")
				}
				if kind == task.TypeDeploy {
					if err := db.BeginServiceInstall(ctx, child.TaskID, child.ExecutionID, node); err != nil {
						t.Fatal(err)
					}
				}
				if err := reports.authorizeMigrationStep(ctx, child, step); err != nil {
					t.Fatal(err)
				}
				status := task.StatusSucceeded
				if kind == task.TypeDeploy && choice == "failed-start" {
					status = task.StatusFailed
				}
				if err := db.CompleteTaskExecution(ctx, child.TaskID, child.ExecutionID, status, time.Now(), ""); err != nil {
					t.Fatal(err)
				}
				if kind == task.TypeDeploy && choice == "interrupted" {
					status = task.StatusRunning
				}
				if err := db.UpsertTaskStep(ctx, task.Step{TaskID: parent.TaskID, StepName: step, Status: status}); err != nil {
					t.Fatal(err)
				}
				return child
			}
			simulate(task.TypeStop, "main", task.StepComposeDown)
			if choice != "resume" {
				simulate(task.TypeDeploy, "edge", task.StepComposeUp)
			}
			var topologyRevision string
			if choice == "repush" {
				if err := catalog.persistMigratedTargetNodes(ctx, parent, p); err != nil {
					t.Fatal(err)
				}
				topologyRevision = mustCurrentRevision(t, cfg.RepoDir)
				runGit(t, cfg.RepoDir, "commit", "--allow-empty", "-m", "unrelated commit before publication retry")
			}
			if choice == "manual-git" {
				writeTopology("edge, other")
				if guard, err := db.MigrationGuard(ctx, "app", "main"); err != nil || guard != parent.OperationID {
					t.Fatalf("transient Git edit released the active migration fence: %v", err)
				}
				writeTopology("main, other")
			}
			if choice == "interrupted" {
				if err := db.RecoverControllerAttempts(ctx, time.Now()); err != nil {
					t.Fatal(err)
				}
			} else if err := db.CompleteTask(ctx, parent.TaskID, task.StatusFailed, time.Now(), "injected failure"); err != nil {
				t.Fatal(err)
			}
			state := func() *controllerv1.Operation {
				t.Helper()
				d, err := api.GetOperation(ctx, &controllerv1.GetOperationRequest{Id: response.OperationId})
				if err != nil {
					t.Fatal(err)
				}
				return d
			}
			before := state()
			if choice == "failed-start" {
				writeTopology("edge, other")
				if !state().Migration.SourceGuarded || state().Retry.Enabled {
					t.Fatal("unverified Git cutover unlocked failed startup")
				}
				writeTopology("main, other")
				stop, err := api.serviceCommands().createServiceTaskWithOptions(ctx, "app", []string{"edge"}, task.TypeStop, nil, serviceTaskCreateOptions{})
				if err != nil || stop.NodeID != "edge" || stop.Plan.StopProject != "app" {
					t.Fatalf("guarded target stop: %+v %v", stop, err)
				}
				runGit(t, cfg.RepoDir, "mv", "app", "moved")
				if err := os.WriteFile(filepath.Join(cfg.RepoDir, "moved", repo.MetaFileName), []byte("name: renamed\nnodes: [main]\nproject_name: app\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				runGit(t, cfg.RepoDir, "commit", "-am", "rename service and directory")
				if _, err := api.serviceCommands().createServiceTaskWithOptions(ctx, "renamed", []string{"main"}, task.TypeDeploy, nil, serviceTaskCreateOptions{}); err == nil || !strings.Contains(err.Error(), store.ErrMigrationGuarded.Error()) {
					t.Fatalf("project alias bypassed guard: %v", err)
				}
				return
			}
			request := &controllerv1.CreateMigrationRollbackRequest{OperationId: parent.TaskID, DeploySource: true}
			switch choice {
			case "resume":
				if before.Migration.SourceGuarded || !before.Migration.GetResumeSource().GetEnabled() || before.Retry.Enabled {
					t.Fatalf("expected confirmed resume only: %v", before)
				}
				if _, err := api.CreateMigrationRollback(ctx, request); err != nil {
					t.Fatal(err)
				}
				if _, err := api.CreateMigrationRollback(ctx, request); err == nil {
					t.Fatal("duplicate resume admitted")
				}
			case "repush":
				if before.Migration.SourceGuarded || !before.Retry.Enabled {
					t.Fatalf("expected publication retry after local cutover: %v", before)
				}
				if _, err := api.RetryOperation(ctx, &controllerv1.RetryOperationRequest{OperationId: response.OperationId}); err != nil {
					t.Fatal(err)
				}
			default:
				if !before.Migration.SourceGuarded || !before.Migration.GetAcknowledgeMigration().GetEnabled() || !before.Retry.Enabled {
					t.Fatalf("missing recovery actions: %v", before)
				}
				if _, err := api.CreateMigrationRollback(ctx, request); err == nil {
					t.Fatal("unsafe source resume")
				}
				for _, kind := range []task.Type{task.TypeDeploy, task.TypeRestart, task.TypeUpdate, task.TypeRestore, task.TypeMigrate} {
					if _, err := seedAttempt(ctx, db, task.Attempt{Type: kind, NodeID: "main", Source: task.SourceAutoDeploy, ServiceName: "app"}); !errors.Is(err, store.ErrMigrationGuarded) {
						t.Fatalf("guard missed %s: %v", kind, err)
					}
				}
				for _, kind := range []task.Type{task.TypeDockerStart, task.TypeDockerRestart} {
					if _, err := seedAttempt(ctx, db, task.Attempt{Type: kind, NodeID: "main", Plan: task.Plan{DockerMutation: task.DockerMutation{ID: "container"}}, Source: task.SourceCLI}); err != nil {
						t.Fatal(err)
					}
					docker := acceptNodeTask(t, ctx, db, "main")
					if err := db.AuthorizeContainerStartup(ctx, docker.TaskID, docker.ExecutionID, "main", "app"); !errors.Is(err, store.ErrMigrationGuarded) {
						t.Fatalf("guard allowed %s", kind)
					}
					if err := db.AuthorizeContainerStartup(ctx, docker.TaskID, docker.ExecutionID, "main", "other"); err != nil {
						t.Fatal(err)
					}
					if err := db.CompleteTaskExecution(ctx, docker.TaskID, docker.ExecutionID, task.StatusSucceeded, time.Now(), ""); err != nil {
						t.Fatal(err)
					}
				}
				switch choice {
				case "acknowledge":
					if _, err := api.ResolveOperationConfirmation(ctx, &controllerv1.ResolveOperationConfirmationRequest{OperationId: parent.TaskID, Decision: controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_APPROVE}); err == nil {
						t.Fatal("approve unlocked source")
					}
					rpc := connect.NewServer(rpcutil.NewServerBearerAuthInterceptor(func(string) (string, error) { return "operator", nil }))
					controllerv1connect.RegisterOperationServiceHandler(rpc, api)
					mux := http.NewServeMux()
					connecthttp.Mount(mux, rpc)
					server := httptest.NewServer(mux)
					defer server.Close()
					client := controllerv1connect.NewOperationServiceClient(connect.NewClient(connecthttp.NewTransport(server.Client(), server.URL), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
					ack := &controllerv1.ResolveOperationConfirmationRequest{OperationId: parent.OperationID, Decision: controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_ACKNOWLEDGE_MIGRATION_RECONCILED}
					writeTopology("other")
					if _, err := client.ResolveOperationConfirmation(ctx, ack); connect.CodeOf(err) != connect.CodeFailedPrecondition {
						t.Fatalf("acknowledged without selecting the source: %v", err)
					}
					writeTopology("main, other")
					if _, err := client.ResolveOperationConfirmation(ctx, ack); err != nil {
						t.Fatal(err)
					}
					if _, err := client.ResolveOperationConfirmation(ctx, ack); connect.CodeOf(err) != connect.CodeFailedPrecondition {
						t.Fatalf("stale acknowledgment: %v", err)
					}
					if after := state(); after.Migration.SourceGuarded || after.Migration.ReconciledBy != "operator" || after.GetRetry().GetEnabled() {
						t.Fatalf("guard release: %v", after)
					}
					return
				case "manual-git":
					writeTopology("other")
					if !state().Migration.SourceGuarded {
						t.Fatal("removed guard without declaring target")
					}
					writeTopology("other, edge")
					if !state().Migration.SourceGuarded {
						t.Fatal("topology alone released source")
					}
					if err := db.UpsertTaskStep(ctx, task.Step{TaskID: parent.TaskID, StepName: task.StepCloudflareTunnelSync, Status: task.StatusSucceeded}); err != nil {
						t.Fatal(err)
					}
					topology, err := db.MigratingTunnelTargets(ctx)
					if err != nil || !slices.Equal(topology["app"], p.Migration.FinalNodes) {
						t.Fatalf("lost pending tunnel topology: %v, %v", topology, err)
					}
					return
				}
				writeTopology("other, main")
				if state().Retry.Enabled {
					t.Fatal("external service edit did not block retry")
				}
				writeTopology("main, other")
				if _, err := api.RetryOperation(ctx, &controllerv1.RetryOperationRequest{OperationId: response.OperationId}); err != nil {
					t.Fatal(err)
				}
				if _, err := api.RetryOperation(ctx, &controllerv1.RetryOperationRequest{OperationId: parent.TaskID}); err == nil {
					t.Fatal("duplicate retry admitted")
				}
			}
			if strings.HasPrefix(scenario, "pending-") {
				if err := db.RecoverControllerAttempts(ctx, time.Now()); err != nil {
					t.Fatal(err)
				}
				for _, kind := range []task.Type{task.TypeMigrate, task.TypeMigrateRollback} {
					if _, err := db.ClaimNextPendingTaskOfType(ctx, kind, time.Now()); !errors.Is(err, store.ErrNoPendingTask) {
						t.Fatalf("claim after restart: %s %v", kind, err)
					}
				}
				if choice == "retry" && !state().Migration.SourceGuarded {
					t.Fatal("interrupted retry released the source guard")
				}
				return
			}
			want := []task.Type{task.TypeMigrate}
			if choice == "resume" {
				want = append(want, task.TypeRestart)
			}
			for i, kind := range want {
				node := "edge"
				if i > 0 {
					node = "main"
				}
				if err := executor.advance(ctx); err != nil {
					t.Fatal(err)
				}
				c, err := db.ClaimNextPendingTaskForNode(ctx, node, time.Now(), time.Now().Add(time.Minute))
				if err != nil || c.Type != kind {
					t.Fatalf("unexpected recovery child %s: %v", c.Type, err)
				}
				cp := c.Plan
				if cp.Migration.VerifyReady != (choice != "resume") || cp.Migration.Resume != (choice == "resume") {
					t.Fatal("unsafe recovery plan")
				}
				if err := db.AcknowledgeTaskExecution(ctx, c.TaskID, c.ExecutionID, time.Now(), time.Now().Add(time.Minute)); err != nil {
					t.Fatal(err)
				}
				if err := db.CompleteTaskExecution(ctx, c.TaskID, c.ExecutionID, task.StatusSucceeded, time.Now(), ""); err != nil {
					t.Fatal(err)
				}
			}
			if err := executor.advance(ctx); err != nil {
				t.Fatal(err)
			}
			after := state()
			if after.Migration.SourceGuarded || after.Migration.GetResumeSource().GetEnabled() {
				t.Fatalf("stale migration state: %v", after)
			}
			if choice != "resume" {
				if choice == "repush" && after.Attempts[len(after.Attempts)-1].ResultRevision != topologyRevision {
					t.Fatalf("unrelated commit changed the migration result: %v", after)
				}
				if len(after.Attempts) != 2 || after.Round != 2 || after.Status != controllerv1.TaskStatus_TASK_STATUS_SUCCEEDED {
					t.Fatal("retry split the operation")
				}
				other, err := db.GetServiceInstanceSnapshot(ctx, "app", "other")
				if err != nil || serviceVersion(other, desiredVersion{p.ServiceDir, p.Fingerprint}).Status != versionPending || other.AppliedFingerprint != fp {
					t.Fatalf("other node changed: %v", err)
				}
				if _, err := requireCurrentVersion(ctx, db, "app", "edge", desiredVersion{p.ServiceDir, p.Fingerprint}); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestMigrationDetailsUseDelegatedSnapshot(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, cfg := newMigrateAdmissionFixture(t)
	catalog := newCatalogWorkspace(db, cfg)
	api := &taskServer{db: db, cfg: cfg, availableNodeIDs: catalog.availableNodeIDs, catalog: catalog}
	result, err := (*serviceCommandServer)(api.serviceCommands()).MigrateService(ctx, &controllerv1.MigrateServiceRequest{ServiceName: "app", SourceNodeId: "main", TargetNodeId: "edge"})
	if err != nil {
		t.Fatal(err)
	}
	parent, err := db.ClaimNextPendingTaskOfType(ctx, task.TypeMigrate, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	before, err := db.GetOperation(ctx, result.OperationId)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.DelegateStep(ctx, task.Attempt{ParentTaskID: parent.TaskID, ParentStep: task.StepComposeUp, NodeID: "edge", Type: task.TypeDeploy, ServiceName: "app"})
	if err != nil {
		t.Fatal(err)
	}
	previous, err := api.operationDetail(ctx, before)
	if err != nil || previous.Migration.TargetMayHaveWrites || len(previous.Attempts[0].Steps) != 0 {
		t.Fatalf("old snapshot saw new deployment: %v %v", previous, err)
	}
	current, err := api.GetOperation(ctx, &controllerv1.GetOperationRequest{Id: result.OperationId})
	if err != nil || !current.Migration.TargetMayHaveWrites || len(current.Attempts[0].Steps) != 1 || current.Attempts[0].Steps[0].Delegated == nil {
		t.Fatalf("missing deployment: %v %v", current, err)
	}
}
