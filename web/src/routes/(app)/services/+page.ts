import type { PageLoad } from "./$types";
import { loadPageContent } from "$lib/page-content";

import { loadRepoHead } from "$lib/api/controller";
import { loadServiceWorkspaces } from "$lib/api/service-index";

export const load: PageLoad = async ({ depends, parent, route }) => {
  await parent();
  depends("app:services");

  const content = Promise.all([loadServiceWorkspaces(), loadRepoHead()])
    .then(([services, repoHead]) => ({
      ready: true,
      error: null,
      services,
      repoHead,
    }))
    .catch((error: unknown) => ({
      ready: true,
      error:
        error instanceof Error ? error.message : "Failed to load services.",
      services: [],
      repoHead: null,
    }));

  return loadPageContent(route.id, content);
};
