import type { PageLoad } from "./$types";

import { loadBackupDetail, loadNodes } from "$lib/api/controller";

export const load: PageLoad = async ({ params, parent }) => {
  await parent();

  try {
    const [backup, nodes] = await Promise.all([
      loadBackupDetail(params.id),
      loadNodes(),
    ]);
    return {
      ready: true,
      error: null,
      backup,
      nodes,
    };
  } catch (error) {
    return {
      ready: true,
      error:
        error instanceof Error
          ? error.message
          : "Failed to load backup detail.",
      backup: null,
      nodes: [],
    };
  }
};
