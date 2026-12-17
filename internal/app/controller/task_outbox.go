package controller

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	appnotify "forgejo.alexma.top/alexma233/composia/internal/app/notify"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func runTaskOutbox(ctx context.Context, runtime *controllerRuntime) {
	for ctx.Err() == nil {
		event, err := runtime.db.NextTaskOutboxEvent(ctx, time.Now().UTC())
		if errors.Is(err, store.ErrNoOutboxEvent) {
			if !sleepContext(ctx, time.Second) {
				return
			}
			continue
		}
		if err != nil {
			log.Printf("task outbox read failed: %v", err)
			if !sleepContext(ctx, time.Second) {
				return
			}
			continue
		}
		executor := runtime.current.Load().executor
		if err := executor.processTaskOutboxEvent(ctx, event); err != nil {
			attempts := event.Attempts + 1
			if retryErr := executor.db.RetryTaskOutboxEvent(ctx, event.EventID, attempts, nextTaskRetry(attempts), err); retryErr != nil {
				log.Printf("task outbox retry failed: %v", retryErr)
			}
			continue
		}
		if err := executor.db.CompleteTaskOutboxEvent(ctx, event.EventID, time.Now().UTC()); err != nil {
			log.Printf("task outbox completion failed: %v", err)
		}
	}
}

func (executor *controllerTaskExecutor) processTaskOutboxEvent(ctx context.Context, event store.TaskOutboxEvent) error {
	detail, err := executor.db.GetTask(ctx, event.TaskID)
	if err != nil {
		return err
	}
	switch event.EventType {
	case "task_completed":
		var followupErr, notifyErr error
		if !event.FollowupsCompleted && detail.Record.Type == task.TypeImageCheck && detail.Record.ParentTaskID == "" && detail.Record.Status == task.StatusSucceeded {
			followupErr = executor.queueAutoApplyUpdateForImageCheck(ctx, detail.Record)
			if followupErr == nil {
				followupErr = executor.db.CompleteTaskOutboxFollowups(ctx, event.EventID, time.Now().UTC())
			}
		}
		if detail.Record.ParentTaskID == "" && !event.NotificationDispatched {
			outcome, err := executor.outcomeNotification(ctx, detail.Record)
			if err != nil {
				return errors.Join(followupErr, err)
			}
			notifyErr = executor.deliverOutboxNotification(ctx, event.EventID, outcome)
		}
		return errors.Join(followupErr, notifyErr)
	case "image_update_applied":
		updateRecord, imageNames, err := executor.persistedImageUpdateApplied(ctx, detail.Record)
		if err != nil {
			return err
		}
		if event.NotificationDispatched {
			return nil
		}
		return executor.deliverOutboxNotification(ctx, event.EventID, imageUpdateAppliedNotificationEvent(detail.Record, updateRecord, imageNames))
	default:
		return fmt.Errorf("unsupported task outbox event type %q", event.EventType)
	}
}

func sleepContext(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (executor *controllerTaskExecutor) deliverOutboxNotification(ctx context.Context, id string, notification appnotify.Event) error {
	err := executor.notifier.SendWithDelivery(ctx, notification, func(channel string, send func() error) error {
		return executor.db.DeliverTaskNotification(ctx, id, channel, send)
	})
	if err != nil {
		return err
	}
	return executor.db.CompleteTaskOutboxNotification(ctx, id, time.Now().UTC())
}
