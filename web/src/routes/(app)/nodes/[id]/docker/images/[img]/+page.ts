import type { PageLoad } from "./$types";

import { inspectNodeImage } from "$lib/api/controller";

export const load: PageLoad = async ({ params, parent }) => {
  await parent();

  try {
    const rawJson = await inspectNodeImage(params.id, params.img);
    return {
      ready: true,
      error: null,
      nodeId: params.id,
      imageId: params.img,
      rawJson,
    };
  } catch (error) {
    return {
      ready: true,
      error: error instanceof Error ? error.message : "Failed to inspect image",
      nodeId: params.id,
      imageId: params.img,
      rawJson: null,
    };
  }
};
