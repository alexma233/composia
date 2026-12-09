import type { PageLoad } from "./$types";

import { inspectNodeContainer } from "$lib/api/controller";

export const load: PageLoad = async ({ params, url, parent }) => {
  await parent();

  try {
    const rawJson = await inspectNodeContainer(params.id, params.cid);
    return {
      ready: true,
      error: null,
      nodeId: params.id,
      containerId: params.cid,
      initialTab: url.searchParams.get("tab") ?? "info",
      rawJson,
    };
  } catch (error) {
    return {
      ready: true,
      error:
        error instanceof Error ? error.message : "Failed to inspect container",
      nodeId: params.id,
      containerId: params.cid,
      initialTab: url.searchParams.get("tab") ?? "info",
      rawJson: null,
    };
  }
};
