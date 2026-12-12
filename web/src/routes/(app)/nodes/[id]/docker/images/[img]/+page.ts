import type { PageLoad } from "./$types";

import { inspectNodeImage } from "$lib/api/controller";

export const load: PageLoad = async ({ params, parent }) => {
  await parent();

  try {
    const rawJson = await inspectNodeImage(params.id, params.img);
    return {
      ready: true,
      error: false,
      nodeId: params.id,
      imageId: params.img,
      rawJson,
    };
  } catch {
    return {
      ready: true,
      error: true,
      nodeId: params.id,
      imageId: params.img,
      rawJson: null,
    };
  }
};
