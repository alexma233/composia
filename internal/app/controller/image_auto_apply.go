package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

var errImageCheckBatchIncomplete = errors.New("image check batch is incomplete")

func (executor *controllerTaskExecutor) queueAutoApplyUpdateForImageCheck(ctx context.Context, record task.Attempt) error {
	params := record.Plan
	if executor.cfg == nil || params.ServiceDir == "" || record.RepoRevision == "" || record.NodeID == "" {
		return nil
	}
	service, err := repo.FindHistoricalServiceAtRevision(executor.cfg.RepoDir, record.RepoRevision, params.ServiceDir)
	if err != nil {
		return fmt.Errorf("load service for image update auto apply: %w", err)
	}
	if len(service.TargetNodes) == 0 || params.ImageCheckBatchID == "" {
		return nil
	}
	if !service.Enabled || !canCheckServiceImages(service) {
		return nil
	}
	if len(params.DiscoveryNodes) > 0 {
		service.TargetNodes = params.DiscoveryNodes
	}
	batch, err := executor.db.ImageCheckBatch(ctx, service.Name, params.ImageCheckBatchID, service.TargetNodes)
	if err != nil {
		return err
	}
	if batch.Failed {
		return nil
	}
	if !batch.Complete {
		return errImageCheckBatchIncomplete
	}
	if batch.RepoRevision != record.RepoRevision && params.Fingerprint == "" {
		return nil
	}
	// Preparing an update can advance HEAD before the outbox retries this check.
	dedupeKey := imageAutoApplyDedupeKey(record, params)
	updates, err := existingServiceTasks(ctx, executor.db, dedupeKey, service.TargetNodes)
	if err != nil {
		return err
	}
	if len(updates) > 0 {
		op, err := executor.db.CurrentOperation(ctx, updates[0].OperationID)
		if err != nil || op.ImageCheckID != "" {
			return err
		}
		// A pre-v21 admission may have committed before its notification was queued.
		op.ImageCheckID = batch.CoordinatorTaskID
		if op.ImageUpdateReady() {
			return executor.db.EnqueueTaskOutboxEvent(ctx, op.ImageCheckID, "image_update_applied", time.Now().UTC())
		}
		return nil
	}
	// A retry can extend the time window past a different check on a previously successful node.
	if batch.Superseded {
		return nil
	}
	catalog, err := repo.CatalogAt(ctx, executor.cfg.RepoDir, "HEAD")
	if err != nil {
		return err
	}
	checksBeforeReconcile, err := executor.db.LatestServiceImageUpdateChecks(ctx, service.Name, service.TargetNodes[0])
	if err != nil {
		return err
	}
	checkedImageNames := params.ImageNames
	if len(checkedImageNames) == 0 {
		checkedImageNames = make([]string, 0, len(service.Meta.Update.Images))
		for imageName := range service.Meta.Update.Images {
			checkedImageNames = append(checkedImageNames, imageName)
		}
	}
	ready, err := executor.reconcileServiceDigestChecks(ctx, service, checkedImageNames, batch.StartedAt, batch.FinishedAt)
	if err != nil || !ready {
		return err
	}
	checks, err := executor.db.LatestServiceImageUpdateChecks(ctx, service.Name, service.TargetNodes[0])
	if err != nil {
		return err
	}
	for _, check := range detectNewImageUpdateChecks(checksBeforeReconcile, checks) {
		dispatchImageUpdateAvailableNotification(executor.notifier, record.Source, record.TaskID, check)
	}
	checksByImage := make(map[string]store.ServiceImageUpdateCheck, len(checks))
	for _, check := range checks {
		checksByImage[check.ImageName] = check
	}
	var selections []imageUpdateSelection
	for imageName, image := range service.Meta.Update.Images {
		if len(params.ImageNames) > 0 && !slices.Contains(params.ImageNames, imageName) {
			continue
		}
		if !effectiveImageAutoApply(executor.cfg, service.Meta.Update, image) {
			continue
		}
		check, ok := checksByImage[imageName]
		if !ok || !check.UpdateAvailable {
			continue
		}
		selection := imageUpdateSelection{ImageName: imageName}
		if !repo.IsDigestImageDiscovery(image.Discovery, service.Meta.Update.DiscoverySources) {
			selection.UseDetected = true
		}
		selections = append(selections, selection)
	}
	if len(selections) == 0 {
		return nil
	}
	current, err := catalog.ByDirectory(params.ServiceDir, executor.availableNodeIDs)
	if err != nil || current.Name != service.Name || !sameNodeSet(current.TargetNodes, service.TargetNodes) {
		return nil //nolint:nilerr // Removed or invalid services are no longer candidates for this batch.
	}
	version, err := catalog.Render(ctx, params.ServiceDir, serviceDecryptor(executor.cfg))
	if err != nil {
		return err
	}
	if version.Fingerprint != params.Fingerprint {
		return nil
	}
	for _, node := range current.TargetNodes {
		if waiting, err := executor.db.WaitingRestore(ctx, current.Name, node); err != nil || waiting {
			return err
		}
		instance, err := executor.db.GetServiceInstanceSnapshot(ctx, current.Name, node)
		if err != nil {
			return err
		}
		if serviceVersion(instance, desiredVersion{version.Directory, version.Fingerprint}).Status != versionCurrent {
			return nil
		}
	}
	commands := newServiceCommands(executor.catalog, executor.taskQueue)
	_, _, err = commands.runServiceUpdateWithImageSelections(ctx, current, nil, serviceTaskCreateOptions{
		BaseRevision: version.Commit, Source: record.Source, ComposeRecreateMode: composeRecreateAuto,
		ImageCheckBatchID: params.ImageCheckBatchID, ImageCheckID: batch.CoordinatorTaskID,
	}, serviceUpdate{selections: selections, baseRevision: version.Commit, commitMessage: "update images for " + service.Name})
	return err
}

func (executor *controllerTaskExecutor) persistedImageUpdateApplied(ctx context.Context, record task.Attempt) (task.Attempt, []string, error) {
	params := record.Plan
	update, err := executor.db.GetTaskByDedupeKey(ctx, dedupeTaskKey(imageAutoApplyDedupeKey(record, params), record.NodeID))
	if err != nil {
		return task.Attempt{}, nil, err
	}
	updateParams := update.Plan
	return update, updateParams.ImageNames, nil
}

func imageAutoApplyDedupeKey(record task.Attempt, params task.Plan) string {
	if params.ImageCheckBatchID == "" {
		return "post:" + record.TaskID + ":image-auto-apply"
	}
	return imageCheckUpdateKey(params.ImageCheckBatchID)
}

func imageCheckUpdateKey(batchID string) string {
	if batchID == "" {
		return ""
	}
	return "image-check:" + batchID + ":auto-apply"
}

func (executor *controllerTaskExecutor) reconcileServiceDigestChecks(ctx context.Context, service repo.Service, imageNames []string, checkedAfter, checkedBefore time.Time) (bool, error) {
	checks, err := executor.db.LatestServiceImageUpdateChecks(ctx, service.Name, service.TargetNodes[0])
	if err != nil {
		return false, err
	}
	states, err := executor.db.ListServiceImageStates(ctx, service.Name)
	if err != nil {
		return false, err
	}
	checksByImage := make(map[string]*store.ServiceImageUpdateCheck, len(checks))
	for index := range checks {
		checksByImage[checks[index].ImageName] = &checks[index]
	}
	changed := false
	for _, imageName := range imageNames {
		check := checksByImage[imageName]
		if check == nil || check.CheckedAt.Before(checkedAfter) || check.CheckedAt.After(checkedBefore) {
			return false, nil
		}
		if check.PolicyType != imageUpdatePolicyDigest || check.CheckStatus == store.ImageCheckStatusError {
			continue
		}
		currentDigest, available, errorSummary := serviceDigestUpdateState(*check, states, service.TargetNodes, checkedAfter, checkedBefore)
		check.CurrentDigest = currentDigest
		check.UpdateAvailable = available
		check.ErrorSummary = errorSummary
		check.CheckStatus = store.ImageCheckStatusOK
		if errorSummary != "" {
			check.CheckStatus = store.ImageCheckStatusError
		}
		changed = true
	}
	if !changed {
		return true, nil
	}
	return true, executor.db.UpsertServiceImageUpdateChecks(ctx, checks)
}
