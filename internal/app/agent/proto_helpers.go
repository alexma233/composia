package agent

import (
	"time"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var (
	protoAgentTaskType     = rpcutil.EnumEncoder[task.Type, agentv1.AgentTaskType](agentv1.AgentTaskType_name)
	protoAgentTaskStatus   = rpcutil.EnumEncoder[task.Status, agentv1.AgentTaskStatus](agentv1.AgentTaskStatus_name)
	protoAgentTaskStepName = rpcutil.EnumEncoder[task.StepName, agentv1.AgentTaskStepName](agentv1.AgentTaskStepName_name)
	dockerErrorCode        = rpcutil.EnumEncoder[string, agentv1.DockerQueryErrorCode](agentv1.DockerQueryErrorCode_name)
)

func agentTaskStatusText(value agentv1.AgentTaskStatus) string {
	return rpcutil.EnumName(value, agentv1.AgentTaskStatus_name)
}

func agentTaskStepNameToTask(value agentv1.AgentTaskStepName) task.StepName {
	return task.StepName(rpcutil.EnumName(value, agentv1.AgentTaskStepName_name))
}

func protoDockerQueryErrorCode(err error) agentv1.DockerQueryErrorCode {
	if err == nil {
		return agentv1.DockerQueryErrorCode_DOCKER_QUERY_ERROR_CODE_UNSPECIFIED
	}
	return dockerErrorCode(dockerQueryErrorCode(err))
}

func protoExecTimestamp(value time.Time) *timestamppb.Timestamp {
	if value.IsZero() {
		return nil
	}
	return timestamppb.New(value.UTC())
}

func applyDockerQueryResult(request *agentv1.ReportDockerQueryResultRequest, query *agentv1.DockerQueryTask, result dockerTaskResult) {
	if request == nil {
		return
	}
	switch query.Query.(type) {
	case *agentv1.DockerQueryTask_ListContainers:
		request.Result = &agentv1.ReportDockerQueryResultRequest_ListContainers{ListContainers: &agentv1.ListContainersResponse{Containers: result.Containers, TotalCount: result.TotalCount}}
		return
	case *agentv1.DockerQueryTask_ListNetworks:
		request.Result = &agentv1.ReportDockerQueryResultRequest_ListNetworks{ListNetworks: &agentv1.ListNetworksResponse{Networks: result.Networks, TotalCount: result.TotalCount}}
		return
	case *agentv1.DockerQueryTask_ListVolumes:
		request.Result = &agentv1.ReportDockerQueryResultRequest_ListVolumes{ListVolumes: &agentv1.ListVolumesResponse{Volumes: result.Volumes, TotalCount: result.TotalCount}}
		return
	case *agentv1.DockerQueryTask_ListImages:
		request.Result = &agentv1.ReportDockerQueryResultRequest_ListImages{ListImages: &agentv1.ListImagesResponse{Images: result.Images, TotalCount: result.TotalCount}}
		return
	}
	if result.Exec != nil {
		startedAt, _ := time.Parse(time.RFC3339, result.Exec.StartedAt)
		finishedAt, _ := time.Parse(time.RFC3339, result.Exec.FinishedAt)
		request.Result = &agentv1.ReportDockerQueryResultRequest_RunContainerExec{RunContainerExec: &agentv1.DockerQueryRunContainerExecResponse{ExitCode: result.Exec.ExitCode, Stdout: result.Exec.Stdout, Stderr: result.Exec.Stderr, TimedOut: result.Exec.TimedOut, StdoutTruncated: result.Exec.StdoutTruncated, StderrTruncated: result.Exec.StderrTruncated, StartedAt: protoExecTimestamp(startedAt), FinishedAt: protoExecTimestamp(finishedAt), Duration: result.Exec.Duration}}
		return
	}
	if result.RawJSON != "" {
		switch query.Query.(type) {
		case *agentv1.DockerQueryTask_InspectContainer:
			request.Result = &agentv1.ReportDockerQueryResultRequest_InspectContainer{InspectContainer: &agentv1.InspectContainerResponse{RawJson: result.RawJSON}}
		case *agentv1.DockerQueryTask_InspectNetwork:
			request.Result = &agentv1.ReportDockerQueryResultRequest_InspectNetwork{InspectNetwork: &agentv1.InspectNetworkResponse{RawJson: result.RawJSON}}
		case *agentv1.DockerQueryTask_InspectVolume:
			request.Result = &agentv1.ReportDockerQueryResultRequest_InspectVolume{InspectVolume: &agentv1.InspectVolumeResponse{RawJson: result.RawJSON}}
		case *agentv1.DockerQueryTask_InspectImage:
			request.Result = &agentv1.ReportDockerQueryResultRequest_InspectImage{InspectImage: &agentv1.InspectImageResponse{RawJson: result.RawJSON}}
		}
		return
	}
	request.Result = &agentv1.ReportDockerQueryResultRequest_ContainerLogs{ContainerLogs: &agentv1.GetContainerLogsResponse{Content: result.Content}}
}
