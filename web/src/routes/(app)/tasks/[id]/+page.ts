import type { PageLoad } from "./$types";

import {
  controllerErrorCode,
  controllerErrorStatus,
  loadServiceInstance,
  loadTaskDetail,
} from "$lib/api/controller";

export const load: PageLoad = async ({ depends, params, parent }) => {
  await parent();
  depends("app:task-detail");

  const taskId = params.id;
  try {
    const task = await loadTaskDetail(taskId);
    const verification =
      task.status === "awaiting_confirmation" &&
      task.restore?.phase === "switched" &&
      task.nodeId
        ? await loadServiceInstance(task.serviceName, task.nodeId).catch(
            () => null,
          )
        : null;
    return { taskId, failure: null, task, verification };
  } catch (error) {
    const status = controllerErrorStatus(error);
    const failure =
      controllerErrorCode(error)?.toLowerCase() === "not_found"
        ? ("notFound" as const)
        : status >= 500 || status === 429 || status === 404
          ? ("retrying" as const)
          : ("unavailable" as const);
    return { taskId, failure, task: null, verification: null };
  }
};
