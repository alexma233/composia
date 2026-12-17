import { controllerClient } from "./controller-transport.ts";

export async function* streamTaskLogs(taskId: string, signal: AbortSignal) {
  const { OperationService } =
    await import("../gen/proto/composia/controller/v1/task_pb.ts");
  yield* controllerClient(OperationService).tailOperationLogs(
    { id: taskId },
    { signal },
  );
}

export async function* streamContainerLogs(
  nodeId: string,
  containerId: string,
  tail: string,
  signal: AbortSignal,
) {
  const { DockerCommandService } =
    await import("../gen/proto/composia/controller/v1/container_pb.ts");
  yield* controllerClient(DockerCommandService).getContainerLogs(
    { nodeId, containerId, tail },
    { signal },
  );
}
