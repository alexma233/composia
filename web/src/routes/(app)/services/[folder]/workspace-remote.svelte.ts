import { onMount, untrack } from "svelte";
import { get } from "svelte/store";
import {
  loadServiceInstance,
  type ServiceInstanceDetail,
  type ServiceWorkspaceSummary,
} from "$lib/api/controller";
import { controllerErrorMessage } from "$lib/api/controller-route";
import {
  loadServiceWorkspaceFiles,
  loadServiceWorkspaceSummary,
  requireWorkspace,
  type ServiceWorkspaceFilesData,
  type ServiceWorkspaceSummaryData,
} from "$lib/api/service-workspace-route";
import { getMessages } from "$lib/i18n";
import { hasActiveOperations, startPolling } from "$lib/refresh";
import { latestServiceConsistency } from "$lib/service-consistency";

type InstanceState = "idle" | "loading" | "loaded" | "error";
type RemoteState = Required<Omit<ServiceWorkspaceSummaryData, "workspace">> & {
  workspace: ServiceWorkspaceSummary | null;
  lastAccepted: string;
  summaryUnavailable: boolean;
  panelsUnavailable: Partial<
    Record<keyof ServiceWorkspaceSummaryData, boolean>
  >;
  workspaceRefreshFailed: boolean;
  instanceLoadState: Record<string, InstanceState>;
  instanceLoadError: Record<string, string>;
};

export function createWorkspaceRemote(
  folder: string,
  pageSummary: () => ServiceWorkspaceSummaryData | null,
  saving: () => boolean,
) {
  const messages = getMessages();
  const state = $state<RemoteState>({
    workspace: null,
    tasks: [],
    actionable: [],
    backups: [],
    imageUpdateChecks: [],
    fileTree: [],
    instances: [],
    lastAccepted: "",
    summaryUnavailable: false,
    workspaceRefreshFailed: false,
    panelsUnavailable: {},
    instanceLoadState: {},
    instanceLoadError: {},
  });
  let active = true;
  let sequence = 0;
  let summaryRequest = 0;
  let filesRequest = 0;
  let appliedWorkspace = 0;
  let appliedInstances = 0;
  const containerRequests = new Map<string, number>();

  function applyWorkspace(
    workspace: ServiceWorkspaceSummary,
    request = ++sequence,
  ) {
    if (request < appliedWorkspace) return;
    appliedWorkspace = request;
    state.workspace = workspace;
  }

  function applyInstances(
    instances: ServiceInstanceDetail[] | undefined,
    request: number,
  ) {
    if (request < appliedInstances) return;
    state.panelsUnavailable.instances = instances === undefined;
    if (!instances) return;
    appliedInstances = request;
    const previous = new Map(
      state.instances.map((instance) => [instance.nodeId, instance]),
    );
    const loadState: Record<string, InstanceState> = {};
    const loadError: Record<string, string> = {};
    state.instances = instances.map((instance) => {
      const { nodeId } = instance;
      const existing = previous.get(nodeId);
      previous.delete(nodeId);
      if (
        existing &&
        (containerRequests.get(nodeId) ?? 0) > request &&
        state.instanceLoadState[nodeId] === "loaded"
      ) {
        loadState[nodeId] = "loaded";
        return existing;
      }
      if (
        !existing ||
        instance.containers.length ||
        existing.serviceName !== instance.serviceName ||
        existing.version.appliedRevision !== instance.version.appliedRevision ||
        existing.version.appliedFingerprint !==
          instance.version.appliedFingerprint ||
        existing.runtimeStatus !== instance.runtimeStatus ||
        existing.updatedAt !== instance.updatedAt ||
        existing.isDeclared !== instance.isDeclared
      ) {
        containerRequests.delete(nodeId);
        loadState[nodeId] = instance.containers.length ? "loaded" : "idle";
        return instance;
      }
      loadState[nodeId] = state.instanceLoadState[nodeId] ?? "idle";
      if (loadState[nodeId] === "error")
        loadError[nodeId] = state.instanceLoadError[nodeId];
      return {
        ...instance,
        containers: existing.containers,
        consistency: latestServiceConsistency(
          existing.consistency,
          instance.consistency,
        ),
      };
    });
    for (const nodeId of previous.keys()) containerRequests.delete(nodeId);
    state.instanceLoadState = loadState;
    state.instanceLoadError = loadError;
  }

  async function loadInstanceContainers(nodeId: string) {
    if (
      !state.workspace?.serviceName ||
      state.instanceLoadState[nodeId] === "loading"
    )
      return;
    const request = ++sequence;
    containerRequests.set(nodeId, request);
    const current = () => active && containerRequests.get(nodeId) === request;
    function fail(message: string) {
      if (!current()) return;
      state.instanceLoadState[nodeId] = "error";
      state.instanceLoadError[nodeId] = message;
    }
    state.instanceLoadState[nodeId] = "loading";
    state.instanceLoadError[nodeId] = "";
    try {
      const workspace = await requireWorkspace(folder);
      if (!current()) return;
      if (!workspace.isDeclared || !workspace.serviceName)
        return fail(get(messages).apiError.serviceNotDeclared);
      const detail = await loadServiceInstance(
        workspace.serviceName,
        nodeId,
        true,
      );
      if (!current()) return;
      if (!detail) return fail(get(messages).apiError.serviceInstanceNotFound);
      state.instances = state.instances.map((instance) => {
        if (instance.nodeId !== nodeId) return instance;
        return request > appliedInstances
          ? detail
          : { ...instance, containers: detail.containers };
      });
      state.instanceLoadState[nodeId] = "loaded";
    } catch (error) {
      const dictionary = get(messages);
      fail(
        controllerErrorMessage(
          error,
          dictionary,
          dictionary.services.instances.loadFailed,
        ),
      );
    }
  }

  function applySummary(
    summary: ServiceWorkspaceSummaryData | null,
    request = ++sequence,
  ) {
    summaryRequest = request;
    state.summaryUnavailable = !summary;
    if (!summary) return;
    const unavailable = state.panelsUnavailable;
    applyWorkspace(summary.workspace, request);
    state.actionable = summary.actionable ?? [];
    state.tasks =
      summary.tasks ??
      state.tasks.filter(
        (task) =>
          !state.actionable.some((entry) => entry.taskId === task.taskId),
      );
    if (
      state.lastAccepted &&
      [...state.actionable, ...state.tasks].some(
        (entry) => entry.taskId === state.lastAccepted,
      )
    ) {
      state.lastAccepted = "";
    }
    state.backups = summary.backups ?? state.backups;
    state.imageUpdateChecks =
      summary.imageUpdateChecks ?? state.imageUpdateChecks;
    unavailable.tasks =
      summary.tasks === undefined || summary.actionable === undefined;
    unavailable.backups = summary.backups === undefined;
    unavailable.imageUpdateChecks = summary.imageUpdateChecks === undefined;
    if (request >= filesRequest && !saving() && !state.workspaceRefreshFailed) {
      unavailable.fileTree = summary.fileTree === undefined;
      if (summary.fileTree) {
        filesRequest = request;
        state.fileTree = summary.fileTree;
      }
    }
    applyInstances(summary.instances, request);
  }

  $effect(() => {
    const summary = pageSummary();
    untrack(() => applySummary(summary));
  });

  async function refreshSummary() {
    const request = ++sequence;
    summaryRequest = request;
    const summary = await loadServiceWorkspaceSummary(folder).catch(() => null);
    if (!active || request !== summaryRequest) return;
    applySummary(summary, request);
    return summary;
  }

  async function readFiles(request = ++sequence) {
    filesRequest = request;
    const snapshot = await loadServiceWorkspaceFiles(folder);
    return { ...snapshot, request };
  }

  function applyFiles(
    snapshot: ServiceWorkspaceFilesData & { request: number },
  ) {
    const { request } = snapshot;
    if (!active || request !== filesRequest) return;
    applyWorkspace(snapshot.workspace, request);
    applyInstances(snapshot.instances, request);
    state.fileTree = snapshot.fileTree;
    state.panelsUnavailable.fileTree = false;
    state.workspaceRefreshFailed = false;
  }

  function markFilesUnavailable() {
    // A failed reconciliation must not lose its retry button to a pre-commit read.
    filesRequest = ++sequence;
    state.workspaceRefreshFailed = true;
  }

  async function refreshFiles() {
    const request = ++sequence;
    try {
      applyFiles(await readFiles(request));
    } catch {
      if (active && request === filesRequest) markFilesUnavailable();
    }
  }

  let stopPolling: (() => void) | undefined;
  function poll(operationId = "") {
    stopPolling?.();
    if (operationId) state.lastAccepted = operationId;
    stopPolling = startPolling(
      async () => {
        const summary = await refreshSummary();
        if (
          operationId &&
          summary?.actionable &&
          !summary.actionable.some(
            (task) =>
              task.taskId === operationId &&
              (task.status === "pending" || task.status === "running"),
          )
        ) {
          operationId = "";
        }
      },
      {
        runImmediately: !!operationId,
        intervalMs: () => {
          if (operationId) return state.summaryUnavailable ? 4000 : 2500;
          return hasActiveOperations(
            [...state.actionable, ...state.tasks].map((task) => task.status),
          )
            ? 5000
            : 30000;
        },
      },
    );
  }

  onMount(() => {
    poll();
    return () => {
      active = false;
      stopPolling?.();
    };
  });
  return {
    state,
    applyWorkspace,
    refreshSummary,
    readFiles,
    applyFiles,
    refreshFiles,
    markFilesUnavailable,
    loadInstanceContainers,
    poll,
  };
}
