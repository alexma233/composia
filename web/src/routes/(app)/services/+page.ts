import type { PageLoad } from "./$types";
import { loadPageContent } from "$lib/page-content";

import { loadRepoHead, loadServiceWorkspaces } from "$lib/api/controller";

export const load: PageLoad = async ({ depends, parent, route }) => {
  await parent();
  depends("app:services");

  const repoHead = loadRepoHead().catch(() => null);
  const content = loadServiceWorkspaces()
    .catch(() => null)
    .then((services) => ({
      ready: true,
      error: services === null,
      services: services ?? [],
    }));

  return { ...(await loadPageContent(route.id, content)), repoHead };
};
