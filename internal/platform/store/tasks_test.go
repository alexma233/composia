package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

func TestClaimNextPendingTaskReturnsOldestPendingTask(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	older := time.Date(2026, 4, 4, 10, 0, 0, 0, time.UTC)
	newer := older.Add(5 * time.Minute)

	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-a", Type: task.TypeDNSUpdate, Source: task.SourceCLI, CreatedAt: older}); err != nil {
		t.Fatalf("create older task: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-b", Type: task.TypeDNSUpdate, Source: task.SourceCLI, CreatedAt: newer}); err != nil {
		t.Fatalf("create newer task: %v", err)
	}

	claimed, err := db.ClaimNextPendingTaskOfType(ctx, task.TypeDNSUpdate, newer.Add(1*time.Minute))
	if err != nil {
		t.Fatalf("claim next pending task: %v", err)
	}
	if claimed.TaskID != "task-a" {
		t.Fatalf("expected oldest task task-a, got %q", claimed.TaskID)
	}
	if claimed.Status != task.StatusRunning {
		t.Fatalf("expected claimed task to be running, got %q", claimed.Status)
	}
}

func TestTaskClaimRouting(t *testing.T) {
	t.Parallel()
	db := openTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := t.Context()
	now := time.Now().UTC()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatal(err)
	}
	for _, kind := range task.ControllerTypes() {
		if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: string(kind), NodeID: "main", Type: kind, Source: task.SourceCLI}); err != nil {
			t.Fatal(err)
		}
	}
	for _, kind := range task.ControllerTypes() {
		local, err := db.ClaimNextPendingTaskOfType(ctx, kind, now)
		if err != nil || local.TaskID != string(kind) || local.ExecutionID != "" || local.Status != task.StatusRunning {
			t.Fatalf("bad controller execution: %+v %v", local, err)
		}
	}
	if _, err := db.DelegateStep(ctx, task.Attempt{TaskID: "preflight", NodeID: "main", Type: task.TypeMigrate, ParentTaskID: string(task.TypeMigrate), ParentStep: task.StepInit, Source: task.SourceCLI}); err != nil {
		t.Fatal(err)
	}
	claim, err := db.ClaimNextPendingTaskForNode(ctx, "main", now, now.Add(time.Minute))
	if err != nil || claim.TaskID != "preflight" || claim.OperationID != string(task.TypeMigrate) || claim.ParentStep != task.StepInit || claim.ExecutionState != task.ExecutionOffered || claim.ExecutionID == "" {
		t.Fatalf("bad delegated execution: %+v %v", claim, err)
	}
	if _, err := db.ClaimNextPendingTaskForNode(ctx, "main", now, now.Add(time.Minute)); !errors.Is(err, ErrNoPendingTask) {
		t.Fatalf("agent claimed controller work: %v", err)
	}
	if err := db.CompleteTask(ctx, claim.ParentTaskID, task.StatusFailed, now, "interrupted"); err != nil {
		t.Fatal(err)
	}
	if err := db.AcknowledgeTaskExecution(ctx, claim.TaskID, claim.ExecutionID, now, now.Add(time.Minute)); !errors.Is(err, ErrTaskExecutionMismatch) {
		t.Fatalf("accepted an abandoned offer: %v", err)
	}
}

func TestClaimNextPendingTaskForNodeAllowsDifferentNodesToRun(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "node-2"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	createdAt := time.Date(2026, 4, 4, 10, 0, 0, 0, time.UTC)
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-main", Type: task.TypeDeploy, Source: task.SourceCLI, NodeID: "main", CreatedAt: createdAt}); err != nil {
		t.Fatalf("create main task: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-node-2", Type: task.TypeDeploy, Source: task.SourceCLI, NodeID: "node-2", CreatedAt: createdAt.Add(1 * time.Minute)}); err != nil {
		t.Fatalf("create node-2 task: %v", err)
	}

	claimed, err := db.ClaimNextPendingTaskForNode(ctx, "main", createdAt.Add(2*time.Minute), createdAt.Add(3*time.Minute))
	if err != nil {
		t.Fatalf("claim main task: %v", err)
	}
	if claimed.TaskID != "task-main" {
		t.Fatalf("expected task-main, got %q", claimed.TaskID)
	}

	claimed, err = db.ClaimNextPendingTaskForNode(ctx, "node-2", createdAt.Add(3*time.Minute), createdAt.Add(4*time.Minute))
	if err != nil {
		t.Fatalf("claim node-2 task: %v", err)
	}
	if claimed.TaskID != "task-node-2" {
		t.Fatalf("expected task-node-2, got %q", claimed.TaskID)
	}
}

func TestNodeClaimsSameSecondContainerTasksInAdmissionOrder(t *testing.T) {
	db := openTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := t.Context()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, id := range []string{"z-first", "a-second"} {
		if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: id, NodeID: "main", Type: task.TypeDockerRestart, Source: task.SourceWeb, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := db.ClaimNextPendingTaskForNode(ctx, "main", now, now.Add(time.Minute))
	if err != nil || first.TaskID != "z-first" {
		t.Fatalf("first task = %q, err = %v", first.TaskID, err)
	}
}

func TestClaimNextPendingTaskForNodeClaimsDifferentNodesConcurrently(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "node-2"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	createdAt := time.Date(2026, 4, 4, 10, 0, 0, 0, time.UTC)
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-main", Type: task.TypeDeploy, Source: task.SourceCLI, NodeID: "main", CreatedAt: createdAt}); err != nil {
		t.Fatalf("create main task: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-node-2", Type: task.TypeDeploy, Source: task.SourceCLI, NodeID: "node-2", CreatedAt: createdAt.Add(1 * time.Minute)}); err != nil {
		t.Fatalf("create node-2 task: %v", err)
	}

	type claimResult struct {
		taskID string
		err    error
	}
	results := make(chan claimResult, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, nodeID := range []string{"main", "node-2"} {
		wg.Add(1)
		go func(nodeID string) {
			defer wg.Done()
			<-start
			record, err := db.ClaimNextPendingTaskForNode(ctx, nodeID, createdAt.Add(2*time.Minute), createdAt.Add(3*time.Minute))
			results <- claimResult{taskID: record.TaskID, err: err}
		}(nodeID)
	}
	close(start)
	wg.Wait()
	close(results)

	claimed := make(map[string]struct{}, 2)
	for result := range results {
		if result.err != nil {
			t.Fatalf("unexpected claim error: %v", result.err)
		}
		claimed[result.taskID] = struct{}{}
	}
	if len(claimed) != 2 {
		t.Fatalf("expected both node tasks to be claimed, got %+v", claimed)
	}
}

func TestClaimNextPendingTaskOfTypeAllowsControllerTaskWhileNodeTaskRuns(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	createdAt := time.Date(2026, 4, 4, 10, 0, 0, 0, time.UTC)
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-node", Type: task.TypeDeploy, Source: task.SourceCLI, Status: task.StatusRunning, CreatedAt: createdAt}); err != nil {
		t.Fatalf("create running node task: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-dns", Type: task.TypeDNSUpdate, Source: task.SourceSystem, CreatedAt: createdAt.Add(time.Minute)}); err != nil {
		t.Fatalf("create controller task: %v", err)
	}

	claimed, err := db.ClaimNextPendingTaskOfType(ctx, task.TypeDNSUpdate, createdAt.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("claim controller task: %v", err)
	}
	if claimed.TaskID != "task-dns" {
		t.Fatalf("expected task-dns, got %q", claimed.TaskID)
	}
}

func TestClaimNextPendingTaskReturnsErrNoPendingTask(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	_, err := db.ClaimNextPendingTaskOfType(context.Background(), task.TypeDNSUpdate, time.Now().UTC())
	if !errors.Is(err, ErrNoPendingTask) {
		t.Fatalf("expected ErrNoPendingTask, got %v", err)
	}
}

func TestCreateTaskIfNoActiveServiceInstanceTaskIsAtomic(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "alpha"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}

	type createResult struct {
		taskID string
		err    error
	}
	results := make(chan createResult, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, taskID := range []string{"task-a", "task-b"} {
		wg.Add(1)
		go func(taskID string) {
			defer wg.Done()
			<-start
			record, err := db.StartOperation(ctx, task.Operation{Type: task.TypeDeploy, Source: task.SourceCLI, ServiceName: "alpha"}, task.Attempt{TaskID: taskID, Type: task.TypeDeploy, Source: task.SourceCLI, ServiceName: "alpha", NodeID: "main"}, TaskAdmissionConstraints{})
			results <- createResult{taskID: record.TaskID, err: err}
		}(taskID)
	}
	close(start)
	wg.Wait()
	close(results)

	successCount := 0
	conflictCount := 0
	for result := range results {
		switch result.err {
		case nil:
			successCount++
		default:
			var activeErr ActiveServiceInstanceTaskError
			if !errors.As(result.err, &activeErr) {
				t.Fatalf("unexpected create error: %v", result.err)
			}
			conflictCount++
		}
	}
	if successCount != 1 || conflictCount != 1 {
		t.Fatalf("expected one success and one conflict, got success=%d conflict=%d", successCount, conflictCount)
	}

	active, err := db.HasActiveServiceInstanceTask(ctx, "alpha", "main")
	if err != nil {
		t.Fatalf("check active service instance task: %v", err)
	}
	if !active {
		t.Fatalf("expected an active service instance task")
	}

	var count int
	if err := db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE service_name = ? AND node_id = ?`, "alpha", "main").Scan(&count); err != nil {
		t.Fatalf("count tasks: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected exactly one queued task, got %d", count)
	}
}

func TestCreateTasksIfNoActiveServiceInstanceTasksIsAllOrNothing(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"alpha": {"main", "edge"}}); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "edge"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-existing", Type: task.TypeDeploy, Source: task.SourceCLI, ServiceName: "alpha", NodeID: "edge"}); err != nil {
		t.Fatalf("create existing task: %v", err)
	}

	_, err := db.AdmitOperation(ctx, task.Operation{Type: task.TypeDeploy, ServiceName: "alpha", Source: task.SourceCLI}, []task.Attempt{
		{TaskID: "task-main", Type: task.TypeDeploy, Source: task.SourceCLI, ServiceName: "alpha", NodeID: "main"},
		{TaskID: "task-edge", Type: task.TypeDeploy, Source: task.SourceCLI, ServiceName: "alpha", NodeID: "edge"},
	}, TaskAdmissionConstraints{})
	if err == nil {
		t.Fatalf("expected active service instance conflict")
	}
	var activeErr ActiveServiceInstanceTaskError
	if !errors.As(err, &activeErr) {
		t.Fatalf("expected active service instance error, got %v", err)
	}
	if activeErr.ServiceName != "alpha" || activeErr.NodeID != "edge" {
		t.Fatalf("unexpected active service instance conflict: %+v", activeErr)
	}

	var count int
	if err := db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE task_id IN ('task-main', 'task-edge')`).Scan(&count); err != nil {
		t.Fatalf("count inserted tasks: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected no partially inserted tasks, got %d", count)
	}
}

func TestCreateTaskIfNoActiveServiceTaskIsAtomic(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "alpha"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}

	type createResult struct {
		taskID string
		err    error
	}
	results := make(chan createResult, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, taskID := range []string{"task-a", "task-b"} {
		wg.Add(1)
		go func(taskID string) {
			defer wg.Done()
			<-start
			record, err := db.StartOperation(ctx, task.Operation{Type: task.TypeMigrate, Source: task.SourceCLI, ServiceName: "alpha"}, task.Attempt{TaskID: taskID, Type: task.TypeMigrate, Source: task.SourceCLI, ServiceName: "alpha"}, TaskAdmissionConstraints{})
			results <- createResult{taskID: record.TaskID, err: err}
		}(taskID)
	}
	close(start)
	wg.Wait()
	close(results)

	successCount := 0
	conflictCount := 0
	for result := range results {
		switch result.err {
		case nil:
			successCount++
		default:
			var activeErr ActiveServiceTaskError
			if !errors.As(result.err, &activeErr) {
				t.Fatalf("unexpected create error: %v", result.err)
			}
			conflictCount++
		}
	}
	if successCount != 1 || conflictCount != 1 {
		t.Fatalf("expected one success and one conflict, got success=%d conflict=%d", successCount, conflictCount)
	}

	var count int
	if err := db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE service_name = ?`, "alpha").Scan(&count); err != nil {
		t.Fatalf("count tasks: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected exactly one queued task, got %d", count)
	}
}

func TestCreateTaskRejectsDuplicateActiveServiceInstanceTaskViaUniqueIndex(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"alpha": {"main"}}); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-existing", Type: task.TypeDeploy, Source: task.SourceCLI, ServiceName: "alpha", NodeID: "main"}); err != nil {
		t.Fatalf("create existing task: %v", err)
	}

	_, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-conflict", Type: task.TypeDeploy, Source: task.SourceCLI, ServiceName: "alpha", NodeID: "main"})
	if err == nil {
		t.Fatal("expected duplicate active service instance task error")
	}
	var activeErr ActiveServiceInstanceTaskError
	if !errors.As(err, &activeErr) {
		t.Fatalf("expected ActiveServiceInstanceTaskError, got %v", err)
	}
}

func TestCreateTaskRejectsMissingServiceInstancePair(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"alpha": {}}); err != nil {
		t.Fatalf("sync declared services without instances: %v", err)
	}

	_, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-invalid", Type: task.TypeDeploy, Source: task.SourceCLI, ServiceName: "alpha", NodeID: "main"})
	if err == nil {
		t.Fatal("expected missing service instance error")
	}
}

func TestListOperationsAppliesFiltersAndCursor(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"alpha": {"main", "node-2"}, "bravo": {"node-2"}}); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-1", Type: task.TypeDeploy, Source: task.SourceCLI, Status: task.StatusSucceeded, ServiceName: "alpha", NodeID: "main", CreatedAt: time.Date(2026, 4, 4, 12, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("create task-1: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-2", Type: task.TypeBackup, Source: task.SourceCLI, Status: task.StatusFailed, ServiceName: "alpha", NodeID: "main", CreatedAt: time.Date(2026, 4, 4, 12, 5, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("create task-2: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-3", Type: task.TypeRestart, Source: task.SourceCLI, Status: task.StatusFailed, ServiceName: "bravo", NodeID: "node-2", CreatedAt: time.Date(2026, 4, 4, 12, 10, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("create task-3: %v", err)
	}

	tasks, totalCount, err := db.ListOperations(ctx, []string{string(task.StatusFailed)}, nil, nil, nil, nil, nil, nil, nil, 1, 1)
	if err != nil {
		t.Fatalf("list failed tasks: %v", err)
	}
	if len(tasks) != 1 || tasks[0].OperationID != "task-3" {
		t.Fatalf("unexpected failed task page: %+v", tasks)
	}
	if totalCount != 2 {
		t.Fatalf("expected total count 2, got %d", totalCount)
	}

	tasks, _, err = db.ListOperations(ctx, nil, []string{"alpha"}, nil, nil, nil, nil, nil, nil, 1, 10)
	if err != nil {
		t.Fatalf("list alpha tasks: %v", err)
	}
	if len(tasks) != 2 || tasks[0].OperationID != "task-2" || tasks[1].OperationID != "task-1" {
		t.Fatalf("unexpected alpha task page: %+v", tasks)
	}
}

func TestListOperationsAppliesNodeAndTypeFilters(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"alpha": {"main", "node-2"}, "bravo": {"node-2"}}); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "node-2"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-1", Type: task.TypeDeploy, Source: task.SourceCLI, Status: task.StatusSucceeded, ServiceName: "alpha", NodeID: "main", CreatedAt: time.Date(2026, 4, 4, 13, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("create task-1: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-2", Type: task.TypeBackup, Source: task.SourceCLI, Status: task.StatusSucceeded, ServiceName: "alpha", NodeID: "node-2", CreatedAt: time.Date(2026, 4, 4, 13, 5, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("create task-2: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-3", Type: task.TypeDeploy, Source: task.SourceCLI, Status: task.StatusSucceeded, ServiceName: "bravo", NodeID: "node-2", CreatedAt: time.Date(2026, 4, 4, 13, 10, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("create task-3: %v", err)
	}

	tasks, _, err := db.ListOperations(ctx, nil, nil, []string{"node-2"}, []string{string(task.TypeDeploy)}, nil, nil, nil, nil, 1, 10)
	if err != nil {
		t.Fatalf("list filtered tasks: %v", err)
	}
	if len(tasks) != 1 || tasks[0].OperationID != "task-3" {
		t.Fatalf("unexpected filtered task list: %+v", tasks)
	}
}

func TestCompleteTaskUpdatesLastTaskWithoutOverwritingRuntimeStatus(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "demo"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-deploy", Type: task.TypeDeploy, Source: task.SourceCLI, ServiceName: "demo", NodeID: "main", CreatedAt: time.Date(2026, 4, 4, 12, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("create deploy task: %v", err)
	}
	if err := db.UpdateServiceInstanceRuntimeStatus(ctx, "demo", "main", ServiceRuntimeStopped, time.Date(2026, 4, 4, 12, 1, 0, 0, time.UTC)); err != nil {
		t.Fatalf("set initial runtime status: %v", err)
	}
	finishedAt := time.Date(2026, 4, 4, 12, 5, 0, 0, time.UTC)
	if err := db.CompleteTask(ctx, "task-deploy", task.StatusSucceeded, finishedAt, ""); err != nil {
		t.Fatalf("complete task: %v", err)
	}

	row := db.sql.QueryRowContext(ctx, `SELECT runtime_status, last_task_id, updated_at FROM services WHERE service_name = 'demo'`)
	var runtimeStatus string
	var lastTaskID string
	var updatedAt string
	if err := row.Scan(&runtimeStatus, &lastTaskID, &updatedAt); err != nil {
		t.Fatalf("scan service state: %v", err)
	}
	if runtimeStatus != ServiceRuntimeStopped {
		t.Fatalf("expected runtime status to stay stopped, got %q", runtimeStatus)
	}
	if lastTaskID != "task-deploy" {
		t.Fatalf("expected last task task-deploy, got %q", lastTaskID)
	}
	if updatedAt != finishedAt.Format(time.RFC3339) {
		t.Fatalf("expected updated_at %q, got %q", finishedAt.Format(time.RFC3339), updatedAt)
	}
}

func TestUpdateTaskParamsJSONReturnsErrTaskNotFound(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	err := db.UpdateTaskParamsJSON(context.Background(), "missing-task", `{"ok":true}`)
	if !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("expected ErrTaskNotFound, got %v", err)
	}
}

func TestResolveMigrationConfirmation(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	createdAt := time.Date(2026, 5, 31, 4, 0, 0, 0, time.UTC)
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-transition", Type: task.TypeMigrate, Source: task.SourceCLI, Status: task.StatusAwaitingConfirmation, CreatedAt: createdAt}); err != nil {
		t.Fatalf("create task: %v", err)
	}
	if err := db.ResolveMigrationConfirmation(ctx, "task-transition", task.StatusPending, createdAt, "retry"); err != nil {
		t.Fatalf("transition task status: %v", err)
	}
	detail, err := db.GetTask(ctx, "task-transition")
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if detail.Record.Status != task.StatusPending || detail.Record.ErrorSummary != "retry" {
		t.Fatalf("unexpected transitioned task: %+v", detail.Record)
	}
	if err := db.ResolveMigrationConfirmation(ctx, "task-transition", task.StatusPending, createdAt, ""); !errors.Is(err, ErrTaskExecutionConflict) {
		t.Fatalf("expected conflict for stale confirmation, got %v", err)
	}
}

func TestTaskStepsUpsertListAndGetTask(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	createdAt := time.Date(2026, 5, 31, 4, 0, 0, 0, time.UTC)
	startedAt := createdAt.Add(time.Minute)
	finishedAt := startedAt.Add(time.Minute)
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-steps", Type: task.TypeDeploy, Source: task.SourceCLI, CreatedAt: createdAt}); err != nil {
		t.Fatalf("create task: %v", err)
	}
	if err := db.UpsertTaskStep(ctx, task.Step{TaskID: "task-steps", StepName: task.StepRender, Status: task.StatusRunning, StartedAt: &startedAt}); err != nil {
		t.Fatalf("upsert running step: %v", err)
	}
	if err := db.UpsertTaskStep(ctx, task.Step{TaskID: "task-steps", StepName: task.StepRender, Status: task.StatusSucceeded, StartedAt: &startedAt, FinishedAt: &finishedAt}); err != nil {
		t.Fatalf("upsert succeeded step: %v", err)
	}
	if err := db.UpsertTaskStep(ctx, task.Step{TaskID: "task-steps", StepName: task.StepComposeUp, Status: task.StatusPending}); err != nil {
		t.Fatalf("upsert pending step: %v", err)
	}

	steps, err := db.ListTaskSteps(ctx, "task-steps")
	if err != nil {
		t.Fatalf("list task steps: %v", err)
	}
	if len(steps) != 2 || steps[0].StepName != task.StepComposeUp || steps[1].StepName != task.StepRender {
		t.Fatalf("unexpected step ordering: %+v", steps)
	}
	if steps[1].Status != task.StatusSucceeded || steps[1].FinishedAt == nil || !steps[1].FinishedAt.Equal(finishedAt) {
		t.Fatalf("unexpected updated render step: %+v", steps[1])
	}

	detail, err := db.GetTask(ctx, "task-steps")
	if err != nil {
		t.Fatalf("get task detail: %v", err)
	}
	if detail.Record.TaskID != "task-steps" || len(detail.Steps) != 2 {
		t.Fatalf("unexpected task detail: %+v", detail)
	}
	if _, err := db.GetTask(ctx, "missing"); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("expected ErrTaskNotFound, got %v", err)
	}
}

func TestHasMatchingTaskInWindow(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	windowStart := time.Date(2026, 5, 31, 4, 5, 0, 0, time.UTC)
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"app": {"main"}}); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-window", Type: task.TypeBackup, Source: task.SourceSchedule, ServiceName: "app", NodeID: "main", ParamsJSON: `{"data_names":["data"]}`, CreatedAt: windowStart.Add(30 * time.Second)}); err != nil {
		t.Fatalf("create task: %v", err)
	}

	matched, err := db.HasMatchingTaskInWindow(ctx, task.SourceSchedule, task.TypeBackup, "app", "main", `{"data_names":["data"]}`, windowStart)
	if err != nil {
		t.Fatalf("has matching task: %v", err)
	}
	if !matched {
		t.Fatalf("expected matching task in window")
	}
	matched, err = db.HasMatchingTaskInWindow(ctx, task.SourceSchedule, task.TypeBackup, "app", "main", `{"data_names":["data"]}`, windowStart.Add(time.Minute))
	if err != nil {
		t.Fatalf("has matching task next window: %v", err)
	}
	if matched {
		t.Fatalf("did not expect task in next window")
	}
}

func TestTaskNodeID(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-node", Type: task.TypeDeploy, Source: task.SourceCLI, NodeID: "main", CreatedAt: time.Date(2026, 5, 31, 4, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("create task: %v", err)
	}
	nodeID, err := db.TaskNodeID(ctx, "task-node")
	if err != nil {
		t.Fatalf("task node id: %v", err)
	}
	if nodeID != "main" {
		t.Fatalf("node id = %q", nodeID)
	}
	if _, err := db.TaskNodeID(ctx, "missing"); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("expected ErrTaskNotFound, got %v", err)
	}
}

func openTestDB(t *testing.T) *DB {
	t.Helper()

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}

	db, err := Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	return db
}
