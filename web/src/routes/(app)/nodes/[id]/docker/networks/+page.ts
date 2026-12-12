import type { PageLoad } from "./$types";

import {
  dockerListPageSize,
  parseDockerListPageQuery,
} from "$lib/docker-list-query";
import { listNodeNetworks } from "$lib/api/controller";

const networkSortFields = ["name", "driver", "created"] as const;
const defaultNetworkSortField = "name";

export const load: PageLoad = async ({ depends, params, url, parent }) => {
  await parent();
  depends("app:docker-networks");
  const query = parseDockerListPageQuery(
    url,
    networkSortFields,
    defaultNetworkSortField,
  );

  try {
    const result = await listNodeNetworks(params.id, {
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
      networks: result.items,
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
      networks: [],
      totalCount: 0,
      page: query.page,
      pageSize: dockerListPageSize,
      search: query.search,
      sortBy: query.sortBy,
      sortDirection: query.sortDirection,
    };
  }
};
