import type { PageLoad } from "./$types";

import { inspectNodeVolume } from "$lib/api/controller";

export const load: PageLoad = async ({ params, parent }) => {
  await parent();

  try {
    const rawJson = await inspectNodeVolume(params.id, params.vol);
    return {
      ready: true,
      error: false,
      nodeId: params.id,
      volumeName: params.vol,
      rawJson,
    };
  } catch {
    return {
      ready: true,
      error: true,
      nodeId: params.id,
      volumeName: params.vol,
      rawJson: null,
    };
  }
};
