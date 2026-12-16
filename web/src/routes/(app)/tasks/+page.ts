import type { PageLoad } from "./$types";
import { loadPageContent } from "$lib/page-content";

import { loadTaskLists } from "$lib/api/controller";
import { loadListFilterOptions } from "$lib/api/list-filter-options";
import { parseHistoryFilters, parsePageParam } from "$lib/filter-query";

export const load: PageLoad = async ({ depends, url, parent, route }) => {
  await parent();
  depends("app:tasks");

  const page = parsePageParam(url.searchParams);
  const filters = parseHistoryFilters(url.searchParams, "tasks");
  const filterOptions = loadListFilterOptions();
  const content = loadTaskLists(page, filters).then((result) => ({
    ready: true,
    error: !result.tasks || !result.actionable,
    filterOptions,
    tasks: result.tasks ?? [],
    actionable: result.actionable ?? [],
    totalCount: result.totalCount ?? null,
    page,
    filters,
  }));

  return loadPageContent(route.id, content);
};
