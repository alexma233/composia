import * as v from "valibot";

const pageSchema = v.pipe(v.number(), v.integer(), v.minValue(1));
const textFilterSchema = v.pipe(v.string(), v.trim(), v.nonEmpty());

export type QueryFilterValues = Record<string, readonly string[]>;

export function parsePageParam(searchParams: URLSearchParams): number {
  const parsed = Number.parseInt(searchParams.get("page") ?? "1", 10);
  const result = v.safeParse(pageSchema, parsed);
  return result.success ? result.output : 1;
}

export const historyStatuses = [
  "pending",
  "running",
  "awaiting_confirmation",
  "succeeded",
  "failed",
  "cancelled",
] as const;

const statusSchema = v.picklist(historyStatuses);

function parseTextFilterValues(values: string[]): string[] {
  return values.flatMap((value) => {
    const result = v.safeParse(textFilterSchema, value);
    return result.success ? [result.output] : [];
  });
}

export function parseHistoryFilters(
  params: URLSearchParams,
  kind: "tasks" | "backups",
) {
  const text = (key: string) => parseTextFilterValues(params.getAll(key));
  const statuses = (key: string) =>
    params.getAll(key).filter((value) => v.is(statusSchema, value));
  return {
    status: statuses("status"),
    excludeStatus: statuses("excludeStatus"),
    serviceName: text("serviceName"),
    excludeServiceName: text("excludeServiceName"),
    nodeId: text("nodeId"),
    excludeNodeId: text("excludeNodeId"),
    ...(kind === "tasks"
      ? { type: text("type"), excludeType: text("excludeType") }
      : {
          dataName: text("dataName"),
          excludeDataName: text("excludeDataName"),
        }),
  };
}

export function buildFilterPageUrl(
  path: string,
  page: number,
  filters: QueryFilterValues,
): string {
  const params = new URLSearchParams();
  if (page > 1) {
    params.set("page", page.toString());
  }

  for (const [key, values] of Object.entries(filters)) {
    for (const value of values) {
      params.append(key, value);
    }
  }

  const query = params.toString();
  return query ? `${path}?${query}` : path;
}
