package controller

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
	backupcfg "forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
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
			server := &serviceCommandServer{db: db, cfg: cfg, availableNodeIDs: configuredNodeIDs(cfg)}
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
				records, _, err := db.ListTasks(ctx, nil, []string{"app"}, nil, []string{string(task.TypeBackup)}, nil, nil, nil, nil, 1, 50)
				if err != nil {
					t.Fatal(err)
				}
				matched := 0
				for _, summary := range records {
					attempts, err := db.OperationAttempts(ctx, summary.TaskID, 0)
					if err != nil || len(attempts) != 1 {
						t.Fatalf("expected one backup attempt: %v", err)
					}
					record := attempts[0]
					if record.Source != source {
						continue
					}
					matched++
					params := mustTaskParams(t, record.ParamsJSON)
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
			if err := runScheduledTasksPass(ctx, db, cfg, configuredNodeIDs(cfg), newTaskQueueNotifier(), time.Now().UTC()); err != nil {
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
			detail, err := db.GetTask(ctx, response.GetTaskId())
			if err != nil {
				t.Fatal(err)
			}
			if names := mustTaskParams(t, detail.Record.ParamsJSON).DataNames; !slices.Equal(names, []string{"physical"}) {
				t.Fatalf("migration selected %v", names)
			}
			runGit(t, cfg.RepoDir, "commit", "--allow-empty", "-m", "advance HEAD after migration admission")
			if err := db.TransitionTaskStatus(ctx, detail.Record.TaskID, task.StatusPending, task.StatusRunning, ""); err != nil {
				t.Fatal(err)
			}
			executor := &controllerTaskExecutor{db: db, cfg: cfg, availableNodeIDs: configuredNodeIDs(cfg), taskResults: newTaskResultNotifier(), repoMu: &sync.Mutex{}}
			done := make(chan struct{})
			var executionErr error
			go func() {
				executionErr = executor.executeMigrateTask(ctx, detail.Record)
				close(done)
			}()
			defer func() { cancel(); <-done }()
			seen := map[task.StepName]bool{}
			ticker := time.NewTicker(5 * time.Millisecond)
			defer ticker.Stop()
			for len(seen) < 6 {
				select {
				case <-done:
					t.Fatalf("early exit: %v", executionErr)
				case <-ctx.Done():
					t.Fatal("migration did not create backup, restore, and deploy children")
				case <-ticker.C:
				}
				records, err := db.ListTaskChildren(ctx, detail.Record.TaskID)
				if err != nil {
					t.Fatal(err)
				}
				for _, child := range records {
					if child.Status != task.StatusPending {
						continue
					}
					wantRevision := detail.Record.RepoRevision
					if child.NodeID == "main" {
						wantRevision = mustTaskParams(t, detail.Record.ParamsJSON).AppliedRevision
					}
					if child.RepoRevision != wantRevision {
						t.Fatalf("child revision %s != pinned %s", child.RepoRevision, wantRevision)
					}
					params := mustTaskParams(t, child.ParamsJSON)
					step := task.StepName(params.Migration.Step)
					if seen[step] {
						t.Fatalf("duplicate step: %v", step)
					}
					child = acceptMigrationChild(t, ctx, db, child.NodeID)
					if err := validateServiceTaskVersion(ctx, db, child, params); err != nil {
						t.Fatalf("%s validation: %v", step, err)
					}
					switch child.Type {
					case task.TypeMigrate, task.TypeStop:
						if child.Type == task.TypeStop && (!seen[task.StepInit] || !seen[task.StepRender]) {
							t.Fatal("stopped before preflight")
						}
						if child.NodeID == "main" {
							if err := db.RecordMigrationEvidence(ctx, child.TaskID, child.ExecutionID, child.NodeID, backupcfg.MigrationEvidence{WasRunning: true, Digest: "source"}); err != nil {
								t.Fatal(err)
							}
						}
					case task.TypeBackup:
						if !seen[task.StepComposeDown] {
							t.Fatal("backup before stop")
						}

						content, err := buildBackupRuntimePayload(cfg, child.ServiceName, child.NodeID, child.RepoRevision, params)
						if err != nil {
							t.Fatal(err)
						}
						var payload backupcfg.RuntimeConfig
						if err := json.Unmarshal([]byte(content), &payload); err != nil {
							t.Fatal(err)
						}
						if !slices.Equal(params.DataNames, []string{"physical"}) || len(payload.Items) != 1 || payload.Items[0].Name != "physical" || payload.Items[0].Strategy != "files.copy_after_stop" || payload.Items[0].Provider != backupProviderRustic || !slices.Equal(payload.Items[0].Include, []string{"app_pgdata"}) {
							t.Fatalf("unexpected migration backup: params=%+v payload=%+v", params, payload)
						}
						if err := db.UpsertBackupRecord(ctx, store.BackupDetail{BackupID: child.TaskID, TaskID: child.TaskID, ServiceName: "app", NodeID: "main", DataName: "physical", Status: string(task.StatusSucceeded), ArtifactRef: "snapshot-physical", SourceRevision: params.AppliedRevision, SourceFingerprint: params.AppliedFingerprint}); err != nil {
							t.Fatal(err)
						}
					case task.TypeRestore:
						content, err := buildRestoreRuntimePayload(cfg, child.ServiceName, child.NodeID, child.RepoRevision, params)
						if err != nil {
							t.Fatal(err)
						}
						var payload backupcfg.RestoreConfig
						if err := json.Unmarshal([]byte(content), &payload); err != nil {
							t.Fatal(err)
						}
						if len(payload.Items) != 1 || payload.Items[0].Name != "physical" || payload.Items[0].Strategy != "files.copy" || payload.Items[0].ArtifactRef != "snapshot-physical" {
							t.Fatalf("unexpected migration restore: %+v", payload)
						}
						if payload.Plan.Mode != backupcfg.ModeBackupConfig || payload.Plan.Action != backupcfg.ActionMigration {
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
						if params.PublishService || params.Migration.TargetDigest != "target" || !slices.Equal(params.Migration.FinalNodes, []string{"edge"}) {
							t.Fatalf("migration must own publication and deploy the final topology: %+v", params)
						}
						if err := db.UpsertTaskStep(ctx, task.StepRecord{TaskID: child.TaskID, StepName: task.StepRender, Status: task.StatusSucceeded}); err != nil {
							t.Fatal(err)
						}
					default:
						t.Fatalf("unexpected child type: %s", child.Type)
					}
					seen[step] = true
					if err := db.CompleteTaskExecution(ctx, child.TaskID, child.ExecutionID, task.StatusSucceeded, time.Now().UTC(), ""); err != nil {
						t.Fatal(err)
					}
					notifyTaskResult(executor.taskResults, child.TaskID)
				}
			}
			<-done
			if executionErr != nil {
				t.Fatal(executionErr)
			}
			finished, err := db.GetTask(ctx, detail.Record.TaskID)
			if err != nil || finished.Record.Status != task.StatusSucceeded || finished.Record.ResultRevision == "" {
				t.Fatalf("migration did not complete automatically: %+v, %v", finished.Record, err)
			}
			fp := mustTaskParams(t, detail.Record.ParamsJSON).Fingerprint
			if _, err := requireCurrentVersion(ctx, db, "app", "edge", desiredVersion{"app", fp}); err != nil {
				t.Fatal(err)
			}
			page, err := (&taskServer{db: db}).GetTask(ctx, &controllerv1.GetTaskRequest{TaskId: detail.Record.OperationID})
			if err != nil || !slices.ContainsFunc(page.GetSteps(), func(step *controllerv1.TaskStepSummary) bool {
				return step.GetStepName() == protoTaskStepName(task.StepComposeUp) && len(step.GetSteps()) == 1 && step.GetSteps()[0].GetStepName() == protoTaskStepName(task.StepRender)
			}) {
				t.Fatalf("target deployment steps not visible on migration: %+v, %v", page, err)
			}
			_, count, err := db.ListTasks(ctx, nil, nil, nil, nil, nil, nil, nil, nil, 1, 10)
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
		server := &serviceCommandServer{db: db, cfg: cfg, availableNodeIDs: configuredNodeIDs(cfg)}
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
		if response.GetTaskId() == "" {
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
		childTasks, _, err := db.ListTasks(ctx, nil, []string{"app"}, []string{"edge"}, nil, nil, nil, nil, nil, 1, 50)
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

		server := &serviceCommandServer{db: db, cfg: cfg, availableNodeIDs: configuredNodeIDs(cfg)}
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
		if _, err := db.CreateTaskIfNoActiveServiceInstanceTask(ctx, task.Record{
			Type: task.TypeDeploy, Source: task.SourceCLI, ServiceName: "app", NodeID: "main", Status: task.StatusPending,
		}); err != nil {
			t.Fatal(err)
		}

		server := &serviceCommandServer{db: db, cfg: cfg, availableNodeIDs: configuredNodeIDs(cfg)}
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

func acceptMigrationChild(t *testing.T, ctx context.Context, db *store.DB, node string) task.Record {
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

func TestMigrationRejectsUnsafeData(t *testing.T) {
	db, cfg := newMigrateAdmissionFixture(t)
	server := &serviceCommandServer{db: db, cfg: cfg, availableNodeIDs: configuredNodeIDs(cfg)}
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
		if err := os.WriteFile(filepath.Join(cfg.RepoDir, "app", repo.MetaFileName), []byte(meta), 0600); err != nil {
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
	for _, choice := range []string{"retry", "repush", "acknowledge", "manual-git", "failed-start", "interrupted", "resume"} {
		t.Run(choice, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			db, cfg := newMigrateAdmissionFixture(t)
			cfg.Nodes = append(cfg.Nodes, config.NodeConfig{ID: "other"})
			path := filepath.Join(cfg.RepoDir, "app", repo.MetaFileName)
			writeTopology := func(nodes string) {
				t.Helper()
				if err := os.WriteFile(path, []byte("name: app\nnodes: ["+nodes+"]\n"), 0600); err != nil {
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
			api := &taskServer{db: db, cfg: cfg, availableNodeIDs: configuredNodeIDs(cfg), repoMu: &sync.Mutex{}, taskResults: newTaskResultNotifier()}
			executor := &controllerTaskExecutor{db: db, cfg: cfg, availableNodeIDs: api.availableNodeIDs, repoMu: api.repoMu, taskResults: api.taskResults}
			reports := &agentReportServer{db: db, cfg: cfg}
			response, err := api.serviceCommands().MigrateService(ctx, &controllerv1.MigrateServiceRequest{ServiceName: "app", SourceNodeId: "main", TargetNodeId: "edge"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.CreateTaskIfNoActiveServiceInstanceTask(ctx, task.Record{ServiceName: "app", NodeID: "other", Type: task.TypeDeploy, Source: task.SourceAutoDeploy}); err == nil {
				t.Fatal("migration owner did not lock the service")
			}
			parent, err := db.ClaimNextPendingTaskOfType(ctx, task.TypeMigrate, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			p := mustTaskParams(t, parent.ParamsJSON)
			if !slices.Equal(p.Migration.FinalNodes, []string{"edge", "other"}) || len(p.Migration.Items) != 0 {
				t.Fatal("wrong final topology or config-only plan")
			}
			p.Migration.Source = backupcfg.MigrationEvidence{WasRunning: true, Digest: "stopped"}
			encoded, err := json.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			if err := db.UpdateTaskParamsJSON(ctx, parent.TaskID, string(encoded)); err != nil {
				t.Fatal(err)
			}
			simulate := func(kind task.Type, node string) task.Record {
				t.Helper()
				if _, err := db.CreateTaskIfNoActiveServiceInstanceTask(ctx, task.Record{ServiceName: "app", NodeID: node, ParentTaskID: parent.TaskID, Type: kind, RepoRevision: parent.RepoRevision, ParamsJSON: string(encoded), Source: task.SourceCLI}); err != nil {
					t.Fatal(err)
				}
				child := acceptMigrationChild(t, ctx, db, node)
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
				if err := reports.authorizeMigrationStep(ctx, child, workflowStepForChild(kind)); err != nil {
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
				if err := db.UpsertTaskStep(ctx, task.StepRecord{TaskID: parent.TaskID, StepName: workflowStepForChild(kind), Status: status}); err != nil {
					t.Fatal(err)
				}
				return child
			}
			simulate(task.TypeStop, "main")
			if choice != "resume" {
				simulate(task.TypeDeploy, "edge")
			}
			var topologyRevision string
			if choice == "repush" {
				if err := executor.persistMigratedTargetNodes(ctx, parent, p); err != nil {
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
				if err := db.FailInterruptedMigrations(ctx, time.Now()); err != nil {
					t.Fatal(err)
				}
			} else if err := db.CompleteTask(ctx, parent.TaskID, task.StatusFailed, time.Now(), "injected failure"); err != nil {
				t.Fatal(err)
			}
			state := func() *controllerv1.GetTaskResponse {
				t.Helper()
				d, err := api.GetTask(ctx, &controllerv1.GetTaskRequest{TaskId: response.OperationId})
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
				if err != nil || stop.NodeID != "edge" || mustTaskParams(t, stop.ParamsJSON).StopProject != "app" {
					t.Fatalf("guarded target stop: %+v %v", stop, err)
				}
				runGit(t, cfg.RepoDir, "mv", "app", "moved")
				if err := os.WriteFile(filepath.Join(cfg.RepoDir, "moved", repo.MetaFileName), []byte("name: renamed\nnodes: [main]\nproject_name: app\n"), 0600); err != nil {
					t.Fatal(err)
				}
				runGit(t, cfg.RepoDir, "commit", "-am", "rename service and directory")
				if _, err := api.serviceCommands().createServiceTaskWithOptions(ctx, "renamed", []string{"main"}, task.TypeDeploy, nil, serviceTaskCreateOptions{}); err == nil || !strings.Contains(err.Error(), store.ErrMigrationGuarded.Error()) {
					t.Fatalf("project alias bypassed guard: %v", err)
				}
				return
			}
			request := &controllerv1.CreateMigrationRollbackRequest{TaskId: parent.TaskID, DeploySource: true}
			if choice == "resume" {
				if before.Migration.SourceGuarded || !before.Migration.GetResumeSource().GetEnabled() || before.Retry.Enabled {
					t.Fatalf("expected confirmed resume only: %v", before)
				}
				if _, err := api.CreateMigrationRollback(ctx, request); err != nil {
					t.Fatal(err)
				}
				if _, err := api.CreateMigrationRollback(ctx, request); err == nil {
					t.Fatal("duplicate resume admitted")
				}
			} else if choice == "repush" {
				if before.Migration.SourceGuarded || !before.Retry.Enabled {
					t.Fatalf("expected publication retry after local cutover: %v", before)
				}
				if _, err := api.RunTaskAgain(ctx, &controllerv1.RunTaskAgainRequest{TaskId: response.OperationId}); err != nil {
					t.Fatal(err)
				}
			} else {
				if !before.Migration.SourceGuarded || !before.Migration.GetAcknowledgeMigration().GetEnabled() || !before.Retry.Enabled {
					t.Fatalf("missing recovery actions: %v", before)
				}
				if _, err := api.CreateMigrationRollback(ctx, request); err == nil {
					t.Fatal("unsafe source resume")
				}
				for _, kind := range []task.Type{task.TypeDeploy, task.TypeRestart, task.TypeUpdate, task.TypeRestore, task.TypeMigrate} {
					if _, err := db.CreateTask(ctx, task.Record{Type: kind, NodeID: "main", Source: task.SourceAutoDeploy, ServiceName: "app"}); !errors.Is(err, store.ErrMigrationGuarded) {
						t.Fatalf("guard missed %s: %v", kind, err)
					}
				}
				for _, kind := range []task.Type{task.TypeDockerStart, task.TypeDockerRestart} {
					if _, err := db.CreateTask(ctx, task.Record{Type: kind, NodeID: "main", ParamsJSON: `{"id":"container"}`, Source: task.SourceCLI}); err != nil {
						t.Fatal(err)
					}
					docker := acceptMigrationChild(t, ctx, db, "main")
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
					if _, err := api.ResolveTaskConfirmation(ctx, &controllerv1.ResolveTaskConfirmationRequest{TaskId: parent.TaskID, Decision: controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_APPROVE}); err == nil {
						t.Fatal("approve unlocked source")
					}
					rpc := connect.NewServer(rpcutil.NewServerBearerAuthInterceptor(func(string) (string, error) { return "operator", nil }))
					controllerv1connect.RegisterTaskServiceHandler(rpc, api)
					mux := http.NewServeMux()
					connecthttp.Mount(mux, rpc)
					server := httptest.NewServer(mux)
					defer server.Close()
					client := controllerv1connect.NewTaskServiceClient(connect.NewClient(connecthttp.NewTransport(server.Client(), server.URL), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
					ack := &controllerv1.ResolveTaskConfirmationRequest{TaskId: parent.OperationID, Decision: controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_ACKNOWLEDGE_MIGRATION_RECONCILED}
					writeTopology("other")
					if _, err := client.ResolveTaskConfirmation(ctx, ack); connect.CodeOf(err) != connect.CodeFailedPrecondition {
						t.Fatalf("acknowledged without selecting the source: %v", err)
					}
					writeTopology("main, other")
					if _, err := client.ResolveTaskConfirmation(ctx, ack); err != nil {
						t.Fatal(err)
					}
					if _, err := client.ResolveTaskConfirmation(ctx, ack); connect.CodeOf(err) != connect.CodeFailedPrecondition {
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
					if err := db.UpsertTaskStep(ctx, task.StepRecord{TaskID: parent.TaskID, StepName: task.StepCloudflareTunnelSync, Status: task.StatusSucceeded}); err != nil {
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
				if _, err := api.RunTaskAgain(ctx, &controllerv1.RunTaskAgainRequest{TaskId: response.OperationId}); err != nil {
					t.Fatal(err)
				}
				if _, err := api.RunTaskAgain(ctx, &controllerv1.RunTaskAgainRequest{TaskId: parent.TaskID}); err == nil {
					t.Fatal("duplicate retry admitted")
				}
			}
			done := make(chan error, 1)
			go func() { done <- executor.runNextPendingTask(ctx) }()
			want := []task.Type{task.TypeMigrate}
			if choice == "resume" {
				want = append(want, task.TypeRestart)
			}
			for i, kind := range want {
				node := "edge"
				if i > 0 {
					node = "main"
				}
				for {
					select {
					case err := <-done:
						t.Fatalf("unexpected early exit: %v", err)
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					case <-time.After(10 * time.Millisecond):
					}
					c, err := db.ClaimNextPendingTaskForNode(ctx, node, time.Now(), time.Now().Add(time.Minute))
					if errors.Is(err, store.ErrNoPendingTask) {
						continue
					}
					if err != nil || c.Type != kind {
						t.Fatalf("unexpected recovery child %s: %v", c.Type, err)
					}
					cp := mustTaskParams(t, c.ParamsJSON)
					if cp.Migration.VerifyReady != (choice != "resume") || cp.Migration.Resume != (choice == "resume") {
						t.Fatal("unsafe recovery plan")
					}
					if err := db.AcknowledgeTaskExecution(ctx, c.TaskID, c.ExecutionID, time.Now(), time.Now().Add(time.Minute)); err != nil {
						t.Fatal(err)
					}
					if err := db.CompleteTaskExecution(ctx, c.TaskID, c.ExecutionID, task.StatusSucceeded, time.Now(), ""); err != nil {
						t.Fatal(err)
					}
					notifyTaskResult(api.taskResults, c.TaskID)
					break
				}
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			after := state()
			if after.Migration.SourceGuarded || after.Migration.GetResumeSource().GetEnabled() {
				t.Fatalf("stale migration state: %v", after)
			}
			if choice != "resume" {
				if choice == "repush" && after.ResultRevision != topologyRevision {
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
