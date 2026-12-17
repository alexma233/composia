---
title: "Agent Internal Reference"
weight: 10
---

# Protocol Documentation
<a name="top"></a>

## Table of Contents

- [proto/composia/agent/v1/agent.proto](#proto_composia_agent_v1_agent-proto)
    - [AcknowledgeExecutionRequest](#composia-agent-v1-AcknowledgeExecutionRequest)
    - [AcknowledgeExecutionResponse](#composia-agent-v1-AcknowledgeExecutionResponse)
    - [BackupCommand](#composia-agent-v1-BackupCommand)
    - [BackupRuntime](#composia-agent-v1-BackupRuntime)
    - [BackupRuntimeItem](#composia-agent-v1-BackupRuntimeItem)
    - [CaddySyncCommand](#composia-agent-v1-CaddySyncCommand)
    - [DockerMutationCommand](#composia-agent-v1-DockerMutationCommand)
    - [DockerStats](#composia-agent-v1-DockerStats)
    - [ExecutionOffer](#composia-agent-v1-ExecutionOffer)
    - [GetServiceBundleRequest](#composia-agent-v1-GetServiceBundleRequest)
    - [GetServiceBundleResponse](#composia-agent-v1-GetServiceBundleResponse)
    - [GetServiceManifestRequest](#composia-agent-v1-GetServiceManifestRequest)
    - [GetServiceManifestResponse](#composia-agent-v1-GetServiceManifestResponse)
    - [GetServiceTaskRuntimeRequest](#composia-agent-v1-GetServiceTaskRuntimeRequest)
    - [GetServiceTaskRuntimeResponse](#composia-agent-v1-GetServiceTaskRuntimeResponse)
    - [HeartbeatRequest](#composia-agent-v1-HeartbeatRequest)
    - [HeartbeatResponse](#composia-agent-v1-HeartbeatResponse)
    - [ImageCandidates](#composia-agent-v1-ImageCandidates)
    - [ImageCandidates.BySourceEntry](#composia-agent-v1-ImageCandidates-BySourceEntry)
    - [ImageCheckCommand](#composia-agent-v1-ImageCheckCommand)
    - [ImageCheckCommand.CandidatesEntry](#composia-agent-v1-ImageCheckCommand-CandidatesEntry)
    - [ImageTags](#composia-agent-v1-ImageTags)
    - [InstallCommand](#composia-agent-v1-InstallCommand)
    - [MigrationChecks](#composia-agent-v1-MigrationChecks)
    - [MigrationCommand](#composia-agent-v1-MigrationCommand)
    - [MigrationEvidence](#composia-agent-v1-MigrationEvidence)
    - [MigrationEvidence.VolumeBytesEntry](#composia-agent-v1-MigrationEvidence-VolumeBytesEntry)
    - [MigrationItem](#composia-agent-v1-MigrationItem)
    - [NodeError](#composia-agent-v1-NodeError)
    - [NodeRequest](#composia-agent-v1-NodeRequest)
    - [NodeResult](#composia-agent-v1-NodeResult)
    - [NodeRuntimeSummary](#composia-agent-v1-NodeRuntimeSummary)
    - [OpenLinkRequest](#composia-agent-v1-OpenLinkRequest)
    - [OpenLinkResponse](#composia-agent-v1-OpenLinkResponse)
    - [OpenSessionRequest](#composia-agent-v1-OpenSessionRequest)
    - [OpenSessionResponse](#composia-agent-v1-OpenSessionResponse)
    - [PollLinkRequest](#composia-agent-v1-PollLinkRequest)
    - [PollLinkResponse](#composia-agent-v1-PollLinkResponse)
    - [PruneCommand](#composia-agent-v1-PruneCommand)
    - [PullNextExecutionRequest](#composia-agent-v1-PullNextExecutionRequest)
    - [PullNextExecutionResponse](#composia-agent-v1-PullNextExecutionResponse)
    - [RemoveContainerRequest](#composia-agent-v1-RemoveContainerRequest)
    - [RemoveContainerResponse](#composia-agent-v1-RemoveContainerResponse)
    - [RemoveImageRequest](#composia-agent-v1-RemoveImageRequest)
    - [RemoveImageResponse](#composia-agent-v1-RemoveImageResponse)
    - [RemoveNetworkRequest](#composia-agent-v1-RemoveNetworkRequest)
    - [RemoveNetworkResponse](#composia-agent-v1-RemoveNetworkResponse)
    - [RemoveVolumeRequest](#composia-agent-v1-RemoveVolumeRequest)
    - [RemoveVolumeResponse](#composia-agent-v1-RemoveVolumeResponse)
    - [RenewExecutionLeaseRequest](#composia-agent-v1-RenewExecutionLeaseRequest)
    - [RenewExecutionLeaseResponse](#composia-agent-v1-RenewExecutionLeaseResponse)
    - [ReplyLinkRequest](#composia-agent-v1-ReplyLinkRequest)
    - [ReplyLinkResponse](#composia-agent-v1-ReplyLinkResponse)
    - [ReportBackupResultRequest](#composia-agent-v1-ReportBackupResultRequest)
    - [ReportBackupResultResponse](#composia-agent-v1-ReportBackupResultResponse)
    - [ReportDockerStatsRequest](#composia-agent-v1-ReportDockerStatsRequest)
    - [ReportDockerStatsResponse](#composia-agent-v1-ReportDockerStatsResponse)
    - [ReportExecutionRequest](#composia-agent-v1-ReportExecutionRequest)
    - [ReportExecutionResponse](#composia-agent-v1-ReportExecutionResponse)
    - [ReportServiceConsistencyCheckRequest](#composia-agent-v1-ReportServiceConsistencyCheckRequest)
    - [ReportServiceConsistencyCheckResponse](#composia-agent-v1-ReportServiceConsistencyCheckResponse)
    - [ReportServiceImageStatesRequest](#composia-agent-v1-ReportServiceImageStatesRequest)
    - [ReportServiceImageStatesResponse](#composia-agent-v1-ReportServiceImageStatesResponse)
    - [ReportServiceImageUpdateChecksRequest](#composia-agent-v1-ReportServiceImageUpdateChecksRequest)
    - [ReportServiceImageUpdateChecksResponse](#composia-agent-v1-ReportServiceImageUpdateChecksResponse)
    - [ReportServiceInstanceStatusRequest](#composia-agent-v1-ReportServiceInstanceStatusRequest)
    - [ReportServiceInstanceStatusResponse](#composia-agent-v1-ReportServiceInstanceStatusResponse)
    - [ReportStepRequest](#composia-agent-v1-ReportStepRequest)
    - [ReportStepResponse](#composia-agent-v1-ReportStepResponse)
    - [RestoreCommand](#composia-agent-v1-RestoreCommand)
    - [RestoreProgress](#composia-agent-v1-RestoreProgress)
    - [RestoreProgress.RollbackRefsEntry](#composia-agent-v1-RestoreProgress-RollbackRefsEntry)
    - [RestoreProgress.TargetsEntry](#composia-agent-v1-RestoreProgress-TargetsEntry)
    - [RestoreRuntime](#composia-agent-v1-RestoreRuntime)
    - [RestoreRuntimeItem](#composia-agent-v1-RestoreRuntimeItem)
    - [RestoreRuntimePlan](#composia-agent-v1-RestoreRuntimePlan)
    - [RunContainerActionRequest](#composia-agent-v1-RunContainerActionRequest)
    - [RunContainerActionResponse](#composia-agent-v1-RunContainerActionResponse)
    - [RusticCommand](#composia-agent-v1-RusticCommand)
    - [RusticRuntime](#composia-agent-v1-RusticRuntime)
    - [ServiceDirectory](#composia-agent-v1-ServiceDirectory)
    - [ServiceImageState](#composia-agent-v1-ServiceImageState)
    - [ServiceImageUpdateCheck](#composia-agent-v1-ServiceImageUpdateCheck)
    - [ServiceManifestFile](#composia-agent-v1-ServiceManifestFile)
    - [StopCommand](#composia-agent-v1-StopCommand)
    - [TerminalSize](#composia-agent-v1-TerminalSize)
    - [UploadTaskLogsRequest](#composia-agent-v1-UploadTaskLogsRequest)
    - [UploadTaskLogsResponse](#composia-agent-v1-UploadTaskLogsResponse)

    - [AgentTaskType](#composia-agent-v1-AgentTaskType)
    - [ContainerAction](#composia-agent-v1-ContainerAction)
    - [NodeError.Code](#composia-agent-v1-NodeError-Code)
    - [PruneTarget](#composia-agent-v1-PruneTarget)
    - [RestoreAction](#composia-agent-v1-RestoreAction)
    - [RestoreMode](#composia-agent-v1-RestoreMode)

    - [AgentExecutionService](#composia-agent-v1-AgentExecutionService)
    - [AgentReportService](#composia-agent-v1-AgentReportService)
    - [BundleService](#composia-agent-v1-BundleService)
    - [NodeLinkService](#composia-agent-v1-NodeLinkService)

- [Scalar Value Types](#scalar-value-types)



<a name="proto_composia_agent_v1_agent-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## proto/composia/agent/v1/agent.proto



<a name="composia-agent-v1-AcknowledgeExecutionRequest"></a>

### AcknowledgeExecutionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| attempt_id | [string](#string) |  |  |
| execution_id | [string](#string) |  |  |






<a name="composia-agent-v1-AcknowledgeExecutionResponse"></a>

### AcknowledgeExecutionResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| lease_expires_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="composia-agent-v1-BackupCommand"></a>

### BackupCommand



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_dir | [string](#string) |  |  |
| rustic_revision | [string](#string) |  |  |
| data_names | [string](#string) | repeated |  |
| migration | [MigrationChecks](#composia-agent-v1-MigrationChecks) |  | A migration backup must verify and preserve the stopped source. |






<a name="composia-agent-v1-BackupRuntime"></a>

### BackupRuntime



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| rustic | [RusticRuntime](#composia-agent-v1-RusticRuntime) |  |  |
| items | [BackupRuntimeItem](#composia-agent-v1-BackupRuntimeItem) | repeated |  |
| restart_blocked | [bool](#bool) |  |  |






<a name="composia-agent-v1-BackupRuntimeItem"></a>

### BackupRuntimeItem



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  |  |
| strategy | [string](#string) |  |  |
| service | [string](#string) |  |  |
| user | [string](#string) |  |  |
| include | [string](#string) | repeated |  |
| provider | [string](#string) |  |  |
| tags | [string](#string) | repeated |  |






<a name="composia-agent-v1-CaddySyncCommand"></a>

### CaddySyncCommand



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_dirs | [string](#string) | repeated |  |
| full_rebuild | [bool](#bool) |  |  |






<a name="composia-agent-v1-DockerMutationCommand"></a>

### DockerMutationCommand
The offer&#39;s type fixes the action and resource; only removals accept flags.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| id | [string](#string) |  |  |
| force | [bool](#bool) |  |  |
| remove_volumes | [bool](#bool) |  |  |






<a name="composia-agent-v1-DockerStats"></a>

### DockerStats
DockerStats describes a node-level Docker usage snapshot.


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






<a name="composia-agent-v1-ExecutionOffer"></a>

### ExecutionOffer
ExecutionOffer describes one executable task assigned to an agent.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| attempt_id | [string](#string) |  | attempt_id identifies the target attempt, not this delivery. |
| type | [AgentTaskType](#composia-agent-v1-AgentTaskType) |  | type identifies the task kind assigned by the controller. |
| service_name | [string](#string) |  | service_name is the logical service name. |
| node_id | [string](#string) |  | node_id is the target node ID for the task. |
| repo_revision | [string](#string) |  | repo_revision is the desired repo revision for this task. |
| execution_id | [string](#string) |  | execution_id identifies this specific delivery and rejects stale reports. |
| lease_expires_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | lease_expires_at is the controller deadline for acknowledging or renewing this execution. |
| operation_id | [string](#string) |  |  |
| round | [uint32](#uint32) |  |  |
| parent_attempt_id | [string](#string) |  |  |
| parent_step | [composia.controller.v1.TaskStepName](#composia-controller-v1-TaskStepName) |  |  |
| install | [InstallCommand](#composia-agent-v1-InstallCommand) |  |  |
| stop | [StopCommand](#composia-agent-v1-StopCommand) |  |  |
| restart | [ServiceDirectory](#composia-agent-v1-ServiceDirectory) |  |  |
| backup | [BackupCommand](#composia-agent-v1-BackupCommand) |  |  |
| restore | [RestoreCommand](#composia-agent-v1-RestoreCommand) |  |  |
| migration | [MigrationCommand](#composia-agent-v1-MigrationCommand) |  |  |
| image_check | [ImageCheckCommand](#composia-agent-v1-ImageCheckCommand) |  |  |
| caddy_sync | [CaddySyncCommand](#composia-agent-v1-CaddySyncCommand) |  |  |
| caddy_reload | [ServiceDirectory](#composia-agent-v1-ServiceDirectory) |  |  |
| rustic | [RusticCommand](#composia-agent-v1-RusticCommand) |  |  |
| prune | [PruneCommand](#composia-agent-v1-PruneCommand) |  |  |
| docker | [DockerMutationCommand](#composia-agent-v1-DockerMutationCommand) |  |  |






<a name="composia-agent-v1-GetServiceBundleRequest"></a>

### GetServiceBundleRequest
GetServiceBundleRequest identifies the task whose bundle should be streamed.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| attempt_id | [string](#string) |  | attempt_id is the controller task ID whose bundle should be streamed. |
| service_dir | [string](#string) |  | service_dir overrides the task service directory for multi-service bundle consumers. |
| execution_id | [string](#string) |  |  |
| restore_previous | [bool](#bool) |  | Select the target&#39;s pre-restore configuration instead of the task configuration. |






<a name="composia-agent-v1-GetServiceBundleResponse"></a>

### GetServiceBundleResponse
GetServiceBundleResponse carries one binary chunk from a task bundle stream.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_name | [string](#string) |  | service_name is the logical service name. |
| repo_revision | [string](#string) |  | repo_revision is the repo revision packaged in the bundle. |
| relative_root | [string](#string) |  | relative_root is the relative root path for the streamed bundle contents. |
| data | [bytes](#bytes) |  | data contains one chunk of the bundle payload. |






<a name="composia-agent-v1-GetServiceManifestRequest"></a>

### GetServiceManifestRequest
GetServiceManifestRequest identifies an active service-scoped execution.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| attempt_id | [string](#string) |  |  |
| execution_id | [string](#string) |  |  |
| service_dir | [string](#string) |  | service_dir selects a related service authorized by the task; empty selects its primary service. |
| restore_previous | [bool](#bool) |  | Select the target&#39;s pre-restore configuration instead of the task configuration. |






<a name="composia-agent-v1-GetServiceManifestResponse"></a>

### GetServiceManifestResponse
GetServiceManifestResponse is bound to the requesting task&#39;s immutable repo revision.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| repo_revision | [string](#string) |  |  |
| relative_root | [string](#string) |  |  |
| files | [ServiceManifestFile](#composia-agent-v1-ServiceManifestFile) | repeated |  |






<a name="composia-agent-v1-GetServiceTaskRuntimeRequest"></a>

### GetServiceTaskRuntimeRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| attempt_id | [string](#string) |  |  |
| execution_id | [string](#string) |  |  |






<a name="composia-agent-v1-GetServiceTaskRuntimeResponse"></a>

### GetServiceTaskRuntimeResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| repo_revision | [string](#string) |  |  |
| service_dir | [string](#string) |  |  |
| backup | [BackupRuntime](#composia-agent-v1-BackupRuntime) |  |  |
| restore | [RestoreRuntime](#composia-agent-v1-RestoreRuntime) |  |  |






<a name="composia-agent-v1-HeartbeatRequest"></a>

### HeartbeatRequest
HeartbeatRequest is the lightweight keepalive sent by an agent.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |
| agent_version | [string](#string) |  | agent_version is the agent version string. |
| sent_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | sent_at is the agent time when the heartbeat was sent. |
| runtime | [NodeRuntimeSummary](#composia-agent-v1-NodeRuntimeSummary) |  |  |






<a name="composia-agent-v1-HeartbeatResponse"></a>

### HeartbeatResponse
HeartbeatResponse acknowledges a heartbeat with the controller receive time.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| received_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="composia-agent-v1-ImageCandidates"></a>

### ImageCandidates



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| merged | [string](#string) | repeated |  |
| by_source | [ImageCandidates.BySourceEntry](#composia-agent-v1-ImageCandidates-BySourceEntry) | repeated |  |






<a name="composia-agent-v1-ImageCandidates-BySourceEntry"></a>

### ImageCandidates.BySourceEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [ImageTags](#composia-agent-v1-ImageTags) |  |  |






<a name="composia-agent-v1-ImageCheckCommand"></a>

### ImageCheckCommand



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_dir | [string](#string) |  |  |
| image_names | [string](#string) | repeated |  |
| semver_allow | [string](#string) | repeated |  |
| candidates | [ImageCheckCommand.CandidatesEntry](#composia-agent-v1-ImageCheckCommand-CandidatesEntry) | repeated |  |
| discover | [bool](#bool) | optional | Absent when discovery follows the service&#39;s declared node order. |






<a name="composia-agent-v1-ImageCheckCommand-CandidatesEntry"></a>

### ImageCheckCommand.CandidatesEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [ImageCandidates](#composia-agent-v1-ImageCandidates) |  |  |






<a name="composia-agent-v1-ImageTags"></a>

### ImageTags



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| tags | [string](#string) | repeated |  |






<a name="composia-agent-v1-InstallCommand"></a>

### InstallCommand
Deploy and update share the same installation inputs.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_dir | [string](#string) |  |  |
| compose_recreate_mode | [string](#string) |  |  |
| caddy_reload_dir | [string](#string) |  |  |






<a name="composia-agent-v1-MigrationChecks"></a>

### MigrationChecks



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| caddy_reload_dir | [string](#string) |  |  |
| items | [MigrationItem](#composia-agent-v1-MigrationItem) | repeated |  |
| source | [MigrationEvidence](#composia-agent-v1-MigrationEvidence) |  |  |
| previous_revision | [string](#string) |  |  |
| target_digest | [string](#string) |  |  |
| verify_ready | [bool](#bool) |  |  |
| resume | [bool](#bool) |  |  |






<a name="composia-agent-v1-MigrationCommand"></a>

### MigrationCommand
The delegated action is fixed by the offer&#39;s type and parent_step.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_dir | [string](#string) |  |  |
| rustic_revision | [string](#string) |  |  |
| checks | [MigrationChecks](#composia-agent-v1-MigrationChecks) |  |  |






<a name="composia-agent-v1-MigrationEvidence"></a>

### MigrationEvidence



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| was_running | [bool](#bool) |  |  |
| repository_id | [string](#string) |  |  |
| volume_bytes | [MigrationEvidence.VolumeBytesEntry](#composia-agent-v1-MigrationEvidence-VolumeBytesEntry) | repeated |  |
| digest | [string](#string) |  |  |






<a name="composia-agent-v1-MigrationEvidence-VolumeBytesEntry"></a>

### MigrationEvidence.VolumeBytesEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [uint64](#uint64) |  |  |






<a name="composia-agent-v1-MigrationItem"></a>

### MigrationItem



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  |  |
| strategy | [string](#string) |  |  |
| include | [string](#string) | repeated |  |






<a name="composia-agent-v1-NodeError"></a>

### NodeError



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| code | [NodeError.Code](#composia-agent-v1-NodeError-Code) |  |  |
| message | [string](#string) |  |  |






<a name="composia-agent-v1-NodeRequest"></a>

### NodeRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| deadline | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | Unary calls must not start or continue after their deadline. |
| list_containers | [composia.controller.v1.ListNodeContainersRequest](#composia-controller-v1-ListNodeContainersRequest) |  |  |
| inspect_container | [composia.controller.v1.InspectNodeContainerRequest](#composia-controller-v1-InspectNodeContainerRequest) |  |  |
| list_networks | [composia.controller.v1.ListNodeNetworksRequest](#composia-controller-v1-ListNodeNetworksRequest) |  |  |
| inspect_network | [composia.controller.v1.InspectNodeNetworkRequest](#composia-controller-v1-InspectNodeNetworkRequest) |  |  |
| list_volumes | [composia.controller.v1.ListNodeVolumesRequest](#composia-controller-v1-ListNodeVolumesRequest) |  |  |
| inspect_volume | [composia.controller.v1.InspectNodeVolumeRequest](#composia-controller-v1-InspectNodeVolumeRequest) |  |  |
| list_images | [composia.controller.v1.ListNodeImagesRequest](#composia-controller-v1-ListNodeImagesRequest) |  |  |
| inspect_image | [composia.controller.v1.InspectNodeImageRequest](#composia-controller-v1-InspectNodeImageRequest) |  |  |
| run_exec | [composia.controller.v1.RunContainerExecRequest](#composia-controller-v1-RunContainerExecRequest) |  |  |
| open_exec | [composia.controller.v1.OpenContainerExecRequest](#composia-controller-v1-OpenContainerExecRequest) |  |  |
| logs | [composia.controller.v1.GetContainerLogsRequest](#composia-controller-v1-GetContainerLogsRequest) |  |  |






<a name="composia-agent-v1-NodeResult"></a>

### NodeResult



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| error | [NodeError](#composia-agent-v1-NodeError) |  |  |
| list_containers | [composia.controller.v1.ListNodeContainersResponse](#composia-controller-v1-ListNodeContainersResponse) |  |  |
| inspect_container | [composia.controller.v1.InspectNodeContainerResponse](#composia-controller-v1-InspectNodeContainerResponse) |  |  |
| list_networks | [composia.controller.v1.ListNodeNetworksResponse](#composia-controller-v1-ListNodeNetworksResponse) |  |  |
| inspect_network | [composia.controller.v1.InspectNodeNetworkResponse](#composia-controller-v1-InspectNodeNetworkResponse) |  |  |
| list_volumes | [composia.controller.v1.ListNodeVolumesResponse](#composia-controller-v1-ListNodeVolumesResponse) |  |  |
| inspect_volume | [composia.controller.v1.InspectNodeVolumeResponse](#composia-controller-v1-InspectNodeVolumeResponse) |  |  |
| list_images | [composia.controller.v1.ListNodeImagesResponse](#composia-controller-v1-ListNodeImagesResponse) |  |  |
| inspect_image | [composia.controller.v1.InspectNodeImageResponse](#composia-controller-v1-InspectNodeImageResponse) |  |  |
| run_exec | [composia.controller.v1.RunContainerExecResponse](#composia-controller-v1-RunContainerExecResponse) |  |  |
| output | [bytes](#bytes) |  |  |
| log | [composia.controller.v1.GetContainerLogsResponse](#composia-controller-v1-GetContainerLogsResponse) |  |  |
| closed | [bool](#bool) |  |  |
| ready | [bool](#bool) |  | Only emitted after the node has attached to a live terminal. |






<a name="composia-agent-v1-NodeRuntimeSummary"></a>

### NodeRuntimeSummary
NodeRuntimeSummary reports basic runtime capacity for a node.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| docker_server_version | [string](#string) |  | docker_server_version is the local Docker Engine version string. |
| disk_total_bytes | [uint64](#uint64) |  | disk_total_bytes is the total disk capacity visible to the agent. |
| disk_free_bytes | [uint64](#uint64) |  | disk_free_bytes is the currently free disk capacity visible to the agent. |






<a name="composia-agent-v1-OpenLinkRequest"></a>

### OpenLinkRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  |  |






<a name="composia-agent-v1-OpenLinkResponse"></a>

### OpenLinkResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| request_id | [string](#string) |  | Empty on the initial handshake. An ID is not permission to start Docker work. |






<a name="composia-agent-v1-OpenSessionRequest"></a>

### OpenSessionRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| request_id | [string](#string) |  | Must be first. Only the authenticated node can redeem an ID, once. |
| result | [NodeResult](#composia-agent-v1-NodeResult) |  |  |






<a name="composia-agent-v1-OpenSessionResponse"></a>

### OpenSessionResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| request | [NodeRequest](#composia-agent-v1-NodeRequest) |  |  |
| stdin | [bytes](#bytes) |  |  |
| resize | [TerminalSize](#composia-agent-v1-TerminalSize) |  |  |






<a name="composia-agent-v1-PollLinkRequest"></a>

### PollLinkRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  |  |
| active_ids | [string](#string) | repeated | Allows caller cancellation to reach in-flight work without a streaming RPC. |






<a name="composia-agent-v1-PollLinkResponse"></a>

### PollLinkResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| request_id | [string](#string) |  |  |
| request | [NodeRequest](#composia-agent-v1-NodeRequest) |  |  |
| canceled_ids | [string](#string) | repeated |  |






<a name="composia-agent-v1-PruneCommand"></a>

### PruneCommand



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| target | [PruneTarget](#composia-agent-v1-PruneTarget) |  |  |






<a name="composia-agent-v1-PullNextExecutionRequest"></a>

### PullNextExecutionRequest
PullNextExecutionRequest identifies the node that is requesting work.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |
| execution_protocol | [uint32](#uint32) |  | execution_protocol must be 6; legacy agents cannot claim new tasks. |






<a name="composia-agent-v1-PullNextExecutionResponse"></a>

### PullNextExecutionResponse
PullNextExecutionResponse indicates whether a task was assigned.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| offer | [ExecutionOffer](#composia-agent-v1-ExecutionOffer) |  | Absent when the long poll timed out. |






<a name="composia-agent-v1-RemoveContainerRequest"></a>

### RemoveContainerRequest
RemoveContainerRequest identifies one local container deletion.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| container_id | [string](#string) |  | container_id is the runtime container ID. |
| force | [bool](#bool) |  | force deletes the container even if it is running. |
| remove_volumes | [bool](#bool) |  | remove_volumes also removes anonymous volumes attached to the container. |






<a name="composia-agent-v1-RemoveContainerResponse"></a>

### RemoveContainerResponse
RemoveContainerResponse acknowledges one local container deletion request.






<a name="composia-agent-v1-RemoveImageRequest"></a>

### RemoveImageRequest
RemoveImageRequest identifies one local image deletion.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| image_id | [string](#string) |  | image_id is the runtime image ID or reference. |
| force | [bool](#bool) |  | force deletes the image even if it has multiple tags or dependent stopped containers. |






<a name="composia-agent-v1-RemoveImageResponse"></a>

### RemoveImageResponse
RemoveImageResponse acknowledges one local image deletion request.






<a name="composia-agent-v1-RemoveNetworkRequest"></a>

### RemoveNetworkRequest
RemoveNetworkRequest identifies one local network deletion.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| network_id | [string](#string) |  | network_id is the runtime network ID. |






<a name="composia-agent-v1-RemoveNetworkResponse"></a>

### RemoveNetworkResponse
RemoveNetworkResponse acknowledges one local network deletion request.






<a name="composia-agent-v1-RemoveVolumeRequest"></a>

### RemoveVolumeRequest
RemoveVolumeRequest identifies one local volume deletion.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| volume_name | [string](#string) |  | volume_name is the runtime volume name. |






<a name="composia-agent-v1-RemoveVolumeResponse"></a>

### RemoveVolumeResponse
RemoveVolumeResponse acknowledges one local volume deletion request.






<a name="composia-agent-v1-RenewExecutionLeaseRequest"></a>

### RenewExecutionLeaseRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| attempt_id | [string](#string) |  |  |
| execution_id | [string](#string) |  |  |






<a name="composia-agent-v1-RenewExecutionLeaseResponse"></a>

### RenewExecutionLeaseResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| lease_expires_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |






<a name="composia-agent-v1-ReplyLinkRequest"></a>

### ReplyLinkRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| request_id | [string](#string) |  |  |
| result | [NodeResult](#composia-agent-v1-NodeResult) |  |  |






<a name="composia-agent-v1-ReplyLinkResponse"></a>

### ReplyLinkResponse







<a name="composia-agent-v1-ReportBackupResultRequest"></a>

### ReportBackupResultRequest
ReportBackupResultRequest reports the result of one backup execution.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| backup_id | [string](#string) |  | backup_id is the backup record ID being updated. |
| attempt_id | [string](#string) |  | attempt_id is the controller task ID that triggered the backup. |
| service_name | [string](#string) |  | service_name is the logical service name. |
| data_name | [string](#string) |  | data_name is the service data entry that was backed up. |
| status | [string](#string) |  | status is the latest backup status string observed by the agent. |
| started_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | started_at is the backup start time. |
| finished_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | finished_at is set when the backup reaches a terminal state. |
| artifact_ref | [string](#string) |  | artifact_ref identifies the produced backup artifact, when present. |
| error_summary | [string](#string) |  | error_summary contains the failure summary when the backup fails. |
| execution_id | [string](#string) |  |  |






<a name="composia-agent-v1-ReportBackupResultResponse"></a>

### ReportBackupResultResponse
ReportBackupResultResponse acknowledges a backup result update.






<a name="composia-agent-v1-ReportDockerStatsRequest"></a>

### ReportDockerStatsRequest
ReportDockerStatsRequest reports the latest node Docker stats snapshot.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |
| stats | [DockerStats](#composia-agent-v1-DockerStats) |  | stats is the current Docker usage snapshot for the node. |






<a name="composia-agent-v1-ReportDockerStatsResponse"></a>

### ReportDockerStatsResponse
ReportDockerStatsResponse acknowledges a Docker stats update.






<a name="composia-agent-v1-ReportExecutionRequest"></a>

### ReportExecutionRequest
ReportExecutionRequest reports the latest task-level state from an agent.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| attempt_id | [string](#string) |  | attempt_id is the controller task ID being updated. |
| status | [composia.controller.v1.TaskStatus](#composia-controller-v1-TaskStatus) |  | status is the latest task status observed by the agent. |
| error_summary | [string](#string) |  | error_summary contains the task failure summary when the task fails. |
| finished_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | finished_at is set when the task reaches a terminal state. |
| execution_id | [string](#string) |  | execution_id binds the terminal report to the current task delivery. |






<a name="composia-agent-v1-ReportExecutionResponse"></a>

### ReportExecutionResponse
ReportExecutionResponse acknowledges a task state update.






<a name="composia-agent-v1-ReportServiceConsistencyCheckRequest"></a>

### ReportServiceConsistencyCheckRequest
ReportServiceConsistencyCheckRequest carries outcomes; provenance is server-derived.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| attempt_id | [string](#string) |  |  |
| execution_id | [string](#string) |  |  |
| files | [ServiceConsistencyOutcome](#composia-agent-v1-ServiceConsistencyOutcome) |  |  |
| compose | [ServiceConsistencyOutcome](#composia-agent-v1-ServiceConsistencyOutcome) |  |  |
| service_dir | [string](#string) |  | service_dir selects a task-authorized related service; empty selects its primary service. |






<a name="composia-agent-v1-ReportServiceConsistencyCheckResponse"></a>

### ReportServiceConsistencyCheckResponse







<a name="composia-agent-v1-ReportServiceImageStatesRequest"></a>

### ReportServiceImageStatesRequest
ReportServiceImageStatesRequest reports image digests observed by one agent.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_name | [string](#string) |  |  |
| node_id | [string](#string) |  |  |
| images | [ServiceImageState](#composia-agent-v1-ServiceImageState) | repeated |  |
| reported_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| attempt_id | [string](#string) |  |  |
| execution_id | [string](#string) |  |  |






<a name="composia-agent-v1-ReportServiceImageStatesResponse"></a>

### ReportServiceImageStatesResponse
ReportServiceImageStatesResponse acknowledges image state updates.






<a name="composia-agent-v1-ReportServiceImageUpdateChecksRequest"></a>

### ReportServiceImageUpdateChecksRequest
ReportServiceImageUpdateChecksRequest reports candidate image updates observed by one agent.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_name | [string](#string) |  |  |
| node_id | [string](#string) |  |  |
| checks | [ServiceImageUpdateCheck](#composia-agent-v1-ServiceImageUpdateCheck) | repeated |  |
| reported_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  |  |
| attempt_id | [string](#string) |  |  |
| execution_id | [string](#string) |  |  |






<a name="composia-agent-v1-ReportServiceImageUpdateChecksResponse"></a>

### ReportServiceImageUpdateChecksResponse
ReportServiceImageUpdateChecksResponse acknowledges image update check results.






<a name="composia-agent-v1-ReportServiceInstanceStatusRequest"></a>

### ReportServiceInstanceStatusRequest
ReportServiceInstanceStatusRequest reports one service instance runtime snapshot.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_name | [string](#string) |  | service_name is the logical service name. |
| node_id | [string](#string) |  | node_id is the stable node identifier. |
| runtime_status | [string](#string) |  | runtime_status is the latest instance status string observed by the agent. |
| reported_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | reported_at is the time when the status snapshot was observed. |
| attempt_id | [string](#string) |  |  |
| execution_id | [string](#string) |  |  |






<a name="composia-agent-v1-ReportServiceInstanceStatusResponse"></a>

### ReportServiceInstanceStatusResponse
ReportServiceInstanceStatusResponse acknowledges a service status update.






<a name="composia-agent-v1-ReportStepRequest"></a>

### ReportStepRequest
ReportStepRequest reports the latest task step state from an agent.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| attempt_id | [string](#string) |  | attempt_id is the controller task ID being updated. |
| step_name | [composia.controller.v1.TaskStepName](#composia-controller-v1-TaskStepName) |  | step_name identifies the step being updated. |
| status | [composia.controller.v1.TaskStatus](#composia-controller-v1-TaskStatus) |  | status is the latest step status observed by the agent. |
| started_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | started_at is set when the step begins. |
| finished_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | finished_at is set when the step reaches a terminal state. |
| execution_id | [string](#string) |  |  |
| before_install | [bool](#bool) |  | before_install requires durable invalidation before replacing managed files. |
| restore_progress | [RestoreProgress](#composia-agent-v1-RestoreProgress) |  | Acknowledge a full checkpoint before making a live change. |
| migration_evidence | [MigrationEvidence](#composia-agent-v1-MigrationEvidence) |  |  |
| docker_project | [string](#string) | optional | Agent-inspected Compose project before starting or restarting a Docker container. |






<a name="composia-agent-v1-ReportStepResponse"></a>

### ReportStepResponse
ReportStepResponse acknowledges a task step state update.






<a name="composia-agent-v1-RestoreCommand"></a>

### RestoreCommand



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_dir | [string](#string) |  |  |
| rustic_revision | [string](#string) |  |  |
| migration_repository_id | [string](#string) |  |  |






<a name="composia-agent-v1-RestoreProgress"></a>

### RestoreProgress



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| sequence | [uint32](#uint32) |  |  |
| phase | [string](#string) |  |  |
| was_running | [bool](#bool) |  |  |
| targets | [RestoreProgress.TargetsEntry](#composia-agent-v1-RestoreProgress-TargetsEntry) | repeated | Keys are exact restore includes, not resolved host paths. |
| rollback_refs | [RestoreProgress.RollbackRefsEntry](#composia-agent-v1-RestoreProgress-RollbackRefsEntry) | repeated | Only verified, protected temporary snapshots, keyed by existing volume include. |
| existing_volumes | [string](#string) | repeated |  |






<a name="composia-agent-v1-RestoreProgress-RollbackRefsEntry"></a>

### RestoreProgress.RollbackRefsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="composia-agent-v1-RestoreProgress-TargetsEntry"></a>

### RestoreProgress.TargetsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="composia-agent-v1-RestoreRuntime"></a>

### RestoreRuntime



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| rustic | [RusticRuntime](#composia-agent-v1-RusticRuntime) |  |  |
| items | [RestoreRuntimeItem](#composia-agent-v1-RestoreRuntimeItem) | repeated |  |
| plan | [RestoreRuntimePlan](#composia-agent-v1-RestoreRuntimePlan) |  |  |






<a name="composia-agent-v1-RestoreRuntimeItem"></a>

### RestoreRuntimeItem



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  |  |
| strategy | [string](#string) |  |  |
| service | [string](#string) |  |  |
| user | [string](#string) |  |  |
| include | [string](#string) | repeated |  |
| provider | [string](#string) |  |  |
| artifact_ref | [string](#string) |  |  |






<a name="composia-agent-v1-RestoreRuntimePlan"></a>

### RestoreRuntimePlan



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| mode | [RestoreMode](#composia-agent-v1-RestoreMode) |  |  |
| action | [RestoreAction](#composia-agent-v1-RestoreAction) |  |  |
| source_node_id | [string](#string) |  |  |
| previous_revision | [string](#string) |  |  |
| includes | [string](#string) | repeated |  |
| progress | [RestoreProgress](#composia-agent-v1-RestoreProgress) |  |  |






<a name="composia-agent-v1-RunContainerActionRequest"></a>

### RunContainerActionRequest
RunContainerActionRequest identifies one local container action.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| container_id | [string](#string) |  |  |
| action | [ContainerAction](#composia-agent-v1-ContainerAction) |  |  |






<a name="composia-agent-v1-RunContainerActionResponse"></a>

### RunContainerActionResponse
RunContainerActionResponse acknowledges a local container action request.






<a name="composia-agent-v1-RusticCommand"></a>

### RusticCommand



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_dir | [string](#string) |  |  |
| service_name | [string](#string) |  | Only forget uses filters or repository-wide scope. |
| data_name | [string](#string) |  |  |
| repo_wide | [bool](#bool) |  |  |






<a name="composia-agent-v1-RusticRuntime"></a>

### RusticRuntime



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_name | [string](#string) |  |  |
| service_dir | [string](#string) |  |  |
| compose_service | [string](#string) |  |  |
| profile | [string](#string) |  |  |
| data_protect_dir | [string](#string) |  |  |
| node_id | [string](#string) |  |  |






<a name="composia-agent-v1-ServiceDirectory"></a>

### ServiceDirectory



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_dir | [string](#string) |  |  |






<a name="composia-agent-v1-ServiceImageState"></a>

### ServiceImageState
ServiceImageState describes one compose service image digest observation.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| compose_service | [string](#string) |  |  |
| image_ref | [string](#string) |  |  |
| local_digest | [string](#string) |  |  |
| remote_digest | [string](#string) |  |  |
| local_digest_observed | [bool](#bool) |  |  |
| remote_digest_observed | [bool](#bool) |  |  |
| check_status | [string](#string) |  |  |
| error_summary | [string](#string) |  |  |






<a name="composia-agent-v1-ServiceImageUpdateCheck"></a>

### ServiceImageUpdateCheck
ServiceImageUpdateCheck describes one configured image update check result.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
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






<a name="composia-agent-v1-ServiceManifestFile"></a>

### ServiceManifestFile
ServiceManifestFile describes one controller-managed runtime file.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| path | [string](#string) |  | path is relative to the service directory, after encrypted file rendering. |
| sha256 | [string](#string) |  | sha256 is the lowercase hexadecimal digest of the installed file contents. |
| mode | [uint32](#uint32) |  | mode contains bundle permission bits; extraction may tighten them through umask. |






<a name="composia-agent-v1-StopCommand"></a>

### StopCommand



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service_dir | [string](#string) |  |  |
| project | [string](#string) |  |  |
| caddy_reload_dir | [string](#string) |  |  |






<a name="composia-agent-v1-TerminalSize"></a>

### TerminalSize



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| rows | [uint32](#uint32) |  |  |
| cols | [uint32](#uint32) |  |  |






<a name="composia-agent-v1-UploadTaskLogsRequest"></a>

### UploadTaskLogsRequest
UploadTaskLogsRequest carries one ordered log chunk for a task.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| attempt_id | [string](#string) |  | attempt_id is the controller task ID receiving the log chunk. |
| seq | [uint64](#uint64) |  | seq is a monotonically increasing sequence number per task log stream. |
| sent_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | sent_at is the agent time when this log chunk was sent. |
| content | [string](#string) |  | content is the incremental log payload. |
| execution_id | [string](#string) |  |  |






<a name="composia-agent-v1-UploadTaskLogsResponse"></a>

### UploadTaskLogsResponse
UploadTaskLogsResponse acknowledges received task log chunks.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| attempt_id | [string](#string) |  | attempt_id is the controller task ID receiving the acknowledgement. |
| last_confirmed_seq | [uint64](#uint64) |  | last_confirmed_seq is the last sequence the controller accepted. |








<a name="composia-agent-v1-AgentTaskType"></a>

### AgentTaskType
AgentTaskType identifies one executable task kind.

| Name | Number | Description |
| ---- | ------ | ----------- |
| AGENT_TASK_TYPE_UNSPECIFIED | 0 |  |
| AGENT_TASK_TYPE_DEPLOY | 1 |  |
| AGENT_TASK_TYPE_STOP | 2 |  |
| AGENT_TASK_TYPE_RESTART | 3 |  |
| AGENT_TASK_TYPE_UPDATE | 4 |  |
| AGENT_TASK_TYPE_BACKUP | 5 |  |
| AGENT_TASK_TYPE_RESTORE | 6 |  |
| AGENT_TASK_TYPE_MIGRATE | 7 |  |
| AGENT_TASK_TYPE_CADDY_SYNC | 9 |  |
| AGENT_TASK_TYPE_CADDY_RELOAD | 10 |  |
| AGENT_TASK_TYPE_IMAGE_CHECK | 11 |  |
| AGENT_TASK_TYPE_PRUNE | 12 |  |
| AGENT_TASK_TYPE_RUSTIC_INIT | 13 |  |
| AGENT_TASK_TYPE_RUSTIC_FORGET | 14 |  |
| AGENT_TASK_TYPE_RUSTIC_PRUNE | 15 |  |
| AGENT_TASK_TYPE_DOCKER_START | 16 |  |
| AGENT_TASK_TYPE_DOCKER_STOP | 17 |  |
| AGENT_TASK_TYPE_DOCKER_RESTART | 18 |  |
| AGENT_TASK_TYPE_DOCKER_REMOVE_CONTAINER | 20 |  |
| AGENT_TASK_TYPE_DOCKER_REMOVE_NETWORK | 21 |  |
| AGENT_TASK_TYPE_DOCKER_REMOVE_VOLUME | 22 |  |
| AGENT_TASK_TYPE_DOCKER_REMOVE_IMAGE | 23 |  |



<a name="composia-agent-v1-ContainerAction"></a>

### ContainerAction
ContainerAction identifies a container lifecycle action.

| Name | Number | Description |
| ---- | ------ | ----------- |
| CONTAINER_ACTION_UNSPECIFIED | 0 | CONTAINER_ACTION_UNSPECIFIED is invalid and should not be used. |
| CONTAINER_ACTION_START | 1 | CONTAINER_ACTION_START starts the container. |
| CONTAINER_ACTION_STOP | 2 | CONTAINER_ACTION_STOP stops the container. |
| CONTAINER_ACTION_RESTART | 3 | CONTAINER_ACTION_RESTART restarts the container. |



<a name="composia-agent-v1-NodeError-Code"></a>

### NodeError.Code
Numeric values match Connect status codes.

| Name | Number | Description |
| ---- | ------ | ----------- |
| CODE_UNSPECIFIED | 0 |  |
| CODE_CANCELED | 1 |  |
| CODE_INVALID_ARGUMENT | 3 |  |
| CODE_DEADLINE_EXCEEDED | 4 |  |
| CODE_NOT_FOUND | 5 |  |
| CODE_PERMISSION_DENIED | 7 |  |
| CODE_RESOURCE_EXHAUSTED | 8 |  |
| CODE_FAILED_PRECONDITION | 9 |  |
| CODE_INTERNAL | 13 |  |
| CODE_UNAVAILABLE | 14 |  |



<a name="composia-agent-v1-PruneTarget"></a>

### PruneTarget


| Name | Number | Description |
| ---- | ------ | ----------- |
| PRUNE_TARGET_UNSPECIFIED | 0 |  |
| PRUNE_TARGET_ALL | 1 |  |
| PRUNE_TARGET_CONTAINERS | 2 |  |
| PRUNE_TARGET_NETWORKS | 3 |  |
| PRUNE_TARGET_IMAGES | 4 |  |
| PRUNE_TARGET_IMAGES_ALL | 5 |  |
| PRUNE_TARGET_VOLUMES | 6 |  |
| PRUNE_TARGET_BUILDER | 7 |  |
| PRUNE_TARGET_SYSTEM | 8 |  |
| PRUNE_TARGET_SYSTEM_ALL | 9 |  |
| PRUNE_TARGET_SYSTEM_ALL_VOLUMES | 10 |  |



<a name="composia-agent-v1-RestoreAction"></a>

### RestoreAction


| Name | Number | Description |
| ---- | ------ | ----------- |
| RESTORE_ACTION_UNSPECIFIED | 0 |  |
| RESTORE_ACTION_APPLY | 1 |  |
| RESTORE_ACTION_CONFIRM | 2 |  |
| RESTORE_ACTION_ROLLBACK | 3 |  |
| RESTORE_ACTION_IMPORT | 4 |  |
| RESTORE_ACTION_MIGRATION | 5 |  |



<a name="composia-agent-v1-RestoreMode"></a>

### RestoreMode


| Name | Number | Description |
| ---- | ------ | ----------- |
| RESTORE_MODE_UNSPECIFIED | 0 |  |
| RESTORE_MODE_BACKUP_CONFIG | 1 |  |
| RESTORE_MODE_DATA_ONLY | 2 |  |







<a name="composia-agent-v1-AgentExecutionService"></a>

### AgentExecutionService
AgentExecutionService lets an agent pull work assigned to its node.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| PullNextExecution | [PullNextExecutionRequest](#composia-agent-v1-PullNextExecutionRequest) | [PullNextExecutionResponse](#composia-agent-v1-PullNextExecutionResponse) | PullNextExecution returns the next available task for the requesting node. |
| AcknowledgeExecution | [AcknowledgeExecutionRequest](#composia-agent-v1-AcknowledgeExecutionRequest) | [AcknowledgeExecutionResponse](#composia-agent-v1-AcknowledgeExecutionResponse) | AcknowledgeExecution confirms that the agent durably accepted an offered task. |
| RenewExecutionLease | [RenewExecutionLeaseRequest](#composia-agent-v1-RenewExecutionLeaseRequest) | [RenewExecutionLeaseResponse](#composia-agent-v1-RenewExecutionLeaseResponse) | RenewExecutionLease extends an accepted task execution lease. |


<a name="composia-agent-v1-AgentReportService"></a>

### AgentReportService
AgentReportService carries agent-to-controller runtime and task reports.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| Heartbeat | [HeartbeatRequest](#composia-agent-v1-HeartbeatRequest) | [HeartbeatResponse](#composia-agent-v1-HeartbeatResponse) | Heartbeat reports that an agent is alive and includes runtime metadata. |
| ReportExecution | [ReportExecutionRequest](#composia-agent-v1-ReportExecutionRequest) | [ReportExecutionResponse](#composia-agent-v1-ReportExecutionResponse) | ReportExecution reports the latest state for one task. |
| ReportStep | [ReportStepRequest](#composia-agent-v1-ReportStepRequest) | [ReportStepResponse](#composia-agent-v1-ReportStepResponse) | ReportStep reports the latest state for one task step. |
| UploadTaskLogs | [UploadTaskLogsRequest](#composia-agent-v1-UploadTaskLogsRequest) stream | [UploadTaskLogsResponse](#composia-agent-v1-UploadTaskLogsResponse) stream | UploadTaskLogs streams log chunks from the agent to the controller. |
| ReportBackupResult | [ReportBackupResultRequest](#composia-agent-v1-ReportBackupResultRequest) | [ReportBackupResultResponse](#composia-agent-v1-ReportBackupResultResponse) | ReportBackupResult reports the result of one backup operation. |
| ReportServiceInstanceStatus | [ReportServiceInstanceStatusRequest](#composia-agent-v1-ReportServiceInstanceStatusRequest) | [ReportServiceInstanceStatusResponse](#composia-agent-v1-ReportServiceInstanceStatusResponse) | ReportServiceInstanceStatus reports the current status of one service instance. |
| ReportServiceConsistencyCheck | [ReportServiceConsistencyCheckRequest](#composia-agent-v1-ReportServiceConsistencyCheckRequest) | [ReportServiceConsistencyCheckResponse](#composia-agent-v1-ReportServiceConsistencyCheckResponse) | ReportServiceConsistencyCheck records the latest independent configuration check. |
| ReportServiceImageStates | [ReportServiceImageStatesRequest](#composia-agent-v1-ReportServiceImageStatesRequest) | [ReportServiceImageStatesResponse](#composia-agent-v1-ReportServiceImageStatesResponse) | ReportServiceImageStates reports image digest observations for one service instance. |
| ReportServiceImageUpdateChecks | [ReportServiceImageUpdateChecksRequest](#composia-agent-v1-ReportServiceImageUpdateChecksRequest) | [ReportServiceImageUpdateChecksResponse](#composia-agent-v1-ReportServiceImageUpdateChecksResponse) | ReportServiceImageUpdateChecks reports candidate image updates for one service instance. |
| ReportDockerStats | [ReportDockerStatsRequest](#composia-agent-v1-ReportDockerStatsRequest) | [ReportDockerStatsResponse](#composia-agent-v1-ReportDockerStatsResponse) | ReportDockerStats reports the latest Docker stats snapshot for one node. |


<a name="composia-agent-v1-BundleService"></a>

### BundleService
BundleService provides deployment bundles and task-authorized configuration reads.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| GetServiceBundle | [GetServiceBundleRequest](#composia-agent-v1-GetServiceBundleRequest) | [GetServiceBundleResponse](#composia-agent-v1-GetServiceBundleResponse) stream | GetServiceBundle streams binary bundle chunks for Deploy and Update only. |
| GetServiceManifest | [GetServiceManifestRequest](#composia-agent-v1-GetServiceManifestRequest) | [GetServiceManifestResponse](#composia-agent-v1-GetServiceManifestResponse) | GetServiceManifest describes persistent service files without downloading or installing them. |
| GetServiceTaskRuntime | [GetServiceTaskRuntimeRequest](#composia-agent-v1-GetServiceTaskRuntimeRequest) | [GetServiceTaskRuntimeResponse](#composia-agent-v1-GetServiceTaskRuntimeResponse) | GetServiceTaskRuntime returns ephemeral backup or restore parameters without installing files. |


<a name="composia-agent-v1-NodeLinkService"></a>

### NodeLinkService
NodeLinkService carries ephemeral reverse RPCs, never durable operations.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| OpenLink | [OpenLinkRequest](#composia-agent-v1-OpenLinkRequest) stream | [OpenLinkResponse](#composia-agent-v1-OpenLinkResponse) stream | OpenLink announces each request once, after a full-duplex handshake. |
| OpenSession | [OpenSessionRequest](#composia-agent-v1-OpenSessionRequest) stream | [OpenSessionResponse](#composia-agent-v1-OpenSessionResponse) stream | OpenSession isolates one reverse call&#39;s flow control and lifetime. |
| PollLink | [PollLinkRequest](#composia-agent-v1-PollLinkRequest) | [PollLinkResponse](#composia-agent-v1-PollLinkResponse) | PollLink and ReplyLink carry unary calls when bidirectional streaming is unavailable. |
| ReplyLink | [ReplyLinkRequest](#composia-agent-v1-ReplyLinkRequest) | [ReplyLinkResponse](#composia-agent-v1-ReplyLinkResponse) |  |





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

