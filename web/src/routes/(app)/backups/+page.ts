import type { PageLoad } from "./$types";
import { loadPageContent } from "$lib/page-content";

import { loadBackups } from "$lib/api/controller";
import { loadListFilterOptions } from "$lib/api/list-filter-options";
import { parseHistoryFilters, parsePageParam } from "$lib/filter-query";

export const load: PageLoad = async ({ depends, url, parent, route }) => {
  await parent();
  depends("app:backups");

  const page = parsePageParam(url.searchParams);
  const filters = parseHistoryFilters(url.searchParams, "backups");
  const filterOptions = loadListFilterOptions();
  const content = loadBackups(page, 20, filters)
    .catch(() => null)
    .then((result) => ({
      ready: true,
      error: result === null,
      filterOptions,
      backups: result?.items ?? [],
      totalCount: result?.totalCount ?? null,
      page,
      filters,
    }));

  return loadPageContent(route.id, content);
};
