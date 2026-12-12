import type { PageLoad } from "./$types";

import { loadBackupDetail, loadNodes } from "$lib/api/controller";

export const load: PageLoad = async ({ params, parent }) => {
  await parent();

  try {
    const [backup, nodes] = await Promise.all([
      loadBackupDetail(params.id),
      loadNodes().catch(() => null),
    ]);
    return {
      ready: true,
      error: false,
      backup,
      nodes,
    };
  } catch {
    return {
      ready: true,
      error: true,
      backup: null,
      nodes: null,
    };
  }
};
