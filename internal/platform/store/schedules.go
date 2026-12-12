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
	if _, err := tx.ExecContext(ctx, `DELETE FROM scheduled_items WHERE (service_name, node_id, type, name) NOT IN (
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
			AND (s.node_id = '' OR t.node_id IS NULL OR t.node_id = s.node_id)
			AND t.status IN ('pending','running','awaiting_confirmation')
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
