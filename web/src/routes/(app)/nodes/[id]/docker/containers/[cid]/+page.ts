import type { PageLoad } from "./$types";

import { inspectNodeContainer } from "$lib/api/controller";

export const load: PageLoad = async ({ params, parent }) => {
  await parent();

  try {
    const rawJson = await inspectNodeContainer(params.id, params.cid);
    return {
      ready: true,
      error: false,
      nodeId: params.id,
      containerId: params.cid,
      rawJson,
    };
  } catch {
    return {
      ready: true,
      error: true,
      nodeId: params.id,
      containerId: params.cid,
      rawJson: null,
    };
  }
};
