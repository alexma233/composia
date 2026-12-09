import type { PageLoad } from "./$types";

import { loadTaskDetail } from "$lib/api/controller";

export const load: PageLoad = async ({ depends, params, parent }) => {
  await parent();
  depends("app:task-detail");

  try {
    return {
      ready: true,
      error: null,
      task: await loadTaskDetail(params.id),
    };
  } catch (error) {
    return {
      ready: true,
      error:
        error instanceof Error ? error.message : "Failed to load task detail.",
      task: null,
    };
  }
};
