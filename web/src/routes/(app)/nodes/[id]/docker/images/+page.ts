import type { PageLoad } from "./$types";
import { listNodeImages } from "$lib/api/controller";
import { loadDockerList } from "$lib/docker-list-query";

export const load: PageLoad = async ({ depends, params, url, parent }) => {
  await parent();
  depends("app:docker-images");
  const { items, ...list } = await loadDockerList(
    params.id,
    url,
    ["name", "size", "created"],
    listNodeImages,
  );
  return { ...list, images: items };
};
