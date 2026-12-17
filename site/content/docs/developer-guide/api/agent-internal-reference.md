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
    - [ContainerInfo](#composia-agent-v1-ContainerInfo)
    - [ContainerInfo.LabelsEntry](#composia-agent-v1-ContainerInfo-LabelsEntry)
    - [DockerQueryRunContainerExecRequest](#composia-agent-v1-DockerQueryRunContainerExecRequest)
    - [DockerQueryRunContainerExecResponse](#composia-agent-v1-DockerQueryRunContainerExecResponse)
    - [DockerQueryTask](#composia-agent-v1-DockerQueryTask)
    - [DockerStats](#composia-agent-v1-DockerStats)
    - [ExecutionOffer](#composia-agent-v1-ExecutionOffer)
    - [GetContainerLogsRequest](#composia-agent-v1-GetContainerLogsRequest)
    - [GetContainerLogsResponse](#composia-agent-v1-GetContainerLogsResponse)
    - [GetServiceBundleRequest](#composia-agent-v1-GetServiceBundleRequest)
    - [GetServiceBundleResponse](#composia-agent-v1-GetServiceBundleResponse)
    - [GetServiceManifestRequest](#composia-agent-v1-GetServiceManifestRequest)
    - [GetServiceManifestResponse](#composia-agent-v1-GetServiceManifestResponse)
    - [GetServiceTaskRuntimeRequest](#composia-agent-v1-GetServiceTaskRuntimeRequest)
    - [GetServiceTaskRuntimeResponse](#composia-agent-v1-GetServiceTaskRuntimeResponse)
    - [HeartbeatRequest](#composia-agent-v1-HeartbeatRequest)
    - [HeartbeatResponse](#composia-agent-v1-HeartbeatResponse)
    - [ImageInfo](#composia-agent-v1-ImageInfo)
    - [InspectContainerRequest](#composia-agent-v1-InspectContainerRequest)
    - [InspectContainerResponse](#composia-agent-v1-InspectContainerResponse)
    - [InspectImageRequest](#composia-agent-v1-InspectImageRequest)
    - [InspectImageResponse](#composia-agent-v1-InspectImageResponse)
    - [InspectNetworkRequest](#composia-agent-v1-InspectNetworkRequest)
    - [InspectNetworkResponse](#composia-agent-v1-InspectNetworkResponse)
    - [InspectVolumeRequest](#composia-agent-v1-InspectVolumeRequest)
    - [InspectVolumeResponse](#composia-agent-v1-InspectVolumeResponse)
    - [ListContainersRequest](#composia-agent-v1-ListContainersRequest)
    - [ListContainersResponse](#composia-agent-v1-ListContainersResponse)
    - [ListImagesRequest](#composia-agent-v1-ListImagesRequest)
    - [ListImagesResponse](#composia-agent-v1-ListImagesResponse)
    - [ListNetworksRequest](#composia-agent-v1-ListNetworksRequest)
    - [ListNetworksResponse](#composia-agent-v1-ListNetworksResponse)
    - [ListVolumesRequest](#composia-agent-v1-ListVolumesRequest)
    - [ListVolumesResponse](#composia-agent-v1-ListVolumesResponse)
    - [MigrationEvidence](#composia-agent-v1-MigrationEvidence)
    - [MigrationEvidence.VolumeBytesEntry](#composia-agent-v1-MigrationEvidence-VolumeBytesEntry)
    - [NetworkInfo](#composia-agent-v1-NetworkInfo)
    - [NetworkInfo.LabelsEntry](#composia-agent-v1-NetworkInfo-LabelsEntry)
    - [NodeRuntimeSummary](#composia-agent-v1-NodeRuntimeSummary)
    - [OpenContainerLogTunnelRequest](#composia-agent-v1-OpenContainerLogTunnelRequest)
    - [OpenContainerLogTunnelResponse](#composia-agent-v1-OpenContainerLogTunnelResponse)
    - [OpenExecTunnelRequest](#composia-agent-v1-OpenExecTunnelRequest)
    - [OpenExecTunnelResponse](#composia-agent-v1-OpenExecTunnelResponse)
    - [PullNextDockerQueryRequest](#composia-agent-v1-PullNextDockerQueryRequest)
    - [PullNextDockerQueryResponse](#composia-agent-v1-PullNextDockerQueryResponse)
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
    - [ReportBackupResultRequest](#composia-agent-v1-ReportBackupResultRequest)
    - [ReportBackupResultResponse](#composia-agent-v1-ReportBackupResultResponse)
    - [ReportDockerQueryResultRequest](#composia-agent-v1-ReportDockerQueryResultRequest)
    - [ReportDockerQueryResultResponse](#composia-agent-v1-ReportDockerQueryResultResponse)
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
    - [RestoreProgress](#composia-agent-v1-RestoreProgress)
    - [RestoreProgress.RollbackRefsEntry](#composia-agent-v1-RestoreProgress-RollbackRefsEntry)
    - [RestoreProgress.TargetsEntry](#composia-agent-v1-RestoreProgress-TargetsEntry)
    - [RunContainerActionRequest](#composia-agent-v1-RunContainerActionRequest)
    - [RunContainerActionResponse](#composia-agent-v1-RunContainerActionResponse)
    - [ServiceConsistencyCheck](#composia-agent-v1-ServiceConsistencyCheck)
    - [ServiceConsistencyOutcome](#composia-agent-v1-ServiceConsistencyOutcome)
    - [ServiceImageState](#composia-agent-v1-ServiceImageState)
    - [ServiceImageUpdateCheck](#composia-agent-v1-ServiceImageUpdateCheck)
    - [ServiceManifestFile](#composia-agent-v1-ServiceManifestFile)
    - [UploadTaskLogsRequest](#composia-agent-v1-UploadTaskLogsRequest)
    - [UploadTaskLogsResponse](#composia-agent-v1-UploadTaskLogsResponse)
    - [VolumeInfo](#composia-agent-v1-VolumeInfo)
    - [VolumeInfo.LabelsEntry](#composia-agent-v1-VolumeInfo-LabelsEntry)

    - [AgentTaskStatus](#composia-agent-v1-AgentTaskStatus)
    - [AgentTaskStepName](#composia-agent-v1-AgentTaskStepName)
    - [AgentTaskType](#composia-agent-v1-AgentTaskType)
    - [ContainerAction](#composia-agent-v1-ContainerAction)
    - [DockerQueryErrorCode](#composia-agent-v1-DockerQueryErrorCode)

    - [AgentExecutionService](#composia-agent-v1-AgentExecutionService)
    - [AgentReportService](#composia-agent-v1-AgentReportService)
    - [BundleService](#composia-agent-v1-BundleService)
    - [DockerService](#composia-agent-v1-DockerService)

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






<a name="composia-agent-v1-ContainerInfo"></a>

### ContainerInfo
ContainerInfo describes one container for list views.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| id | [string](#string) |  |  |
| name | [string](#string) |  | name is the runtime container name. |
| image | [string](#string) |  |  |
| state | [string](#string) |  | state is the low-level Docker state value. |
| status | [string](#string) |  | status is the Docker status string intended for display. |
| created | [string](#string) |  | created is the container creation timestamp string. |
| labels | [ContainerInfo.LabelsEntry](#composia-agent-v1-ContainerInfo-LabelsEntry) | repeated | labels is the container label map. |
| ports | [string](#string) | repeated | ports contains display-formatted published port mappings. |
| networks | [string](#string) | repeated | networks lists connected Docker network names. |
| image_id | [string](#string) |  | image_id is the resolved image ID. |






<a name="composia-agent-v1-ContainerInfo-LabelsEntry"></a>

### ContainerInfo.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="composia-agent-v1-DockerQueryRunContainerExecRequest"></a>

### DockerQueryRunContainerExecRequest
DockerQueryRunContainerExecRequest runs a non-interactive command in one local container.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| container_id | [string](#string) |  |  |
| command | [string](#string) | repeated |  |
| stdin | [bytes](#bytes) |  |  |
| timeout_seconds | [uint32](#uint32) |  |  |
| max_output_bytes | [uint64](#uint64) |  |  |






<a name="composia-agent-v1-DockerQueryRunContainerExecResponse"></a>

### DockerQueryRunContainerExecResponse
DockerQueryRunContainerExecResponse returns the collected exec result.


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






<a name="composia-agent-v1-DockerQueryTask"></a>

### DockerQueryTask
DockerQueryTask describes one synchronous Docker query assigned to an agent.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| query_id | [string](#string) |  | query_id is the controller-generated query ID. |
| node_id | [string](#string) |  | node_id is the target node ID for the query. |
| list_containers | [ListContainersRequest](#composia-agent-v1-ListContainersRequest) |  |  |
| inspect_container | [InspectContainerRequest](#composia-agent-v1-InspectContainerRequest) |  |  |
| list_networks | [ListNetworksRequest](#composia-agent-v1-ListNetworksRequest) |  |  |
| inspect_network | [InspectNetworkRequest](#composia-agent-v1-InspectNetworkRequest) |  |  |
| list_volumes | [ListVolumesRequest](#composia-agent-v1-ListVolumesRequest) |  |  |
| inspect_volume | [InspectVolumeRequest](#composia-agent-v1-InspectVolumeRequest) |  |  |
| list_images | [ListImagesRequest](#composia-agent-v1-ListImagesRequest) |  |  |
| inspect_image | [InspectImageRequest](#composia-agent-v1-InspectImageRequest) |  |  |
| container_logs | [GetContainerLogsRequest](#composia-agent-v1-GetContainerLogsRequest) |  |  |
| run_container_exec | [DockerQueryRunContainerExecRequest](#composia-agent-v1-DockerQueryRunContainerExecRequest) |  |  |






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
| service_dir | [string](#string) |  | service_dir is the task service directory path within the bundle. |
| data_names | [string](#string) | repeated | data_names lists selected data entries for backup-like tasks. |
| params_json | [string](#string) |  | params_json stores task-type-specific JSON parameters. |
| execution_id | [string](#string) |  | execution_id identifies this specific delivery and rejects stale reports. |
| lease_expires_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | lease_expires_at is the controller deadline for acknowledging or renewing this execution. |
| operation_id | [string](#string) |  |  |
| round | [uint32](#uint32) |  |  |
| parent_attempt_id | [string](#string) |  |  |
| parent_step | [AgentTaskStepName](#composia-agent-v1-AgentTaskStepName) |  |  |






<a name="composia-agent-v1-GetContainerLogsRequest"></a>

### GetContainerLogsRequest
GetContainerLogsRequest fetches logs for one local container.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| container_id | [string](#string) |  | container_id is the runtime container ID. |
| tail | [string](#string) |  | tail is forwarded to the Docker log tail option. |
| timestamps | [bool](#bool) |  | timestamps includes Docker timestamps in the returned log output. |






<a name="composia-agent-v1-GetContainerLogsResponse"></a>

### GetContainerLogsResponse
GetContainerLogsResponse returns one streamed log chunk.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| content | [string](#string) |  |  |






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
| config_json | [string](#string) |  | config_json contains the existing backup or restore runtime contract, for in-memory use only. |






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






<a name="composia-agent-v1-ImageInfo"></a>

### ImageInfo
ImageInfo describes one Docker image for list views.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| id | [string](#string) |  |  |
| repo_tags | [string](#string) | repeated | repo_tags lists named tags referencing the image. |
| size | [int64](#int64) |  | size is the image size in bytes. |
| virtual_size | [int64](#int64) |  | virtual_size is the virtual image size in bytes. |
| created | [string](#string) |  | created is the image creation timestamp string. |
| repo_digests | [string](#string) | repeated | repo_digests lists immutable digest references for the image. |
| architecture | [string](#string) |  | architecture is the image CPU architecture string. |
| os | [string](#string) |  | os is the image operating system string. |
| author | [string](#string) |  | author is the image author metadata, when present. |
| containers_count | [uint32](#uint32) |  | containers_count is the number of containers using the image. |
| is_dangling | [bool](#bool) |  | is_dangling reports whether the image is dangling. |






<a name="composia-agent-v1-InspectContainerRequest"></a>

### InspectContainerRequest
InspectContainerRequest identifies one local container.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| container_id | [string](#string) |  | container_id is the runtime container ID. |






<a name="composia-agent-v1-InspectContainerResponse"></a>

### InspectContainerResponse
InspectContainerResponse returns raw Docker inspect JSON.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| raw_json | [string](#string) |  |  |






<a name="composia-agent-v1-InspectImageRequest"></a>

### InspectImageRequest
InspectImageRequest identifies one local image.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| image_id | [string](#string) |  | image_id is the runtime image ID. |






<a name="composia-agent-v1-InspectImageResponse"></a>

### InspectImageResponse
InspectImageResponse returns raw Docker inspect JSON.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| raw_json | [string](#string) |  |  |






<a name="composia-agent-v1-InspectNetworkRequest"></a>

### InspectNetworkRequest
InspectNetworkRequest identifies one local network.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| network_id | [string](#string) |  | network_id is the runtime network ID. |






<a name="composia-agent-v1-InspectNetworkResponse"></a>

### InspectNetworkResponse
InspectNetworkResponse returns raw Docker inspect JSON.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| raw_json | [string](#string) |  |  |






<a name="composia-agent-v1-InspectVolumeRequest"></a>

### InspectVolumeRequest
InspectVolumeRequest identifies one local volume.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| volume_name | [string](#string) |  | volume_name is the runtime volume name. |






<a name="composia-agent-v1-InspectVolumeResponse"></a>

### InspectVolumeResponse
InspectVolumeResponse returns raw Docker inspect JSON.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| raw_json | [string](#string) |  |  |






<a name="composia-agent-v1-ListContainersRequest"></a>

### ListContainersRequest
ListContainersRequest requests all local Docker containers.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| page_size | [uint32](#uint32) |  | page_size is the requested page size. |
| page | [uint32](#uint32) |  | page is the 1-based page number. |
| search | [string](#string) |  | search is a case-insensitive substring match across key fields. |
| sort_by | [string](#string) |  | sort_by identifies the field used to sort results. |
| sort_desc | [bool](#bool) |  | sort_desc reverses the sort order when true. |






<a name="composia-agent-v1-ListContainersResponse"></a>

### ListContainersResponse
ListContainersResponse returns local container summaries.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| containers | [ContainerInfo](#composia-agent-v1-ContainerInfo) | repeated |  |
| total_count | [uint32](#uint32) |  |  |






<a name="composia-agent-v1-ListImagesRequest"></a>

### ListImagesRequest
ListImagesRequest requests all local Docker images.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| page_size | [uint32](#uint32) |  | page_size is the requested page size. |
| page | [uint32](#uint32) |  | page is the 1-based page number. |
| search | [string](#string) |  | search is a case-insensitive substring match across key fields. |
| sort_by | [string](#string) |  | sort_by identifies the field used to sort results. |
| sort_desc | [bool](#bool) |  | sort_desc reverses the sort order when true. |






<a name="composia-agent-v1-ListImagesResponse"></a>

### ListImagesResponse
ListImagesResponse returns local image summaries.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| images | [ImageInfo](#composia-agent-v1-ImageInfo) | repeated |  |
| total_count | [uint32](#uint32) |  |  |






<a name="composia-agent-v1-ListNetworksRequest"></a>

### ListNetworksRequest
ListNetworksRequest requests all local Docker networks.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| page_size | [uint32](#uint32) |  | page_size is the requested page size. |
| page | [uint32](#uint32) |  | page is the 1-based page number. |
| search | [string](#string) |  | search is a case-insensitive substring match across key fields. |
| sort_by | [string](#string) |  | sort_by identifies the field used to sort results. |
| sort_desc | [bool](#bool) |  | sort_desc reverses the sort order when true. |






<a name="composia-agent-v1-ListNetworksResponse"></a>

### ListNetworksResponse
ListNetworksResponse returns local network summaries.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| networks | [NetworkInfo](#composia-agent-v1-NetworkInfo) | repeated |  |
| total_count | [uint32](#uint32) |  |  |






<a name="composia-agent-v1-ListVolumesRequest"></a>

### ListVolumesRequest
ListVolumesRequest requests all local Docker volumes.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| page_size | [uint32](#uint32) |  | page_size is the requested page size. |
| page | [uint32](#uint32) |  | page is the 1-based page number. |
| search | [string](#string) |  | search is a case-insensitive substring match across key fields. |
| sort_by | [string](#string) |  | sort_by identifies the field used to sort results. |
| sort_desc | [bool](#bool) |  | sort_desc reverses the sort order when true. |
| include_sizes | [bool](#bool) |  | include_sizes requests Docker&#39;s potentially expensive volume size calculation. |






<a name="composia-agent-v1-ListVolumesResponse"></a>

### ListVolumesResponse
ListVolumesResponse returns local volume summaries.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| volumes | [VolumeInfo](#composia-agent-v1-VolumeInfo) | repeated |  |
| total_count | [uint32](#uint32) |  |  |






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






<a name="composia-agent-v1-NetworkInfo"></a>

### NetworkInfo
NetworkInfo describes one Docker network for list views.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| id | [string](#string) |  |  |
| name | [string](#string) |  | name is the runtime network name. |
| driver | [string](#string) |  | driver is the Docker network driver name. |
| scope | [string](#string) |  | scope is the Docker network scope. |
| internal | [bool](#bool) |  | internal reports whether the network is internal-only. |
| attachable | [bool](#bool) |  | attachable reports whether standalone containers may attach to the network. |
| created | [string](#string) |  | created is the network creation timestamp string. |
| labels | [NetworkInfo.LabelsEntry](#composia-agent-v1-NetworkInfo-LabelsEntry) | repeated | labels is the network label map. |
| subnet | [string](#string) |  | subnet is the primary IPv4 subnet, when available. |
| gateway | [string](#string) |  | gateway is the primary IPv4 gateway, when available. |
| containers_count | [uint32](#uint32) |  | containers_count is the number of connected containers. |
| ipv6_enabled | [bool](#bool) |  | ipv6_enabled reports whether IPv6 is enabled for the network. |






<a name="composia-agent-v1-NetworkInfo-LabelsEntry"></a>

### NetworkInfo.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="composia-agent-v1-NodeRuntimeSummary"></a>

### NodeRuntimeSummary
NodeRuntimeSummary reports basic runtime capacity for a node.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| docker_server_version | [string](#string) |  | docker_server_version is the local Docker Engine version string. |
| disk_total_bytes | [uint64](#uint64) |  | disk_total_bytes is the total disk capacity visible to the agent. |
| disk_free_bytes | [uint64](#uint64) |  | disk_free_bytes is the currently free disk capacity visible to the agent. |






<a name="composia-agent-v1-OpenContainerLogTunnelRequest"></a>

### OpenContainerLogTunnelRequest
OpenContainerLogTunnelRequest carries one container log tunnel frame to the controller.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| session_id | [string](#string) |  | session_id identifies the container log session. |
| kind | [string](#string) |  | kind identifies the frame type carried in this message. |
| content | [string](#string) |  | content carries one log chunk for chunk frames. |
| error_message | [string](#string) |  | error_message contains the frame-level failure summary, when present. |
| error_code | [string](#string) |  | error_code carries a Connect-style lowercase code string such as not_found. |






<a name="composia-agent-v1-OpenContainerLogTunnelResponse"></a>

### OpenContainerLogTunnelResponse
OpenContainerLogTunnelResponse carries one container log tunnel frame to the agent.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| session_id | [string](#string) |  | session_id identifies the container log session. |
| kind | [string](#string) |  | kind identifies the frame type carried in this message. |
| container_id | [string](#string) |  | container_id identifies the target container for the log session. |
| tail | [string](#string) |  | tail is forwarded to the Docker log tail option for the session. |
| timestamps | [bool](#bool) |  | timestamps includes Docker timestamps in streamed log chunks. |






<a name="composia-agent-v1-OpenExecTunnelRequest"></a>

### OpenExecTunnelRequest
OpenExecTunnelRequest carries one frame for an interactive exec session.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| session_id | [string](#string) |  | session_id identifies the interactive exec session. |
| kind | [string](#string) |  | kind identifies the frame type carried in this message. |
| payload | [bytes](#bytes) |  | payload holds raw terminal or control bytes for the frame. |
| rows | [uint32](#uint32) |  | rows is the terminal row count carried by resize frames. |
| cols | [uint32](#uint32) |  | cols is the terminal column count carried by resize frames. |
| node_id | [string](#string) |  | node_id identifies the node that should execute the command. |
| container_id | [string](#string) |  | container_id identifies the target container for the exec session. |
| command | [string](#string) | repeated | command stores the exec command and arguments. |






<a name="composia-agent-v1-OpenExecTunnelResponse"></a>

### OpenExecTunnelResponse
OpenExecTunnelResponse carries one frame back to the controller side.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| session_id | [string](#string) |  | session_id identifies the interactive exec session. |
| kind | [string](#string) |  | kind identifies the frame type carried in this message. |
| payload | [bytes](#bytes) |  | payload holds raw terminal or control bytes for the frame. |
| rows | [uint32](#uint32) |  | rows is the terminal row count carried by resize frames. |
| cols | [uint32](#uint32) |  | cols is the terminal column count carried by resize frames. |
| error | [string](#string) |  | error contains the frame-level error message, when present. |
| container_id | [string](#string) |  | container_id identifies the target container for the exec session. |
| command | [string](#string) | repeated | command stores the exec command and arguments. |






<a name="composia-agent-v1-PullNextDockerQueryRequest"></a>

### PullNextDockerQueryRequest
PullNextDockerQueryRequest identifies the node that is requesting a Docker query.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |






<a name="composia-agent-v1-PullNextDockerQueryResponse"></a>

### PullNextDockerQueryResponse
PullNextDockerQueryResponse indicates whether a Docker query was assigned.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| has_query | [bool](#bool) |  | has_query is false when there is currently no Docker query to run. |
| query | [DockerQueryTask](#composia-agent-v1-DockerQueryTask) |  | query is populated only when has_query is true. |






<a name="composia-agent-v1-PullNextExecutionRequest"></a>

### PullNextExecutionRequest
PullNextExecutionRequest identifies the node that is requesting work.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node_id | [string](#string) |  | node_id is the stable node identifier. |
| execution_protocol | [uint32](#uint32) |  | execution_protocol must be 5; legacy agents cannot claim new tasks. |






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






<a name="composia-agent-v1-ReportDockerQueryResultRequest"></a>

### ReportDockerQueryResultRequest
ReportDockerQueryResultRequest reports the result of one direct Docker query.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| query_id | [string](#string) |  | query_id is the controller-generated query ID. |
| node_id | [string](#string) |  | node_id is the stable node identifier that executed the query. |
| list_containers | [ListContainersResponse](#composia-agent-v1-ListContainersResponse) |  |  |
| inspect_container | [InspectContainerResponse](#composia-agent-v1-InspectContainerResponse) |  |  |
| list_networks | [ListNetworksResponse](#composia-agent-v1-ListNetworksResponse) |  |  |
| inspect_network | [InspectNetworkResponse](#composia-agent-v1-InspectNetworkResponse) |  |  |
| list_volumes | [ListVolumesResponse](#composia-agent-v1-ListVolumesResponse) |  |  |
| inspect_volume | [InspectVolumeResponse](#composia-agent-v1-InspectVolumeResponse) |  |  |
| list_images | [ListImagesResponse](#composia-agent-v1-ListImagesResponse) |  |  |
| inspect_image | [InspectImageResponse](#composia-agent-v1-InspectImageResponse) |  |  |
| container_logs | [GetContainerLogsResponse](#composia-agent-v1-GetContainerLogsResponse) |  |  |
| run_container_exec | [DockerQueryRunContainerExecResponse](#composia-agent-v1-DockerQueryRunContainerExecResponse) |  |  |
| error_message | [string](#string) |  | error_message contains the human-readable failure summary when the query fails. |
| error_code | [DockerQueryErrorCode](#composia-agent-v1-DockerQueryErrorCode) |  | error_code carries the normalized failure code when the query fails. |






<a name="composia-agent-v1-ReportDockerQueryResultResponse"></a>

### ReportDockerQueryResultResponse
ReportDockerQueryResultResponse acknowledges a Docker query result.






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
| status | [AgentTaskStatus](#composia-agent-v1-AgentTaskStatus) |  | status is the latest task status observed by the agent. |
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
| step_name | [AgentTaskStepName](#composia-agent-v1-AgentTaskStepName) |  | step_name identifies the step being updated. |
| status | [AgentTaskStatus](#composia-agent-v1-AgentTaskStatus) |  | status is the latest step status observed by the agent. |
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






<a name="composia-agent-v1-ServiceConsistencyCheck"></a>

### ServiceConsistencyCheck
ServiceConsistencyCheck is the most recent check, not a live-state guarantee.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| files | [ServiceConsistencyOutcome](#composia-agent-v1-ServiceConsistencyOutcome) |  |  |
| compose | [ServiceConsistencyOutcome](#composia-agent-v1-ServiceConsistencyOutcome) |  |  |
| checked_at | [string](#string) |  |  |
| repo_revision | [string](#string) |  |  |
| attempt_id | [string](#string) |  |  |






<a name="composia-agent-v1-ServiceConsistencyOutcome"></a>

### ServiceConsistencyOutcome
ServiceConsistencyOutcome is independent of runtime and image availability.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| status | [string](#string) |  | status is unknown, consistent, drifted, error, or not_applicable. |
| reasons | [string](#string) | repeated |  |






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






<a name="composia-agent-v1-VolumeInfo"></a>

### VolumeInfo
VolumeInfo describes one Docker volume for list views.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  | name is the runtime volume name. |
| driver | [string](#string) |  | driver is the Docker volume driver name. |
| mountpoint | [string](#string) |  | mountpoint is the volume mount path on the node. |
| scope | [string](#string) |  | scope is the Docker volume scope. |
| created | [string](#string) |  | created is the volume creation timestamp string. |
| labels | [VolumeInfo.LabelsEntry](#composia-agent-v1-VolumeInfo-LabelsEntry) | repeated | labels is the volume label map. |
| size_bytes | [int64](#int64) |  | size_bytes is the reported volume size in bytes. |
| containers_count | [uint32](#uint32) |  | containers_count is the number of attached containers. |
| in_use | [bool](#bool) |  | in_use reports whether any container currently uses the volume. |
| size_known | [bool](#bool) |  | size_known reports whether Docker returned a nonnegative size for this volume. |
| usage_known | [bool](#bool) |  | usage_known reports whether Docker returned the container list used to count mounts. |






<a name="composia-agent-v1-VolumeInfo-LabelsEntry"></a>

### VolumeInfo.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |








<a name="composia-agent-v1-AgentTaskStatus"></a>

### AgentTaskStatus
AgentTaskStatus identifies a task lifecycle status reported by an agent.

| Name | Number | Description |
| ---- | ------ | ----------- |
| AGENT_TASK_STATUS_UNSPECIFIED | 0 |  |
| AGENT_TASK_STATUS_PENDING | 1 |  |
| AGENT_TASK_STATUS_RUNNING | 2 |  |
| AGENT_TASK_STATUS_AWAITING_CONFIRMATION | 3 |  |
| AGENT_TASK_STATUS_SUCCEEDED | 4 |  |
| AGENT_TASK_STATUS_FAILED | 5 |  |
| AGENT_TASK_STATUS_CANCELLED | 6 |  |



<a name="composia-agent-v1-AgentTaskStepName"></a>

### AgentTaskStepName
AgentTaskStepName identifies a task step reported by an agent.

| Name | Number | Description |
| ---- | ------ | ----------- |
| AGENT_TASK_STEP_NAME_UNSPECIFIED | 0 |  |
| AGENT_TASK_STEP_NAME_RENDER | 1 |  |
| AGENT_TASK_STEP_NAME_PULL | 2 |  |
| AGENT_TASK_STEP_NAME_BACKUP | 3 |  |
| AGENT_TASK_STEP_NAME_COMPOSE_DOWN | 4 |  |
| AGENT_TASK_STEP_NAME_COMPOSE_UP | 5 |  |
| AGENT_TASK_STEP_NAME_TRANSFER | 6 |  |
| AGENT_TASK_STEP_NAME_RESTORE | 7 |  |
| AGENT_TASK_STEP_NAME_DNS_UPDATE | 8 |  |
| AGENT_TASK_STEP_NAME_CADDY_SYNC | 9 |  |
| AGENT_TASK_STEP_NAME_CADDY_RELOAD | 10 |  |
| AGENT_TASK_STEP_NAME_IMAGE_CHECK | 11 |  |
| AGENT_TASK_STEP_NAME_INIT | 12 |  |
| AGENT_TASK_STEP_NAME_PRUNE | 13 |  |
| AGENT_TASK_STEP_NAME_AWAITING_CONFIRMATION | 14 |  |
| AGENT_TASK_STEP_NAME_PERSIST_REPO | 15 |  |
| AGENT_TASK_STEP_NAME_FINALIZE | 16 |  |
| AGENT_TASK_STEP_NAME_DOCKER_START | 17 |  |
| AGENT_TASK_STEP_NAME_DOCKER_STOP | 18 |  |
| AGENT_TASK_STEP_NAME_DOCKER_RESTART | 19 |  |
| AGENT_TASK_STEP_NAME_DOCKER_REMOVE | 20 |  |
| AGENT_TASK_STEP_NAME_CLOUDFLARE_TUNNEL_SYNC | 21 |  |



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
| AGENT_TASK_TYPE_DNS_UPDATE | 8 |  |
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
| AGENT_TASK_TYPE_CLOUDFLARE_TUNNEL_SYNC | 24 |  |



<a name="composia-agent-v1-ContainerAction"></a>

### ContainerAction
ContainerAction identifies a container lifecycle action.

| Name | Number | Description |
| ---- | ------ | ----------- |
| CONTAINER_ACTION_UNSPECIFIED | 0 | CONTAINER_ACTION_UNSPECIFIED is invalid and should not be used. |
| CONTAINER_ACTION_START | 1 | CONTAINER_ACTION_START starts the container. |
| CONTAINER_ACTION_STOP | 2 | CONTAINER_ACTION_STOP stops the container. |
| CONTAINER_ACTION_RESTART | 3 | CONTAINER_ACTION_RESTART restarts the container. |



<a name="composia-agent-v1-DockerQueryErrorCode"></a>

### DockerQueryErrorCode
DockerQueryErrorCode identifies the normalized error code for a Docker query.

| Name | Number | Description |
| ---- | ------ | ----------- |
| DOCKER_QUERY_ERROR_CODE_UNSPECIFIED | 0 |  |
| DOCKER_QUERY_ERROR_CODE_INVALID_ARGUMENT | 1 |  |
| DOCKER_QUERY_ERROR_CODE_NOT_FOUND | 2 |  |
| DOCKER_QUERY_ERROR_CODE_FAILED_PRECONDITION | 3 |  |
| DOCKER_QUERY_ERROR_CODE_PERMISSION_DENIED | 4 |  |
| DOCKER_QUERY_ERROR_CODE_DEADLINE_EXCEEDED | 5 |  |
| DOCKER_QUERY_ERROR_CODE_UNAVAILABLE | 6 |  |
| DOCKER_QUERY_ERROR_CODE_INTERNAL | 7 |  |







<a name="composia-agent-v1-AgentExecutionService"></a>

### AgentExecutionService
AgentExecutionService lets an agent pull work assigned to its node.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| PullNextExecution | [PullNextExecutionRequest](#composia-agent-v1-PullNextExecutionRequest) | [PullNextExecutionResponse](#composia-agent-v1-PullNextExecutionResponse) | PullNextExecution returns the next available task for the requesting node. |
| AcknowledgeExecution | [AcknowledgeExecutionRequest](#composia-agent-v1-AcknowledgeExecutionRequest) | [AcknowledgeExecutionResponse](#composia-agent-v1-AcknowledgeExecutionResponse) | AcknowledgeExecution confirms that the agent durably accepted an offered task. |
| RenewExecutionLease | [RenewExecutionLeaseRequest](#composia-agent-v1-RenewExecutionLeaseRequest) | [RenewExecutionLeaseResponse](#composia-agent-v1-RenewExecutionLeaseResponse) | RenewExecutionLease extends an accepted task execution lease. |
| PullNextDockerQuery | [PullNextDockerQueryRequest](#composia-agent-v1-PullNextDockerQueryRequest) | [PullNextDockerQueryResponse](#composia-agent-v1-PullNextDockerQueryResponse) | PullNextDockerQuery returns the next in-memory Docker query for the requesting node. |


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
| ReportDockerQueryResult | [ReportDockerQueryResultRequest](#composia-agent-v1-ReportDockerQueryResultRequest) | [ReportDockerQueryResultResponse](#composia-agent-v1-ReportDockerQueryResultResponse) | ReportDockerQueryResult reports the result of one direct Docker query. |
| OpenExecTunnel | [OpenExecTunnelRequest](#composia-agent-v1-OpenExecTunnelRequest) stream | [OpenExecTunnelResponse](#composia-agent-v1-OpenExecTunnelResponse) stream | OpenExecTunnel proxies interactive exec traffic between controller and agent. |
| OpenContainerLogTunnel | [OpenContainerLogTunnelRequest](#composia-agent-v1-OpenContainerLogTunnelRequest) stream | [OpenContainerLogTunnelResponse](#composia-agent-v1-OpenContainerLogTunnelResponse) stream | OpenContainerLogTunnel proxies live container log traffic between controller and agent. |


<a name="composia-agent-v1-BundleService"></a>

### BundleService
BundleService provides deployment bundles and task-authorized configuration reads.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| GetServiceBundle | [GetServiceBundleRequest](#composia-agent-v1-GetServiceBundleRequest) | [GetServiceBundleResponse](#composia-agent-v1-GetServiceBundleResponse) stream | GetServiceBundle streams binary bundle chunks for Deploy and Update only. |
| GetServiceManifest | [GetServiceManifestRequest](#composia-agent-v1-GetServiceManifestRequest) | [GetServiceManifestResponse](#composia-agent-v1-GetServiceManifestResponse) | GetServiceManifest describes persistent service files without downloading or installing them. |
| GetServiceTaskRuntime | [GetServiceTaskRuntimeRequest](#composia-agent-v1-GetServiceTaskRuntimeRequest) | [GetServiceTaskRuntimeResponse](#composia-agent-v1-GetServiceTaskRuntimeResponse) | GetServiceTaskRuntime returns ephemeral backup or restore parameters without installing files. |


<a name="composia-agent-v1-DockerService"></a>

### DockerService
DockerService exposes Docker operations that run on the agent node.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| ListContainers | [ListContainersRequest](#composia-agent-v1-ListContainersRequest) | [ListContainersResponse](#composia-agent-v1-ListContainersResponse) | ListContainers lists local Docker containers. |
| InspectContainer | [InspectContainerRequest](#composia-agent-v1-InspectContainerRequest) | [InspectContainerResponse](#composia-agent-v1-InspectContainerResponse) | InspectContainer returns raw Docker inspect JSON for one container. |
| RunContainerAction | [RunContainerActionRequest](#composia-agent-v1-RunContainerActionRequest) | [RunContainerActionResponse](#composia-agent-v1-RunContainerActionResponse) | RunContainerAction applies a lifecycle action to one container. |
| RemoveContainer | [RemoveContainerRequest](#composia-agent-v1-RemoveContainerRequest) | [RemoveContainerResponse](#composia-agent-v1-RemoveContainerResponse) | RemoveContainer deletes one container. |
| GetContainerLogs | [GetContainerLogsRequest](#composia-agent-v1-GetContainerLogsRequest) | [GetContainerLogsResponse](#composia-agent-v1-GetContainerLogsResponse) stream | GetContainerLogs streams log text for one container. |
| ListNetworks | [ListNetworksRequest](#composia-agent-v1-ListNetworksRequest) | [ListNetworksResponse](#composia-agent-v1-ListNetworksResponse) | ListNetworks lists local Docker networks. |
| InspectNetwork | [InspectNetworkRequest](#composia-agent-v1-InspectNetworkRequest) | [InspectNetworkResponse](#composia-agent-v1-InspectNetworkResponse) | InspectNetwork returns raw Docker inspect JSON for one network. |
| RemoveNetwork | [RemoveNetworkRequest](#composia-agent-v1-RemoveNetworkRequest) | [RemoveNetworkResponse](#composia-agent-v1-RemoveNetworkResponse) | RemoveNetwork deletes one network. |
| ListVolumes | [ListVolumesRequest](#composia-agent-v1-ListVolumesRequest) | [ListVolumesResponse](#composia-agent-v1-ListVolumesResponse) | ListVolumes lists local Docker volumes. |
| InspectVolume | [InspectVolumeRequest](#composia-agent-v1-InspectVolumeRequest) | [InspectVolumeResponse](#composia-agent-v1-InspectVolumeResponse) | InspectVolume returns raw Docker inspect JSON for one volume. |
| RemoveVolume | [RemoveVolumeRequest](#composia-agent-v1-RemoveVolumeRequest) | [RemoveVolumeResponse](#composia-agent-v1-RemoveVolumeResponse) | RemoveVolume deletes one volume. |
| ListImages | [ListImagesRequest](#composia-agent-v1-ListImagesRequest) | [ListImagesResponse](#composia-agent-v1-ListImagesResponse) | ListImages lists local Docker images. |
| InspectImage | [InspectImageRequest](#composia-agent-v1-InspectImageRequest) | [InspectImageResponse](#composia-agent-v1-InspectImageResponse) | InspectImage returns raw Docker inspect JSON for one image. |
| RemoveImage | [RemoveImageRequest](#composia-agent-v1-RemoveImageRequest) | [RemoveImageResponse](#composia-agent-v1-RemoveImageResponse) | RemoveImage deletes one image. |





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

