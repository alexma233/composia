package controller

import (
	"context"
	"errors"
	"fmt"

	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"

	"connectrpc.com/connect/v2"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

func serviceRuntimePayload(ctx context.Context, cfg *config.ControllerConfig, record task.Attempt, params task.Plan) (*agentv1.GetServiceTaskRuntimeResponse, error) {
	primary, err := taskServiceRevision(ctx, cfg, record, params, "", false)
	if err != nil {
		return nil, err
	}
	if primary.Definition.Meta.DataProtect == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "service does not declare data protection")
	}
	provider := primary
	if params.RusticDir == primary.Directory && record.Type == task.TypeBackup && params.Migration == nil {
		if params.RusticRevision != primary.Commit || params.RusticFingerprint != primary.Fingerprint {
			return nil, rpcError(connect.CodeFailedPrecondition, repo.ErrVersionMismatch)
		}
		if err := validateRusticServiceTargetNode(primary.Definition, record.NodeID); err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
	} else {
		if params.RusticDir == "" || params.RusticDir == primary.Directory {
			return nil, connect.NewError(connect.CodeFailedPrecondition, "runtime requires a separate Rustic provider")
		}
		provider, err = taskServiceRevision(ctx, cfg, record, params, params.RusticDir, false)
		if err != nil {
			return nil, err
		}
	}
	meta := provider.Definition.Meta
	rustic := &agentv1.RusticRuntime{
		ServiceName: provider.Name, ServiceDir: provider.Directory, NodeId: record.NodeID,
		ComposeService: meta.RusticComposeService(), Profile: meta.RusticProfile(), DataProtectDir: meta.RusticDataProtectDir(),
	}
	response := &agentv1.GetServiceTaskRuntimeResponse{RepoRevision: primary.Commit, ServiceDir: primary.Directory}
	if record.Type == task.TypeRestore {
		restore, e := buildRestoreRuntime(primary.Definition, rustic, params)
		if e != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, e)
		}
		response.Runtime = &agentv1.GetServiceTaskRuntimeResponse_Restore{Restore: restore}
	} else {
		backup, e := buildBackupRuntime(primary.Definition, rustic, params)
		if e != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, e)
		}
		response.Runtime = &agentv1.GetServiceTaskRuntimeResponse_Backup{Backup: backup}
	}
	return response, nil
}

func buildBackupRuntime(service repo.Service, rustic *agentv1.RusticRuntime, params task.Plan) (*agentv1.BackupRuntime, error) {
	selected := make(map[string]struct{}, len(params.DataNames))
	for _, name := range params.DataNames {
		selected[name] = struct{}{}
	}
	runtime := &agentv1.BackupRuntime{Rustic: rustic}
	for _, data := range service.Meta.DataProtect.Data {
		if _, ok := selected[data.Name]; !ok || data.Backup == nil {
			continue
		}
		provider := backupProviderRustic
		if service.Meta.Backup != nil {
			for _, backupItem := range service.Meta.Backup.Data {
				if backupItem.Name == data.Name {
					if backupItem.Provider != "" {
						provider = backupItem.Provider
					}
					break
				}
			}
		}
		if provider != backupProviderRustic {
			return nil, fmt.Errorf("backup provider %q is not implemented", provider)
		}
		runtime.Items = append(runtime.Items, &agentv1.BackupRuntimeItem{
			Name: data.Name, Strategy: data.Backup.Strategy, Service: data.Backup.Service, User: data.Backup.User,
			Include: data.Backup.Include, Provider: provider, Tags: []string{"composia-service:" + service.Name, "composia-data:" + data.Name},
		})
	}
	return runtime, nil
}

var (
	protoRestoreMode   = rpcutil.EnumEncoder[string, agentv1.RestoreMode](agentv1.RestoreMode_name)
	protoRestoreAction = rpcutil.EnumEncoder[string, agentv1.RestoreAction](agentv1.RestoreAction_name)
)

func buildRestoreRuntime(service repo.Service, rustic *agentv1.RusticRuntime, params task.Plan) (*agentv1.RestoreRuntime, error) {
	plan := params.Restore
	if plan == nil || protoRestoreMode(plan.Mode) == 0 || protoRestoreAction(plan.Action) == 0 {
		return nil, errors.New("restore requires a pinned restore plan")
	}
	progress := plan.Progress
	runtime := &agentv1.RestoreRuntime{Rustic: rustic, Plan: &agentv1.RestoreRuntimePlan{
		Mode: protoRestoreMode(plan.Mode), Action: protoRestoreAction(plan.Action),
		SourceNodeId: plan.SourceNodeID, PreviousRevision: plan.PreviousRevision, Includes: plan.Includes,
		Progress: &agentv1.RestoreProgress{
			Sequence: progress.Sequence, Phase: progress.Phase, WasRunning: progress.WasRunning,
			Targets: progress.Targets, RollbackRefs: progress.RollbackRefs, ExistingVolumes: progress.ExistingVolumes,
		},
	}}
	artifactsByName := make(map[string]string, len(params.RestoreItems))
	for _, item := range params.RestoreItems {
		if item.DataName == "" || item.ArtifactRef == "" {
			continue
		}
		artifactsByName[item.DataName] = item.ArtifactRef
	}
	for _, data := range service.Meta.DataProtect.Data {
		artifactRef, ok := artifactsByName[data.Name]
		if !ok || data.Restore == nil {
			continue
		}
		runtime.Items = append(runtime.Items, &agentv1.RestoreRuntimeItem{
			Name: data.Name, Strategy: data.Restore.Strategy, Service: data.Restore.Service, User: data.Restore.User,
			Include: data.Restore.Include, Provider: backupProviderRustic, ArtifactRef: artifactRef,
		})
	}
	if len(runtime.Items) == 0 || len(runtime.Items) != len(params.RestoreItems) {
		return nil, errors.New("restore requires a compatible definition for every selected item")
	}
	return runtime, nil
}
