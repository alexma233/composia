package agent

import (
	"testing"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
)

func TestParseDockerTaskParamsInfersRemoveResourceFromTaskType(t *testing.T) {
	tests := []struct {
		name     string
		taskType agentv1.AgentTaskType
		resource string
	}{
		{name: "container", taskType: agentv1.AgentTaskType_AGENT_TASK_TYPE_DOCKER_REMOVE_CONTAINER, resource: dockerResourceContainer},
		{name: "network", taskType: agentv1.AgentTaskType_AGENT_TASK_TYPE_DOCKER_REMOVE_NETWORK, resource: "network"},
		{name: "volume", taskType: agentv1.AgentTaskType_AGENT_TASK_TYPE_DOCKER_REMOVE_VOLUME, resource: "volume"},
		{name: "image", taskType: agentv1.AgentTaskType_AGENT_TASK_TYPE_DOCKER_REMOVE_IMAGE, resource: "image"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params, err := parseDockerTaskParams(&agentv1.DockerMutationCommand{Id: "resource-id"}, tt.taskType)
			if err != nil {
				t.Fatalf("parse docker task params: %v", err)
			}
			if params.Action != dockerActionsRemove || params.Resource != tt.resource || params.ID != "resource-id" {
				t.Fatalf("unexpected params: %+v", params)
			}
		})
	}
}
