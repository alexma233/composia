import { createClient } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";

import { DockerCommandService } from "$lib/gen/proto/composia/controller/v1/container_pb";
import { TaskService } from "$lib/gen/proto/composia/controller/v1/task_pb";

const transport = createConnectTransport({
  baseUrl: `${window.location.origin}/api/controller`,
  useBinaryFormat: false,
});
const headers = { "X-Composia-Source": "web" };

export function streamTaskLogs(taskId: string, signal: AbortSignal) {
  return createClient(TaskService, transport).tailTaskLogs(
    { taskId },
    { headers, signal },
  );
}

export function streamContainerLogs(
  nodeId: string,
  containerId: string,
  tail: string,
  signal: AbortSignal,
) {
  return createClient(DockerCommandService, transport).getContainerLogs(
    { nodeId, containerId, tail },
    { headers, signal },
  );
}
