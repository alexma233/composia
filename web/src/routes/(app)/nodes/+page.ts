import type { PageLoad } from "./$types";
import { loadPageContent } from "$lib/page-content";

import { loadNodes } from "$lib/api/controller";

export const load: PageLoad = async ({ depends, parent, route }) => {
  await parent();
  depends("app:nodes");

  const content = loadNodes()
    .then((nodes) => ({
      ready: true,
      error: false,
      nodes,
    }))
    .catch(() => ({
      ready: true,
      error: true,
      nodes: [],
    }));

  return loadPageContent(route.id, content);
};
