import type { PageLoad } from "./$types";

import { inspectNodeNetwork } from "$lib/api/controller";

export const load: PageLoad = async ({ params, parent }) => {
  await parent();

  try {
    const rawJson = await inspectNodeNetwork(params.id, params.nid);
    return {
      ready: true,
      error: null,
      nodeId: params.id,
      networkId: params.nid,
      rawJson,
    };
  } catch (error) {
    return {
      ready: true,
      error:
        error instanceof Error ? error.message : "Failed to inspect network",
      nodeId: params.id,
      networkId: params.nid,
      rawJson: null,
    };
  }
};
