package controller

import (
	"time"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var (
	protoAgentStep        = rpcutil.EnumEncoder[task.StepName, agentv1.AgentTaskStepName](agentv1.AgentTaskStepName_name)
	protoAttemptPhase     = rpcutil.EnumEncoder[task.Phase, controllerv1.AttemptPhase](controllerv1.AttemptPhase_name)
	protoExecutionState   = rpcutil.EnumEncoder[task.ExecutionState, controllerv1.ExecutionState](controllerv1.ExecutionState_name)
	protoTaskType         = rpcutil.EnumEncoder[task.Type, controllerv1.TaskType](controllerv1.TaskType_name)
	protoTaskStatus       = rpcutil.EnumEncoder[task.Status, controllerv1.TaskStatus](controllerv1.TaskStatus_name)
	protoTaskSource       = rpcutil.EnumEncoder[task.Source, controllerv1.TaskSource](controllerv1.TaskSource_name)
	protoTaskStepName     = rpcutil.EnumEncoder[task.StepName, controllerv1.TaskStepName](controllerv1.TaskStepName_name)
	protoCapabilityReason = rpcutil.EnumEncoder[string, controllerv1.CapabilityReasonCode](controllerv1.CapabilityReasonCode_name)
	protoAgentTaskType    = rpcutil.EnumEncoder[task.Type, agentv1.AgentTaskType](agentv1.AgentTaskType_name)
)

func taskStatusFromProto(value controllerv1.TaskStatus) (task.Status, bool) {
	name := rpcutil.EnumName(value, controllerv1.TaskStatus_name)
	return task.Status(name), name != ""
}

func taskTypeFromProto(value controllerv1.TaskType) (task.Type, bool) {
	name := rpcutil.EnumName(value, controllerv1.TaskType_name)
	return task.Type(name), name != ""
}

func taskStatusFromAgentProto(value agentv1.AgentTaskStatus) (task.Status, bool) {
	name := rpcutil.EnumName(value, agentv1.AgentTaskStatus_name)
	return task.Status(name), name != ""
}

func taskStepNameFromAgentProto(value agentv1.AgentTaskStepName) (task.StepName, bool) {
	name := rpcutil.EnumName(value, agentv1.AgentTaskStepName_name)
	return task.StepName(name), name != ""
}

func dockerQueryErrorCodeText(value agentv1.DockerQueryErrorCode) string {
	return rpcutil.EnumName(value, agentv1.DockerQueryErrorCode_name)
}

func taskStatusesFromProto(values []controllerv1.TaskStatus) []string {
	return taskFilterNames(values, taskStatusFromProto)
}

func taskTypesFromProto(values []controllerv1.TaskType) []string {
	return taskFilterNames(values, taskTypeFromProto)
}

func taskFilterNames[E ~int32, S ~string](values []E, decode func(E) (S, bool)) []string {
	filters := make([]string, 0, len(values))
	for _, value := range values {
		if name, ok := decode(value); ok {
			filters = append(filters, string(name))
		}
	}
	return filters
}

func taskConfirmationDecisionFromProto(value controllerv1.TaskConfirmationDecision) string {
	switch value {
	case controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_APPROVE:
		return confirmationDecisionApprove
	case controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_REJECT:
		return confirmationDecisionReject
	default:
		return ""
	}
}

func protoTaskTime(value time.Time) *timestamppb.Timestamp {
	return timestamppb.New(value.UTC())
}

func protoNullableTaskTime(value *time.Time) *timestamppb.Timestamp {
	if value == nil {
		return nil
	}
	return protoTaskTime(*value)
}
