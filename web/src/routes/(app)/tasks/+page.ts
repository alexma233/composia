import type { PageLoad } from "./$types";
import { loadPageContent } from "$lib/page-content";

import { loadTaskLists } from "$lib/api/controller";
import { loadListFilterOptions } from "$lib/api/list-filter-options";
import {
  parseEnumFilterValues,
  parsePageParam,
  parseTextFilterValues,
} from "$lib/filter-query";

const taskStatuses = [
  "pending",
  "running",
  "awaiting_confirmation",
  "succeeded",
  "failed",
  "cancelled",
] as const;

export const load: PageLoad = async ({ depends, url, parent, route }) => {
  await parent();
  depends("app:tasks");

  const page = parsePageParam(url.searchParams);
  const status = parseEnumFilterValues(
    url.searchParams.getAll("status"),
    taskStatuses,
  );
  const serviceName = parseTextFilterValues(
    url.searchParams.getAll("serviceName"),
  );
  const nodeId = parseTextFilterValues(url.searchParams.getAll("nodeId"));
  const type = parseTextFilterValues(url.searchParams.getAll("type"));
  const excludeStatus = parseEnumFilterValues(
    url.searchParams.getAll("excludeStatus"),
    taskStatuses,
  );
  const excludeServiceName = parseTextFilterValues(
    url.searchParams.getAll("excludeServiceName"),
  );
  const excludeNodeId = parseTextFilterValues(
    url.searchParams.getAll("excludeNodeId"),
  );
  const excludeType = parseTextFilterValues(
    url.searchParams.getAll("excludeType"),
  );

  const filters = {
    status,
    excludeStatus,
    serviceName,
    excludeServiceName,
    nodeId,
    excludeNodeId,
    type,
    excludeType,
  };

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
