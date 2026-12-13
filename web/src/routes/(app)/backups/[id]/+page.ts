import type { PageLoad } from "./$types";

import { loadBackupDetail } from "$lib/api/controller";

export const load: PageLoad = async ({ params, parent }) => {
  await parent();

  try {
    const backup = await loadBackupDetail(params.id);
    return {
      ready: true,
      error: false,
      backup,
    };
  } catch {
    return {
      ready: true,
      error: true,
      backup: null,
    };
  }
};
