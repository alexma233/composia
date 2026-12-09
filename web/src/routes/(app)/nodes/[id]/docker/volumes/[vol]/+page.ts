import type { PageLoad } from "./$types";

import { inspectNodeVolume } from "$lib/api/controller";

export const load: PageLoad = async ({ params, parent }) => {
  await parent();

  try {
    const rawJson = await inspectNodeVolume(params.id, params.vol);
    return {
      ready: true,
      error: null,
      nodeId: params.id,
      volumeName: params.vol,
      rawJson,
    };
  } catch (error) {
    return {
      ready: true,
      error:
        error instanceof Error ? error.message : "Failed to inspect volume",
      nodeId: params.id,
      volumeName: params.vol,
      rawJson: null,
    };
  }
};
