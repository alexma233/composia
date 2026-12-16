import type { PageLoad } from "./$types";
import { listNodeVolumes } from "$lib/api/controller";
import { loadDockerList } from "$lib/docker-list-query";

export const load: PageLoad = async ({ depends, params, url, parent }) => {
  await parent();
  depends("app:docker-volumes");
  const showSizes = url.searchParams.get("showSizes") === "true";
  const { items, ...list } = await loadDockerList(
    params.id,
    url,
    ["name", "driver", "created"],
    listNodeVolumes,
    showSizes,
  );
  return { ...list, volumes: items, showSizes };
};
