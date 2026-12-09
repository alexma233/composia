import type { PageLoad } from "./$types";
import { loadPageContent } from "$lib/page-content";

import { loadNodes } from "$lib/api/controller";

export const load: PageLoad = async ({ depends, parent, route }) => {
  await parent();
  depends("app:nodes");

  const content = loadNodes()
    .then((nodes) => ({
      ready: true,
      error: null,
      nodes,
    }))
    .catch((error: unknown) => ({
      ready: true,
      error: error instanceof Error ? error.message : "Failed to load nodes.",
      nodes: [],
    }));

  return loadPageContent(route.id, content);
};
