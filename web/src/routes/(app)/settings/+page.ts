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
    loadSystemStatus(),
    loadRepoHead(),
    Promise.resolve(parentData.capabilities),
    loadCurrentConfig(),
    listRepoCommits(10),
  ])
    .then(
      ([system, repoHead, capabilities, currentConfig, initialCommits]) => ({
        ready: true,
        error: null,
        system,
        repoHead,
        capabilities,
        currentConfig,
        initialCommits,
      }),
    )
    .catch((error: unknown) => ({
      ready: true,
      error:
        error instanceof Error ? error.message : "Failed to load settings.",
      system: null,
      repoHead: null,
      capabilities: null,
      currentConfig: null,
      initialCommits: { commits: [], nextCursor: "" },
    }));

  return loadPageContent(route.id, content);
};
