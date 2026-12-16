import type { PageLoad } from "./$types";
import { listNodeNetworks } from "$lib/api/controller";
import { loadDockerList } from "$lib/docker-list-query";

export const load: PageLoad = async ({ depends, params, url, parent }) => {
  await parent();
  depends("app:docker-networks");
  const { items, ...list } = await loadDockerList(
    params.id,
    url,
    ["name", "driver", "created"],
    listNodeNetworks,
  );
  return { ...list, networks: items };
};
