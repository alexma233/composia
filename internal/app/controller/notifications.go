package controller

import (
	"context"
	"time"

	appnotify "forgejo.alexma.top/alexma233/composia/internal/app/notify"
	corenotify "forgejo.alexma.top/alexma233/composia/internal/core/notify"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func dispatchTaskRecordNotification(notifier *appnotify.Notifier, eventType corenotify.EventType, record task.Record) {
	if notifier == nil {
		return
	}
	notifier.Dispatch(taskRecordNotificationEvent(eventType, record))
}

func taskRecordNotificationEvent(eventType corenotify.EventType, record task.Record) appnotify.Event {
	return appnotify.Event{
		Type:       eventType,
		OccurredAt: derefTaskTime(record.FinishedAt, record.StartedAt),
		Source:     record.Source,
		Task: &appnotify.TaskEvent{
			TaskID:       record.TaskID,
			TaskType:     record.Type,
			Status:       record.Status,
			ServiceName:  record.ServiceName,
			NodeID:       record.NodeID,
			TriggeredBy:  record.TriggeredBy,
			ErrorSummary: record.ErrorSummary,
			StartedAt:    record.StartedAt,
			FinishedAt:   record.FinishedAt,
		},
	}
}

func (server *agentReportServer) outcomeNotification(ctx context.Context, record task.Record) (appnotify.Event, error) {
	latest := []task.Record{record}
	var succeeded uint32
	if record.OperationID != "" {
		attempts, err := server.db.OperationAttempts(ctx, record.OperationID, record.Round)
		if err != nil {
			return appnotify.Event{}, err
		}
		if len(attempts) == 0 {
			return appnotify.Event{}, store.ErrTaskNotFound
		}
		op := summarizeOperation(attempts)
		op.record.Source, op.record.TriggeredBy = record.Source, record.TriggeredBy
		record, latest, succeeded = op.record, op.latest, op.succeeded
	} else if record.Status == task.StatusSucceeded {
		succeeded = 1
	}
	eventType, ok := taskEventTypeForStatus(record.Status)
	if !ok {
		return appnotify.Event{}, store.ErrTaskExecutionConflict
	}
	event := taskRecordNotificationEvent(eventType, record)
	event.Task.Round, event.Task.TotalCount, event.Task.SucceededCount = record.Round, len(latest), succeeded
	if record.Type == task.TypeBackup {
		event.AlternateType, _ = backupEventTypeForStatus(string(record.Status))
		for _, target := range latest {
			backups, err := server.db.ListBackupsForTask(ctx, target.TaskID)
			if err != nil {
				return appnotify.Event{}, err
			}
			for _, b := range backups {
				event.Task.Backups = append(event.Task.Backups, appnotify.BackupEvent{BackupID: b.BackupID, NodeID: b.NodeID, DataName: b.DataName, Status: b.Status, ArtifactRef: b.ArtifactRef, ErrorSummary: b.ErrorSummary})
			}
		}
	}
	return event, nil
}

func dispatchImageUpdateAvailableNotification(notifier *appnotify.Notifier, source task.Source, taskID string, check store.ServiceImageUpdateCheck) {
	if notifier == nil {
		return
	}
	notifier.Dispatch(appnotify.Event{
		Type:       corenotify.EventImageUpdateAvailable,
		OccurredAt: check.CheckedAt,
		Source:     source,
		ImageUpdate: &appnotify.ImageUpdateEvent{
			TaskID:          taskID,
			ServiceName:     check.ServiceName,
			NodeID:          check.NodeID,
			ImageName:       check.ImageName,
			ImageRef:        check.ImageRef,
			CandidateTag:    check.CandidateTag,
			CandidateDigest: check.CandidateDigest,
			CheckStatus:     check.CheckStatus,
		},
	})
}

func imageUpdateAppliedNotificationEvent(sourceRecord, updateRecord task.Record, imageNames []string) appnotify.Event {
	return appnotify.Event{
		Type:       corenotify.EventImageUpdateApplied,
		OccurredAt: updateRecord.CreatedAt,
		Source:     sourceRecord.Source,
		ImageUpdate: &appnotify.ImageUpdateEvent{
			TaskID:           sourceRecord.TaskID,
			UpdateTaskID:     updateRecord.TaskID,
			ServiceName:      sourceRecord.ServiceName,
			NodeID:           sourceRecord.NodeID,
			SelectedImageIDs: append([]string(nil), imageNames...),
		},
	}
}

func dispatchNodeNotification(notifier *appnotify.Notifier, eventType corenotify.EventType, snapshot store.NodeSnapshot) {
	if notifier == nil {
		return
	}
	notifier.Dispatch(appnotify.Event{
		Type:       eventType,
		OccurredAt: parseNodeHeartbeatTime(snapshot.LastHeartbeat),
		Node: &appnotify.NodeEvent{
			NodeID:        snapshot.NodeID,
			LastHeartbeat: snapshot.LastHeartbeat,
		},
	})
}

func detectNewImageUpdateChecks(previous []store.ServiceImageUpdateCheck, current []store.ServiceImageUpdateCheck) []store.ServiceImageUpdateCheck {
	previousByImage := make(map[string]store.ServiceImageUpdateCheck, len(previous))
	for _, check := range previous {
		previousByImage[check.ImageName] = check
	}
	newlyAvailable := make([]store.ServiceImageUpdateCheck, 0)
	for _, check := range current {
		if !check.UpdateAvailable || check.CheckStatus == store.ImageCheckStatusError {
			continue
		}
		previousCheck, ok := previousByImage[check.ImageName]
		if !ok || !previousCheck.UpdateAvailable || previousCheck.CandidateTag != check.CandidateTag || previousCheck.CandidateDigest != check.CandidateDigest {
			newlyAvailable = append(newlyAvailable, check)
		}
	}
	return newlyAvailable
}

func taskEventTypeForStatus(status task.Status) (corenotify.EventType, bool) {
	switch status {
	case task.StatusSucceeded:
		return corenotify.EventTaskCompleted, true
	case task.StatusFailed:
		return corenotify.EventTaskFailed, true
	case task.StatusCancelled:
		return corenotify.EventTaskCancelled, true
	default:
		return "", false
	}
}

func backupEventTypeForStatus(status string) (corenotify.EventType, bool) {
	switch task.Status(status) {
	case task.StatusSucceeded:
		return corenotify.EventBackupCompleted, true
	case task.StatusFailed:
		return corenotify.EventBackupFailed, true
	default:
		return "", false
	}
}

func parseNodeHeartbeatTime(value string) time.Time {
	if value == "" {
		return time.Now().UTC()
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Now().UTC()
	}
	return parsed.UTC()
}

func timeFromBackup(detail store.BackupDetail) time.Time {
	if detail.FinishedAt != "" {
		if parsed, err := time.Parse(time.RFC3339, detail.FinishedAt); err == nil {
			return parsed.UTC()
		}
	}
	if detail.StartedAt != "" {
		if parsed, err := time.Parse(time.RFC3339, detail.StartedAt); err == nil {
			return parsed.UTC()
		}
	}
	return time.Now().UTC()
}

func derefTaskTime(values ...*time.Time) time.Time {
	for _, value := range values {
		if value != nil {
			return value.UTC()
		}
	}
	return time.Now().UTC()
}

func snapshotIfExists(ctx context.Context, db *store.DB, nodeID string) (store.NodeSnapshot, bool) {
	snapshot, err := db.GetNodeSnapshot(ctx, nodeID)
	if err == nil {
		return snapshot, true
	}
	return store.NodeSnapshot{}, false
}
