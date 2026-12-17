import type { PageLoad } from "./$types";
import { loadPageContent } from "$lib/page-content";

import {
  listRepoCommits,
  loadCurrentConfig,
  loadRepoHead,
  loadSystemStatus,
} from "$lib/api/controller";

export const load: PageLoad = async ({ depends, parent, route }) => {
  depends("app:settings");

  const parentData = await parent();
  const content = Promise.all([
    loadSystemStatus().catch(() => null),
    loadRepoHead().catch(() => null),
    Promise.resolve(parentData.capabilities),
    loadCurrentConfig().catch(() => null),
    listRepoCommits(10).catch(() => null),
  ]).then(
    ([system, repoHead, capabilities, currentConfig, initialCommits]) => ({
      partial: !system || !repoHead || !currentConfig || !initialCommits,
      system,
      repoHead,
      capabilities,
      currentConfig,
      initialCommits,
    }),
  );

  return loadPageContent(route.id, content);
};
