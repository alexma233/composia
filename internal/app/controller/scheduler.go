package controller

import (
	"context"
	"encoding/json"
	"log"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/schedule"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

const schedulerTickInterval = 15 * time.Second

func runScheduledTasks(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, availableNodeIDs map[string]struct{}, taskQueue *taskQueueNotifier, repoMu *sync.Mutex) {
	if db == nil || cfg == nil || repoMu == nil {
		return
	}
	ticker := time.NewTicker(schedulerTickInterval)
	defer ticker.Stop()

	runPass := func() {
		repoMu.Lock()
		defer repoMu.Unlock()
		if err := runScheduledTasksPass(ctx, db, cfg, availableNodeIDs, taskQueue, time.Now().UTC()); err != nil {
			log.Printf("scheduler pass failed: %v", err)
		}
	}

	runPass()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runPass()
		}
	}
}

func runScheduledTasksPass(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, availableNodeIDs map[string]struct{}, taskQueue *taskQueueNotifier, now time.Time) error {
	services, err := repo.DiscoverServices(cfg.RepoDir, availableNodeIDs)
	if err != nil {
		return err
	}
	windowStart := schedule.WindowStart(now)
	items := make([]store.ScheduledItem, 0)
	imageGroups := make(map[store.ScheduleTarget][]string)
	for _, service := range services {
		if !service.Enabled {
			continue
		}
		add := func(kind task.Type, node, name, spec string) {
			if spec == "" {
				return
			}
			parsed, err := schedule.Parse(spec)
			if err != nil {
				log.Printf("invalid %s schedule for %s/%s: %v", kind, service.Name, name, err)
				return
			}
			items = append(items, store.ScheduledItem{
				ScheduleTarget: store.ScheduleTarget{Service: service.Name, Node: node, Type: kind},
				Name:           name, Due: schedule.DueNow(parsed, windowStart),
			})
		}
		groups := make(map[string][]string)
		for _, node := range service.TargetNodes {
			instance, err := db.GetServiceInstanceSnapshot(ctx, service.Name, node)
			if err != nil {
				return err
			}
			if instance.AppliedFingerprint == "" {
				continue
			}
			local, err := appliedService(cfg, instance)
			if err != nil {
				log.Printf("scheduler: read applied configuration for %s@%s: %v", service.Name, node, err)
				continue
			}
			if !local.Enabled {
				continue
			}
			if local.Meta.Backup != nil {
				for _, item := range local.Meta.Backup.Data {
					if item.Enabled == nil || *item.Enabled {
						add(task.TypeBackup, node, item.Name, effectiveBackupSchedule(cfg, item.Schedule))
					}
				}
			}
			if canCheckServiceImages(local) {
				groups[instance.AppliedFingerprint] = append(groups[instance.AppliedFingerprint], node)
				for name, image := range local.Meta.Update.Images {
					add(task.TypeImageCheck, node, name, effectiveImageCheckSchedule(cfg, local.Meta.Update.CheckSchedule, image.CheckSchedule))
				}
			}
		}
		for _, group := range groups {
			for _, node := range group {
				imageGroups[store.ScheduleTarget{Service: service.Name, Node: node, Type: task.TypeImageCheck}] = group
			}
		}
	}
	batches, err := db.PendingSchedules(ctx, items, windowStart)
	if err != nil {
		return err
	}
	server := &serviceCommandServer{db: db, cfg: cfg, availableNodeIDs: availableNodeIDs, taskQueue: taskQueue}
	// Pending work belongs to each node. Only share discovery for identical Applied and due images.
	images := make(map[store.ScheduleTarget][]string)
	for _, batch := range batches {
		if batch.Type == task.TypeImageCheck {
			images[batch.ScheduleTarget] = batch.Names
		}
	}
	var order []store.ScheduleTarget
	pending := make(map[store.ScheduleTarget][]task.Attempt)
	for _, batch := range batches {
		options := serviceTaskCreateOptions{Source: task.SourceSchedule, CreatedAt: &windowStart}
		var nodes, data []string
		if batch.Type == task.TypeImageCheck {
			if _, pending := images[batch.ScheduleTarget]; !pending {
				continue
			}
			for _, node := range imageGroups[batch.ScheduleTarget] {
				key := store.ScheduleTarget{Service: batch.Service, Node: node, Type: batch.Type}
				if slices.Equal(images[key], batch.Names) {
					nodes = append(nodes, node)
					delete(images, key)
				}
			}
			if len(nodes) == 0 {
				continue
			}
			options.ImageNames = batch.Names
			options.SemverAllow = effectiveControllerSemverAllow(cfg)
		} else {
			nodes, data = []string{batch.Node}, batch.Names
		}
		records, err := server.planServiceTasks(ctx, batch.Service, nodes, batch.Type, data, options)
		if err != nil {
			log.Printf("scheduler deferred %s for %s: %v", batch.Type, batch.Service, err)
			continue
		}
		key := store.ScheduleTarget{Service: batch.Service, Type: batch.Type}
		if len(pending[key]) == 0 {
			order = append(order, key)
		}
		pending[key] = append(pending[key], records...)
	}
	for _, key := range order {
		if _, err := server.admitServiceTasks(ctx, task.Operation{Type: key.Type, ServiceName: key.Service}, pending[key], ""); err != nil {
			log.Printf("scheduler deferred %s for %s: %v", key.Type, key.Service, err)
		}
	}
	if err := scheduleRusticMaintenance(ctx, db, cfg, availableNodeIDs, taskQueue, windowStart); err != nil {
		log.Printf("scheduler rustic maintenance scan failed: %v", err)
	}
	return nil
}

func effectiveControllerSemverAllow(cfg *config.ControllerConfig) []string {
	if cfg == nil || cfg.Updates == nil || cfg.Updates.Semver == nil || len(cfg.Updates.Semver.DefaultAllow) == 0 {
		return nil
	}
	return append([]string(nil), cfg.Updates.Semver.DefaultAllow...)
}

func effectiveImageCheckSchedule(cfg *config.ControllerConfig, serviceSchedule, imageSchedule string) string {
	imageSchedule = schedule.Normalize(imageSchedule)
	if schedule.IsDisabled(imageSchedule) {
		return ""
	}
	if imageSchedule != "" {
		return imageSchedule
	}
	serviceSchedule = schedule.Normalize(serviceSchedule)
	if schedule.IsDisabled(serviceSchedule) {
		return ""
	}
	if serviceSchedule != "" {
		return serviceSchedule
	}
	if cfg == nil || cfg.Updates == nil {
		return ""
	}
	defaultSchedule := schedule.Normalize(cfg.Updates.DefaultCheckSchedule)
	if defaultSchedule == "" || schedule.IsDisabled(defaultSchedule) {
		return ""
	}
	return defaultSchedule
}

func effectiveBackupSchedule(cfg *config.ControllerConfig, itemSchedule string) string {
	itemSchedule = schedule.Normalize(itemSchedule)
	if schedule.IsDisabled(itemSchedule) {
		return ""
	}
	if itemSchedule != "" {
		return itemSchedule
	}
	if cfg == nil || cfg.Backup == nil {
		return ""
	}
	defaultSchedule := schedule.Normalize(cfg.Backup.DefaultSchedule)
	if defaultSchedule == "" || schedule.IsDisabled(defaultSchedule) {
		return ""
	}
	return defaultSchedule
}

func scheduleRusticMaintenance(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, availableNodeIDs map[string]struct{}, taskQueue *taskQueueNotifier, now time.Time) error {
	if cfg.Rustic == nil || cfg.Rustic.Maintenance == nil {
		return nil
	}
	if err := scheduleRusticMaintenanceTask(ctx, db, cfg, availableNodeIDs, taskQueue, now, task.TypeRusticForget, schedule.Normalize(cfg.Rustic.Maintenance.ForgetSchedule)); err != nil {
		return err
	}
	if err := scheduleRusticMaintenanceTask(ctx, db, cfg, availableNodeIDs, taskQueue, now, task.TypeRusticPrune, schedule.Normalize(cfg.Rustic.Maintenance.PruneSchedule)); err != nil {
		return err
	}
	return nil
}

func scheduleRusticMaintenanceTask(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, availableNodeIDs map[string]struct{}, taskQueue *taskQueueNotifier, now time.Time, taskType task.Type, spec string) error {
	if spec == "" || schedule.IsDisabled(spec) {
		return nil
	}
	parsed, err := schedule.Parse(spec)
	if err != nil {
		return err
	}
	if !schedule.DueNow(parsed, now) {
		return nil
	}
	rusticService, err := repo.FindRusticInfraService(cfg.RepoDir, availableNodeIDs)
	if err != nil {
		return err
	}
	serviceDir, err := filepath.Rel(cfg.RepoDir, rusticService.Directory)
	if err != nil {
		return err
	}
	if !rusticService.Enabled {
		return nil
	}
	nodeID, err := chooseScheduledRusticMainNode(ctx, db, cfg, rusticService, taskType)
	if err != nil {
		return err
	}
	paramsJSONBytes, err := json.Marshal(rusticMaintenanceTaskParams{ServiceDir: serviceDir, RepoWide: true})
	if err != nil {
		return err
	}
	paramsJSON := string(paramsJSONBytes)
	exists, err := db.HasMatchingTaskInWindow(ctx, task.SourceSchedule, taskType, rusticService.Name, nodeID, paramsJSON, now)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	createdAt := now
	if _, err := createNodeRusticMaintenanceTask(ctx, db, cfg, availableNodeIDs, nodeID, taskType, rusticMaintenanceTaskParams{ServiceDir: serviceDir, RepoWide: true}, task.SourceSchedule, &createdAt); err != nil {
		return err
	}
	taskQueue.Notify()
	return nil
}

func chooseScheduledRusticMainNode(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, rusticService repo.Service, taskType task.Type) (string, error) {
	candidates := append([]string(nil), rusticService.TargetNodes...)
	if cfg.Rustic != nil && len(cfg.Rustic.MainNodes) > 0 {
		allowed := make(map[string]struct{}, len(cfg.Rustic.MainNodes))
		for _, nodeID := range cfg.Rustic.MainNodes {
			allowed[nodeID] = struct{}{}
		}
		filtered := make([]string, 0, len(candidates))
		for _, nodeID := range candidates {
			if _, ok := allowed[nodeID]; ok {
				filtered = append(filtered, nodeID)
			}
		}
		candidates = filtered
	}
	if len(candidates) == 0 {
		return "", errNoEligibleRusticNode(taskType)
	}
	slices.Sort(candidates)
	for _, nodeID := range candidates {
		if err := validateTaskTargetNode(ctx, db, cfg, nodeID, taskType); err == nil {
			return nodeID, nil
		}
	}
	return "", errNoEligibleRusticNode(taskType)
}

func errNoEligibleRusticNode(taskType task.Type) error {
	return &scheduledRusticNodeError{taskType: taskType}
}

type scheduledRusticNodeError struct {
	taskType task.Type
}

func (err *scheduledRusticNodeError) Error() string {
	return "no eligible online rustic main node is available for " + string(err.taskType)
}
