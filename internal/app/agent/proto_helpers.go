package agent

import (
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
)

var (
	protoAgentTaskType     = rpcutil.EnumEncoder[task.Type, agentv1.AgentTaskType](agentv1.AgentTaskType_name)
	protoAgentTaskStatus   = rpcutil.EnumEncoder[task.Status, controllerv1.TaskStatus](controllerv1.TaskStatus_name)
	protoAgentTaskStepName = rpcutil.EnumEncoder[task.StepName, controllerv1.TaskStepName](controllerv1.TaskStepName_name)
)

func agentTaskStatusText(value controllerv1.TaskStatus) string {
	return rpcutil.EnumName(value, controllerv1.TaskStatus_name)
}

func agentTaskStepNameToTask(value controllerv1.TaskStepName) task.StepName {
	return task.StepName(rpcutil.EnumName(value, controllerv1.TaskStepName_name))
}
