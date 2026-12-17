package store

import (
	"context"

	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

func seedAttempt(ctx context.Context, db *DB, a task.Attempt) (task.Attempt, error) {
	id := a.OperationID
	if id == "" {
		id = a.TaskID
	}
	return db.StartOperation(ctx, task.Operation{OperationID: id, Type: a.Type, ServiceName: a.ServiceName, Source: a.Source, TriggeredBy: a.TriggeredBy, CreatedAt: a.CreatedAt}, a, TaskAdmissionConstraints{})
}

func syncDeclaredServicesForTests(ctx context.Context, db *DB, serviceNames ...string) error {
	declared := make(map[string][]string, len(serviceNames))
	for _, serviceName := range serviceNames {
		declared[serviceName] = []string{"main"}
	}
	return db.SyncControllerConfig(ctx, []string{"main"}, declared)
}
