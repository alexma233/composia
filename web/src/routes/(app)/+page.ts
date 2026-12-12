import type { PageLoad } from "./$types";
import { loadPageContent } from "$lib/page-content";

import { loadBackups, loadSystemStatus, loadTasks } from "$lib/api/controller";

export const load: PageLoad = async ({ depends, parent, route }) => {
  await parent();
  depends("app:dashboard");

  const content = Promise.all([
    loadSystemStatus().catch(() => null),
    loadTasks(1, 6).catch(() => null),
    loadBackups(1, 6).catch(() => null),
  ]).then(([system, tasks, backups]) => ({ system, tasks, backups }));

  return loadPageContent(route.id, content);
};
