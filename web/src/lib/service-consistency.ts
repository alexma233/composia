import type {
  ServiceConsistencyCheck,
  ServiceConsistencyOutcome,
} from "./gen/proto/composia/agent/v1/observation_pb.ts";

export type ConsistencyStatus =
  "unknown" | "consistent" | "drifted" | "error" | "not_applicable";

export type ConsistencyOutcome = {
  status: ConsistencyStatus;
  reasons: string[];
};

export type ServiceConsistency = {
  files: ConsistencyOutcome;
  compose: ConsistencyOutcome;
  checkedAt: string;
  repoRevision: string;
  taskId: string;
};

export function latestServiceConsistency(
  current: ServiceConsistency | undefined,
  incoming: ServiceConsistency,
): ServiceConsistency {
  // A new install clears the check, even when redeploying the same revision.
  if (!incoming.checkedAt || current?.repoRevision !== incoming.repoRevision) {
    return incoming;
  }
  // Controller timestamps are UTC RFC3339Nano; dropping Z preserves fractional-second ordering.
  return current.checkedAt.replace(/Z$/, "") >
    incoming.checkedAt.replace(/Z$/, "")
    ? current
    : incoming;
}

function outcome(value?: ServiceConsistencyOutcome): ConsistencyOutcome {
  const status = value?.status;
  return {
    status:
      status === "consistent" ||
      status === "drifted" ||
      status === "error" ||
      status === "not_applicable"
        ? status
        : "unknown",
    reasons: value?.reasons ?? [],
  };
}

export function serviceConsistency(
  value?: ServiceConsistencyCheck,
): ServiceConsistency {
  return {
    files: outcome(value?.files),
    compose: outcome(value?.compose),
    checkedAt: value?.checkedAt ?? "",
    repoRevision: value?.repoRevision ?? "",
    taskId: value?.attemptId ?? "",
  };
}
