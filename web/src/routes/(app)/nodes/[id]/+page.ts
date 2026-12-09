import type { PageLoad } from "./$types";

import {
  loadNodeDetail,
  loadTasks,
  loadNodeDockerStats,
} from "$lib/api/controller";

export const load: PageLoad = async ({ depends, params, parent }) => {
  await parent();
  depends("app:node-detail");

  try {
    const [node, tasksResult, dockerStats] = await Promise.all([
      loadNodeDetail(params.id),
      loadTasks(1, 20, { nodeId: [params.id] }),
      loadNodeDockerStats(params.id),
    ]);

    return {
      ready: true,
      error: null,
      node,
      tasks: tasksResult.items,
      dockerStats,
    };
  } catch (error) {
    return {
      ready: true,
      error:
        error instanceof Error ? error.message : "Failed to load node detail.",
      node: null,
      tasks: [],
      dockerStats: null,
    };
  }
};
