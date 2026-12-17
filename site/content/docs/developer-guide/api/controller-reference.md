---
title: "Controller Reference"
weight: 10
---

# Protocol Documentation
<a name="top"></a>

## Table of Contents

- [proto/composia/controller/v1/system.proto](#proto_composia_controller_v1_system-proto)
    - [AccessTokenSummary](#composia-controller-v1-AccessTokenSummary)
    - [BackupConfigSummary](#composia-controller-v1-BackupConfigSummary)
    - [Capability](#composia-controller-v1-Capability)
    - [DNSConfigSummary](#composia-controller-v1-DNSConfigSummary)
    - [GetCapabilitiesRequest](#composia-controller-v1-GetCapabilitiesRequest)
    - [GetCapabilitiesResponse](#composia-controller-v1-GetCapabilitiesResponse)
    - [GetCurrentConfigRequest](#composia-controller-v1-GetCurrentConfigRequest)
    - [GetCurrentConfigResponse](#composia-controller-v1-GetCurrentConfigResponse)
    - [GetSystemStatusRequest](#composia-controller-v1-GetSystemStatusRequest)
    - [GetSystemStatusResponse](#composia-controller-v1-GetSystemStatusResponse)
    - [GitConfigSummary](#composia-controller-v1-GitConfigSummary)
    - [GlobalCapabilities](#composia-controller-v1-GlobalCapabilities)
    - [NodeConfigSummary](#composia-controller-v1-NodeConfigSummary)
    - [ReloadControllerConfigRequest](#composia-controller-v1-ReloadControllerConfigRequest)
    - [ReloadControllerConfigResponse](#composia-controller-v1-ReloadControllerConfigResponse)
    - [SecretsConfigSummary](#composia-controller-v1-SecretsConfigSummary)

    - [CapabilityReasonCode](#composia-controller-v1-CapabilityReasonCode)

    - [SystemService](#composia-controller-v1-SystemService)

- [proto/composia/controller/v1/task.proto](#proto_composia_controller_v1_task-proto)
    - [Attempt](#composia-controller-v1-Attempt)
    - [CreateMigrationRollbackRequest](#composia-controller-v1-CreateMigrationRollbackRequest)
    - [Execution](#composia-controller-v1-Execution)
    - [FailLostExecutionRequest](#composia-controller-v1-FailLostExecutionRequest)
    - [GetOperationRequest](#composia-controller-v1-GetOperationRequest)
    - [ListOperationsRequest](#composia-controller-v1-ListOperationsRequest)
    - [ListOperationsResponse](#composia-controller-v1-ListOperationsResponse)
    - [MigrationState](#composia-controller-v1-MigrationState)
    - [Operation](#composia-controller-v1-Operation)
    - [OperationActionResponse](#composia-controller-v1-OperationActionResponse)
    - [OperationSummary](#composia-controller-v1-OperationSummary)
    - [ResolveOperationConfirmationRequest](#composia-controller-v1-ResolveOperationConfirmationRequest)
    - [RestoreState](#composia-controller-v1-RestoreState)
    - [RestoreState.TargetsEntry](#composia-controller-v1-RestoreState-TargetsEntry)
    - [RetryOperationRequest](#composia-controller-v1-RetryOperationRequest)
    - [Step](#composia-controller-v1-Step)
    - [TailOperationLogsRequest](#composia-controller-v1-TailOperationLogsRequest)
    - [TailOperationLogsResponse](#composia-controller-v1-TailOperationLogsResponse)

    - [AttemptPhase](#composia-controller-v1-AttemptPhase)
    - [ExecutionState](#composia-controller-v1-ExecutionState)
    - [TaskConfirmationDecision](#composia-controller-v1-TaskConfirmationDecision)
    - [TaskSource](#composia-controller-v1-TaskSource)
    - [TaskStatus](#composia-controller-v1-TaskStatus)
    - [TaskStepName](#composia-controller-v1-TaskStepName)
    - [TaskType](#composia-controller-v1-TaskType)

    - [OperationService](#composia-controller-v1-OperationService)

- [proto/composia/controller/v1/backup.proto](#proto_composia_controller_v1_backup-proto)
    - [BackupActionCapabilities](#composia-controller-v1-BackupActionCapabilities)
    - [BackupSummary](#composia-controller-v1-BackupSummary)
    - [GetBackupRequest](#composia-controller-v1-GetBackupRequest)
    - [GetBackupResponse](#composia-controller-v1-GetBackupResponse)
    - [ListBackupsRequest](#composia-controller-v1-ListBackupsRequest)
    - [ListBackupsResponse](#composia-controller-v1-ListBackupsResponse)
    - [RestoreBackupRequest](#composia-controller-v1-RestoreBackupRequest)
    - [RestoreItemChoice](#composia-controller-v1-RestoreItemChoice)
    - [RestoreTarget](#composia-controller-v1-RestoreTarget)

    - [BackupCommandService](#composia-controller-v1-BackupCommandService)
    - [BackupQueryService](#composia-controller-v1-BackupQueryService)

- [proto/composia/controller/v1/container.proto](#proto_composia_controller_v1_container-proto)
    - [GetContainerLogsRequest](#composia-controller-v1-GetContainerLogsRequest)
    - [GetContainerLogsResponse](#composia-controller-v1-GetContainerLogsResponse)
    - [OpenContainerExecRequest](#composia-controller-v1-OpenContainerExecRequest)
    - [OpenContainerExecResponse](#composia-controller-v1-OpenContainerExecResponse)
    - [RemoveContainerRequest](#composia-controller-v1-RemoveContainerRequest)
    - [RemoveImageRequest](#composia-controller-v1-RemoveImageRequest)
    - [RemoveNetworkRequest](#composia-controller-v1-RemoveNetworkRequest)
    - [RemoveVolumeRequest](#composia-controller-v1-RemoveVolumeRequest)
    - [RunContainerActionRequest](#composia-controller-v1-RunContainerActionRequest)
    - [RunContainerExecRequest](#composia-controller-v1-RunContainerExecRequest)
    - [RunContainerExecResponse](#composia-controller-v1-RunContainerExecResponse)

    - [ContainerAction](#composia-controller-v1-ContainerAction)

    - [DockerCommandService](#composia-controller-v1-DockerCommandService)

- [proto/composia/controller/v1/controller_config.proto](#proto_composia_controller_v1_controller_config-proto)
    - [GetEditableConfigRequest](#composia-controller-v1-GetEditableConfigRequest)
    - [GetEditableConfigResponse](#composia-controller-v1-GetEditableConfigResponse)
    - [UpdateEditableConfigRequest](#composia-controller-v1-UpdateEditableConfigRequest)
    - [UpdateEditableConfigResponse](#composia-controller-v1-UpdateEditableConfigResponse)

    - [ControllerConfigService](#composia-controller-v1-ControllerConfigService)

- [proto/composia/controller/v1/node.proto](#proto_composia_controller_v1_node-proto)
    - [ContainerInfo](#composia-controller-v1-ContainerInfo)
    - [ContainerInfo.LabelsEntry](#composia-controller-v1-ContainerInfo-LabelsEntry)
    - [DockerStats](#composia-controller-v1-DockerStats)
    - [ForgetNodeRusticRequest](#composia-controller-v1-ForgetNodeRusticRequest)
    - [GetNodeDockerStatsRequest](#composia-controller-v1-GetNodeDockerStatsRequest)
    - [GetNodeDockerStatsResponse](#composia-controller-v1-GetNodeDockerStatsResponse)
    - [GetNodeRequest](#composia-controller-v1-GetNodeRequest)
    - [GetNodeResponse](#composia-controller-v1-GetNodeResponse)
    - [ImageInfo](#composia-controller-v1-ImageInfo)
    - [InitNodeRusticRequest](#composia-controller-v1-InitNodeRusticRequest)
    - [InspectNodeContainerRequest](#composia-controller-v1-InspectNodeContainerRequest)
    - [InspectNodeContainerResponse](#composia-controller-v1-InspectNodeContainerResponse)
    - [InspectNodeImageRequest](#composia-controller-v1-InspectNodeImageRequest)
    - [InspectNodeImageResponse](#composia-controller-v1-InspectNodeImageResponse)
    - [InspectNodeNetworkRequest](#composia-controller-v1-InspectNodeNetworkRequest)
    - [InspectNodeNetworkResponse](#composia-controller-v1-InspectNodeNetworkResponse)
    - [InspectNodeVolumeRequest](#composia-controller-v1-InspectNodeVolumeRequest)
    - [InspectNodeVolumeResponse](#composia-controller-v1-InspectNodeVolumeResponse)
    - [ListNodeContainersRequest](#composia-controller-v1-ListNodeContainersRequest)
    - [ListNodeContainersResponse](#composia-controller-v1-ListNodeContainersResponse)
    - [ListNodeImagesRequest](#composia-controller-v1-ListNodeImagesRequest)
    - [ListNodeImagesResponse](#composia-controller-v1-ListNodeImagesResponse)
    - [ListNodeNetworksRequest](#composia-controller-v1-ListNodeNetworksRequest)
    - [ListNodeNetworksResponse](#composia-controller-v1-ListNodeNetworksResponse)
    - [ListNodeVolumesRequest](#composia-controller-v1-ListNodeVolumesRequest)
    - [ListNodeVolumesResponse](#composia-controller-v1-ListNodeVolumesResponse)
    - [ListNodesRequest](#composia-controller-v1-ListNodesRequest)
    - [ListNodesResponse](#composia-controller-v1-ListNodesResponse)
    - [NetworkInfo](#composia-controller-v1-NetworkInfo)
    - [NetworkInfo.LabelsEntry](#composia-controller-v1-NetworkInfo-LabelsEntry)
    - [NodeActionCapabilities](#composia-controller-v1-NodeActionCapabilities)
    - [NodeSummary](#composia-controller-v1-NodeSummary)
    - [PruneNodeDockerRequest](#composia-controller-v1-PruneNodeDockerRequest)
    - [PruneNodeRusticRequest](#composia-controller-v1-PruneNodeRusticRequest)
    - [ReloadNodeCaddyRequest](#composia-controller-v1-ReloadNodeCaddyRequest)
    - [SyncNodeCaddyFilesRequest](#composia-controller-v1-SyncNodeCaddyFilesRequest)
    - [VolumeInfo](#composia-controller-v1-VolumeInfo)
    - [VolumeInfo.LabelsEntry](#composia-controller-v1-VolumeInfo-LabelsEntry)

    - [DockerQueryService](#composia-controller-v1-DockerQueryService)
    - [NodeMaintenanceService](#composia-controller-v1-NodeMaintenanceService)
    - [NodeQueryService](#composia-controller-v1-NodeQueryService)

- [proto/composia/controller/v1/repo.proto](#proto_composia_controller_v1_repo-proto)
    - [CreateRepoDirectoryRequest](#composia-controller-v1-CreateRepoDirectoryRequest)
    - [CreateRepoFileRequest](#composia-controller-v1-CreateRepoFileRequest)
    - [CreateRepoServiceFolderRequest](#composia-controller-v1-CreateRepoServiceFolderRequest)
    - [DeleteRepoPathRequest](#composia-controller-v1-DeleteRepoPathRequest)
    - [EditError](#composia-controller-v1-EditError)
    - [GetRepoFileRequest](#composia-controller-v1-GetRepoFileRequest)
    - [GetRepoFileResponse](#composia-controller-v1-GetRepoFileResponse)
    - [GetRepoHeadRequest](#composia-controller-v1-GetRepoHeadRequest)
    - [GetRepoHeadResponse](#composia-controller-v1-GetRepoHeadResponse)
    - [ListRepoCommitsRequest](#composia-controller-v1-ListRepoCommitsRequest)
    - [ListRepoCommitsResponse](#composia-controller-v1-ListRepoCommitsResponse)
    - [ListRepoFilesRequest](#composia-controller-v1-ListRepoFilesRequest)
    - [ListRepoFilesResponse](#composia-controller-v1-ListRepoFilesResponse)
    - [MoveRepoPathRequest](#composia-controller-v1-MoveRepoPathRequest)
    - [RepoCommitSummary](#composia-controller-v1-RepoCommitSummary)
    - [RepoFileEntry](#composia-controller-v1-RepoFileEntry)
    - [RepoFileUpdate](#composia-controller-v1-RepoFileUpdate)
    - [RepoValidationError](#composia-controller-v1-RepoValidationError)
    - [RepoWriteResult](#composia-controller-v1-RepoWriteResult)
    - [SyncRepoRequest](#composia-controller-v1-SyncRepoRequest)
    - [SyncRepoResponse](#composia-controller-v1-SyncRepoResponse)
    - [UpdateRepoFileRequest](#composia-controller-v1-UpdateRepoFileRequest)
    - [ValidateRepoRequest](#composia-controller-v1-ValidateRepoRequest)
    - [ValidateRepoResponse](#composia-controller-v1-ValidateRepoResponse)

    - [RepoCommandService](#composia-controller-v1-RepoCommandService)
    - [RepoQueryService](#composia-controller-v1-RepoQueryService)

- [proto/composia/controller/v1/service.proto](#proto_composia_controller_v1_service-proto)
    - [GetServiceImageUpdateChecksRequest](#composia-controller-v1-GetServiceImageUpdateChecksRequest)
    - [GetServiceImageUpdateChecksResponse](#composia-controller-v1-GetServiceImageUpdateChecksResponse)
    - [GetServiceInstanceRequest](#composia-controller-v1-GetServiceInstanceRequest)
    - [GetServiceInstanceResponse](#composia-controller-v1-GetServiceInstanceResponse)
    - [GetServiceRequest](#composia-controller-v1-GetServiceRequest)
    - [GetServiceResponse](#composia-controller-v1-GetServiceResponse)
    - [GetServiceWorkspaceRequest](#composia-controller-v1-GetServiceWorkspaceRequest)
    - [GetServiceWorkspaceResponse](#composia-controller-v1-GetServiceWorkspaceResponse)
    - [ImageUpdateSelection](#composia-controller-v1-ImageUpdateSelection)
    - [ListServiceInstancesRequest](#composia-controller-v1-ListServiceInstancesRequest)
    - [ListServiceInstancesResponse](#composia-controller-v1-ListServiceInstancesResponse)
    - [ListServiceWorkspacesRequest](#composia-controller-v1-ListServiceWorkspacesRequest)
    - [ListServiceWorkspacesResponse](#composia-controller-v1-ListServiceWorkspacesResponse)
    - [ListServicesRequest](#composia-controller-v1-ListServicesRequest)
    - [ListServicesResponse](#composia-controller-v1-ListServicesResponse)
    - [MigrateServiceRequest](#composia-controller-v1-MigrateServiceRequest)
    - [RunServiceActionRequest](#composia-controller-v1-RunServiceActionRequest)
    - [RunServiceActionResponse](#composia-controller-v1-RunServiceActionResponse)
    - [ServiceActionCapabilities](#composia-controller-v1-ServiceActionCapabilities)
    - [ServiceContainerSummary](#composia-controller-v1-ServiceContainerSummary)
    - [ServiceImageUpdateCheckSummary](#composia-controller-v1-ServiceImageUpdateCheckSummary)
    - [ServiceInstanceDetail](#composia-controller-v1-ServiceInstanceDetail)
    - [ServiceInstanceSummary](#composia-controller-v1-ServiceInstanceSummary)
    - [ServiceSummary](#composia-controller-v1-ServiceSummary)
    - [ServiceVersion](#composia-controller-v1-ServiceVersion)
    - [ServiceWorkspaceSnapshot](#composia-controller-v1-ServiceWorkspaceSnapshot)
    - [ServiceWorkspaceSummary](#composia-controller-v1-ServiceWorkspaceSummary)
    - [WorkspaceIndex](#composia-controller-v1-WorkspaceIndex)
    - [WorkspaceLink](#composia-controller-v1-WorkspaceLink)

    - [ComposeRecreateMode](#composia-controller-v1-ComposeRecreateMode)
    - [ServiceAction](#composia-controller-v1-ServiceAction)

    - [ServiceCommandService](#composia-controller-v1-ServiceCommandService)
    - [ServiceInstanceService](#composia-controller-v1-ServiceInstanceService)
    - [ServiceQueryService](#composia-controller-v1-ServiceQueryService)

- [Scalar Value Types](#scalar-value-types)



<a name="proto_composia_controller_v1_system-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## proto/composia/controller/v1/system.proto



<a name="composia-controller-v1-AccessTokenSummary"></a>

### AccessTokenSummary
AccessTokenSummary describes one controller access token without exposing the token string.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  | name is the operator-facing token name. |
| enabled | [bool](#bool) |  | enabled reports whether this token may be used. |
| comment | [string](#string) |  | comment is the optional operator note attached to the token. |






<a name="composia-controller-v1-BackupConfigSummary"></a>

### BackupConfigSummary
BackupConfigSummary describes optional backup integration state.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| has_rustic | [bool](#bool) |  | has_rustic reports whether Rustic backup integration is configured. |






<a name="composia-controller-v1-Capability"></a>

### Capability
Capability describes whether a feature or action may currently be used.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| enabled | [bool](#bool) |  |  |
| reason_code | [CapabilityReasonCode](#composia-controller-v1-CapabilityReasonCode) |  | reason_code explains why the capability is disabled when enabled is false. |






<a name="composia-controller-v1-DNSConfigSummary"></a>

### DNSConfigSummary
DNSConfigSummary describes optional DNS integration state.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| has_cloudflare | [bool](#bool) |  | has_cloudflare reports whether Cloudflare DNS integration is configured. |






<a name="composia-controller-v1-GetCapabilitiesRequest"></a>

### GetCapabilitiesRequest
GetCapabilitiesRequest requests global controller-backed feature availability.






<a name="composia-controller-v1-GetCapabilitiesResponse"></a>

### GetCapabilitiesResponse
GetCapabilitiesResponse returns global feature availability for the web UI.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| global | [GlobalCapabilities](#composia-controller-v1-GlobalCapabilities) |  |  |






<a name="composia-controller-v1-GetCurrentConfigRequest"></a>

### GetCurrentConfigRequest
GetCurrentConfigRequest requests the active redacted controller config.






<a name="composia-controller-v1-GetCurrentConfigResponse"></a>

### GetCurrentConfigResponse
GetCurrentConfigResponse contains redacted config summaries only.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| listen_addr | [string](#string) |  | listen_addr is the controller listen address. |
| git | [GitConfigSummary](#composia-controller-v1-GitConfigSummary) |  | git is the configured Git sync summary for the controller repo. |
| nodes | [NodeConfigSummary](#composia-controller-v1-NodeConfigSummary) | repeated | nodes lists configured execution nodes. |
| access_tokens | [AccessTokenSummary](#composia-controller-v1-AccessTokenSummary) | repeated | access_tokens lists token metadata without returning secret token values. |
| dns | [DNSConfigSummary](#composia-controller-v1-DNSConfigSummary) |  | dns describes optional DNS integration configuration. |
| backup | [BackupConfigSummary](#composia-controller-v1-BackupConfigSummary) |  | backup describes optional backup integration configuration. |
| secrets | [SecretsConfigSummary](#composia-controller-v1-SecretsConfigSummary) |  | secrets describes the active secrets provider configuration. |






<a name="composia-controller-v1-GetSystemStatusRequest"></a>

### GetSystemStatusRequest
GetSystemStatusRequest requests the current controller runtime state.






<a name="composia-controller-v1-GetSystemStatusResponse"></a>

### GetSystemStatusResponse
GetSystemStatusResponse describes the current controller runtime state.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| version | [string](#string) |  | version is the controller version string. |
| now | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | now is the controller time when the response was generated. |
| configured_node_count | [uint64](#uint64) |  | configured_node_count is the number of nodes present in config. |
| online_node_count | [uint64](#uint64) |  | online_node_count is the number of nodes with a recent heartbeat. |
| service_count | [uint64](#uint64) |  | service_count is the total number of declared services. |
| running_service_count | [uint64](#uint64) |  | running_service_count is the number of declared services with at least one running instance. |






<a name="composia-controller-v1-GitConfigSummary"></a>

### GitConfigSummary
GitConfigSummary describes controller Git sync settings without credentials.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| remote_url | [string](#string) |  | remote_url is the configured Git remote URL. |
| branch | [string](#string) |  | branch is the tracked Git branch name. |
| pull_interval | [string](#string) |  | pull_interval stores the configured pull interval duration string. |
| has_auth | [bool](#bool) |  | has_auth reports whether Git auth is configured, not the auth value itself. |
| author_name | [string](#string) |  | author_name is the Git author name for controller-created commits. |
| author_email | [string](#string) |  | author_email is the Git author email for controller-created commits. |






<a name="composia-controller-v1-GlobalCapabilities"></a>

### GlobalCapabilities
GlobalCapabilities describes controller-wide feature availability.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| backup | [Capability](#composia-controller-v1-Capability) |  |  |
| dns | [Capability](#composia-controller-v1-Capability) |  |  |
| secrets | [Capability](#composia-controller-v1-Capability) |  |  |
| rustic_maintenance | [Capability](#composia-controller-v1-Capability) |  |  |






<a name="composia-controller-v1-NodeConfigSummary"></a>

### NodeConfigSummary
NodeConfigSummary describes one configured node entry.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| id | [string](#string) |  | id is the stable node identifier used across controller and agents. |
| display_name | [string](#string) |  | display_name is the human-readable node label. |
| enabled | [bool](#bool) |  | enabled reports whether the node is eligible for controller actions. |
| public_ipv4 | [string](#string) |  | public_ipv4 is empty when no public IPv4 address is configured. |
| public_ipv6 | [string](#string) |  | public_ipv6 is empty when no public IPv6 address is configured. |






<a name="composia-controller-v1-ReloadControllerConfigRequest"></a>

### ReloadControllerConfigRequest
ReloadControllerConfigRequest requests an in-process controller config reload.






<a name="composia-controller-v1-ReloadControllerConfigResponse"></a>

### ReloadControllerConfigResponse
ReloadControllerConfigResponse confirms that the reload was accepted.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| accepted | [bool](#bool) |  | accepted is true when the current config passed reload validation and was scheduled. |






<a name="composia-controller-v1-SecretsConfigSummary"></a>

### SecretsConfigSummary
SecretsConfigSummary describes the active secrets provider setup.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| provider | [string](#string) |  | provider is the configured secrets provider name. |
| has_identity | [bool](#bool) |  | has_identity reports whether an identity source is configured. |
| has_recipient | [bool](#bool) |  | has_recipient reports whether a recipient source is configured. |








<a name="composia-controller-v1-CapabilityReasonCode"></a>

### CapabilityReasonCode
CapabilityReasonCode explains why a capability is disabled.

| Name | Number | Description |
| ---- | ------ | ----------- |
| CAPABILITY_REASON_CODE_UNSPECIFIED | 0 |  |
| CAPABILITY_REASON_CODE_MISSING_BACKUP_INTEGRATION | 1 |  |
| CAPABILITY_REASON_CODE_MISSING_BACKUP_DEFINITION | 2 |  |
| CAPABILITY_REASON_CODE_MISSING_RESTORE_DEFINITION | 3 |  |
| CAPABILITY_REASON_CODE_MISSING_MIGRATE_DEFINITION | 4 |  |
| CAPABILITY_REASON_CODE_MISSING_DNS_INTEGRATION | 5 |  |
| CAPABILITY_REASON_CODE_MISSING_SECRETS_CONFIG | 6 |  |
| CAPABILITY_REASON_CODE_MISSING_CADDY_INFRA | 7 |  |
| CAPABILITY_REASON_CODE_MISSING_SERVICE_META | 8 |  |
| CAPABILITY_REASON_CODE_SERVICE_NOT_DECLARED | 9 |  |
| CAPABILITY_REASON_CODE_SERVICE_DNS_NOT_DECLARED | 10 |  |
| CAPABILITY_REASON_CODE_SERVICE_NOT_CADDY_MANAGED | 11 |  |
| CAPABILITY_REASON_CODE_NODE_DISABLED | 12 |  |
| CAPABILITY_REASON_CODE_NODE_OFFLINE | 13 |  |
| CAPABILITY_REASON_CODE_NODE_NOT_ELIGIBLE | 14 |  |
| CAPABILITY_REASON_CODE_NODE_NOT_RUSTIC_MANAGED | 15 |  |
| CAPABILITY_REASON_CODE_MISSING_ELIGIBLE_RUSTIC_NODE | 16 |  |
| CAPABILITY_REASON_CODE_MISSING_ONLINE_RUSTIC_NODE | 17 |  |
| CAPABILITY_REASON_CODE_BACKUP_NOT_SUCCEEDED | 18 |  |
| CAPABILITY_REASON_CODE_BACKUP_ARTIFACT_MISSING | 19 |  |
| CAPABILITY_REASON_CODE_MISSING_RESTORE_TARGET_NODE | 20 |  |
| CAPABILITY_REASON_CODE_MISSING_CLOUDFLARE_TUNNEL_INTEGRATION | 21 |  |
| CAPABILITY_REASON_CODE_SERVICE_NOT_CLOUDFLARE_TUNNEL_MANAGED | 22 |  |







<a name="composia-controller-v1-SystemService"></a>

### SystemService
SystemService exposes controller status and redacted config data.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| GetSystemStatus | [GetSystemStatusRequest](#composia-controller-v1-GetSystemStatusRequest) | [GetSystemStatusResponse](#composia-controller-v1-GetSystemStatusResponse) | GetSystemStatus returns the current controller status and node counts. |
| ReloadControllerConfig | [ReloadControllerConfigRequest](#composia-controller-v1-ReloadControllerConfigRequest) | [ReloadControllerConfigResponse](#composia-controller-v1-ReloadControllerConfigResponse) | ReloadControllerConfig validates and applies the controller config without replacing the process. |
| GetCurrentConfig | [GetCurrentConfigRequest](#composia-controller-v1-GetCurrentConfigRequest) | [GetCurrentConfigResponse](#composia-controller-v1-GetCurrentConfigResponse) | GetCurrentConfig returns the active controller config as a redacted summary. |
| GetCapabilities | [GetCapabilitiesRequest](#composia-controller-v1-GetCapabilitiesRequest) | [GetCapabilitiesResponse](#composia-controller-v1-GetCapabilitiesResponse) | GetCapabilities returns global feature availability for the current controller state. |





<a name="proto_composia_controller_v1_task-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## proto/composia/controller/v1/task.proto



<a name="composia-controller-v1-Attempt"></a>

### Attempt



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| attempt_id | [string](#string) |  |  |
| previous_attempt_id | [string](#string) |  |  |
| node_id | [string](#string) |  |  |
| round | [uint32](#uint32) |  |  |
| status | [TaskStatus](#composia-controller-v1-TaskStatus) |  |  |
| phase | [AttemptPhase](#composia-controller-v1-AttemptPhase) |  |  |
| created_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| started_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| finished_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| repo_revision | [string](#string) |  |  |
| result_revision | [string](#string) |  |  |
| original_revision | [string](#string) |  |  |
| error_summary | [string](#string) |  |  |
| steps | [Step](#composia-controller-v1-Step) | repeated |  |
| executions | [Execution](#composia-controller-v1-Execution) | repeated |  |
| latest | [bool](#bool) |  |  |
| type | [TaskType](#composia-controller-v1-TaskType) |  |  |
| source | [TaskSource](#composia-controller-v1-TaskSource) |  |  |
| triggered_by | [string](#string) |  |  |






<a name="composia-controller-v1-CreateMigrationRollbackRequest"></a>

### CreateMigrationRollbackRequest
CreateMigrationRollbackRequest selects safe recovery actions for one migration task.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| operation_id | [string](#string) |  | Select the failed migration operation. |
| rollback_dns | [bool](#bool) |  | Legacy action; must be false. |
| deploy_source | [bool](#bool) |  | Explicit confirmation to resume the unchanged source, then restore ingress. |
| stop_target | [bool](#bool) |  | Legacy action; must be false. |
| cleanup_target | [bool](#bool) |  | Legacy action; must be false. |






<a name="composia-controller-v1-Execution"></a>

### Execution
A lease is never reused, including after manual restore confirmation.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| execution_id | [string](#string) |  |  |
| state | [ExecutionState](#composia-controller-v1-ExecutionState) |  |  |
| offered_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| accepted_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| heartbeat_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| lease_expires_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| completed_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| result | [TaskStatus](#composia-controller-v1-TaskStatus) |  |  |






<a name="composia-controller-v1-FailLostExecutionRequest"></a>

### FailLostExecutionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| execution_id | [string](#string) |  | Reconciliation applies to this grant only, never to a later delivery. |
| error_summary | [string](#string) |  |  |






<a name="composia-controller-v1-GetOperationRequest"></a>

### GetOperationRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| id | [string](#string) |  | An operation ID or an attempt ID from a historical link. |






<a name="composia-controller-v1-ListOperationsRequest"></a>

### ListOperationsRequest
ListOperationsRequest filters task results by included and excluded values.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| status | [TaskStatus](#composia-controller-v1-TaskStatus) | repeated | status includes only tasks matching one of these statuses. |
| service_name | [string](#string) | repeated | service_name includes only tasks for these services. |
| page_size | [uint32](#uint32) |  | page_size is the requested page size. |
| page | [uint32](#uint32) |  | page is the 1-based page number. |
| node_id | [string](#string) | repeated | node_id includes only tasks for these nodes. |
| type | [TaskType](#composia-controller-v1-TaskType) | repeated | type includes only tasks of these types. |
| exclude_status | [TaskStatus](#composia-controller-v1-TaskStatus) | repeated | exclude_status removes tasks matching these statuses. |
| exclude_service_name | [string](#string) | repeated | exclude_service_name removes tasks for these services. |
| exclude_node_id | [string](#string) | repeated | exclude_node_id removes tasks for these nodes. |
| exclude_type | [TaskType](#composia-controller-v1-TaskType) | repeated | exclude_type removes tasks of these types. |
| actionable_only | [bool](#bool) |  | Return active operations and eligible failures independently of history pagination. |






<a name="composia-controller-v1-ListOperationsResponse"></a>

### ListOperationsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| operations | [OperationSummary](#composia-controller-v1-OperationSummary) | repeated |  |
| total_count | [uint32](#uint32) |  |  |






<a name="composia-controller-v1-MigrationState"></a>

### MigrationState



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| source_node_id | [string](#string) |  |  |
| target_node_id | [string](#string) |  |  |
| source_was_running | [bool](#bool) |  |  |
| target_may_have_writes | [bool](#bool) |  |  |
| resume_source | [Capability](#composia-controller-v1-Capability) |  |  |
| config_only | [bool](#bool) |  |  |
| source_runtime | [string](#string) |  |  |
| target_runtime | [string](#string) |  |  |
| source_guarded | [bool](#bool) |  |  |
| acknowledge_migration | [Capability](#composia-controller-v1-Capability) |  |  |
| reconciled_by | [string](#string) |  |  |






<a name="composia-controller-v1-Operation"></a>

### Operation
Each target contributes only its most recent attempt to the outcome.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| operation_id | [string](#string) |  |  |
| type | [TaskType](#composia-controller-v1-TaskType) |  |  |
| source | [TaskSource](#composia-controller-v1-TaskSource) |  |  |
| service_name | [string](#string) |  |  |
| node_id | [string](#string) |  |  |
| status | [TaskStatus](#composia-controller-v1-TaskStatus) |  |  |
| created_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| started_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| finished_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| repo_revision | [string](#string) |  |  |
| error_summary | [string](#string) |  |  |
| triggered_by | [string](#string) |  |  |
| original_revision | [string](#string) |  |  |
| round | [uint32](#uint32) |  |  |
| total_count | [uint32](#uint32) |  |  |
| succeeded_count | [uint32](#uint32) |  |  |
| failed_count | [uint32](#uint32) |  |  |
| retry | [Capability](#composia-controller-v1-Capability) |  |  |
| attempts | [Attempt](#composia-controller-v1-Attempt) | repeated | Ordered by round and admission, including superseded attempts. |
| restore | [RestoreState](#composia-controller-v1-RestoreState) |  |  |
| migration | [MigrationState](#composia-controller-v1-MigrationState) |  |  |






<a name="composia-controller-v1-OperationActionResponse"></a>

### OperationActionResponse
Commands return a stable operation ID and, for a single target, its attempt.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| attempt_id | [string](#string) |  |  |
| status | [TaskStatus](#composia-controller-v1-TaskStatus) |  |  |
| repo_revision | [string](#string) |  |  |
| operation_id | [string](#string) |  |  |






<a name="composia-controller-v1-OperationSummary"></a>

### OperationSummary



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| operation_id | [string](#string) |  |  |
| type | [TaskType](#composia-controller-v1-TaskType) |  |  |
| status | [TaskStatus](#composia-controller-v1-TaskStatus) |  |  |
| service_name | [string](#string) |  |  |
| node_id | [string](#string) |  |  |
| created_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| total_count | [uint32](#uint32) |  |  |
| succeeded_count | [uint32](#uint32) |  |  |
| failed_count | [uint32](#uint32) |  |  |
| round | [uint32](#uint32) |  |  |
| retry | [Capability](#composia-controller-v1-Capability) |  |  |
| resume_source | [Capability](#composia-controller-v1-Capability) |  |  |
| acknowledge_migration | [Capability](#composia-controller-v1-Capability) |  |  |






<a name="composia-controller-v1-ResolveOperationConfirmationRequest"></a>

### ResolveOperationConfirmationRequest
ResolveOperationConfirmationRequest resolves a task in awaiting_confirmation state.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| operation_id | [string](#string) |  |  |
| decision | [TaskConfirmationDecision](#composia-controller-v1-TaskConfirmationDecision) |  | decision resolves the confirmation gate. |
| comment | [string](#string) |  |  |






<a name="composia-controller-v1-RestoreState"></a>

### RestoreState



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| mode | [string](#string) |  |  |
| action | [string](#string) |  |  |
| phase | [string](#string) |  |  |
| targets | [RestoreState.TargetsEntry](#composia-controller-v1-RestoreState-TargetsEntry) | repeated |  |
| backup_ids | [string](#string) | repeated |  |
| source_revision | [string](#string) |  |  |
| previous_revision | [string](#string) |  |  |
| was_running | [bool](#bool) |  |  |
| decisions | [TaskConfirmationDecision](#composia-controller-v1-TaskConfirmationDecision) | repeated | Only decisions valid at this checkpoint. Admission rechecks live constraints. |






<a name="composia-controller-v1-RestoreState-TargetsEntry"></a>

### RestoreState.TargetsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="composia-controller-v1-RetryOperationRequest"></a>

### RetryOperationRequest
RetryOperationRequest identifies the operation to retry.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| operation_id | [string](#string) |  |  |






<a name="composia-controller-v1-Step"></a>

### Step



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| step_name | [TaskStepName](#composia-controller-v1-TaskStepName) |  |  |
| status | [TaskStatus](#composia-controller-v1-TaskStatus) |  |  |
| started_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| finished_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| delegated | [Attempt](#composia-controller-v1-Attempt) |  | A delegated attempt belongs to this step, never to the operation totals. |
| execution_id | [string](#string) |  | Empty for local controller steps and history without a known grant. |






<a name="composia-controller-v1-TailOperationLogsRequest"></a>

### TailOperationLogsRequest
TailOperationLogsRequest identifies the task log stream to follow.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| id | [string](#string) |  |  |






<a name="composia-controller-v1-TailOperationLogsResponse"></a>

### TailOperationLogsResponse
TailOperationLogsResponse carries one incremental log chunk.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| content | [string](#string) |  |  |








<a name="composia-controller-v1-AttemptPhase"></a>

### AttemptPhase


| Name | Number | Description |
| ---- | ------ | ----------- |
| ATTEMPT_PHASE_UNSPECIFIED | 0 |  |
| ATTEMPT_PHASE_PREPARING | 1 |  |
| ATTEMPT_PHASE_PUBLISHING | 2 |  |



<a name="composia-controller-v1-ExecutionState"></a>

### ExecutionState


| Name | Number | Description |
| ---- | ------ | ----------- |
| EXECUTION_STATE_UNSPECIFIED | 0 |  |
| EXECUTION_STATE_OFFERED | 1 |  |
| EXECUTION_STATE_ACCEPTED | 2 |  |
| EXECUTION_STATE_LEASE_LOST | 3 |  |
| EXECUTION_STATE_EXPIRED | 4 |  |
| EXECUTION_STATE_COMPLETED | 5 |  |



<a name="composia-controller-v1-TaskConfirmationDecision"></a>

### TaskConfirmationDecision
TaskConfirmationDecision identifies how an operator resolved a confirmation gate.

| Name | Number | Description |
| ---- | ------ | ----------- |
| TASK_CONFIRMATION_DECISION_UNSPECIFIED | 0 |  |
| TASK_CONFIRMATION_DECISION_APPROVE | 1 |  |
| TASK_CONFIRMATION_DECISION_REJECT | 2 |  |
| TASK_CONFIRMATION_DECISION_ROLLBACK | 3 | Restore the pre-restore state, discarding subsequent writes. |
| TASK_CONFIRMATION_DECISION_ACKNOWLEDGE_MIGRATION_RECONCILED | 4 | The operator has stopped the target and reconciled the data manually. Release only; never start the source. |



<a name="composia-controller-v1-TaskSource"></a>

### TaskSource
TaskSource identifies what created a task.

| Name | Number | Description |
| ---- | ------ | ----------- |
| TASK_SOURCE_UNSPECIFIED | 0 |  |
| TASK_SOURCE_WEB | 1 |  |
| TASK_SOURCE_CLI | 2 |  |
| TASK_SOURCE_OTHERS | 3 |  |
| TASK_SOURCE_SCHEDULE | 4 |  |
| TASK_SOURCE_SYSTEM | 5 |  |
| TASK_SOURCE_AUTO_DEPLOY | 6 |  |



<a name="composia-controller-v1-TaskStatus"></a>

### TaskStatus
TaskStatus identifies a task lifecycle status.

| Name | Number | Description |
| ---- | ------ | ----------- |
| TASK_STATUS_UNSPECIFIED | 0 |  |
| TASK_STATUS_PENDING | 1 |  |
| TASK_STATUS_RUNNING | 2 |  |
| TASK_STATUS_AWAITING_CONFIRMATION | 3 |  |
| TASK_STATUS_SUCCEEDED | 4 |  |
| TASK_STATUS_FAILED | 5 |  |
| TASK_STATUS_CANCELLED | 6 |  |



<a name="composia-controller-v1-TaskStepName"></a>

### TaskStepName
TaskStepName identifies one recorded task step.

| Name | Number | Description |
| ---- | ------ | ----------- |
| TASK_STEP_NAME_UNSPECIFIED | 0 |  |
| TASK_STEP_NAME_RENDER | 1 |  |
| TASK_STEP_NAME_PULL | 2 |  |
| TASK_STEP_NAME_BACKUP | 3 |  |
| TASK_STEP_NAME_COMPOSE_DOWN | 4 |  |
| TASK_STEP_NAME_COMPOSE_UP | 5 |  |
| TASK_STEP_NAME_TRANSFER | 6 |  |
| TASK_STEP_NAME_RESTORE | 7 |  |
| TASK_STEP_NAME_DNS_UPDATE | 8 |  |
| TASK_STEP_NAME_CADDY_SYNC | 9 |  |
| TASK_STEP_NAME_CADDY_RELOAD | 10 |  |
| TASK_STEP_NAME_IMAGE_CHECK | 11 |  |
| TASK_STEP_NAME_INIT | 12 |  |
| TASK_STEP_NAME_PRUNE | 13 |  |
| TASK_STEP_NAME_AWAITING_CONFIRMATION | 14 |  |
| TASK_STEP_NAME_PERSIST_REPO | 15 |  |
| TASK_STEP_NAME_FINALIZE | 16 |  |
| TASK_STEP_NAME_DOCKER_START | 17 |  |
| TASK_STEP_NAME_DOCKER_STOP | 18 |  |
| TASK_STEP_NAME_DOCKER_RESTART | 19 |  |
| TASK_STEP_NAME_DOCKER_REMOVE | 20 |  |
| TASK_STEP_NAME_CLOUDFLARE_TUNNEL_SYNC | 21 |  |



<a name="composia-controller-v1-TaskType"></a>

### TaskType
TaskType identifies a controller task kind.

| Name | Number | Description |
| ---- | ------ | ----------- |
| TASK_TYPE_UNSPECIFIED | 0 |  |
| TASK_TYPE_DEPLOY | 1 |  |
| TASK_TYPE_STOP | 2 |  |
| TASK_TYPE_RESTART | 3 |  |
| TASK_TYPE_UPDATE | 4 |  |
| TASK_TYPE_BACKUP | 5 |  |
| TASK_TYPE_RESTORE | 6 |  |
| TASK_TYPE_MIGRATE | 7 |  |
| TASK_TYPE_DNS_UPDATE | 8 |  |
| TASK_TYPE_CADDY_SYNC | 9 |  |
| TASK_TYPE_CADDY_RELOAD | 10 |  |
| TASK_TYPE_IMAGE_CHECK | 11 |  |
| TASK_TYPE_PRUNE | 12 |  |
| TASK_TYPE_RUSTIC_INIT | 13 |  |
| TASK_TYPE_RUSTIC_FORGET | 14 |  |
| TASK_TYPE_RUSTIC_PRUNE | 15 |  |
| TASK_TYPE_DOCKER_START | 16 |  |
| TASK_TYPE_DOCKER_STOP | 17 |  |
| TASK_TYPE_DOCKER_RESTART | 18 |  |
| TASK_TYPE_MIGRATE_ROLLBACK | 20 |  |
| TASK_TYPE_DOCKER_REMOVE_CONTAINER | 21 |  |
| TASK_TYPE_DOCKER_REMOVE_NETWORK | 22 |  |
| TASK_TYPE_DOCKER_REMOVE_VOLUME | 23 |  |
| TASK_TYPE_DOCKER_REMOVE_IMAGE | 24 |  |
| TASK_TYPE_CLOUDFLARE_TUNNEL_SYNC | 25 |  |







<a name="composia-controller-v1-OperationService"></a>

### OperationService
OperationService exposes one history per intent, not per delivery.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| ListOperations | [ListOperationsRequest](#composia-controller-v1-ListOperationsRequest) | [ListOperationsResponse](#composia-controller-v1-ListOperationsResponse) |  |
| GetOperation | [GetOperationRequest](#composia-controller-v1-GetOperationRequest) | [Operation](#composia-controller-v1-Operation) |  |
| TailOperationLogs | [TailOperationLogsRequest](#composia-controller-v1-TailOperationLogsRequest) | [TailOperationLogsResponse](#composia-controller-v1-TailOperationLogsResponse) stream |  |
| RetryOperation | [RetryOperationRequest](#composia-controller-v1-RetryOperationRequest) | [OperationActionResponse](#composia-controller-v1-OperationActionResponse) |  |
| FailLostExecution | [FailLostExecutionRequest](#composia-controller-v1-FailLostExecutionRequest) | [OperationActionResponse](#composia-controller-v1-OperationActionResponse) |  |
| ResolveOperationConfirmation | [ResolveOperationConfirmationRequest](#composia-controller-v1-ResolveOperationConfirmationRequest) | [OperationActionResponse](#composia-controller-v1-OperationActionResponse) |  |
| CreateMigrationRollback | [CreateMigrationRollbackRequest](#composia-controller-v1-CreateMigrationRollbackRequest) | [OperationActionResponse](#composia-controller-v1-OperationActionResponse) |  |





<a name="proto_composia_controller_v1_backup-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## proto/composia/controller/v1/backup.proto



<a name="composia-controller-v1-BackupActionCapabilities"></a>

### BackupActionCapabilities
BackupActionCapabilities describes whether backup-scoped actions may run.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| restore | [Capability](#composia-controller-v1-Capability) |  |  |






<a name="composia-controller-v1-BackupSummary"></a>

### BackupSummary
BackupSummary describes one backup record in list results.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| backup_id | [string](#string) |  |  |
| attempt_id | [string](#string) |  | attempt_id links the backup record to the originating attempt. |
| service_name | [string](#string) |  |  |
| data_name | [string](#string) |  |  |
| status | [string](#string) |  | status is the latest backup status string. |
| started_at | [string](#string) |  | started_at is the backup start timestamp string. |
| finished_at | [string](#string) |  | finished_at is empty until the backup reaches a terminal state. |
| node_id | [string](#string) |  |  |
| source_revision | [string](#string) |  |  |
| source_fingerprint | [string](#string) |  |  |






<a name="composia-controller-v1-GetBackupRequest"></a>

### GetBackupRequest
GetBackupRequest identifies one backup record by ID.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| backup_id | [string](#string) |  |  |






<a name="composia-controller-v1-GetBackupResponse"></a>

### GetBackupResponse
GetBackupResponse describes one backup record in detail.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| backup_id | [string](#string) |  |  |
| attempt_id | [string](#string) |  | attempt_id links the backup record to the originating attempt. |
| service_name | [string](#string) |  |  |
| data_name | [string](#string) |  |  |
| status | [string](#string) |  | status is the latest backup status string. |
| started_at | [string](#string) |  | started_at is the backup start timestamp string. |
| finished_at | [string](#string) |  | finished_at is empty until the backup reaches a terminal state. |
| artifact_ref | [string](#string) |  | artifact_ref identifies the produced backup artifact, when present. |
| error_summary | [string](#string) |  | error_summary contains the failure summary when the backup fails. |
| actions | [BackupActionCapabilities](#composia-controller-v1-BackupActionCapabilities) |  | actions describes whether backup-scoped actions may currently run. |
| node_id | [string](#string) |  |  |
| source_revision | [string](#string) |  |  |
| source_fingerprint | [string](#string) |  |  |
| restore_targets | [RestoreTarget](#composia-controller-v1-RestoreTarget) | repeated |  |
| source_strategy | [string](#string) |  | Backup strategy from the verified source revision, if available. |






<a name="composia-controller-v1-ListBackupsRequest"></a>

### ListBackupsRequest
ListBackupsRequest filters backup records by included and excluded values.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_name | [string](#string) | repeated | service_name includes only backups for these services. |
| status | [string](#string) | repeated | status includes only backups matching one of these status strings. |
| data_name | [string](#string) | repeated | data_name includes only backups for these service data entries. |
| page_size | [uint32](#uint32) |  | page_size is the requested page size. |
| page | [uint32](#uint32) |  | page is the 1-based page number. |
| node_id | [string](#string) | repeated | node_id includes only backups for these source nodes. |
| exclude_service_name | [string](#string) | repeated | exclude_service_name removes backups for these services. |
| exclude_status | [string](#string) | repeated | exclude_status removes backups matching these status strings. |
| exclude_data_name | [string](#string) | repeated | exclude_data_name removes backups for these service data entries. |
| exclude_node_id | [string](#string) | repeated | exclude_node_id removes backups for these source nodes. |






<a name="composia-controller-v1-ListBackupsResponse"></a>

### ListBackupsResponse
ListBackupsResponse returns one page of backup records.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| backups | [BackupSummary](#composia-controller-v1-BackupSummary) | repeated |  |
| total_count | [uint32](#uint32) |  |  |






<a name="composia-controller-v1-RestoreBackupRequest"></a>

### RestoreBackupRequest
RestoreBackupRequest identifies the backup record and target node for one restore task.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| backup_id | [string](#string) |  |  |
| node_id | [string](#string) |  | node_id identifies the destination node for the restore task. |
| mode | [string](#string) |  | backup_config or data_only. Switching configuration can conflict with unselected data. |
| additional_backup_ids | [string](#string) | repeated | Additional file items from the same backup task, not a consistency group. |






<a name="composia-controller-v1-RestoreItemChoice"></a>

### RestoreItemChoice



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| backup_id | [string](#string) |  |  |
| data_name | [string](#string) |  |  |
| modes | [string](#string) | repeated | Eligible restore modes. The controller rechecks the entire selection on submission. |






<a name="composia-controller-v1-RestoreTarget"></a>

### RestoreTarget
Only eligible nodes are returned. An empty applied revision means a new target.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  |  |
| applied_revision | [string](#string) |  |  |
| applied_fingerprint | [string](#string) |  |  |
| mode_required | [bool](#bool) |  |  |
| modes | [string](#string) | repeated |  |
| additional_items | [RestoreItemChoice](#composia-controller-v1-RestoreItemChoice) | repeated | Same-task file items compatible with this target and the primary item. |












<a name="composia-controller-v1-BackupCommandService"></a>

### BackupCommandService
BackupCommandService starts backup-related actions.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| RestoreBackup | [RestoreBackupRequest](#composia-controller-v1-RestoreBackupRequest) | [OperationActionResponse](#composia-controller-v1-OperationActionResponse) | RestoreBackup starts an async restore task from one backup record. |


<a name="composia-controller-v1-BackupQueryService"></a>

### BackupQueryService
BackupQueryService exposes backup record queries.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| ListBackups | [ListBackupsRequest](#composia-controller-v1-ListBackupsRequest) | [ListBackupsResponse](#composia-controller-v1-ListBackupsResponse) | ListBackups returns backup records with filtering and pagination. |
| GetBackup | [GetBackupRequest](#composia-controller-v1-GetBackupRequest) | [GetBackupResponse](#composia-controller-v1-GetBackupResponse) | GetBackup returns one backup record by ID. |





<a name="proto_composia_controller_v1_container-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## proto/composia/controller/v1/container.proto



<a name="composia-controller-v1-GetContainerLogsRequest"></a>

### GetContainerLogsRequest
GetContainerLogsRequest fetches logs for one container.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  |  |
| container_id | [string](#string) |  |  |
| tail | [string](#string) |  | tail is forwarded to the Docker log tail option. |
| timestamps | [bool](#bool) |  | timestamps includes Docker timestamps in the returned log output. |






<a name="composia-controller-v1-GetContainerLogsResponse"></a>

### GetContainerLogsResponse
GetContainerLogsResponse returns one streamed log chunk.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| content | [string](#string) |  |  |






<a name="composia-controller-v1-OpenContainerExecRequest"></a>

### OpenContainerExecRequest
OpenContainerExecRequest starts an interactive exec session.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  |  |
| container_id | [string](#string) |  |  |
| command | [string](#string) | repeated | command stores the exec command and arguments. |
| rows | [uint32](#uint32) |  | rows is the initial terminal row count. |
| cols | [uint32](#uint32) |  | cols is the initial terminal column count. |






<a name="composia-controller-v1-OpenContainerExecResponse"></a>

### OpenContainerExecResponse
OpenContainerExecResponse returns the session identity and websocket path.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| session_id | [string](#string) |  | session_id identifies the created interactive exec session. |
| websocket_path | [string](#string) |  | websocket_path is the controller websocket path for the interactive tunnel. |






<a name="composia-controller-v1-RemoveContainerRequest"></a>

### RemoveContainerRequest
RemoveContainerRequest identifies one node-scoped container deletion.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  |  |
| container_id | [string](#string) |  |  |
| force | [bool](#bool) |  |  |
| remove_volumes | [bool](#bool) |  |  |






<a name="composia-controller-v1-RemoveImageRequest"></a>

### RemoveImageRequest
RemoveImageRequest identifies one node-scoped image deletion.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  |  |
| image_id | [string](#string) |  |  |
| force | [bool](#bool) |  |  |






<a name="composia-controller-v1-RemoveNetworkRequest"></a>

### RemoveNetworkRequest
RemoveNetworkRequest identifies one node-scoped network deletion.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  |  |
| network_id | [string](#string) |  |  |






<a name="composia-controller-v1-RemoveVolumeRequest"></a>

### RemoveVolumeRequest
RemoveVolumeRequest identifies one node-scoped volume deletion.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  |  |
| volume_name | [string](#string) |  |  |






<a name="composia-controller-v1-RunContainerActionRequest"></a>

### RunContainerActionRequest
RunContainerActionRequest identifies one node-scoped container action.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  |  |
| container_id | [string](#string) |  |  |
| action | [ContainerAction](#composia-controller-v1-ContainerAction) |  |  |






<a name="composia-controller-v1-RunContainerExecRequest"></a>

### RunContainerExecRequest
RunContainerExecRequest runs a non-interactive command in one container.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  |  |
| container_id | [string](#string) |  |  |
| command | [string](#string) | repeated | command stores the exec command and arguments. |
| stdin | [bytes](#bytes) |  | stdin carries optional bytes written before stdin is closed. |
| timeout_seconds | [uint32](#uint32) |  | timeout_seconds bounds command runtime on the agent. |
| max_output_bytes | [uint64](#uint64) |  | max_output_bytes limits each stdout/stderr stream; zero uses the agent default. |






<a name="composia-controller-v1-RunContainerExecResponse"></a>

### RunContainerExecResponse
RunContainerExecResponse returns the completed exec result.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| exit_code | [int32](#int32) |  |  |
| stdout | [string](#string) |  |  |
| stderr | [string](#string) |  |  |
| timed_out | [bool](#bool) |  |  |
| stdout_truncated | [bool](#bool) |  |  |
| stderr_truncated | [bool](#bool) |  |  |
| started_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| finished_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| duration | [string](#string) |  |  |








<a name="composia-controller-v1-ContainerAction"></a>

### ContainerAction
ContainerAction identifies a container lifecycle action.

| Name | Number | Description |
| ---- | ------ | ----------- |
| CONTAINER_ACTION_UNSPECIFIED | 0 | CONTAINER_ACTION_UNSPECIFIED is invalid and should not be used. |
| CONTAINER_ACTION_START | 1 | CONTAINER_ACTION_START starts the container. |
| CONTAINER_ACTION_STOP | 2 | CONTAINER_ACTION_STOP stops the container. |
| CONTAINER_ACTION_RESTART | 3 | CONTAINER_ACTION_RESTART restarts the container. |







<a name="composia-controller-v1-DockerCommandService"></a>

### DockerCommandService
DockerCommandService exposes node-scoped Docker command entrypoints.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| RunContainerAction | [RunContainerActionRequest](#composia-controller-v1-RunContainerActionRequest) | [OperationActionResponse](#composia-controller-v1-OperationActionResponse) | RunContainerAction starts an async action for one container on one node. |
| RemoveContainer | [RemoveContainerRequest](#composia-controller-v1-RemoveContainerRequest) | [OperationActionResponse](#composia-controller-v1-OperationActionResponse) | RemoveContainer starts an async deletion for one container on one node. |
| GetContainerLogs | [GetContainerLogsRequest](#composia-controller-v1-GetContainerLogsRequest) | [GetContainerLogsResponse](#composia-controller-v1-GetContainerLogsResponse) stream | GetContainerLogs streams log text for one container. |
| OpenContainerExec | [OpenContainerExecRequest](#composia-controller-v1-OpenContainerExecRequest) | [OpenContainerExecResponse](#composia-controller-v1-OpenContainerExecResponse) | OpenContainerExec opens an interactive exec session for one container. |
| RunContainerExec | [RunContainerExecRequest](#composia-controller-v1-RunContainerExecRequest) | [RunContainerExecResponse](#composia-controller-v1-RunContainerExecResponse) | RunContainerExec runs a non-interactive exec command and returns collected output. |
| RemoveNetwork | [RemoveNetworkRequest](#composia-controller-v1-RemoveNetworkRequest) | [OperationActionResponse](#composia-controller-v1-OperationActionResponse) | RemoveNetwork starts an async deletion for one network on one node. |
| RemoveVolume | [RemoveVolumeRequest](#composia-controller-v1-RemoveVolumeRequest) | [OperationActionResponse](#composia-controller-v1-OperationActionResponse) | RemoveVolume starts an async deletion for one volume on one node. |
| RemoveImage | [RemoveImageRequest](#composia-controller-v1-RemoveImageRequest) | [OperationActionResponse](#composia-controller-v1-OperationActionResponse) | RemoveImage starts an async deletion for one image on one node. |





<a name="proto_composia_controller_v1_controller_config-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## proto/composia/controller/v1/controller_config.proto



<a name="composia-controller-v1-GetEditableConfigRequest"></a>

### GetEditableConfigRequest







<a name="composia-controller-v1-GetEditableConfigResponse"></a>

### GetEditableConfigResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| yaml | [string](#string) |  |  |
| revision | [string](#string) |  |  |






<a name="composia-controller-v1-UpdateEditableConfigRequest"></a>

### UpdateEditableConfigRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| yaml | [string](#string) |  |  |
| base_revision | [string](#string) |  |  |






<a name="composia-controller-v1-UpdateEditableConfigResponse"></a>

### UpdateEditableConfigResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| revision | [string](#string) |  |  |












<a name="composia-controller-v1-ControllerConfigService"></a>

### ControllerConfigService
ControllerConfigService edits the explicitly opt-in, non-secret controller config projection.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| GetEditableConfig | [GetEditableConfigRequest](#composia-controller-v1-GetEditableConfigRequest) | [GetEditableConfigResponse](#composia-controller-v1-GetEditableConfigResponse) | GetEditableConfig returns the current whitelist-only YAML projection. |
| UpdateEditableConfig | [UpdateEditableConfigRequest](#composia-controller-v1-UpdateEditableConfigRequest) | [UpdateEditableConfigResponse](#composia-controller-v1-UpdateEditableConfigResponse) | UpdateEditableConfig validates, atomically applies, and queues a controller runtime reload. |





<a name="proto_composia_controller_v1_node-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## proto/composia/controller/v1/node.proto



<a name="composia-controller-v1-ContainerInfo"></a>

### ContainerInfo
ContainerInfo describes one container for node-scoped list views.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| id | [string](#string) |  |  |
| name | [string](#string) |  | name is the runtime container name. |
| image | [string](#string) |  |  |
| state | [string](#string) |  | state is the low-level Docker state value. |
| status | [string](#string) |  | status is the Docker status string intended for display. |
| created | [string](#string) |  | created is the container creation timestamp string. |
| labels | [ContainerInfo.LabelsEntry](#composia-controller-v1-ContainerInfo-LabelsEntry) | repeated | labels is the container label map. |
| ports | [string](#string) | repeated | ports contains display-formatted published port mappings. |
| networks | [string](#string) | repeated | networks lists connected Docker network names. |
| image_id | [string](#string) |  | image_id is the resolved image ID. |






<a name="composia-controller-v1-ContainerInfo-LabelsEntry"></a>

### ContainerInfo.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="composia-controller-v1-DockerStats"></a>

### DockerStats
DockerStats describes the latest Docker usage snapshot for one node.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| containers_total | [uint32](#uint32) |  |  |
| containers_running | [uint32](#uint32) |  | containers_running is the number of running containers. |
| containers_stopped | [uint32](#uint32) |  | containers_stopped is the number of stopped containers. |
| containers_paused | [uint32](#uint32) |  | containers_paused is the number of paused containers. |
| images | [uint32](#uint32) |  | images is the number of local Docker images. |
| networks | [uint32](#uint32) |  | networks is the number of local Docker networks. |
| volumes | [uint32](#uint32) |  | volumes is the number of local Docker volumes. |
| volumes_size_bytes | [uint64](#uint64) |  | volumes_size_bytes is the total reported volume size in bytes. |
| disks_usage_bytes | [uint64](#uint64) |  | disks_usage_bytes is the Docker-reported disk usage in bytes. |
| docker_server_version | [string](#string) |  |  |






<a name="composia-controller-v1-ForgetNodeRusticRequest"></a>

### ForgetNodeRusticRequest
ForgetNodeRusticRequest forgets backup snapshots for one node and dataset.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |
| service_name | [string](#string) |  | service_name narrows the operation to one service. |
| data_name | [string](#string) |  | data_name narrows the operation to one service data entry. |






<a name="composia-controller-v1-GetNodeDockerStatsRequest"></a>

### GetNodeDockerStatsRequest
GetNodeDockerStatsRequest identifies the node whose Docker stats should be returned.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |






<a name="composia-controller-v1-GetNodeDockerStatsResponse"></a>

### GetNodeDockerStatsResponse
GetNodeDockerStatsResponse returns the latest known Docker stats snapshot.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| stats | [DockerStats](#composia-controller-v1-DockerStats) |  |  |






<a name="composia-controller-v1-GetNodeRequest"></a>

### GetNodeRequest
GetNodeRequest identifies one node by ID.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |






<a name="composia-controller-v1-GetNodeResponse"></a>

### GetNodeResponse
GetNodeResponse returns one node summary.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node | [NodeSummary](#composia-controller-v1-NodeSummary) |  | node contains the requested configured node. The RPC returns NotFound when the requested node does not exist. |






<a name="composia-controller-v1-ImageInfo"></a>

### ImageInfo
ImageInfo describes one Docker image for node-scoped list views.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| id | [string](#string) |  |  |
| repo_tags | [string](#string) | repeated | repo_tags lists named tags referencing the image. |
| size | [int64](#int64) |  | size is the image size in bytes. |
| created | [string](#string) |  | created is the image creation timestamp string. |
| repo_digests | [string](#string) | repeated | repo_digests lists immutable digest references for the image. |
| virtual_size | [int64](#int64) |  | virtual_size is the virtual image size in bytes. |
| architecture | [string](#string) |  | architecture is the image CPU architecture string. |
| os | [string](#string) |  | os is the image operating system string. |
| containers_count | [uint32](#uint32) |  | containers_count is the number of containers using the image. |
| is_dangling | [bool](#bool) |  | is_dangling reports whether the image is dangling. |
| author | [string](#string) |  | author is the image author metadata, when present. |






<a name="composia-controller-v1-InitNodeRusticRequest"></a>

### InitNodeRusticRequest
InitNodeRusticRequest initializes the Rustic repository on one node.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |






<a name="composia-controller-v1-InspectNodeContainerRequest"></a>

### InspectNodeContainerRequest
InspectNodeContainerRequest identifies one node-scoped container.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |
| container_id | [string](#string) |  | container_id is the runtime container ID. |






<a name="composia-controller-v1-InspectNodeContainerResponse"></a>

### InspectNodeContainerResponse
InspectNodeContainerResponse returns raw Docker inspect JSON.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| raw_json | [string](#string) |  |  |






<a name="composia-controller-v1-InspectNodeImageRequest"></a>

### InspectNodeImageRequest
InspectNodeImageRequest identifies one node-scoped image.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |
| image_id | [string](#string) |  | image_id is the runtime image ID. |






<a name="composia-controller-v1-InspectNodeImageResponse"></a>

### InspectNodeImageResponse
InspectNodeImageResponse returns raw Docker inspect JSON.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| raw_json | [string](#string) |  |  |






<a name="composia-controller-v1-InspectNodeNetworkRequest"></a>

### InspectNodeNetworkRequest
InspectNodeNetworkRequest identifies one node-scoped network.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |
| network_id | [string](#string) |  | network_id is the runtime network ID. |






<a name="composia-controller-v1-InspectNodeNetworkResponse"></a>

### InspectNodeNetworkResponse
InspectNodeNetworkResponse returns raw Docker inspect JSON.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| raw_json | [string](#string) |  |  |






<a name="composia-controller-v1-InspectNodeVolumeRequest"></a>

### InspectNodeVolumeRequest
InspectNodeVolumeRequest identifies one node-scoped volume.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |
| volume_name | [string](#string) |  | volume_name is the runtime volume name. |






<a name="composia-controller-v1-InspectNodeVolumeResponse"></a>

### InspectNodeVolumeResponse
InspectNodeVolumeResponse returns raw Docker inspect JSON.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| raw_json | [string](#string) |  |  |






<a name="composia-controller-v1-ListNodeContainersRequest"></a>

### ListNodeContainersRequest
ListNodeContainersRequest identifies the node whose containers should be listed.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |
| page_size | [uint32](#uint32) |  | page_size is the requested page size. |
| page | [uint32](#uint32) |  | page is the 1-based page number. |
| search | [string](#string) |  | search is a case-insensitive substring match across key fields. |
| sort_by | [string](#string) |  | sort_by identifies the field used to sort results. |
| sort_desc | [bool](#bool) |  | sort_desc reverses the sort order when true. |






<a name="composia-controller-v1-ListNodeContainersResponse"></a>

### ListNodeContainersResponse
ListNodeContainersResponse returns node-scoped container summaries.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| containers | [ContainerInfo](#composia-controller-v1-ContainerInfo) | repeated |  |
| total_count | [uint32](#uint32) |  |  |






<a name="composia-controller-v1-ListNodeImagesRequest"></a>

### ListNodeImagesRequest
ListNodeImagesRequest identifies the node whose images should be listed.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |
| page_size | [uint32](#uint32) |  | page_size is the requested page size. |
| page | [uint32](#uint32) |  | page is the 1-based page number. |
| search | [string](#string) |  | search is a case-insensitive substring match across key fields. |
| sort_by | [string](#string) |  | sort_by identifies the field used to sort results. |
| sort_desc | [bool](#bool) |  | sort_desc reverses the sort order when true. |






<a name="composia-controller-v1-ListNodeImagesResponse"></a>

### ListNodeImagesResponse
ListNodeImagesResponse returns node-scoped image summaries.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| images | [ImageInfo](#composia-controller-v1-ImageInfo) | repeated |  |
| total_count | [uint32](#uint32) |  |  |






<a name="composia-controller-v1-ListNodeNetworksRequest"></a>

### ListNodeNetworksRequest
ListNodeNetworksRequest identifies the node whose networks should be listed.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |
| page_size | [uint32](#uint32) |  | page_size is the requested page size. |
| page | [uint32](#uint32) |  | page is the 1-based page number. |
| search | [string](#string) |  | search is a case-insensitive substring match across key fields. |
| sort_by | [string](#string) |  | sort_by identifies the field used to sort results. |
| sort_desc | [bool](#bool) |  | sort_desc reverses the sort order when true. |






<a name="composia-controller-v1-ListNodeNetworksResponse"></a>

### ListNodeNetworksResponse
ListNodeNetworksResponse returns node-scoped network summaries.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| networks | [NetworkInfo](#composia-controller-v1-NetworkInfo) | repeated |  |
| total_count | [uint32](#uint32) |  |  |






<a name="composia-controller-v1-ListNodeVolumesRequest"></a>

### ListNodeVolumesRequest
ListNodeVolumesRequest identifies the node whose volumes should be listed.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |
| page_size | [uint32](#uint32) |  | page_size is the requested page size. |
| page | [uint32](#uint32) |  | page is the 1-based page number. |
| search | [string](#string) |  | search is a case-insensitive substring match across key fields. |
| sort_by | [string](#string) |  | sort_by identifies the field used to sort results. |
| sort_desc | [bool](#bool) |  | sort_desc reverses the sort order when true. |
| include_sizes | [bool](#bool) |  | include_sizes requests Docker&#39;s potentially expensive volume size calculation. |






<a name="composia-controller-v1-ListNodeVolumesResponse"></a>

### ListNodeVolumesResponse
ListNodeVolumesResponse returns node-scoped volume summaries.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| volumes | [VolumeInfo](#composia-controller-v1-VolumeInfo) | repeated |  |
| total_count | [uint32](#uint32) |  |  |






<a name="composia-controller-v1-ListNodesRequest"></a>

### ListNodesRequest
ListNodesRequest requests all configured nodes.






<a name="composia-controller-v1-ListNodesResponse"></a>

### ListNodesResponse
ListNodesResponse returns all configured nodes.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| nodes | [NodeSummary](#composia-controller-v1-NodeSummary) | repeated |  |






<a name="composia-controller-v1-NetworkInfo"></a>

### NetworkInfo
NetworkInfo describes one Docker network for node-scoped list views.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| id | [string](#string) |  |  |
| name | [string](#string) |  | name is the runtime network name. |
| driver | [string](#string) |  | driver is the Docker network driver name. |
| scope | [string](#string) |  | scope is the Docker network scope. |
| internal | [bool](#bool) |  | internal reports whether the network is internal-only. |
| attachable | [bool](#bool) |  | attachable reports whether standalone containers may attach to the network. |
| created | [string](#string) |  | created is the network creation timestamp string. |
| labels | [NetworkInfo.LabelsEntry](#composia-controller-v1-NetworkInfo-LabelsEntry) | repeated | labels is the network label map. |
| subnet | [string](#string) |  | subnet is the primary IPv4 subnet, when available. |
| gateway | [string](#string) |  | gateway is the primary IPv4 gateway, when available. |
| containers_count | [uint32](#uint32) |  | containers_count is the number of connected containers. |
| ipv6_enabled | [bool](#bool) |  | ipv6_enabled reports whether IPv6 is enabled for the network. |






<a name="composia-controller-v1-NetworkInfo-LabelsEntry"></a>

### NetworkInfo.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="composia-controller-v1-NodeActionCapabilities"></a>

### NodeActionCapabilities
NodeActionCapabilities describes whether node-scoped actions may run.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| caddy_sync | [Capability](#composia-controller-v1-Capability) |  |  |
| caddy_reload | [Capability](#composia-controller-v1-Capability) |  |  |
| rustic_maintenance | [Capability](#composia-controller-v1-Capability) |  |  |






<a name="composia-controller-v1-NodeSummary"></a>

### NodeSummary
NodeSummary describes one configured node.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |
| display_name | [string](#string) |  | display_name is the human-readable node label. |
| enabled | [bool](#bool) |  | enabled reports whether the node is eligible for controller actions. |
| is_online | [bool](#bool) |  | is_online reports whether the node has a recent heartbeat. |
| last_heartbeat | [string](#string) |  | last_heartbeat is the last recorded heartbeat timestamp string. |
| actions | [NodeActionCapabilities](#composia-controller-v1-NodeActionCapabilities) |  | actions describes whether node-scoped actions may currently run. |






<a name="composia-controller-v1-PruneNodeDockerRequest"></a>

### PruneNodeDockerRequest
PruneNodeDockerRequest prunes one Docker resource class on a node.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |
| target | [string](#string) |  | target identifies which Docker resource group to prune. |






<a name="composia-controller-v1-PruneNodeRusticRequest"></a>

### PruneNodeRusticRequest
PruneNodeRusticRequest prunes backup data for one node and dataset.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |
| service_name | [string](#string) |  | service_name narrows the operation to one service. |
| data_name | [string](#string) |  | data_name narrows the operation to one service data entry. |






<a name="composia-controller-v1-ReloadNodeCaddyRequest"></a>

### ReloadNodeCaddyRequest
ReloadNodeCaddyRequest identifies the node whose Caddy instance should be reloaded.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |






<a name="composia-controller-v1-SyncNodeCaddyFilesRequest"></a>

### SyncNodeCaddyFilesRequest
SyncNodeCaddyFilesRequest syncs Caddy files for one node.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |
| service_name | [string](#string) |  | service_name optionally narrows the sync to one service. |
| full_rebuild | [bool](#bool) |  | full_rebuild forces a full Caddy file rebuild instead of an incremental sync. |






<a name="composia-controller-v1-VolumeInfo"></a>

### VolumeInfo
VolumeInfo describes one Docker volume for node-scoped list views.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  | name is the runtime volume name. |
| driver | [string](#string) |  | driver is the Docker volume driver name. |
| mountpoint | [string](#string) |  | mountpoint is the volume mount path on the node. |
| scope | [string](#string) |  | scope is the Docker volume scope. |
| created | [string](#string) |  | created is the volume creation timestamp string. |
| labels | [VolumeInfo.LabelsEntry](#composia-controller-v1-VolumeInfo-LabelsEntry) | repeated | labels is the volume label map. |
| size_bytes | [int64](#int64) |  | size_bytes is the reported volume size in bytes. |
| containers_count | [uint32](#uint32) |  | containers_count is the number of attached containers. |
| in_use | [bool](#bool) |  | in_use reports whether any container currently uses the volume. |
| size_known | [bool](#bool) |  | size_known reports whether Docker returned a nonnegative size for this volume. |
| usage_known | [bool](#bool) |  | usage_known reports whether Docker returned the container list used to count mounts. |






<a name="composia-controller-v1-VolumeInfo-LabelsEntry"></a>

### VolumeInfo.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |












<a name="composia-controller-v1-DockerQueryService"></a>

### DockerQueryService
DockerQueryService exposes read-only Docker resource queries for one node.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| ListNodeContainers | [ListNodeContainersRequest](#composia-controller-v1-ListNodeContainersRequest) | [ListNodeContainersResponse](#composia-controller-v1-ListNodeContainersResponse) | ListNodeContainers lists containers on one node. |
| InspectNodeContainer | [InspectNodeContainerRequest](#composia-controller-v1-InspectNodeContainerRequest) | [InspectNodeContainerResponse](#composia-controller-v1-InspectNodeContainerResponse) | InspectNodeContainer returns raw Docker inspect JSON for one container. |
| ListNodeNetworks | [ListNodeNetworksRequest](#composia-controller-v1-ListNodeNetworksRequest) | [ListNodeNetworksResponse](#composia-controller-v1-ListNodeNetworksResponse) | ListNodeNetworks lists networks on one node. |
| InspectNodeNetwork | [InspectNodeNetworkRequest](#composia-controller-v1-InspectNodeNetworkRequest) | [InspectNodeNetworkResponse](#composia-controller-v1-InspectNodeNetworkResponse) | InspectNodeNetwork returns raw Docker inspect JSON for one network. |
| ListNodeVolumes | [ListNodeVolumesRequest](#composia-controller-v1-ListNodeVolumesRequest) | [ListNodeVolumesResponse](#composia-controller-v1-ListNodeVolumesResponse) | ListNodeVolumes lists volumes on one node. |
| InspectNodeVolume | [InspectNodeVolumeRequest](#composia-controller-v1-InspectNodeVolumeRequest) | [InspectNodeVolumeResponse](#composia-controller-v1-InspectNodeVolumeResponse) | InspectNodeVolume returns raw Docker inspect JSON for one volume. |
| ListNodeImages | [ListNodeImagesRequest](#composia-controller-v1-ListNodeImagesRequest) | [ListNodeImagesResponse](#composia-controller-v1-ListNodeImagesResponse) | ListNodeImages lists images on one node. |
| InspectNodeImage | [InspectNodeImageRequest](#composia-controller-v1-InspectNodeImageRequest) | [InspectNodeImageResponse](#composia-controller-v1-InspectNodeImageResponse) | InspectNodeImage returns raw Docker inspect JSON for one image. |


<a name="composia-controller-v1-NodeMaintenanceService"></a>

### NodeMaintenanceService
NodeMaintenanceService triggers async maintenance work on one node.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| SyncNodeCaddyFiles | [SyncNodeCaddyFilesRequest](#composia-controller-v1-SyncNodeCaddyFilesRequest) | [OperationActionResponse](#composia-controller-v1-OperationActionResponse) | SyncNodeCaddyFiles starts a task to sync Caddy files on one node. |
| ReloadNodeCaddy | [ReloadNodeCaddyRequest](#composia-controller-v1-ReloadNodeCaddyRequest) | [OperationActionResponse](#composia-controller-v1-OperationActionResponse) | ReloadNodeCaddy starts a task to reload Caddy on one node. |
| PruneNodeDocker | [PruneNodeDockerRequest](#composia-controller-v1-PruneNodeDockerRequest) | [OperationActionResponse](#composia-controller-v1-OperationActionResponse) | PruneNodeDocker starts a task to prune Docker resources on one node. |
| InitNodeRustic | [InitNodeRusticRequest](#composia-controller-v1-InitNodeRusticRequest) | [OperationActionResponse](#composia-controller-v1-OperationActionResponse) | InitNodeRustic starts a task to initialize the Rustic repository on one node. |
| ForgetNodeRustic | [ForgetNodeRusticRequest](#composia-controller-v1-ForgetNodeRusticRequest) | [OperationActionResponse](#composia-controller-v1-OperationActionResponse) | ForgetNodeRustic starts a task to forget Rustic snapshots for one node. |
| PruneNodeRustic | [PruneNodeRusticRequest](#composia-controller-v1-PruneNodeRusticRequest) | [OperationActionResponse](#composia-controller-v1-OperationActionResponse) | PruneNodeRustic starts a task to prune Rustic data on one node. |


<a name="composia-controller-v1-NodeQueryService"></a>

### NodeQueryService
NodeQueryService exposes read-only node and node-scoped task queries.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| ListNodes | [ListNodesRequest](#composia-controller-v1-ListNodesRequest) | [ListNodesResponse](#composia-controller-v1-ListNodesResponse) | ListNodes returns all configured nodes with current online state. |
| GetNode | [GetNodeRequest](#composia-controller-v1-GetNodeRequest) | [GetNodeResponse](#composia-controller-v1-GetNodeResponse) | GetNode returns one node by ID. |
| GetNodeDockerStats | [GetNodeDockerStatsRequest](#composia-controller-v1-GetNodeDockerStatsRequest) | [GetNodeDockerStatsResponse](#composia-controller-v1-GetNodeDockerStatsResponse) | GetNodeDockerStats returns the latest Docker stats snapshot for one node. |





<a name="proto_composia_controller_v1_repo-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## proto/composia/controller/v1/repo.proto



<a name="composia-controller-v1-CreateRepoDirectoryRequest"></a>

### CreateRepoDirectoryRequest
CreateRepoDirectoryRequest creates one repo-relative directory path.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| path | [string](#string) |  | path is the repo-relative directory path to create. |
| base_revision | [string](#string) |  | base_revision protects against writing on top of an unexpected HEAD. |
| commit_message | [string](#string) |  | commit_message is used for the generated Git commit. |






<a name="composia-controller-v1-CreateRepoFileRequest"></a>

### CreateRepoFileRequest
CreateRepoFileRequest creates one file without replacing an existing path.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| path | [string](#string) |  | path is the new repo-relative file path. |
| content | [string](#string) |  | content is plaintext for .enc files and stored text for other files. |
| base_revision | [string](#string) |  | base_revision protects against writing on top of an unexpected HEAD. |
| commit_message | [string](#string) |  | commit_message is used for the generated Git commit. |






<a name="composia-controller-v1-CreateRepoServiceFolderRequest"></a>

### CreateRepoServiceFolderRequest
CreateRepoServiceFolderRequest creates a new service folder without replacing an existing path.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| path | [string](#string) |  | path is a new top-level directory for docker-compose.yaml and composia-meta.yaml. |
| base_revision | [string](#string) |  | base_revision protects against writing on top of an unexpected HEAD. |
| commit_message | [string](#string) |  | commit_message is used for the generated Git commit. |






<a name="composia-controller-v1-DeleteRepoPathRequest"></a>

### DeleteRepoPathRequest
DeleteRepoPathRequest deletes one repo-relative path.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| path | [string](#string) |  | path is the repo-relative path to delete. |
| base_revision | [string](#string) |  | base_revision protects against writing on top of an unexpected HEAD. |
| commit_message | [string](#string) |  | commit_message is used for the generated Git commit. |






<a name="composia-controller-v1-EditError"></a>

### EditError
EditError classifies a rejected change independently of the diagnostic message.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| reason_code | [string](#string) |  |  |






<a name="composia-controller-v1-GetRepoFileRequest"></a>

### GetRepoFileRequest
GetRepoFileRequest addresses one repo-relative file path.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| path | [string](#string) |  |  |






<a name="composia-controller-v1-GetRepoFileResponse"></a>

### GetRepoFileResponse
GetRepoFileResponse returns a repo file and its API-visible text content.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| path | [string](#string) |  | path is the repo-relative path that was read. |
| content | [string](#string) |  | content is decrypted plaintext for .enc files and stored text for other files. |
| size | [int64](#int64) |  | size is the byte length of content. ListRepoFiles reports stored sizes instead. |






<a name="composia-controller-v1-GetRepoHeadRequest"></a>

### GetRepoHeadRequest
GetRepoHeadRequest requests the current controller repo state.






<a name="composia-controller-v1-GetRepoHeadResponse"></a>

### GetRepoHeadResponse
GetRepoHeadResponse describes the current repo state known to the controller.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| head_revision | [string](#string) |  | head_revision is the current HEAD commit ID. |
| branch | [string](#string) |  |  |
| has_remote | [bool](#bool) |  |  |
| clean_worktree | [bool](#bool) |  | clean_worktree reports whether there are uncommitted local changes. |
| sync_status | [string](#string) |  | sync_status is the controller&#39;s repo sync status string. |
| last_sync_error | [string](#string) |  | last_sync_error contains the most recent sync failure, when present. |
| last_successful_pull_at | [string](#string) |  | last_successful_pull_at is the last successful pull timestamp string. |






<a name="composia-controller-v1-ListRepoCommitsRequest"></a>

### ListRepoCommitsRequest
ListRepoCommitsRequest pages commit history with an opaque cursor.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| page_size | [uint32](#uint32) |  | page_size is the requested page size. |
| cursor | [string](#string) |  | cursor is an opaque pagination cursor from a previous response. |






<a name="composia-controller-v1-ListRepoCommitsResponse"></a>

### ListRepoCommitsResponse
ListRepoCommitsResponse returns one page of commits.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| commits | [RepoCommitSummary](#composia-controller-v1-RepoCommitSummary) | repeated |  |
| next_cursor | [string](#string) |  | next_cursor is empty when there are no more results. |






<a name="composia-controller-v1-ListRepoFilesRequest"></a>

### ListRepoFilesRequest
ListRepoFilesRequest lists repo entries under path.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| path | [string](#string) |  | path is repo-relative. An empty path refers to the repo root. |
| recursive | [bool](#bool) |  | recursive includes all descendants under path when true. |






<a name="composia-controller-v1-ListRepoFilesResponse"></a>

### ListRepoFilesResponse
ListRepoFilesResponse returns repo entries for the requested path.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| entries | [RepoFileEntry](#composia-controller-v1-RepoFileEntry) | repeated |  |






<a name="composia-controller-v1-MoveRepoPathRequest"></a>

### MoveRepoPathRequest
MoveRepoPathRequest moves one repo-relative path to another.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| source_path | [string](#string) |  | source_path is the existing repo-relative path to move. |
| destination_path | [string](#string) |  | destination_path is the new repo-relative path. |
| base_revision | [string](#string) |  | base_revision protects against writing on top of an unexpected HEAD. |
| commit_message | [string](#string) |  | commit_message is used for the generated Git commit. |






<a name="composia-controller-v1-RepoCommitSummary"></a>

### RepoCommitSummary
RepoCommitSummary describes one commit in repo history.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| commit_id | [string](#string) |  |  |
| subject | [string](#string) |  | subject is the commit subject line. |
| committed_at | [string](#string) |  | committed_at is the commit timestamp string. |






<a name="composia-controller-v1-RepoFileEntry"></a>

### RepoFileEntry
RepoFileEntry describes one direct child entry in the repo tree.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| path | [string](#string) |  | path is a repo-relative path. |
| name | [string](#string) |  | name is the final path segment. |
| is_dir | [bool](#bool) |  | is_dir reports whether the entry is a directory. |
| size | [int64](#int64) |  | size is the file size in bytes. Directories may report zero. |






<a name="composia-controller-v1-RepoFileUpdate"></a>

### RepoFileUpdate
RepoFileUpdate holds one repo-relative file and its plaintext contents.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| path | [string](#string) |  |  |
| content | [string](#string) |  |  |






<a name="composia-controller-v1-RepoValidationError"></a>

### RepoValidationError
RepoValidationError identifies one validation problem in repo content.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| path | [string](#string) |  | path is the repo-relative path where validation failed. |
| line | [uint32](#uint32) |  | line is the 1-based line number when the error maps to one line. |
| message | [string](#string) |  | message is a human-readable validation failure description. |






<a name="composia-controller-v1-RepoWriteResult"></a>

### RepoWriteResult
RepoWriteResult reports the commit and sync result for a repo write.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| commit_id | [string](#string) |  | commit_id is the Git commit created for the write. |
| sync_status | [string](#string) |  | sync_status is the repo sync state after the write. |
| push_error | [string](#string) |  | push_error contains the last push error when sync_status is failed. |
| last_successful_pull_at | [string](#string) |  | last_successful_pull_at is the last successful pull timestamp string. |






<a name="composia-controller-v1-SyncRepoRequest"></a>

### SyncRepoRequest
SyncRepoRequest asks the controller to refresh repo state from its remote.






<a name="composia-controller-v1-SyncRepoResponse"></a>

### SyncRepoResponse
SyncRepoResponse returns the repo state after a sync attempt.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| head_revision | [string](#string) |  | head_revision is the current HEAD commit ID after the sync attempt. |
| branch | [string](#string) |  | branch is the currently checked out branch name. |
| sync_status | [string](#string) |  | sync_status is the repo sync state after the sync attempt. |
| last_sync_error | [string](#string) |  | last_sync_error contains the most recent sync failure, when present. |
| last_successful_pull_at | [string](#string) |  | last_successful_pull_at is the last successful pull timestamp string. |






<a name="composia-controller-v1-UpdateRepoFileRequest"></a>

### UpdateRepoFileRequest
UpdateRepoFileRequest accepts either path and content or a nonempty files list.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| path | [string](#string) |  | path is the repo-relative path to update. |
| content | [string](#string) |  | content is plaintext for .enc files and stored text for other files. |
| base_revision | [string](#string) |  | base_revision protects against writing on top of an unexpected HEAD. |
| commit_message | [string](#string) |  | commit_message is used for the generated Git commit. |
| files | [RepoFileUpdate](#composia-controller-v1-RepoFileUpdate) | repeated | files share a base revision and a single commit. Paths must be unique. |






<a name="composia-controller-v1-ValidateRepoRequest"></a>

### ValidateRepoRequest
ValidateRepoRequest asks the controller to validate repo content.






<a name="composia-controller-v1-ValidateRepoResponse"></a>

### ValidateRepoResponse
ValidateRepoResponse returns all repo validation problems found.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| errors | [RepoValidationError](#composia-controller-v1-RepoValidationError) | repeated |  |












<a name="composia-controller-v1-RepoCommandService"></a>

### RepoCommandService
RepoCommandService applies changes to the controller Git repo.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| UpdateRepoFile | [UpdateRepoFileRequest](#composia-controller-v1-UpdateRepoFileRequest) | [RepoWriteResult](#composia-controller-v1-RepoWriteResult) | UpdateRepoFile commits one or more files together, encrypting plaintext for .enc files. |
| CreateRepoFile | [CreateRepoFileRequest](#composia-controller-v1-CreateRepoFileRequest) | [RepoWriteResult](#composia-controller-v1-RepoWriteResult) | CreateRepoFile creates a file only if its path does not exist, encrypting plaintext for .enc files. |
| CreateRepoServiceFolder | [CreateRepoServiceFolderRequest](#composia-controller-v1-CreateRepoServiceFolderRequest) | [RepoWriteResult](#composia-controller-v1-RepoWriteResult) | CreateRepoServiceFolder creates a new top-level service folder with both starter files in one commit. |
| CreateRepoDirectory | [CreateRepoDirectoryRequest](#composia-controller-v1-CreateRepoDirectoryRequest) | [RepoWriteResult](#composia-controller-v1-RepoWriteResult) | CreateRepoDirectory creates one directory, creates a commit, and reports sync state. |
| MoveRepoPath | [MoveRepoPathRequest](#composia-controller-v1-MoveRepoPathRequest) | [RepoWriteResult](#composia-controller-v1-RepoWriteResult) | MoveRepoPath moves or renames one repo path. |
| DeleteRepoPath | [DeleteRepoPathRequest](#composia-controller-v1-DeleteRepoPathRequest) | [RepoWriteResult](#composia-controller-v1-RepoWriteResult) | DeleteRepoPath deletes one repo path. |
| SyncRepo | [SyncRepoRequest](#composia-controller-v1-SyncRepoRequest) | [SyncRepoResponse](#composia-controller-v1-SyncRepoResponse) | SyncRepo pulls or syncs the repo and returns the resulting state snapshot. |


<a name="composia-controller-v1-RepoQueryService"></a>

### RepoQueryService
RepoQueryService exposes read-only views of the controller Git repo.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| GetRepoHead | [GetRepoHeadRequest](#composia-controller-v1-GetRepoHeadRequest) | [GetRepoHeadResponse](#composia-controller-v1-GetRepoHeadResponse) | GetRepoHead returns current HEAD and sync metadata. |
| ListRepoFiles | [ListRepoFilesRequest](#composia-controller-v1-ListRepoFilesRequest) | [ListRepoFilesResponse](#composia-controller-v1-ListRepoFilesResponse) | ListRepoFiles lists direct children for one repo path. |
| GetRepoFile | [GetRepoFileRequest](#composia-controller-v1-GetRepoFileRequest) | [GetRepoFileResponse](#composia-controller-v1-GetRepoFileResponse) | GetRepoFile returns plaintext for .enc files and stored content for other files. |
| ListRepoCommits | [ListRepoCommitsRequest](#composia-controller-v1-ListRepoCommitsRequest) | [ListRepoCommitsResponse](#composia-controller-v1-ListRepoCommitsResponse) | ListRepoCommits returns commit history using cursor pagination. |
| ValidateRepo | [ValidateRepoRequest](#composia-controller-v1-ValidateRepoRequest) | [ValidateRepoResponse](#composia-controller-v1-ValidateRepoResponse) | ValidateRepo runs repo validation and returns structured errors. |





<a name="proto_composia_controller_v1_service-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## proto/composia/controller/v1/service.proto



<a name="composia-controller-v1-GetServiceImageUpdateChecksRequest"></a>

### GetServiceImageUpdateChecksRequest
GetServiceImageUpdateChecksRequest identifies one service and optional node.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_name | [string](#string) |  |  |
| node_id | [string](#string) |  |  |






<a name="composia-controller-v1-GetServiceImageUpdateChecksResponse"></a>

### GetServiceImageUpdateChecksResponse
GetServiceImageUpdateChecksResponse returns latest image update checks.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| checks | [ServiceImageUpdateCheckSummary](#composia-controller-v1-ServiceImageUpdateCheckSummary) | repeated |  |






<a name="composia-controller-v1-GetServiceInstanceRequest"></a>

### GetServiceInstanceRequest
GetServiceInstanceRequest identifies one service instance by service and node.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_name | [string](#string) |  | service_name is the logical service name. |
| node_id | [string](#string) |  | node_id identifies the node hosting the requested instance. |
| include_containers | [bool](#bool) |  | include_containers includes instance container details when true. |






<a name="composia-controller-v1-GetServiceInstanceResponse"></a>

### GetServiceInstanceResponse
GetServiceInstanceResponse returns one service instance detail.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| instance | [ServiceInstanceDetail](#composia-controller-v1-ServiceInstanceDetail) |  | instance contains the requested service instance. The RPC returns NotFound when the requested instance does not exist. |






<a name="composia-controller-v1-GetServiceRequest"></a>

### GetServiceRequest
GetServiceRequest addresses one service by logical name.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_name | [string](#string) |  | service_name is the logical service name. |
| include_containers | [bool](#bool) |  | include_containers includes per-instance container details when true. |






<a name="composia-controller-v1-GetServiceResponse"></a>

### GetServiceResponse
GetServiceResponse describes one service and all known instances.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  |  |
| runtime_status | [string](#string) |  | runtime_status is the controller&#39;s aggregated status string. |
| updated_at | [string](#string) |  | updated_at is the last known status update timestamp string. |
| nodes | [string](#string) | repeated | nodes lists the declared target nodes for this service. |
| enabled | [bool](#bool) |  | enabled reports the desired-state enabled flag for this service. |
| directory | [string](#string) |  | directory is the service directory inside the repo. |
| instances | [ServiceInstanceDetail](#composia-controller-v1-ServiceInstanceDetail) | repeated | instances lists per-node runtime details known to the controller. |
| actions | [ServiceActionCapabilities](#composia-controller-v1-ServiceActionCapabilities) |  | actions describes whether service-scoped actions may currently run. |






<a name="composia-controller-v1-GetServiceWorkspaceRequest"></a>

### GetServiceWorkspaceRequest
GetServiceWorkspaceRequest identifies one top-level service workspace folder.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| folder | [string](#string) |  |  |
| include_snapshot | [bool](#bool) |  | include_snapshot loads the workspace panels without querying Docker. |
| include_index | [bool](#bool) |  | include_index also loads the navigation list on the initial read. |






<a name="composia-controller-v1-GetServiceWorkspaceResponse"></a>

### GetServiceWorkspaceResponse
GetServiceWorkspaceResponse returns one top-level repo service workspace.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| workspace | [ServiceWorkspaceSummary](#composia-controller-v1-ServiceWorkspaceSummary) |  |  |
| snapshot | [ServiceWorkspaceSnapshot](#composia-controller-v1-ServiceWorkspaceSnapshot) |  |  |






<a name="composia-controller-v1-ImageUpdateSelection"></a>

### ImageUpdateSelection
ImageUpdateSelection identifies one configured image update to apply.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| image_name | [string](#string) |  |  |
| target_tag | [string](#string) |  |  |
| use_detected | [bool](#bool) |  |  |






<a name="composia-controller-v1-ListServiceInstancesRequest"></a>

### ListServiceInstancesRequest
ListServiceInstancesRequest addresses one service by logical name.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_name | [string](#string) |  | service_name is the logical service name. |






<a name="composia-controller-v1-ListServiceInstancesResponse"></a>

### ListServiceInstancesResponse
ListServiceInstancesResponse returns known instances for one service.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| instances | [ServiceInstanceSummary](#composia-controller-v1-ServiceInstanceSummary) | repeated |  |






<a name="composia-controller-v1-ListServiceWorkspacesRequest"></a>

### ListServiceWorkspacesRequest
ListServiceWorkspacesRequest requests all top-level service workspaces.






<a name="composia-controller-v1-ListServiceWorkspacesResponse"></a>

### ListServiceWorkspacesResponse
ListServiceWorkspacesResponse returns top-level repo service workspaces.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| workspaces | [ServiceWorkspaceSummary](#composia-controller-v1-ServiceWorkspaceSummary) | repeated |  |






<a name="composia-controller-v1-ListServicesRequest"></a>

### ListServicesRequest
ListServicesRequest filters services by runtime status and page.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| runtime_status | [string](#string) |  | runtime_status narrows results to one aggregated status string when set. |
| page_size | [uint32](#uint32) |  | page_size is the requested page size. |
| page | [uint32](#uint32) |  | page is the 1-based page number. |






<a name="composia-controller-v1-ListServicesResponse"></a>

### ListServicesResponse
ListServicesResponse returns one page of service summaries.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| services | [ServiceSummary](#composia-controller-v1-ServiceSummary) | repeated |  |
| total_count | [uint32](#uint32) |  | total_count is the total number of matches before pagination. |






<a name="composia-controller-v1-MigrateServiceRequest"></a>

### MigrateServiceRequest
MigrateServiceRequest moves a service from one node to another.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_name | [string](#string) |  |  |
| source_node_id | [string](#string) |  | source_node_id identifies the current source node. |
| target_node_id | [string](#string) |  | target_node_id identifies the destination node. |






<a name="composia-controller-v1-RunServiceActionRequest"></a>

### RunServiceActionRequest
RunServiceActionRequest starts an async action for a service.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_name | [string](#string) |  | service_name is the logical service name. |
| action | [ServiceAction](#composia-controller-v1-ServiceAction) |  | action is the async operation to start. |
| node_ids | [string](#string) | repeated | node_ids optionally narrows the action to selected nodes. |
| data_names | [string](#string) | repeated | data_names narrows backup-like actions to selected data entries. |
| compose_recreate_mode | [ComposeRecreateMode](#composia-controller-v1-ComposeRecreateMode) |  | compose_recreate_mode controls deploy/update container recreation behavior. |
| image_updates | [ImageUpdateSelection](#composia-controller-v1-ImageUpdateSelection) | repeated | image_updates applies selected configured image updates before running update. |
| use_all_detected_image_updates | [bool](#bool) |  | use_all_detected_image_updates applies every detected image update for the service. |
| backup_before_update | [bool](#bool) | optional | backup_before_update overrides the service config cascade for this request. |
| base_revision | [string](#string) |  | base_revision guards repo-backed image updates and optionally pins deployments to the expected HEAD. |
| commit_message | [string](#string) |  | commit_message is used for repo-backed image update commits. |






<a name="composia-controller-v1-RunServiceActionResponse"></a>

### RunServiceActionResponse
RunServiceActionResponse returns every queued task and any repo write side effect.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| attempts | [OperationActionResponse](#composia-controller-v1-OperationActionResponse) | repeated |  |
| repo_write | [RepoWriteResult](#composia-controller-v1-RepoWriteResult) |  |  |






<a name="composia-controller-v1-ServiceActionCapabilities"></a>

### ServiceActionCapabilities
ServiceActionCapabilities describes whether service-scoped actions may run.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| backup | [Capability](#composia-controller-v1-Capability) |  |  |
| restore | [Capability](#composia-controller-v1-Capability) |  |  |
| migrate | [Capability](#composia-controller-v1-Capability) |  |  |
| dns_update | [Capability](#composia-controller-v1-Capability) |  |  |
| caddy_sync | [Capability](#composia-controller-v1-Capability) |  |  |
| cloudflare_tunnel_sync | [Capability](#composia-controller-v1-Capability) |  |  |
| restart | [Capability](#composia-controller-v1-Capability) |  |  |
| image_check | [Capability](#composia-controller-v1-Capability) |  |  |
| update | [Capability](#composia-controller-v1-Capability) |  |  |
| migrate_config_only | [bool](#bool) |  | No protected data is declared. Migration will transfer configuration only. |






<a name="composia-controller-v1-ServiceContainerSummary"></a>

### ServiceContainerSummary
ServiceContainerSummary describes one container belonging to a service instance.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| container_id | [string](#string) |  | container_id is the runtime container ID. |
| name | [string](#string) |  | name is the runtime container name. |
| image | [string](#string) |  |  |
| state | [string](#string) |  | state is the low-level Docker state value. |
| status | [string](#string) |  | status is the Docker status string intended for display. |
| created | [string](#string) |  | created is the container creation timestamp string. |
| compose_project | [string](#string) |  | compose_project is the Compose project label, when present. |
| compose_service | [string](#string) |  | compose_service is the Compose service label, when present. |






<a name="composia-controller-v1-ServiceImageUpdateCheckSummary"></a>

### ServiceImageUpdateCheckSummary
ServiceImageUpdateCheckSummary describes the latest update check for one configured image.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_name | [string](#string) |  |  |
| node_id | [string](#string) |  |  |
| image_name | [string](#string) |  |  |
| image_ref | [string](#string) |  |  |
| policy_type | [string](#string) |  |  |
| current_value | [string](#string) |  |  |
| current_tag | [string](#string) |  |  |
| current_digest | [string](#string) |  |  |
| candidate_tag | [string](#string) |  |  |
| candidate_digest | [string](#string) |  |  |
| candidate_tags | [string](#string) | repeated |  |
| update_available | [bool](#bool) |  |  |
| check_status | [string](#string) |  |  |
| error_summary | [string](#string) |  |  |
| checked_at | [string](#string) |  |  |






<a name="composia-controller-v1-ServiceInstanceDetail"></a>

### ServiceInstanceDetail
ServiceInstanceDetail extends the instance summary with container details.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_name | [string](#string) |  | service_name is the logical service name. |
| node_id | [string](#string) |  | node_id identifies the node hosting this instance. |
| runtime_status | [string](#string) |  | runtime_status is the controller&#39;s current status string for this instance. |
| updated_at | [string](#string) |  | updated_at is the last known status update timestamp string. |
| is_declared | [bool](#bool) |  | is_declared reports whether this instance is part of desired state. |
| containers | [ServiceContainerSummary](#composia-controller-v1-ServiceContainerSummary) | repeated | containers lists runtime containers currently associated with the instance. |
| pending_deploy_revision | [string](#string) |  | pending_deploy_revision is set when a repo change affects this service and a deploy is pending. |
| consistency | [composia.agent.v1.ServiceConsistencyCheck](#composia-agent-v1-ServiceConsistencyCheck) |  | consistency is the most recent configuration check, not a live runtime guarantee. |
| version | [ServiceVersion](#composia-controller-v1-ServiceVersion) |  |  |
| actions | [ServiceActionCapabilities](#composia-controller-v1-ServiceActionCapabilities) |  |  |






<a name="composia-controller-v1-ServiceInstanceSummary"></a>

### ServiceInstanceSummary
ServiceInstanceSummary describes one service instance on one node.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_name | [string](#string) |  | service_name is the logical service name. |
| node_id | [string](#string) |  | node_id identifies the node hosting this instance. |
| runtime_status | [string](#string) |  | runtime_status is the controller&#39;s current status string for this instance. |
| updated_at | [string](#string) |  | updated_at is the last known status update timestamp string. |
| is_declared | [bool](#bool) |  | is_declared reports whether this instance is part of desired state. |
| pending_deploy_revision | [string](#string) |  | pending_deploy_revision is set when a repo change affects this service and a deploy is pending. |
| consistency | [composia.agent.v1.ServiceConsistencyCheck](#composia-agent-v1-ServiceConsistencyCheck) |  | consistency is the most recent configuration check, not a live runtime guarantee. |
| version | [ServiceVersion](#composia-controller-v1-ServiceVersion) |  |  |
| actions | [ServiceActionCapabilities](#composia-controller-v1-ServiceActionCapabilities) |  |  |






<a name="composia-controller-v1-ServiceSummary"></a>

### ServiceSummary
ServiceSummary describes one service for list views.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  | name is the logical service name. |
| is_declared | [bool](#bool) |  | is_declared reports whether the service exists in desired state. |
| runtime_status | [string](#string) |  | runtime_status is the controller&#39;s aggregated status string. |
| updated_at | [string](#string) |  | updated_at is the last known status update timestamp string. |
| instance_count | [uint32](#uint32) |  | instance_count is the number of known service instances. |
| running_count | [uint32](#uint32) |  | running_count is the number of running service instances. |
| target_node_count | [uint32](#uint32) |  | target_node_count is the number of declared target nodes. |






<a name="composia-controller-v1-ServiceVersion"></a>

### ServiceVersion
ServiceVersion compares the saved rendered configuration to the last trusted application.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| status | [string](#string) |  | status is not_deployed, unknown, up_to_date, or pending_deploy. |
| desired_fingerprint | [string](#string) |  |  |
| applied_fingerprint | [string](#string) |  |  |
| applied_revision | [string](#string) |  |  |






<a name="composia-controller-v1-ServiceWorkspaceSnapshot"></a>

### ServiceWorkspaceSnapshot
A missing panel indicates a read failure, not an empty collection.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| head | [GetRepoHeadResponse](#composia-controller-v1-GetRepoHeadResponse) |  |  |
| index | [WorkspaceIndex](#composia-controller-v1-WorkspaceIndex) |  |  |
| files | [ListRepoFilesResponse](#composia-controller-v1-ListRepoFilesResponse) |  |  |
| instances | [ListServiceInstancesResponse](#composia-controller-v1-ListServiceInstancesResponse) |  |  |
| history | [ListOperationsResponse](#composia-controller-v1-ListOperationsResponse) |  |  |
| actionable | [ListOperationsResponse](#composia-controller-v1-ListOperationsResponse) |  |  |
| backups | [ListBackupsResponse](#composia-controller-v1-ListBackupsResponse) |  |  |
| images | [GetServiceImageUpdateChecksResponse](#composia-controller-v1-GetServiceImageUpdateChecksResponse) |  |  |






<a name="composia-controller-v1-ServiceWorkspaceSummary"></a>

### ServiceWorkspaceSummary
ServiceWorkspaceSummary describes one top-level repo workspace and any merged service state.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| folder | [string](#string) |  | folder is the repo-relative top-level folder name for this workspace. |
| display_name | [string](#string) |  | display_name is the preferred workspace label for operator-facing lists. |
| service_name | [string](#string) |  | service_name is empty until the workspace has a parseable service name. |
| has_meta | [bool](#bool) |  | has_meta reports whether composia-meta.yaml exists in the workspace. |
| is_declared | [bool](#bool) |  | is_declared reports whether this workspace currently maps to a declared controller service. |
| runtime_status | [string](#string) |  | runtime_status is the merged controller status or a workspace-local placeholder. |
| updated_at | [string](#string) |  | updated_at is the last known controller update timestamp string. |
| nodes | [string](#string) | repeated | nodes lists declared target nodes when the workspace meta is parseable. |
| enabled | [bool](#bool) |  | enabled reports the desired-state enabled flag when the workspace meta is parseable. |
| actions | [ServiceActionCapabilities](#composia-controller-v1-ServiceActionCapabilities) |  | actions describes whether service-scoped actions may currently run. |






<a name="composia-controller-v1-WorkspaceIndex"></a>

### WorkspaceIndex



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| workspaces | [WorkspaceLink](#composia-controller-v1-WorkspaceLink) | repeated |  |






<a name="composia-controller-v1-WorkspaceLink"></a>

### WorkspaceLink



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| folder | [string](#string) |  |  |
| display_name | [string](#string) |  |  |








<a name="composia-controller-v1-ComposeRecreateMode"></a>

### ComposeRecreateMode
ComposeRecreateMode controls whether docker compose up recreates containers.

| Name | Number | Description |
| ---- | ------ | ----------- |
| COMPOSE_RECREATE_MODE_UNSPECIFIED | 0 | COMPOSE_RECREATE_MODE_UNSPECIFIED uses the default automatic behavior. |
| COMPOSE_RECREATE_MODE_AUTO | 1 | COMPOSE_RECREATE_MODE_AUTO recreates when bind mounts need refreshed. |
| COMPOSE_RECREATE_MODE_NO_RECREATE | 2 | COMPOSE_RECREATE_MODE_NO_RECREATE runs docker compose up without forcing recreation. |
| COMPOSE_RECREATE_MODE_FORCE_RECREATE | 3 | COMPOSE_RECREATE_MODE_FORCE_RECREATE always passes --force-recreate. |



<a name="composia-controller-v1-ServiceAction"></a>

### ServiceAction
ServiceAction identifies an async action that targets a service.

| Name | Number | Description |
| ---- | ------ | ----------- |
| SERVICE_ACTION_UNSPECIFIED | 0 | SERVICE_ACTION_UNSPECIFIED is invalid and should not be used. |
| SERVICE_ACTION_DEPLOY | 1 | SERVICE_ACTION_DEPLOY creates or reconciles the service on target nodes. |
| SERVICE_ACTION_UPDATE | 2 | SERVICE_ACTION_UPDATE refreshes the running service from desired state. |
| SERVICE_ACTION_STOP | 3 | SERVICE_ACTION_STOP stops the service. |
| SERVICE_ACTION_RESTART | 4 | SERVICE_ACTION_RESTART restarts the service. |
| SERVICE_ACTION_BACKUP | 5 | SERVICE_ACTION_BACKUP triggers a backup task. |
| SERVICE_ACTION_DNS_UPDATE | 6 | SERVICE_ACTION_DNS_UPDATE refreshes DNS records for the service. |
| SERVICE_ACTION_CADDY_SYNC | 7 | SERVICE_ACTION_CADDY_SYNC syncs related Caddy configuration. |
| SERVICE_ACTION_CLOUDFLARE_TUNNEL_SYNC | 8 | SERVICE_ACTION_CLOUDFLARE_TUNNEL_SYNC syncs related Cloudflare Tunnel configuration. |
| SERVICE_ACTION_IMAGE_CHECK | 9 | SERVICE_ACTION_IMAGE_CHECK checks configured images for available updates. |







<a name="composia-controller-v1-ServiceCommandService"></a>

### ServiceCommandService
ServiceCommandService triggers service-level state changes and async actions.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| RunServiceAction | [RunServiceActionRequest](#composia-controller-v1-RunServiceActionRequest) | [RunServiceActionResponse](#composia-controller-v1-RunServiceActionResponse) | RunServiceAction starts an async action for a service and returns all created tasks. |
| MigrateService | [MigrateServiceRequest](#composia-controller-v1-MigrateServiceRequest) | [OperationActionResponse](#composia-controller-v1-OperationActionResponse) | MigrateService starts an async service migration between two nodes. |


<a name="composia-controller-v1-ServiceInstanceService"></a>

### ServiceInstanceService
ServiceInstanceService queries and operates on one concrete service instance.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| ListServiceInstances | [ListServiceInstancesRequest](#composia-controller-v1-ListServiceInstancesRequest) | [ListServiceInstancesResponse](#composia-controller-v1-ListServiceInstancesResponse) | ListServiceInstances lists all instances for one service. |
| GetServiceInstance | [GetServiceInstanceRequest](#composia-controller-v1-GetServiceInstanceRequest) | [GetServiceInstanceResponse](#composia-controller-v1-GetServiceInstanceResponse) | GetServiceInstance returns the detail for one service instance on one node. |


<a name="composia-controller-v1-ServiceQueryService"></a>

### ServiceQueryService
ServiceQueryService exposes read-only service workspace, declared service, task, and backup queries.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| ListServices | [ListServicesRequest](#composia-controller-v1-ListServicesRequest) | [ListServicesResponse](#composia-controller-v1-ListServicesResponse) | ListServices returns declared services with pagination. |
| ListServiceWorkspaces | [ListServiceWorkspacesRequest](#composia-controller-v1-ListServiceWorkspacesRequest) | [ListServiceWorkspacesResponse](#composia-controller-v1-ListServiceWorkspacesResponse) | ListServiceWorkspaces returns top-level repo service workspaces with merged controller state. |
| GetService | [GetServiceRequest](#composia-controller-v1-GetServiceRequest) | [GetServiceResponse](#composia-controller-v1-GetServiceResponse) | GetService returns the full detail for a single service. |
| GetServiceWorkspace | [GetServiceWorkspaceRequest](#composia-controller-v1-GetServiceWorkspaceRequest) | [GetServiceWorkspaceResponse](#composia-controller-v1-GetServiceWorkspaceResponse) | GetServiceWorkspace returns one top-level repo service workspace. |
| GetServiceImageUpdateChecks | [GetServiceImageUpdateChecksRequest](#composia-controller-v1-GetServiceImageUpdateChecksRequest) | [GetServiceImageUpdateChecksResponse](#composia-controller-v1-GetServiceImageUpdateChecksResponse) | GetServiceImageUpdateChecks returns latest configured image update checks for one service. |





## Scalar Value Types

| .proto Type | Notes | C++ | Java | Python | Go | C# | PHP | Ruby |
| ----------- | ----- | --- | ---- | ------ | -- | -- | --- | ---- |
| <a name="double" /> double |  | double | double | float | float64 | double | float | Float |
| <a name="float" /> float |  | float | float | float | float32 | float | float | Float |
| <a name="int32" /> int32 | Uses variable-length encoding. Inefficient for encoding negative numbers – if your field is likely to have negative values, use sint32 instead. | int32 | int | int | int32 | int | integer | Bignum or Fixnum (as required) |
| <a name="int64" /> int64 | Uses variable-length encoding. Inefficient for encoding negative numbers – if your field is likely to have negative values, use sint64 instead. | int64 | long | int/long | int64 | long | integer/string | Bignum |
| <a name="uint32" /> uint32 | Uses variable-length encoding. | uint32 | int | int/long | uint32 | uint | integer | Bignum or Fixnum (as required) |
| <a name="uint64" /> uint64 | Uses variable-length encoding. | uint64 | long | int/long | uint64 | ulong | integer/string | Bignum or Fixnum (as required) |
| <a name="sint32" /> sint32 | Uses variable-length encoding. Signed int value. These more efficiently encode negative numbers than regular int32s. | int32 | int | int | int32 | int | integer | Bignum or Fixnum (as required) |
| <a name="sint64" /> sint64 | Uses variable-length encoding. Signed int value. These more efficiently encode negative numbers than regular int64s. | int64 | long | int/long | int64 | long | integer/string | Bignum |
| <a name="fixed32" /> fixed32 | Always four bytes. More efficient than uint32 if values are often greater than 2^28. | uint32 | int | int | uint32 | uint | integer | Bignum or Fixnum (as required) |
| <a name="fixed64" /> fixed64 | Always eight bytes. More efficient than uint64 if values are often greater than 2^56. | uint64 | long | int/long | uint64 | ulong | integer/string | Bignum |
| <a name="sfixed32" /> sfixed32 | Always four bytes. | int32 | int | int | int32 | int | integer | Bignum or Fixnum (as required) |
| <a name="sfixed64" /> sfixed64 | Always eight bytes. | int64 | long | int/long | int64 | long | integer/string | Bignum |
| <a name="bool" /> bool |  | bool | boolean | boolean | bool | bool | boolean | TrueClass/FalseClass |
| <a name="string" /> string | A string must always contain UTF-8 encoded or 7-bit ASCII text. | string | String | str/unicode | string | string | string | String (UTF-8) |
| <a name="bytes" /> bytes | May contain any arbitrary sequence of bytes. | string | ByteString | str | []byte | ByteString | string | String (ASCII-8BIT) |

