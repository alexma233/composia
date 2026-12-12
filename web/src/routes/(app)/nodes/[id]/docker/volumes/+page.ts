import type { PageLoad } from "./$types";

import {
  dockerListPageSize,
  parseDockerListPageQuery,
} from "$lib/docker-list-query";
import { listNodeVolumes } from "$lib/api/controller";

const volumeSortFields = ["name", "driver", "created"] as const;
const defaultVolumeSortField = "name";

export const load: PageLoad = async ({ depends, params, url, parent }) => {
  await parent();
  depends("app:docker-volumes");
  const query = parseDockerListPageQuery(
    url,
    volumeSortFields,
    defaultVolumeSortField,
  );
  const showSizes = url.searchParams.get("showSizes") === "true";

  try {
    const result = await listNodeVolumes(params.id, {
      page: query.page,
      pageSize: dockerListPageSize,
      search: query.search,
      sortBy: query.sortBy,
      sortDesc: query.sortDesc,
      includeSizes: showSizes,
    });

    return {
      ready: true,
      error: false,
      nodeId: params.id,
      volumes: result.items,
      totalCount: result.totalCount,
      page: query.page,
      pageSize: dockerListPageSize,
      search: query.search,
      sortBy: query.sortBy,
      sortDirection: query.sortDirection,
      showSizes,
    };
  } catch {
    return {
      ready: true,
      error: true,
      nodeId: params.id,
      volumes: [],
      totalCount: 0,
      page: query.page,
      pageSize: dockerListPageSize,
      search: query.search,
      sortBy: query.sortBy,
      sortDirection: query.sortDirection,
      showSizes,
    };
  }
};
