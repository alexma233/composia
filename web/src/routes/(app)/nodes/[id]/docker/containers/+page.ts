import type { PageLoad } from "./$types";
import { listNodeContainers } from "$lib/api/controller";
import { loadDockerList } from "$lib/docker-list-query";

export const load: PageLoad = async ({ depends, params, url, parent }) => {
  await parent();
  depends("app:docker-containers");
  const { items, ...list } = await loadDockerList(
    params.id,
    url,
    ["name", "state", "image", "created"],
    listNodeContainers,
  );
  return { ...list, containers: items };
};
