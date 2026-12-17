package store

import (
	"context"
	"database/sql"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

type ScheduleTarget struct {
	Service string    `json:"service"`
	Node    string    `json:"node"`
	Type    task.Type `json:"type"`
}

type ScheduledItem struct {
	ScheduleTarget
	Name string `json:"name"`
	Due  bool   `json:"-"`
}

type ScheduledBatch struct {
	ScheduleTarget
	Names []string
}

// Admission must only acknowledge the items it actually scheduled, in the same transaction.
func acknowledgeSchedule(ctx context.Context, tx *sql.Tx, a task.Attempt, inputs task.Plan) error {
	var names []string
	switch a.Type {
	case task.TypeImageCheck:
		names = inputs.ImageNames
	case task.TypeBackup:
		names = inputs.DataNames
	default:
		return nil
	}
	for _, name := range names {
		if _, err := tx.ExecContext(ctx, `UPDATE scheduled_items SET pending_since=NULL
			WHERE service_name=? AND type=? AND node_id IN ('',?) AND name=? AND due_at<=?`,
			a.ServiceName, a.Type, a.NodeID, name, a.CreatedAt.Unix()); err != nil {
			return err
		}
	}
	return nil
}

// Keep the latest occurrence per item, but retain its place in the queue across busy minutes.
func (db *DB) PendingSchedules(ctx context.Context, items []ScheduledItem, now time.Time) ([]ScheduledBatch, error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	// The full configuration can exceed SQLite's limit on parameters in a single query.
	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE schedule_config (
		service_name TEXT, node_id TEXT, type TEXT, name TEXT, due INTEGER,
		PRIMARY KEY(service_name,node_id,type,name)) WITHOUT ROWID`); err != nil {
		return nil, err
	}
	insert, err := tx.PrepareContext(ctx, `INSERT INTO schedule_config VALUES(?,?,?,?,?)
		ON CONFLICT DO UPDATE SET due=due OR excluded.due`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = insert.Close() }()
	for _, item := range items {
		if _, err := insert.ExecContext(ctx, item.Service, item.Node, item.Type, item.Name, item.Due); err != nil {
			return nil, err
		}
	}
	// Older controllers used a single empty node ID for all targets, including acknowledgements.
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO scheduled_items
		SELECT s.service_name, c.node_id, s.type, s.name, s.due_at, s.pending_since
		FROM scheduled_items s JOIN schedule_config c USING(service_name,type,name)
		WHERE s.type='image_check' AND s.node_id=''`); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM scheduled_items WHERE NOT EXISTS (
        SELECT 1 FROM tasks WHERE tasks.service_name=scheduled_items.service_name
        AND type IN ('deploy','update') AND status IN ('pending','running')
    ) AND (service_name, node_id, type, name) NOT IN (
		SELECT service_name,node_id,type,name FROM schedule_config
	)`); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO scheduled_items(service_name, node_id, type, name, due_at, pending_since)
		SELECT service_name,node_id,type,name,?1,?1 FROM schedule_config WHERE due
		ON CONFLICT DO UPDATE SET due_at=excluded.due_at, pending_since=COALESCE(pending_since, excluded.due_at)
		WHERE excluded.due_at>due_at`, now.Unix()); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "DROP TABLE schedule_config"); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT service_name, node_id, type, name
		FROM scheduled_items s WHERE pending_since IS NOT NULL AND NOT EXISTS (
			SELECT 1 FROM tasks t WHERE t.service_name = s.service_name
			AND (s.type = 'image_check' OR t.node_id IS NULL OR t.node_id = s.node_id)
			AND t.status IN ('pending','running','awaiting_confirmation') AND NOT (t.type='restore' AND t.status='awaiting_confirmation')
		) ORDER BY MIN(pending_since) OVER (PARTITION BY service_name,node_id,type), type, service_name, node_id, name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var batches []ScheduledBatch
	for rows.Next() {
		var target ScheduleTarget
		var name string
		if err := rows.Scan(&target.Service, &target.Node, &target.Type, &name); err != nil {
			return nil, err
		}
		if len(batches) == 0 || batches[len(batches)-1].ScheduleTarget != target {
			batches = append(batches, ScheduledBatch{ScheduleTarget: target})
		}
		batch := &batches[len(batches)-1]
		batch.Names = append(batch.Names, name)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return batches, tx.Commit()
}
