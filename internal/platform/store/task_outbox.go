package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

var ErrNoOutboxEvent = errors.New("no outbox event")

type TaskOutboxEvent struct {
	EventID                string
	TaskID                 string
	EventType              string
	Attempts               int
	FollowupsCompleted     bool
	NotificationDispatched bool
}

func (db *DB) NextTaskOutboxEvent(ctx context.Context, now time.Time) (TaskOutboxEvent, error) {
	var event TaskOutboxEvent
	err := db.sql.QueryRowContext(ctx, `
		SELECT event_id, task_id, event_type, attempts,
		       followups_completed_at IS NOT NULL, notification_dispatched_at IS NOT NULL OR (event_type='task_completed' AND outcome_key IS NULL)
		FROM task_outbox
		WHERE processed_at IS NULL AND next_attempt_at <= ?
		ORDER BY created_at, rowid
		LIMIT 1
	`, now.UTC().Format(time.RFC3339)).Scan(&event.EventID, &event.TaskID, &event.EventType, &event.Attempts, &event.FollowupsCompleted, &event.NotificationDispatched)
	if errors.Is(err, sql.ErrNoRows) {
		return TaskOutboxEvent{}, ErrNoOutboxEvent
	}
	if err != nil {
		return TaskOutboxEvent{}, fmt.Errorf("read next task outbox event: %w", err)
	}
	return event, nil
}

func (db *DB) EnqueueTaskOutboxEvent(ctx context.Context, taskID, eventType string, createdAt time.Time) error {
	return enqueueTaskOutboxEvent(ctx, db.sql, taskID, eventType, createdAt)
}

// Only the last terminal execution of each round owns its notification. All
// executions still have their own followups, including image checks.
func enqueueTaskOutboxEvent(ctx context.Context, db sqlTaskExecer, taskID, eventType string, createdAt time.Time) error {
	if eventType != "task_completed" && eventType != "image_update_applied" {
		return fmt.Errorf("unsupported task outbox event type %q", eventType)
	}
	_, err := db.ExecContext(ctx, `
		INSERT INTO task_outbox(event_id,task_id,event_type,next_attempt_at,created_at,outcome_key)
		SELECT ?1,t.task_id,?2,?3,?3,
		CASE WHEN ?2='task_completed' AND t.parent_task_id IS NULL AND EXISTS (
			SELECT 1 FROM operations op WHERE op.operation_id=t.operation_id AND op.round=t.operation_round
			AND op.status IN ('succeeded','failed','cancelled')
		) THEN t.operation_id||':'||t.operation_round END
		FROM tasks t WHERE t.task_id=?4
		ON CONFLICT DO NOTHING
	`, uuid.NewString(), eventType, createdAt.UTC().Format(time.RFC3339), taskID)
	if err != nil {
		return fmt.Errorf("enqueue task outbox event for %q: %w", taskID, err)
	}
	return nil
}

func (db *DB) CompleteTaskOutboxFollowups(ctx context.Context, eventID string, completedAt time.Time) error {
	_, err := db.sql.ExecContext(ctx, `UPDATE task_outbox SET followups_completed_at = COALESCE(followups_completed_at, ?) WHERE event_id = ?`, completedAt.UTC().Format(time.RFC3339), eventID)
	if err != nil {
		return fmt.Errorf("complete task outbox followups %q: %w", eventID, err)
	}
	return nil
}

func (db *DB) CompleteTaskOutboxNotification(ctx context.Context, eventID string, dispatchedAt time.Time) error {
	_, err := db.sql.ExecContext(ctx, `UPDATE task_outbox SET notification_dispatched_at = COALESCE(notification_dispatched_at, ?) WHERE event_id = ?`, dispatchedAt.UTC().Format(time.RFC3339), eventID)
	if err != nil {
		return fmt.Errorf("complete task outbox notification %q: %w", eventID, err)
	}
	return nil
}

func (db *DB) CompleteTaskOutboxEvent(ctx context.Context, eventID string, processedAt time.Time) error {
	_, err := db.sql.ExecContext(ctx, `UPDATE task_outbox SET processed_at = ?, last_error = NULL WHERE event_id = ?`, processedAt.UTC().Format(time.RFC3339), eventID)
	if err != nil {
		return fmt.Errorf("complete task outbox event %q: %w", eventID, err)
	}
	return nil
}

func (db *DB) RetryTaskOutboxEvent(ctx context.Context, eventID string, attempts int, nextAttemptAt time.Time, eventErr error) error {
	_, err := db.sql.ExecContext(ctx, `UPDATE task_outbox SET attempts = ?, next_attempt_at = ?, last_error = ? WHERE event_id = ?`, attempts, nextAttemptAt.UTC().Format(time.RFC3339), eventErr.Error(), eventID)
	if err != nil {
		return fmt.Errorf("retry task outbox event %q: %w", eventID, err)
	}
	return nil
}

// The controller runs a single outbox consumer; do not hold a SQLite lock over network I/O.
func (db *DB) DeliverTaskNotification(ctx context.Context, id, channel string, send func() error) error {
	var delivered bool
	if err := db.sql.QueryRowContext(ctx, `SELECT notification_dispatched_at IS NOT NULL OR EXISTS (
 SELECT 1 FROM task_notification_deliveries WHERE event_id=?1 AND channel=?2
 ) FROM task_outbox WHERE event_id=?1`, id, channel).Scan(&delivered); err != nil {
		return err
	}
	if delivered {
		return nil
	}
	if err := send(); err != nil {
		return err
	}
	_, err := db.sql.ExecContext(context.WithoutCancel(ctx), `INSERT INTO task_notification_deliveries(event_id,channel) VALUES(?,?) ON CONFLICT DO NOTHING`, id, channel)
	return err
}
