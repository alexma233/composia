import type { PageLoad } from "./$types";
import { loadPageContent } from "$lib/page-content";

import { loadBackups, loadNodes, loadServices } from "$lib/api/controller";
import {
  parseEnumFilterValues,
  parsePageParam,
  parseTextFilterValues,
} from "$lib/filter-query";

const backupStatuses = [
  "pending",
  "running",
  "awaiting_confirmation",
  "succeeded",
  "failed",
  "cancelled",
] as const;

export const load: PageLoad = async ({ depends, url, parent, route }) => {
  await parent();
  depends("app:backups");

  const page = parsePageParam(url.searchParams);
  const status = parseEnumFilterValues(
    url.searchParams.getAll("status"),
    backupStatuses,
  );
  const serviceName = parseTextFilterValues(
    url.searchParams.getAll("serviceName"),
  );
  const nodeId = parseTextFilterValues(url.searchParams.getAll("nodeId"));
  const dataName = parseTextFilterValues(url.searchParams.getAll("dataName"));
  const excludeStatus = parseEnumFilterValues(
    url.searchParams.getAll("excludeStatus"),
    backupStatuses,
  );
  const excludeServiceName = parseTextFilterValues(
    url.searchParams.getAll("excludeServiceName"),
  );
  const excludeNodeId = parseTextFilterValues(
    url.searchParams.getAll("excludeNodeId"),
  );
  const excludeDataName = parseTextFilterValues(
    url.searchParams.getAll("excludeDataName"),
  );

  const filters = {
    status,
    excludeStatus,
    serviceName,
    excludeServiceName,
    nodeId,
    excludeNodeId,
    dataName,
    excludeDataName,
  };

  const content = Promise.all([
    loadServices(1, 200),
    loadNodes(),
    loadBackups(page, 20, filters),
  ])
    .then(([servicesResult, nodes, result]) => ({
      ready: true,
      error: null,
      services: servicesResult.items,
      nodes,
      backups: result.items,
      totalCount: result.totalCount,
      page,
      filters,
    }))
    .catch((error: unknown) => ({
      ready: true,
      error: error instanceof Error ? error.message : "Failed to load backups.",
      services: [],
      nodes: [],
      backups: [],
      totalCount: 0,
      page: 1,
      filters,
    }));

  return loadPageContent(route.id, content);
};
