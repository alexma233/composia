import type { PageLoad } from "./$types";
import { loadPageContent } from "$lib/page-content";

import { loadTasks } from "$lib/api/controller";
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
  const content = loadTasks(page, 20, filters).catch(() => null).then((result) => ({
    ready: true,
    error: result === null,
    filterOptions,
    tasks: result?.items ?? [],
    totalCount: result?.totalCount ?? null,
    page,
    filters,
  }));

  return loadPageContent(route.id, content);
};
