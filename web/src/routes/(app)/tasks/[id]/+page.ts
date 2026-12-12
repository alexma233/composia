import type { PageLoad } from "./$types";

import { controllerErrorCode, controllerErrorStatus, loadTaskDetail } from "$lib/api/controller";

export const load: PageLoad = async ({ depends, params, parent }) => {
  await parent();
  depends("app:task-detail");

  const taskId = params.id;
  try {
    return { taskId, failure: null, task: await loadTaskDetail(taskId) };
  } catch (error) {
    const status = controllerErrorStatus(error);
    const failure = controllerErrorCode(error)?.toLowerCase() === "not_found"
      ? "notFound" as const
      : status >= 500 || status === 429 || status === 404
      ? "retrying" as const
      : "unavailable" as const;
    return { taskId, failure, task: null };
  }
};
