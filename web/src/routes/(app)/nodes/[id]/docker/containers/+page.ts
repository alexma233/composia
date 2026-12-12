import type { PageLoad } from "./$types";

import {
  dockerListPageSize,
  parseDockerListPageQuery,
} from "$lib/docker-list-query";
import { listNodeContainers } from "$lib/api/controller";

const containerSortFields = ["name", "state", "image", "created"] as const;
const defaultContainerSortField = "name";

export const load: PageLoad = async ({ depends, params, url, parent }) => {
  await parent();
  depends("app:docker-containers");
  const query = parseDockerListPageQuery(
    url,
    containerSortFields,
    defaultContainerSortField,
  );

  try {
    const result = await listNodeContainers(params.id, {
      page: query.page,
      pageSize: dockerListPageSize,
      search: query.search,
      sortBy: query.sortBy,
      sortDesc: query.sortDesc,
    });

    return {
      ready: true,
      error: false,
      nodeId: params.id,
      containers: result.items,
      totalCount: result.totalCount,
      page: query.page,
      pageSize: dockerListPageSize,
      search: query.search,
      sortBy: query.sortBy,
      sortDirection: query.sortDirection,
    };
  } catch {
    return {
      ready: true,
      error: true,
      nodeId: params.id,
      containers: [],
      totalCount: 0,
      page: query.page,
      pageSize: dockerListPageSize,
      search: query.search,
      sortBy: query.sortBy,
      sortDirection: query.sortDirection,
    };
  }
};
