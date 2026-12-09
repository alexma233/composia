import type { PageLoad } from "./$types";
import { loadPageContent } from "$lib/page-content";

import { loadDashboard } from "$lib/api/controller";

export const load: PageLoad = async ({ depends, parent, route }) => {
  await parent();
  depends("app:dashboard");

  const content = loadDashboard()
    .then((dashboard) => ({
      ready: true,
      error: null,
      dashboard,
      totalTaskCount: dashboard.totalTaskCount,
      totalBackupCount: dashboard.totalBackupCount,
    }))
    .catch((error: unknown) => ({
      ready: true,
      error:
        error instanceof Error
          ? error.message
          : "Failed to load dashboard data.",
      dashboard: null,
      totalTaskCount: 0,
      totalBackupCount: 0,
    }));

  return loadPageContent(route.id, content);
};
