package controller

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/repo"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestRestoreBackupPinnedCutover(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	cfg := &config.ControllerConfig{RepoDir: t.TempDir(), LogDir: t.TempDir(), Nodes: []config.NodeConfig{{ID: "main"}}}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(cfg.LogDir, "tasks"), 0o750))
	createGitRepoWithContent(t, cfg.RepoDir, map[string]string{
		"app/README.md": "v1",
		"app/composia-meta.yaml": `name: app
nodes: [main]
data_protect:
  data:
    - name: data
      backup: {strategy: files.copy, include: [vol, ./dir]}
      restore: {strategy: files.copy, include: [vol, ./dir]}
    - name: media
      backup: {strategy: files.copy, include: [media]}
      restore: {strategy: files.copy, include: [media]}
    - name: db
      backup: {strategy: database.pgdumpall, service: postgres}
      restore: {strategy: database.pgimport, service: postgres}
backup:
  data: [{name: data}, {name: db}, {name: media}]
`,
		"rustic/composia-meta.yaml": "name: rustic\nnodes: [main]\ninfra:\n  rustic:\n    compose_service: rustic\n",
	})
	must(db.SyncControllerConfig(ctx, []string{"main"}, map[string][]string{"app": {"main"}, "rustic": {"main"}}))
	now := time.Now().UTC()
	must(db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: now}))
	v1 := currentRevision(t, cfg.RepoDir)
	fp := seedAppliedService(t, db, cfg.RepoDir, "app")
	seedAppliedService(t, db, cfg.RepoDir, "rustic")
	nodes := configuredNodeIDs(cfg)
	commands := &serviceCommands{db: db, cfg: cfg, availableNodeIDs: nodes}
	api := &backupServer{db: db, cfg: cfg, availableNodeIDs: nodes}
	tasks := &taskServer{db: db, cfg: cfg}
	rpc := connect.NewServer(rpcutil.NewServerBearerAuthInterceptor(func(string) (string, error) { return "main", nil }))
	agentv1connect.RegisterAgentReportServiceHandler(rpc, &agentReportServer{db: db, cfg: cfg})
	agentv1connect.RegisterBundleServiceHandler(rpc, &bundleServer{db: db, cfg: cfg})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpc, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()
	client := connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken))
	reports := agentv1connect.NewAgentReportServiceClient(client)
	bundles := agentv1connect.NewBundleServiceClient(client)
	claim := func(id string) string {
		t.Helper()
		r, err := db.ClaimNextPendingTaskForNode(ctx, "main", now, now.Add(time.Minute))
		must(err)
		if r.TaskID != id {
			t.Fatal("wrong task")
		}
		must(db.AcknowledgeTaskExecution(ctx, id, r.ExecutionID, now, now.Add(time.Minute)))
		return r.ExecutionID
	}
	source, err := commands.createServiceTaskWithOptions(ctx, "app", nil, task.TypeBackup, []string{"data", "db", "media"}, serviceTaskCreateOptions{})
	must(err)
	exec := claim(source.TaskID)
	for _, name := range []string{"data", "db", "media"} {
		_, err = reports.ReportBackupResult(ctx, &agentv1.ReportBackupResultRequest{AttemptId: source.TaskID, ExecutionId: exec, DataName: name, Status: "succeeded", ArtifactRef: "snapshot-" + name, StartedAt: timestamppb.New(now), FinishedAt: timestamppb.New(now)})
		must(err)
	}
	must(db.CompleteTaskExecution(ctx, source.TaskID, exec, task.StatusSucceeded, now, ""))
	req := &controllerv1.RestoreBackupRequest{NodeId: "main", BackupId: source.TaskID + ":data"}
	commit := func(content string) {
		must(os.WriteFile(filepath.Join(cfg.RepoDir, "app", "README.md"), []byte(content), 0o600))
		runGit(t, cfg.RepoDir, "commit", "-am", content)
	}
	const meta = "app/composia-meta.yaml"
	content, err := repo.ReadFile(cfg.RepoDir, meta)
	must(err)
	_, err = repo.WriteFile(cfg.RepoDir, meta, strings.ReplaceAll(content.Content, "media", "photos")+"project_name: replacement\n")
	must(err)
	commit("v2")
	info, err := api.GetBackup(ctx, &controllerv1.GetBackupRequest{BackupId: req.BackupId})
	must(err)
	if info.SourceRevision != v1 || info.SourceFingerprint != fp || len(info.RestoreTargets) != 1 || info.RestoreTargets[0].ModeRequired {
		t.Fatal("pending edits influenced restore target")
	}
	choices := info.RestoreTargets[0].AdditionalItems
	if info.SourceStrategy != "files.copy" || len(choices) != 1 || choices[0].BackupId != source.TaskID+":media" || choices[0].DataName != "media" || len(choices[0].Modes) != 2 {
		t.Fatalf("unexpected file selection: %v", info)
	}
	pgInfo, err := api.GetBackup(ctx, &controllerv1.GetBackupRequest{BackupId: source.TaskID + ":db"})
	must(err)
	if pgInfo.SourceStrategy != "database.pgdumpall" || len(pgInfo.RestoreTargets) != 1 || len(pgInfo.RestoreTargets[0].AdditionalItems) != 0 {
		t.Fatalf("expected single-item PostgreSQL import: %v", pgInfo)
	}
	v2 := currentRevision(t, cfg.RepoDir)
	seedAppliedService(t, db, cfg.RepoDir, "app")
	commit("v3")
	info, err = api.GetBackup(ctx, &controllerv1.GetBackupRequest{BackupId: req.BackupId})
	must(err)
	if len(info.RestoreTargets) != 1 || !info.RestoreTargets[0].ModeRequired {
		t.Fatalf("missing explicit mode choice: %v", info)
	}
	choices = info.RestoreTargets[0].AdditionalItems
	if len(choices) != 1 || len(choices[0].Modes) != 1 || choices[0].Modes[0] != backup.ModeBackupConfig {
		t.Fatalf("incompatible item offered for data_only: %v", choices)
	}
	if _, err := api.RestoreBackup(ctx, req); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal("mismatch accepted without mode")
	}
	pg, err := api.RestoreBackup(ctx, &controllerv1.RestoreBackupRequest{BackupId: source.TaskID + ":db", NodeId: "main"})
	must(err)
	if pg.RepoRevision != v2 {
		t.Fatal("import did not use target version")
	}
	must(db.CompleteTaskExecution(ctx, pg.AttemptId, claim(pg.AttemptId), task.StatusSucceeded, now, ""))
	req.Mode = backup.ModeBackupConfig
	req.AdditionalBackupIds = []string{source.TaskID + ":db"}
	if _, err := api.RestoreBackup(ctx, req); err == nil {
		t.Fatal("mixed import accepted")
	}
	req.AdditionalBackupIds = []string{choices[0].BackupId}
	req.Mode = backup.ModeDataOnly
	if _, err := api.RestoreBackup(ctx, req); err == nil {
		t.Fatal("incompatible batch accepted")
	}
	req.Mode = backup.ModeBackupConfig
	for _, rollback := range []bool{true, false} {
		created, err := api.RestoreBackup(ctx, req)
		must(err)
		id := created.AttemptId
		exec = claim(id)
		reportStep := func(execution string, name controllerv1.TaskStepName, status controllerv1.TaskStatus) error {
			_, err := reports.ReportStep(ctx, &agentv1.ReportStepRequest{AttemptId: id, ExecutionId: execution, StepName: name, Status: status})
			return err
		}
		startExecution := func() {
			t.Helper()
			must(reportStep(exec, controllerv1.TaskStepName_TASK_STEP_NAME_RENDER, controllerv1.TaskStatus_TASK_STATUS_RUNNING))
			must(reportStep(exec, controllerv1.TaskStepName_TASK_STEP_NAME_RENDER, controllerv1.TaskStatus_TASK_STATUS_SUCCEEDED))
			must(reportStep(exec, controllerv1.TaskStepName_TASK_STEP_NAME_RESTORE, controllerv1.TaskStatus_TASK_STATUS_RUNNING))
		}
		startExecution()
		for _, previous := range []bool{true, false} {
			stream, err := bundles.GetServiceBundle(ctx, &agentv1.GetServiceBundleRequest{AttemptId: id, ExecutionId: exec, RestorePrevious: previous})
			must(err)
			want := v1
			if previous {
				want = v2
			}
			first, err := stream.Receive()
			must(err)
			if first.RepoRevision != want {
				t.Fatalf("wrong bundle revision: %s", first.RepoRevision)
			}
			for err == nil {
				_, err = stream.Receive()
			}
			if !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			_ = stream.Close()
		}
		progress := &agentv1.RestoreProgress{ExistingVolumes: []string{"vol"}, WasRunning: true}
		checkpoint := func(sequence uint32, phase, state string) error {
			progress.Sequence, progress.Phase, progress.Targets = sequence, phase, map[string]string{"vol": state, "./dir": state, "media": state}
			_, err := reports.ReportStep(ctx, &agentv1.ReportStepRequest{AttemptId: id, ExecutionId: exec, StepName: controllerv1.TaskStepName_TASK_STEP_NAME_RESTORE, Status: controllerv1.TaskStatus_TASK_STATUS_RUNNING, RestoreProgress: progress})
			return err
		}
		must(checkpoint(1, "staging", "pending"))
		must(checkpoint(1, "staging", "pending"))
		if checkpoint(2, "cutover", "staged") == nil {
			t.Fatal("unprotected cutover")
		}
		progress.RollbackRefs = map[string]string{"vol": "snapshot-data"}
		if checkpoint(2, "cutover", "staged") == nil {
			t.Fatal("source as rollback material")
		}
		progress.RollbackRefs["vol"] = "rollback-only"
		must(checkpoint(2, "cutover", "staged"))
		must(checkpoint(3, "switched", "switched"))
		status, summary := task.StatusSucceeded, ""
		if !rollback {
			status, summary = task.StatusFailed, "startup failed"
		}
		for range 2 {
			must(db.CompleteTaskExecution(ctx, id, exec, status, now, summary))
		}
		detail, err := tasks.GetOperation(ctx, &controllerv1.GetOperationRequest{Id: id})
		must(err)
		if detail.Status != controllerv1.TaskStatus_TASK_STATUS_AWAITING_CONFIRMATION || detail.ErrorSummary != summary || detail.GetRestore().GetPhase() != "switched" {
			t.Fatal("restore did not retain pending state")
		}
		if decisions := detail.GetRestore().GetDecisions(); len(decisions) != 2 || decisions[0] != controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_ROLLBACK || decisions[1] != controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_APPROVE {
			t.Fatalf("switched restore decisions: %v", decisions)
		}
		snapshot, err := db.GetServiceInstanceSnapshot(ctx, "app", "main")
		must(err)
		if rollback && snapshot.AppliedRevision != v1 || !rollback && !snapshot.ApplicationUnknown {
			t.Fatal("incorrect trust after startup")
		}
		if !rollback {
			stop, err := commands.planServiceTasks(ctx, "app", nil, task.TypeStop, nil, serviceTaskCreateOptions{})
			must(err)
			if len(stop) != 1 || stop[0].RepoRevision != v1 || stop[0].Plan.StopProject != "app" {
				t.Fatal("stop after failed restore startup must target the switched project, not Git")
			}
		}
		if busy, err := db.HasActiveServiceTask(ctx, "app"); err != nil || busy {
			t.Fatal("waiting restore blocked a repo edit")
		}
		if _, err := db.StartOperation(ctx, task.Operation{Type: task.TypeMigrate, Source: task.SourceCLI, ServiceName: "app"}, task.Attempt{ServiceName: "app", Type: task.TypeMigrate, Source: task.SourceCLI}, store.TaskAdmissionConstraints{}); err == nil {
			t.Fatal("waiting restore allowed migration")
		}
		for _, kind := range []task.Type{task.TypeDeploy, task.TypeUpdate, task.TypeRestore, task.TypeBackup, task.TypeStop, task.TypeRestart} {
			r, err := db.StartOperation(ctx, task.Operation{Type: kind, Source: task.SourceCLI, ServiceName: "app"}, task.Attempt{ServiceName: "app", NodeID: "main", Type: kind, Source: task.SourceCLI}, store.TaskAdmissionConstraints{})
			if kind == task.TypeDeploy || kind == task.TypeUpdate || kind == task.TypeRestore {
				if err == nil {
					t.Fatalf("unlocked %s", kind)
				}
				continue
			}
			must(err)
			must(db.CompleteTask(ctx, r.TaskID, task.StatusSucceeded, now, ""))
		}
		decision := controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_APPROVE
		if rollback {
			decision = controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_ROLLBACK
		}
		resolve := func() error {
			_, err := tasks.ResolveOperationConfirmation(ctx, &controllerv1.ResolveOperationConfirmationRequest{OperationId: id, Decision: decision})
			return err
		}
		must(resolve())
		must(resolve())
		if err := db.CompleteTaskExecution(ctx, id, exec, status, now, summary); !errors.Is(err, store.ErrTaskExecutionMismatch) {
			t.Fatal("stale completion accepted")
		}
		oldExecution := exec
		exec = claim(id)
		if reportStep(oldExecution, controllerv1.TaskStepName_TASK_STEP_NAME_RESTORE, controllerv1.TaskStatus_TASK_STATUS_RUNNING) == nil {
			t.Fatal("accepted previous restore execution")
		}
		startExecution()
		seedAppliedService(t, db, cfg.RepoDir, "rustic")
		_, err = reports.ReportServiceConsistencyCheck(ctx, &agentv1.ReportServiceConsistencyCheckRequest{AttemptId: id, ExecutionId: exec, ServiceDir: "rustic", Files: &agentv1.ServiceConsistencyOutcome{Status: "consistent"}, Compose: &agentv1.ServiceConsistencyOutcome{Status: "unknown"}})
		must(err)
		provider, err := db.AppliedRusticInstance(ctx, "main")
		must(err)
		if provider.Consistency == nil || provider.Consistency.RepoRevision != provider.AppliedRevision {
			t.Fatal("lost provenance for identical Rustic redeploy")
		}
		want := v1
		if rollback {
			must(checkpoint(4, "rolling_back", "restoring"))
			must(checkpoint(5, "recovered", "recovered"))
			must(checkpoint(6, "cleaning", "recovered"))
			want = v2
		} else {
			must(checkpoint(4, "cleaning", "switched"))
			must(db.CompleteTaskExecution(ctx, id, exec, task.StatusFailed, now, "cleanup interrupted"))
			detail, err := tasks.GetOperation(ctx, &controllerv1.GetOperationRequest{Id: id})
			must(err)
			if decisions := detail.GetRestore().GetDecisions(); len(decisions) != 1 || decisions[0] != controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_APPROVE {
				t.Fatalf("cleanup retry decisions: %v", decisions)
			}
			decision = controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_ROLLBACK
			if resolve() == nil {
				t.Fatal("rollback after cleanup started")
			}
			decision = controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_APPROVE
			must(resolve())
			exec = claim(id)
			startExecution()
		}
		must(reportStep(exec, controllerv1.TaskStepName_TASK_STEP_NAME_RESTORE, controllerv1.TaskStatus_TASK_STATUS_SUCCEEDED))
		must(db.CompleteTaskExecution(ctx, id, exec, task.StatusSucceeded, now, ""))
		op, err := tasks.GetOperation(ctx, &controllerv1.GetOperationRequest{Id: id})
		must(err)
		wantGrants := 2
		if !rollback {
			wantGrants++
		}
		if len(op.Attempts) != 1 || len(op.Attempts[0].Executions) != wantGrants || op.Attempts[0].Executions[0].ExecutionId != oldExecution || op.Attempts[0].Executions[wantGrants-1].ExecutionId != exec {
			t.Fatalf("restore lost grant history: %v", op)
		}
		steps, err := db.ListTaskSteps(ctx, id)
		must(err)
		if !hasTaskStepStatus(steps, task.StepRestore, status) || !hasTaskStepStatus(steps, task.StepAwaitingConfirmation, task.StatusSucceeded) {
			t.Fatalf("confirmation replaced the original restore outcome: %+v", steps)
		}
		snapshot, err = db.GetServiceInstanceSnapshot(ctx, "app", "main")
		must(err)
		if snapshot.AppliedRevision != want || snapshot.ApplicationUnknown || currentRevision(t, cfg.RepoDir) == want {
			t.Fatal("wrong final version")
		}
	}
}

func TestInterruptedRestoreFencesPartialData(t *testing.T) {
	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := t.Context()
	if err := db.SyncControllerConfig(ctx, []string{"cutover", "rolling_back"}, map[string][]string{"app": {"cutover", "rolling_back"}}); err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"cutover", "rolling_back"} {
		_, err := seedAttempt(ctx, db, task.Attempt{Type: task.TypeRestore, Source: task.SourceCLI, Status: task.StatusAwaitingConfirmation, ServiceName: "app", NodeID: phase, Plan: mustTaskParams(t, `{"restore":{"mode":"data_only","progress":{"phase":"`+phase+`"}}}`)})
		if err != nil {
			t.Fatal(err)
		}
		for _, kind := range []task.Type{task.TypeRestart, task.TypeBackup, task.TypeStop, task.TypeImageCheck} {
			blocked, err := db.HasConflictingServiceInstanceTask(ctx, "app", phase, kind)
			if err != nil || blocked != (kind == task.TypeRestart || kind == task.TypeBackup) {
				t.Fatalf("%s %s blocked=%t: %v", phase, kind, blocked, err)
			}
		}
	}
}
