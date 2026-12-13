package store

import (
	"context"
	"encoding/json"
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

// Keep the latest occurrence per item, but retain its place in the queue across busy minutes.
func (db *DB) PendingSchedules(ctx context.Context, items []ScheduledItem, now time.Time) ([]ScheduledBatch, error) {
	config, err := json.Marshal(items)
	if err != nil {
		return nil, err
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	// Older controllers used a single empty node ID for all targets, including acknowledgements.
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO scheduled_items
		SELECT s.service_name, value->>'node', s.type, s.name, s.due_at, s.pending_since
		FROM scheduled_items s JOIN json_each(?) ON s.service_name=value->>'service'
		AND s.name=value->>'name' AND s.type=value->>'type'
		WHERE s.type='image_check' AND s.node_id=''`, string(config)); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM scheduled_items WHERE NOT EXISTS (
        SELECT 1 FROM tasks WHERE tasks.service_name=scheduled_items.service_name
        AND type IN ('deploy','update') AND status IN ('pending','running')
    ) AND (service_name, node_id, type, name) NOT IN (
		SELECT value->>'service', value->>'node', value->>'type', value->>'name' FROM json_each(?) WHERE type = 'object'
	)`, string(config)); err != nil {
		return nil, err
	}
	for _, item := range items {
		if !item.Due {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO scheduled_items(service_name, node_id, type, name, due_at, pending_since)
			VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT DO UPDATE SET
			due_at = excluded.due_at, pending_since = COALESCE(pending_since, excluded.due_at)
			WHERE excluded.due_at > due_at`, item.Service, item.Node, item.Type, item.Name, now.Unix(), now.Unix()); err != nil {
			return nil, err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT service_name, node_id, type, json_group_array(name ORDER BY name)
		FROM scheduled_items s WHERE pending_since IS NOT NULL AND NOT EXISTS (
			SELECT 1 FROM tasks t WHERE t.service_name = s.service_name
			AND (s.type = 'image_check' OR t.node_id IS NULL OR t.node_id = s.node_id)
			AND t.status IN ('pending','running','awaiting_confirmation') AND NOT (t.type='restore' AND t.status='awaiting_confirmation')
		) GROUP BY service_name, node_id, type ORDER BY MIN(pending_since), type, service_name, node_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var batches []ScheduledBatch
	for rows.Next() {
		var batch ScheduledBatch
		var names string
		if err := rows.Scan(&batch.Service, &batch.Node, &batch.Type, &names); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(names), &batch.Names); err != nil {
			return nil, err
		}
		batches = append(batches, batch)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return batches, tx.Commit()
}
