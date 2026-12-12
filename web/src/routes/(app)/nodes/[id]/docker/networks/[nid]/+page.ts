import type { PageLoad } from "./$types";

import { inspectNodeNetwork } from "$lib/api/controller";

export const load: PageLoad = async ({ params, parent }) => {
  await parent();

  try {
    const rawJson = await inspectNodeNetwork(params.id, params.nid);
    return {
      ready: true,
      error: false,
      nodeId: params.id,
      networkId: params.nid,
      rawJson,
    };
  } catch {
    return {
      ready: true,
      error: true,
      nodeId: params.id,
      networkId: params.nid,
      rawJson: null,
    };
  }
};
