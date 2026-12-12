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
      loadTasks(1, 20, { nodeId: [params.id] }).catch(() => null),
      loadNodeDockerStats(params.id).catch(() => null),
    ]);

    return {
      ready: true,
      nodeId: params.id,
      error: false,
      node,
      tasks: tasksResult?.items ?? [],
      tasksUnavailable: tasksResult === null,
      dockerStats,
    };
  } catch {
    return {
      ready: true,
      nodeId: params.id,
      error: true,
      node: null,
      tasks: [],
      tasksUnavailable: true,
      dockerStats: null,
    };
  }
};
