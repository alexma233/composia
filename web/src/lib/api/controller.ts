import {
  serviceConsistency,
  type ServiceConsistency,
  type ServiceConsistencyResponse,
} from "../service-consistency.ts";
import { ControllerRpcError, controllerRpcCall } from "./controller-rpc.ts";

export { ControllerRpcError };

type RpcRequest = Record<string, unknown>;

const controllerRpcBasePath = "/api/controller";

export function controllerProcedure(path: string): string {
  return `${controllerRpcBasePath}${path}`;
}

export type PaginatedResult<T> = {
  items: T[];
  totalCount: number;
};

export type Capability = {
  enabled: boolean;
  reasonCode: string;
};

export type GlobalCapabilities = {
  backup: Capability;
  dns: Capability;
  secrets: Capability;
  rusticMaintenance: Capability;
};

export type SystemCapabilities = {
  global: GlobalCapabilities;
};

export type ServiceActionCapabilities = {
  update: Capability;
  restart: Capability;
  imageCheck: Capability;
  backup: Capability;
  restore: Capability;
  migrate: Capability;
  migrateConfigOnly: boolean;
  dnsUpdate: Capability;
  caddySync: Capability;
  cloudflareTunnelSync: Capability;
};

export type NodeActionCapabilities = {
  caddySync: Capability;
  caddyReload: Capability;
  rusticMaintenance: Capability;
};

export type BackupActionCapabilities = {
  restore: Capability;
};

export type SystemStatus = {
  version: string;
  configuredNodeCount?: number | string;
  onlineNodeCount?: number | string;
  serviceCount?: number | string;
  runningServiceCount?: number | string;
};

export type GitConfigSummary = {
  remoteUrl: string;
  branch: string;
  pullInterval: string;
  hasAuth: boolean;
  authorName: string;
  authorEmail: string;
};

export type NodeConfigSummary = {
  id: string;
  displayName: string;
  enabled: boolean;
  publicIpv4: string;
  publicIpv6: string;
};

export type AccessTokenSummary = {
  name: string;
  enabled: boolean;
  comment: string;
};

export type CurrentConfig = {
  listenAddr: string;
  git?: GitConfigSummary;
  nodes: NodeConfigSummary[];
  accessTokens: AccessTokenSummary[];
};

export type EditableControllerConfig = {
  yaml: string;
  revision: string;
};

export type ServiceSummary = {
  name: string;
  folder?: string;
  isDeclared: boolean;
  runtimeStatus: string;
  updatedAt: string;
  instanceCount: number;
  runningCount: number;
  targetNodeCount: number;
};

export type ServiceWorkspaceSummary = {
  folder: string;
  displayName: string;
  serviceName: string;
  hasMeta: boolean;
  isDeclared: boolean;
  runtimeStatus: string;
  updatedAt: string;
  nodes: string[];
  enabled: boolean;
  actions: ServiceActionCapabilities;
};

export type ServiceInstanceSummary = {
  serviceName: string;
  nodeId: string;
  runtimeStatus: string;
  updatedAt: string;
  isDeclared: boolean;
  version: {
    status: string;
    desiredFingerprint: string;
    appliedFingerprint: string;
    appliedRevision: string;
  };
  actions: ServiceActionCapabilities;
  consistency: ServiceConsistency;
};

export type ServiceContainerSummary = {
  containerId: string;
  name: string;
  image: string;
  state: string;
  status: string;
  created: string;
  composeProject: string;
  composeService: string;
};

export type ServiceInstanceDetail = ServiceInstanceSummary & {
  containers: ServiceContainerSummary[];
};

export type NodeSummary = {
  nodeId: string;
  displayName: string;
  enabled: boolean;
  isOnline: boolean;
  lastHeartbeat: string;
  actions: NodeActionCapabilities;
};

export type TaskSummary = {
  totalCount: number;
  succeededCount: number;
  failedCount: number;
  round: number;
  retry: Capability;
  taskId: string;
  type: string;
  status: string;
  serviceName: string;
  nodeId: string;
  createdAt: string;
};

export type TaskStepSummary = {
  taskId: string;
  stepName: string;
  status: string;
  startedAt: string;
  finishedAt: string;
  steps: TaskStepSummary[];
};

export type TaskDetail = TaskSummary & {
  restore?: {
    mode: string;
    action: string;
    phase: string;
    targets: Record<string, string>;
    backupIds: string[];
    sourceRevision: string;
    previousRevision: string;
  };
  migration?: {
    sourceNodeId: string;
    targetNodeId: string;
    sourceRuntime: string;
    targetRuntime: string;
    sourceGuarded: boolean;
    targetMayHaveWrites: boolean;
    configOnly: boolean;
    reconciledBy: string;
    resumeSource: Capability;
    acknowledgeMigration: Capability;
  };
  operationId: string;
  originalRevision: string;
  attempts: TaskDetail[];
  nodes: { nodeId: string; attempts: TaskDetail[] }[];
  source: string;
  startedAt: string;
  finishedAt: string;
  repoRevision: string;
  errorSummary: string;
  triggeredBy: string;
  resultRevision: string;
  attemptOfTaskId: string;
  steps: TaskStepSummary[];
};

export type NodeDockerStats = {
  containersTotal: number;
  containersRunning: number;
  containersStopped: number;
  containersPaused: number;
  images: number;
  networks: number;
  volumes: number;
  volumesSizeBytes: number;
  disksUsageBytes: number;
  dockerServerVersion: string;
};

export type ServiceDetail = {
  name: string;
  runtimeStatus: string;
  updatedAt: string;
  nodes: string[];
  enabled: boolean;
  directory: string;
  instances: ServiceInstanceDetail[];
  actions: ServiceActionCapabilities;
};

export type TaskActionResult = {
  operationId: string;
  taskId: string;
  status: string;
  repoRevision: string;
};

export type ServiceActionResult = {
  tasks: TaskActionResult[];
  repoWrite?: RepoWriteResult;
};

export type ImageUpdateCheckSummary = {
  serviceName: string;
  nodeId: string;
  imageName: string;
  imageRef: string;
  policyType: string;
  currentValue: string;
  currentTag: string;
  currentDigest: string;
  candidateTag: string;
  candidateDigest: string;
  candidateTags: string[];
  updateAvailable: boolean;
  checkStatus: string;
  errorSummary: string;
  checkedAt: string;
};

export type ImageUpdateSelection = {
  imageName: string;
  targetTag?: string;
  useDetected?: boolean;
};

export type ContainerRemoveOptions = {
  force?: boolean;
  removeVolumes?: boolean;
};

export type ServiceAction =
  | "deploy"
  | "update"
  | "stop"
  | "restart"
  | "backup"
  | "image_check"
  | "dns_update"
  | "caddy_sync"
  | "cloudflare_tunnel_sync";

export type ComposeRecreateMode = "auto" | "no_recreate" | "force_recreate";

export async function migrateService(
  serviceName: string,
  sourceNodeId: string,
  targetNodeId: string,
): Promise<TaskActionResult> {
  return callTaskAction(
    controllerProcedure(
      "/composia.controller.v1.ServiceCommandService/MigrateService",
    ),
    { serviceName, sourceNodeId, targetNodeId },
  );
}

export type BackupSummary = {
  backupId: string;
  taskId: string;
  serviceName: string;
  nodeId: string;
  dataName: string;
  status: string;
  startedAt: string;
  finishedAt: string;
};

export type RestoreSelection = {
  nodeId: string;
  mode: string;
  additionalBackupIds: string[];
};

type RestoreTarget = {
  nodeId: string;
  appliedRevision: string;
  appliedFingerprint: string;
  modeRequired: boolean;
  modes: string[];
  additionalItems: { backupId: string; dataName: string; modes: string[] }[];
};

export type BackupDetail = BackupSummary & {
  sourceRevision: string;
  sourceFingerprint: string;
  sourceStrategy: string;
  restoreTargets: RestoreTarget[];
  artifactRef: string;
  errorSummary: string;
  actions: BackupActionCapabilities;
};

export type RepoFileEntry = {
  path: string;
  name: string;
  isDir: boolean;
  size: number;
};

export type RepoFileContent = {
  path: string;
  content: string;
  size: number;
};

export type RepoHead = {
  branch: string;
  headRevision: string;
  cleanWorktree: boolean;
  hasRemote: boolean;
  syncStatus: string;
  lastSyncError: string;
  lastSuccessfulPullAt: string;
};

export type RepoWriteResult = {
  commitId: string;
  syncStatus: string;
  pushError: string;
  lastSuccessfulPullAt: string;
};

export type RepoSyncResult = {
  headRevision: string;
  branch: string;
  syncStatus: string;
  lastSyncError: string;
  lastSuccessfulPullAt: string;
};

export type RepoCommitSummary = {
  commitId: string;
  subject: string;
  committedAt: string;
};

type CapabilityInput = {
  enabled?: unknown;
  reasonCode?: unknown;
  reason_code?: unknown;
};

function parseCapability(capability?: CapabilityInput | null): Capability {
  return {
    enabled: capability?.enabled === true,
    reasonCode: normalizeCapabilityReasonCode(
      capability?.reasonCode ?? capability?.reason_code,
    ),
  };
}

function normalizeEnumSuffix(prefix: string, value: unknown): string {
  if (typeof value !== "string") {
    return "";
  }
  const normalized = value.trim();
  if (!normalized) {
    return "";
  }
  if (normalized.startsWith(prefix)) {
    return normalized.slice(prefix.length).toLowerCase();
  }
  return normalized.toLowerCase();
}

function normalizeTaskStatus(value: unknown): string {
  return normalizeEnumSuffix("TASK_STATUS_", value);
}

function normalizeTaskType(value: unknown): string {
  return normalizeEnumSuffix("TASK_TYPE_", value);
}

function normalizeTaskSource(value: unknown): string {
  return normalizeEnumSuffix("TASK_SOURCE_", value);
}

function normalizeTaskStepName(value: unknown): string {
  return normalizeEnumSuffix("TASK_STEP_NAME_", value);
}

function normalizeCapabilityReasonCode(value: unknown): string {
  return normalizeEnumSuffix("CAPABILITY_REASON_CODE_", value);
}

function encodeTaskStatus(value: string): string {
  return `TASK_STATUS_${value.trim().toUpperCase()}`;
}

function encodeTaskType(value: string): string {
  return `TASK_TYPE_${value.trim().toUpperCase()}`;
}

export type TaskDecision = "approve" | "rollback" | "acknowledge_migration_reconciled";

type ServiceActionsResponse = Partial<Record<
  Exclude<keyof ServiceActionCapabilities, "migrateConfigOnly"> | "image_check" | "dns_update" | "caddy_sync" | "cloudflare_tunnel_sync",
  CapabilityInput
>> & { migrateConfigOnly?: boolean; migrate_config_only?: boolean };

function parseServiceActionCapabilities(actions?: ServiceActionsResponse): ServiceActionCapabilities {
  return {
    update: parseCapability(actions?.update),
    restart: parseCapability(actions?.restart),
    imageCheck: parseCapability(actions?.imageCheck ?? actions?.image_check),
    backup: parseCapability(actions?.backup),
    restore: parseCapability(actions?.restore),
    migrate: parseCapability(actions?.migrate),
    migrateConfigOnly: actions?.migrateConfigOnly ?? actions?.migrate_config_only ?? false,
    dnsUpdate: parseCapability(actions?.dnsUpdate ?? actions?.dns_update),
    caddySync: parseCapability(actions?.caddySync ?? actions?.caddy_sync),
    cloudflareTunnelSync: parseCapability(
      actions?.cloudflareTunnelSync ?? actions?.cloudflare_tunnel_sync,
    ),
  };
}

function parseNodeActionCapabilities(
  actions?: {
    caddySync?: {
      enabled?: unknown;
      reasonCode?: unknown;
      reason_code?: unknown;
    };
    caddy_sync?: {
      enabled?: unknown;
      reasonCode?: unknown;
      reason_code?: unknown;
    };
    caddyReload?: {
      enabled?: unknown;
      reasonCode?: unknown;
      reason_code?: unknown;
    };
    caddy_reload?: {
      enabled?: unknown;
      reasonCode?: unknown;
      reason_code?: unknown;
    };
    rusticMaintenance?: {
      enabled?: unknown;
      reasonCode?: unknown;
      reason_code?: unknown;
    };
    rustic_maintenance?: {
      enabled?: unknown;
      reasonCode?: unknown;
      reason_code?: unknown;
    };
  } | null,
): NodeActionCapabilities {
  return {
    caddySync: parseCapability(actions?.caddySync ?? actions?.caddy_sync),
    caddyReload: parseCapability(actions?.caddyReload ?? actions?.caddy_reload),
    rusticMaintenance: parseCapability(
      actions?.rusticMaintenance ?? actions?.rustic_maintenance,
    ),
  };
}

function parseBackupActionCapabilities(
  actions?: {
    restore?: {
      enabled?: unknown;
      reasonCode?: unknown;
      reason_code?: unknown;
    };
  } | null,
): BackupActionCapabilities {
  return {
    restore: parseCapability(actions?.restore),
  };
}

function parseGlobalCapabilities(
  global?: {
    backup?: { enabled?: unknown; reasonCode?: unknown; reason_code?: unknown };
    dns?: { enabled?: unknown; reasonCode?: unknown; reason_code?: unknown };
    secrets?: {
      enabled?: unknown;
      reasonCode?: unknown;
      reason_code?: unknown;
    };
    rusticMaintenance?: {
      enabled?: unknown;
      reasonCode?: unknown;
      reason_code?: unknown;
    };
    rustic_maintenance?: {
      enabled?: unknown;
      reasonCode?: unknown;
      reason_code?: unknown;
    };
  } | null,
): GlobalCapabilities {
  return {
    backup: parseCapability(global?.backup),
    dns: parseCapability(global?.dns),
    secrets: parseCapability(global?.secrets),
    rusticMaintenance: parseCapability(
      global?.rusticMaintenance ?? global?.rustic_maintenance,
    ),
  };
}

export async function loadSystemStatus(): Promise<SystemStatus> {
  return rpcCall<SystemStatus>(
    controllerProcedure(
      "/composia.controller.v1.SystemService/GetSystemStatus",
    ),
    {},
  );
}

export async function loadCurrentConfig(): Promise<CurrentConfig> {
  const response = await rpcCall<{
    listenAddr?: string;
    listen_addr?: string;
    git?: {
      remoteUrl?: string;
      remote_url?: string;
      branch?: string;
      pullInterval?: string;
      pull_interval?: string;
      hasAuth?: boolean;
      has_auth?: boolean;
      authorName?: string;
      author_name?: string;
      authorEmail?: string;
      author_email?: string;
    };
    nodes?: Array<{
      id?: string;
      displayName?: string;
      display_name?: string;
      enabled?: boolean;
      publicIpv4?: string;
      public_ipv4?: string;
      publicIpv6?: string;
      public_ipv6?: string;
    }>;
    accessTokens?: Array<{
      name?: string;
      enabled?: boolean;
      comment?: string;
    }>;
    access_tokens?: Array<{
      name?: string;
      enabled?: boolean;
      comment?: string;
    }>;
  }>(
    controllerProcedure(
      "/composia.controller.v1.SystemService/GetCurrentConfig",
    ),
    {},
  );

  const rawGit = response.git;
  const rawTokens = response.accessTokens ?? response.access_tokens;

  return {
    listenAddr: response.listenAddr ?? response.listen_addr ?? "",
    git: rawGit
      ? {
          remoteUrl: rawGit.remoteUrl ?? rawGit.remote_url ?? "",
          branch: rawGit.branch ?? "",
          pullInterval: rawGit.pullInterval ?? rawGit.pull_interval ?? "",
          hasAuth: rawGit.hasAuth ?? rawGit.has_auth ?? false,
          authorName: rawGit.authorName ?? rawGit.author_name ?? "",
          authorEmail: rawGit.authorEmail ?? rawGit.author_email ?? "",
        }
      : undefined,
    nodes: (response.nodes ?? []).map((node) => ({
      id: node.id ?? "",
      displayName: node.displayName ?? node.display_name ?? "",
      enabled: node.enabled ?? false,
      publicIpv4: node.publicIpv4 ?? node.public_ipv4 ?? "",
      publicIpv6: node.publicIpv6 ?? node.public_ipv6 ?? "",
    })),
    accessTokens: (rawTokens ?? []).map((token) => ({
      name: token.name ?? "",
      enabled: token.enabled ?? false,
      comment: token.comment ?? "",
    })),
  };
}

export async function reloadControllerConfig(): Promise<{ accepted: boolean }> {
  return rpcCall<{ accepted: boolean }>(
    controllerProcedure(
      "/composia.controller.v1.SystemService/ReloadControllerConfig",
    ),
    {},
  );
}

export async function loadEditableControllerConfig(): Promise<EditableControllerConfig> {
  const response = await rpcCall<{
    yaml?: string;
    revision?: string;
  }>(
    controllerProcedure(
      "/composia.controller.v1.ControllerConfigService/GetEditableConfig",
    ),
    {},
  );
  return { yaml: response.yaml ?? "", revision: response.revision ?? "" };
}

export async function updateEditableControllerConfig(
  yaml: string,
  baseRevision: string,
): Promise<{ revision: string }> {
  const response = await rpcCall<{ revision?: string }>(
    controllerProcedure(
      "/composia.controller.v1.ControllerConfigService/UpdateEditableConfig",
    ),
    { yaml, baseRevision },
  );
  return { revision: response.revision ?? "" };
}

export async function loadSystemCapabilities(): Promise<SystemCapabilities> {
  const response = await rpcCall<{
    global?: {
      backup?: {
        enabled?: unknown;
        reasonCode?: unknown;
        reason_code?: unknown;
      };
      dns?: { enabled?: unknown; reasonCode?: unknown; reason_code?: unknown };
      secrets?: {
        enabled?: unknown;
        reasonCode?: unknown;
        reason_code?: unknown;
      };
      rusticMaintenance?: {
        enabled?: unknown;
        reasonCode?: unknown;
        reason_code?: unknown;
      };
      rustic_maintenance?: {
        enabled?: unknown;
        reasonCode?: unknown;
        reason_code?: unknown;
      };
    };
  }>(
    controllerProcedure(
      "/composia.controller.v1.SystemService/GetCapabilities",
    ),
    {},
  );
  return {
    global: parseGlobalCapabilities(response.global),
  };
}

export async function loadServices(
  page = 1,
  pageSize = 50,
): Promise<PaginatedResult<ServiceSummary>> {
  const response = await rpcCall<{
    services?: Array<
      ServiceSummary & {
        instance_count?: number;
        running_count?: number;
        target_node_count?: number;
      }
    >;
    totalCount?: number;
  }>(
    controllerProcedure(
      "/composia.controller.v1.ServiceQueryService/ListServices",
    ),
    { page, pageSize },
  );
  return {
    items: (response.services ?? []).map((service) => ({
      ...service,
      instanceCount: service.instanceCount ?? service.instance_count ?? 0,
      runningCount: service.runningCount ?? service.running_count ?? 0,
      targetNodeCount:
        service.targetNodeCount ?? service.target_node_count ?? 0,
    })),
    totalCount: response.totalCount ?? 0,
  };
}

type WorkspaceResponse = {
  folder: string;
  displayName?: string;
  display_name?: string;
  serviceName?: string;
  service_name?: string;
  hasMeta?: boolean;
  has_meta?: boolean;
  isDeclared?: boolean;
  is_declared?: boolean;
  runtimeStatus?: string;
  runtime_status?: string;
  updatedAt?: string;
  updated_at?: string;
  nodes?: string[];
  enabled?: boolean;
  actions?: ServiceActionsResponse;
};

function parseWorkspace(workspace: WorkspaceResponse): ServiceWorkspaceSummary {
  return {
    folder: workspace.folder,
    displayName: workspace.displayName ?? workspace.display_name ?? workspace.folder,
    serviceName: workspace.serviceName ?? workspace.service_name ?? "",
    hasMeta: workspace.hasMeta ?? workspace.has_meta ?? false,
    isDeclared: workspace.isDeclared ?? workspace.is_declared ?? false,
    runtimeStatus: workspace.runtimeStatus ?? workspace.runtime_status ?? "unknown",
    updatedAt: workspace.updatedAt ?? workspace.updated_at ?? "",
    nodes: workspace.nodes ?? [],
    enabled: workspace.enabled ?? false,
    actions: parseServiceActionCapabilities(workspace.actions),
  };
}

export async function loadServiceWorkspaces(): Promise<ServiceWorkspaceSummary[]> {
  const response = await rpcCall<{ workspaces?: WorkspaceResponse[] }>(
    controllerProcedure("/composia.controller.v1.ServiceQueryService/ListServiceWorkspaces"),
    {},
  );
  return (response.workspaces ?? []).map(parseWorkspace);
}

export async function loadServiceWorkspace(
  folder: string,
): Promise<ServiceWorkspaceSummary | null> {
  const response = await rpcCall<{ workspace?: WorkspaceResponse }>(
    controllerProcedure("/composia.controller.v1.ServiceQueryService/GetServiceWorkspace"),
    { folder },
  );
  return response.workspace ? parseWorkspace(response.workspace) : null;
}

export async function loadNodes(): Promise<NodeSummary[]> {
  const response = await rpcCall<{
    nodes?: Array<{
      nodeId?: string;
      node_id?: string;
      displayName?: string;
      display_name?: string;
      enabled?: boolean;
      isOnline?: boolean;
      is_online?: boolean;
      lastHeartbeat?: string;
      last_heartbeat?: string;
      actions?: {
        caddySync?: {
          enabled?: unknown;
          reasonCode?: unknown;
          reason_code?: unknown;
        };
        caddy_sync?: {
          enabled?: unknown;
          reasonCode?: unknown;
          reason_code?: unknown;
        };
        caddyReload?: {
          enabled?: unknown;
          reasonCode?: unknown;
          reason_code?: unknown;
        };
        caddy_reload?: {
          enabled?: unknown;
          reasonCode?: unknown;
          reason_code?: unknown;
        };
        rusticMaintenance?: {
          enabled?: unknown;
          reasonCode?: unknown;
          reason_code?: unknown;
        };
        rustic_maintenance?: {
          enabled?: unknown;
          reasonCode?: unknown;
          reason_code?: unknown;
        };
      };
    }>;
  }>(
    controllerProcedure("/composia.controller.v1.NodeQueryService/ListNodes"),
    {},
  );
  return (response.nodes ?? []).map((node) => ({
    nodeId: node.nodeId ?? node.node_id ?? "",
    displayName:
      node.displayName ??
      node.display_name ??
      node.nodeId ??
      node.node_id ??
      "",
    enabled: node.enabled ?? false,
    isOnline: node.isOnline ?? node.is_online ?? false,
    lastHeartbeat: node.lastHeartbeat ?? node.last_heartbeat ?? "",
    actions: parseNodeActionCapabilities(node.actions),
  }));
}

export type TaskFilter = {
  actionableOnly?: boolean;
  serviceName?: string[];
  nodeId?: string[];
  status?: string[];
  type?: string[];
  excludeServiceName?: string[];
  excludeNodeId?: string[];
  excludeStatus?: string[];
  excludeType?: string[];
};

export type BackupFilter = {
  serviceName?: string[];
  status?: string[];
  dataName?: string[];
  nodeId?: string[];
  excludeServiceName?: string[];
  excludeStatus?: string[];
  excludeDataName?: string[];
  excludeNodeId?: string[];
};

type TaskSummaryResponse = {
  taskId?: string;
  task_id?: string;
  type?: unknown;
  status?: unknown;
  serviceName?: string;
  service_name?: string;
  nodeId?: string;
  node_id?: string;
  createdAt?: string;
  created_at?: string;
  totalCount?: number;
  total_count?: number;
  succeededCount?: number;
  succeeded_count?: number;
  failedCount?: number;
  failed_count?: number;
  round?: number;
  retry?: CapabilityInput;
};

function normalizeTaskSummary(task: TaskSummaryResponse): TaskSummary {
  return {
    taskId: task.taskId ?? task.task_id ?? "",
    type: normalizeTaskType(task.type),
    status: normalizeTaskStatus(task.status),
    serviceName: task.serviceName ?? task.service_name ?? "",
    nodeId: task.nodeId ?? task.node_id ?? "",
    createdAt: task.createdAt ?? task.created_at ?? "",
    totalCount: task.totalCount ?? task.total_count ?? 1,
    succeededCount: task.succeededCount ?? task.succeeded_count ?? 0,
    failedCount: task.failedCount ?? task.failed_count ?? 0,
    round: task.round ?? 1,
    retry: parseCapability(task.retry),
  };
}

export async function loadTasks(
  page = 1,
  pageSize = 50,
  filter?: TaskFilter,
): Promise<PaginatedResult<TaskSummary>> {
  const response = await rpcCall<{
    tasks?: TaskSummaryResponse[];
    totalCount?: number;
  }>(controllerProcedure("/composia.controller.v1.TaskService/ListTasks"), {
    page,
    pageSize,
    actionableOnly: filter?.actionableOnly,
    status: (filter?.status ?? []).map(encodeTaskStatus),
    service_name: filter?.serviceName ?? [],
    node_id: filter?.nodeId ?? [],
    type: (filter?.type ?? []).map(encodeTaskType),
    exclude_status: (filter?.excludeStatus ?? []).map(encodeTaskStatus),
    exclude_service_name: filter?.excludeServiceName ?? [],
    exclude_node_id: filter?.excludeNodeId ?? [],
    exclude_type: (filter?.excludeType ?? []).map(encodeTaskType),
  });
  return {
    items: (response.tasks ?? []).map(normalizeTaskSummary),
    totalCount: response.totalCount ?? 0,
  };
}

export async function loadTaskLists(page: number, filter: TaskFilter) {
  // The controller returns all actionable operations regardless of history pagination.
  const [history, actionable] = await Promise.all([
    loadTasks(page, 20, filter).catch(() => null),
    loadTasks(1, 0, { ...filter, actionableOnly: true }).catch(() => null),
  ]);
  const pinned = new Set(actionable?.items.map((task) => task.taskId));
  return {
    actionable: actionable?.items,
    tasks: history?.items.filter((task) => !pinned.has(task.taskId)),
    totalCount: history?.totalCount,
  };
}

export async function loadBackups(
  page = 1,
  pageSize = 100,
  filter?: BackupFilter,
): Promise<PaginatedResult<BackupSummary>> {
  const response = await rpcCall<{
    backups?: BackupSummary[];
    totalCount?: number;
  }>(
    controllerProcedure(
      "/composia.controller.v1.BackupQueryService/ListBackups",
    ),
    {
      page,
      pageSize,
      service_name: filter?.serviceName ?? [],
      status: filter?.status ?? [],
      data_name: filter?.dataName ?? [],
      node_id: filter?.nodeId ?? [],
      exclude_service_name: filter?.excludeServiceName ?? [],
      exclude_status: filter?.excludeStatus ?? [],
      exclude_data_name: filter?.excludeDataName ?? [],
      exclude_node_id: filter?.excludeNodeId ?? [],
    },
  );
  return {
    items: response.backups ?? [],
    totalCount: response.totalCount ?? 0,
  };
}

type RestoreTargetResponse = Partial<Omit<RestoreTarget, "additionalItems">> & {
  node_id?: string;
  applied_revision?: string;
  applied_fingerprint?: string;
  mode_required?: boolean;
  additionalItems?: RestoreItemResponse[];
  additional_items?: RestoreItemResponse[];
};

type RestoreItemResponse = Partial<RestoreTarget["additionalItems"][number]> & {
  backup_id?: string;
  data_name?: string;
};

export async function loadBackupDetail(
  backupId: string,
): Promise<BackupDetail> {
  const response = await rpcCall<{
    backupId?: string;
    backup_id?: string;
    sourceRevision?: string;
    source_revision?: string;
    sourceFingerprint?: string;
    source_fingerprint?: string;
    sourceStrategy?: string;
    source_strategy?: string;
    restoreTargets?: RestoreTargetResponse[];
    restore_targets?: RestoreTargetResponse[];
    taskId?: string;
    task_id?: string;
    serviceName?: string;
    service_name?: string;
    dataName?: string;
    data_name?: string;
    nodeId?: string;
    node_id?: string;
    status?: string;
    startedAt?: string;
    started_at?: string;
    finishedAt?: string;
    finished_at?: string;
    artifactRef?: string;
    artifact_ref?: string;
    errorSummary?: string;
    error_summary?: string;
    actions?: {
      restore?: {
        enabled?: unknown;
        reasonCode?: unknown;
        reason_code?: unknown;
      };
    };
  }>(
    controllerProcedure("/composia.controller.v1.BackupQueryService/GetBackup"),
    { backupId },
  );
  return {
    backupId: response.backupId ?? response.backup_id ?? backupId,
    taskId: response.taskId ?? response.task_id ?? "",
    serviceName: response.serviceName ?? response.service_name ?? "",
    dataName: response.dataName ?? response.data_name ?? "",
    nodeId: response.nodeId ?? response.node_id ?? "",
    status: response.status ?? "",
    startedAt: response.startedAt ?? response.started_at ?? "",
    finishedAt: response.finishedAt ?? response.finished_at ?? "",
    artifactRef: response.artifactRef ?? response.artifact_ref ?? "",
    errorSummary: response.errorSummary ?? response.error_summary ?? "",
    sourceRevision: response.sourceRevision ?? response.source_revision ?? "",
    sourceFingerprint: response.sourceFingerprint ?? response.source_fingerprint ?? "",
    sourceStrategy: response.sourceStrategy ?? response.source_strategy ?? "",
    restoreTargets: (response.restoreTargets ?? response.restore_targets ?? []).map((target) => ({
      nodeId: target.nodeId ?? target.node_id ?? "",
      appliedRevision: target.appliedRevision ?? target.applied_revision ?? "",
      appliedFingerprint: target.appliedFingerprint ?? target.applied_fingerprint ?? "",
      modeRequired: target.modeRequired ?? target.mode_required ?? false,
      modes: (target.modes ?? []).filter((mode) => mode === "backup_config" || mode === "data_only"),
      additionalItems: (target.additionalItems ?? target.additional_items ?? []).map((item) => ({
        backupId: item.backupId ?? item.backup_id ?? "",
        dataName: item.dataName ?? item.data_name ?? "",
        modes: item.modes ?? [],
      })),
    })),
    actions: parseBackupActionCapabilities(response.actions),
  };
}

export async function restoreBackup(
  backupId: string,
  selection: RestoreSelection,
): Promise<TaskActionResult> {
  return callTaskAction(
    controllerProcedure(
      "/composia.controller.v1.BackupCommandService/RestoreBackup",
    ),
    { backupId, ...selection },
  );
}

export async function loadRepoHead(): Promise<RepoHead> {
  return rpcCall<RepoHead>(
    controllerProcedure("/composia.controller.v1.RepoQueryService/GetRepoHead"),
    {},
  );
}

export async function listRepoCommits(
  pageSize: number,
  cursor = "",
): Promise<{ commits: RepoCommitSummary[]; nextCursor: string }> {
  const response = await rpcCall<{
    commits?: RepoCommitSummary[];
    nextCursor?: string;
    next_cursor?: string;
  }>(
    controllerProcedure(
      "/composia.controller.v1.RepoQueryService/ListRepoCommits",
    ),
    { pageSize, cursor },
  );
  return {
    commits: response.commits ?? [],
    nextCursor: response.nextCursor ?? response.next_cursor ?? "",
  };
}

export async function loadRepoEntries(
  path = "",
  options: { recursive?: boolean } = {},
): Promise<RepoFileEntry[]> {
  const response = await rpcCall<{ entries?: RepoFileEntry[] }>(
    controllerProcedure(
      "/composia.controller.v1.RepoQueryService/ListRepoFiles",
    ),
    { path, recursive: options.recursive ?? false },
  );
  return response.entries ?? [];
}

export async function loadRepoFile(path: string): Promise<RepoFileContent> {
  return rpcCall<RepoFileContent>(
    controllerProcedure("/composia.controller.v1.RepoQueryService/GetRepoFile"),
    { path },
  );
}

export async function updateRepoFiles(
  files: { path: string; content: string }[],
  baseRevision: string,
): Promise<RepoWriteResult> {
  return rpcCall<RepoWriteResult>(
    controllerProcedure("/composia.controller.v1.RepoCommandService/UpdateRepoFile"),
    files.length === 1
      ? { ...files[0], baseRevision, commitMessage: "" }
      : { files, baseRevision, commitMessage: "" },
  );
}

export async function createRepoFile(
  path: string,
  content: string,
  baseRevision: string,
): Promise<RepoWriteResult> {
  return rpcCall<RepoWriteResult>(
    controllerProcedure("/composia.controller.v1.RepoCommandService/CreateRepoFile"),
    { path, content, baseRevision },
  );
}

export async function createRepoServiceFolder(path: string, baseRevision: string) {
  return rpcCall<RepoWriteResult>(
    controllerProcedure("/composia.controller.v1.RepoCommandService/CreateRepoServiceFolder"),
    { path, baseRevision },
  );
}

export async function createRepoDirectory(
  path: string,
  baseRevision: string,
  commitMessage = "",
): Promise<RepoWriteResult> {
  return rpcCall<RepoWriteResult>(
    controllerProcedure(
      "/composia.controller.v1.RepoCommandService/CreateRepoDirectory",
    ),
    { path, baseRevision, commitMessage },
  );
}

export async function moveRepoPath(
  sourcePath: string,
  destinationPath: string,
  baseRevision: string,
  commitMessage = "",
): Promise<RepoWriteResult> {
  return rpcCall<RepoWriteResult>(
    controllerProcedure(
      "/composia.controller.v1.RepoCommandService/MoveRepoPath",
    ),
    { sourcePath, destinationPath, baseRevision, commitMessage },
  );
}

export async function deleteRepoPath(
  path: string,
  baseRevision: string,
  commitMessage = "",
): Promise<RepoWriteResult> {
  return rpcCall<RepoWriteResult>(
    controllerProcedure(
      "/composia.controller.v1.RepoCommandService/DeleteRepoPath",
    ),
    { path, baseRevision, commitMessage },
  );
}

export async function syncRepo(): Promise<RepoSyncResult> {
  return rpcCall<RepoSyncResult>(
    controllerProcedure("/composia.controller.v1.RepoCommandService/SyncRepo"),
    {},
  );
}

type InstanceResponse = {
  serviceName?: string;
  service_name?: string;
  nodeId?: string;
  node_id?: string;
  runtimeStatus?: string;
  runtime_status?: string;
  updatedAt?: string;
  updated_at?: string;
  isDeclared?: boolean;
  is_declared?: boolean;
  consistency?: ServiceConsistencyResponse;
  version?: Partial<ServiceInstanceSummary["version"]> & {
    desired_fingerprint?: string;
    applied_fingerprint?: string;
    applied_revision?: string;
  };
  actions?: ServiceActionsResponse;
  containers?: Array<{
    containerId?: string;
    container_id?: string;
    name?: string;
    image?: string;
    state?: string;
    status?: string;
    created?: string;
    composeProject?: string;
    compose_project?: string;
    composeService?: string;
    compose_service?: string;
  }>;
};

function normalizeInstance(instance: InstanceResponse, serviceName: string, nodeId = ""): ServiceInstanceDetail {
  const version = instance.version;
  return {
    serviceName: instance.serviceName ?? instance.service_name ?? serviceName,
    nodeId: instance.nodeId ?? instance.node_id ?? nodeId,
    runtimeStatus:
      instance.runtimeStatus ?? instance.runtime_status ?? "unknown",
    updatedAt: instance.updatedAt ?? instance.updated_at ?? "",
    isDeclared: instance.isDeclared ?? instance.is_declared ?? false,
    version: {
      status: version?.status ?? "unknown",
      desiredFingerprint: version?.desiredFingerprint ?? version?.desired_fingerprint ?? "",
      appliedFingerprint: version?.appliedFingerprint ?? version?.applied_fingerprint ?? "",
      appliedRevision: version?.appliedRevision ?? version?.applied_revision ?? "",
    },
    actions: parseServiceActionCapabilities(instance.actions),
    consistency: serviceConsistency(instance.consistency),
    containers: (instance.containers ?? []).map((container) => ({
      containerId: container.containerId ?? container.container_id ?? "",
      name: container.name ?? "",
      image: container.image ?? "",
      state: container.state ?? "unknown",
      status: container.status ?? "",
      created: container.created ?? "",
      composeProject:
        container.composeProject ?? container.compose_project ?? "",
      composeService:
        container.composeService ?? container.compose_service ?? "",
    })),
  };
}

export async function loadServiceInstances(
  serviceName: string,
): Promise<ServiceInstanceDetail[]> {
  const response = await rpcCall<{ instances?: InstanceResponse[] }>(
    controllerProcedure(
      "/composia.controller.v1.ServiceInstanceService/ListServiceInstances",
    ),
    { serviceName },
  );
  return (response.instances ?? []).map((instance) => normalizeInstance(instance, serviceName));
}

export async function loadServiceInstance(
  serviceName: string,
  nodeId: string,
  includeContainers = false,
): Promise<ServiceInstanceDetail | null> {
  const response = await rpcCall<{ instance?: InstanceResponse }>(
    controllerProcedure(
      "/composia.controller.v1.ServiceInstanceService/GetServiceInstance",
    ),
    { serviceName, nodeId, includeContainers },
  );
  return response.instance ? normalizeInstance(response.instance, serviceName, nodeId) : null;
}

export async function runServiceAction(
  serviceName: string,
  action: ServiceAction,
  options: {
    nodeIds?: string[];
    dataNames?: string[];
    composeRecreateMode?: ComposeRecreateMode;
    imageUpdates?: ImageUpdateSelection[];
    useAllDetectedImageUpdates?: boolean;
    backupBeforeUpdate?: boolean;
    baseRevision?: string;
    commitMessage?: string;
  } = {},
): Promise<ServiceActionResult> {
  return callServiceAction(
    controllerProcedure(
      "/composia.controller.v1.ServiceCommandService/RunServiceAction",
    ),
    {
      serviceName,
      action: toServiceActionEnum(action),
      nodeIds: options.nodeIds ?? [],
      dataNames: options.dataNames ?? [],
      composeRecreateMode: toComposeRecreateModeEnum(
        options.composeRecreateMode ?? "auto",
      ),
      imageUpdates: (options.imageUpdates ?? []).map((update) => ({
        imageName: update.imageName,
        targetTag: update.targetTag ?? "",
        useDetected: update.useDetected ?? false,
      })),
      useAllDetectedImageUpdates: options.useAllDetectedImageUpdates ?? false,
      backupBeforeUpdate: options.backupBeforeUpdate,
      baseRevision: options.baseRevision ?? "",
      commitMessage: options.commitMessage ?? "",
    },
  );
}

export async function loadServiceImageUpdateChecks(
  serviceName: string,
  nodeId?: string,
): Promise<ImageUpdateCheckSummary[]> {
  const response = await rpcCall<{
    checks?: Array<{
      serviceName?: string;
      service_name?: string;
      nodeId?: string;
      node_id?: string;
      imageName?: string;
      image_name?: string;
      imageRef?: string;
      image_ref?: string;
      policyType?: string;
      policy_type?: string;
      currentValue?: string;
      current_value?: string;
      currentTag?: string;
      current_tag?: string;
      currentDigest?: string;
      current_digest?: string;
      candidateTag?: string;
      candidate_tag?: string;
      candidateDigest?: string;
      candidate_digest?: string;
      candidateTags?: string[];
      candidate_tags?: string[];
      updateAvailable?: boolean;
      update_available?: boolean;
      checkStatus?: string;
      check_status?: string;
      errorSummary?: string;
      error_summary?: string;
      checkedAt?: string;
      checked_at?: string;
    }>;
  }>(
    controllerProcedure(
      "/composia.controller.v1.ServiceQueryService/GetServiceImageUpdateChecks",
    ),
    { serviceName, nodeId: nodeId ?? "" },
  );
  return (response.checks ?? []).map((check) => ({
    serviceName: check.serviceName ?? check.service_name ?? serviceName,
    nodeId: check.nodeId ?? check.node_id ?? "",
    imageName: check.imageName ?? check.image_name ?? "",
    imageRef: check.imageRef ?? check.image_ref ?? "",
    policyType: check.policyType ?? check.policy_type ?? "",
    currentValue: check.currentValue ?? check.current_value ?? "",
    currentTag: check.currentTag ?? check.current_tag ?? "",
    currentDigest: check.currentDigest ?? check.current_digest ?? "",
    candidateTag: check.candidateTag ?? check.candidate_tag ?? "",
    candidateDigest: check.candidateDigest ?? check.candidate_digest ?? "",
    candidateTags: check.candidateTags ?? check.candidate_tags ?? [],
    updateAvailable: check.updateAvailable ?? check.update_available ?? false,
    checkStatus: check.checkStatus ?? check.check_status ?? "unknown",
    errorSummary: check.errorSummary ?? check.error_summary ?? "",
    checkedAt: check.checkedAt ?? check.checked_at ?? "",
  }));
}

export async function loadNodeDetail(
  nodeId: string,
): Promise<NodeSummary | null> {
  const response = await rpcCall<{
    node?: {
      nodeId?: string;
      node_id?: string;
      displayName?: string;
      display_name?: string;
      enabled?: boolean;
      isOnline?: boolean;
      is_online?: boolean;
      lastHeartbeat?: string;
      last_heartbeat?: string;
      actions?: {
        caddySync?: {
          enabled?: unknown;
          reasonCode?: unknown;
          reason_code?: unknown;
        };
        caddy_sync?: {
          enabled?: unknown;
          reasonCode?: unknown;
          reason_code?: unknown;
        };
        caddyReload?: {
          enabled?: unknown;
          reasonCode?: unknown;
          reason_code?: unknown;
        };
        caddy_reload?: {
          enabled?: unknown;
          reasonCode?: unknown;
          reason_code?: unknown;
        };
        rusticMaintenance?: {
          enabled?: unknown;
          reasonCode?: unknown;
          reason_code?: unknown;
        };
        rustic_maintenance?: {
          enabled?: unknown;
          reasonCode?: unknown;
          reason_code?: unknown;
        };
      };
    };
  }>(controllerProcedure("/composia.controller.v1.NodeQueryService/GetNode"), {
    nodeId,
  });
  if (!response.node) {
    return null;
  }
  return {
    nodeId: response.node.nodeId ?? response.node.node_id ?? nodeId,
    displayName:
      response.node.displayName ??
      response.node.display_name ??
      response.node.nodeId ??
      response.node.node_id ??
      nodeId,
    enabled: response.node.enabled ?? false,
    isOnline: response.node.isOnline ?? response.node.is_online ?? false,
    lastHeartbeat:
      response.node.lastHeartbeat ?? response.node.last_heartbeat ?? "",
    actions: parseNodeActionCapabilities(response.node.actions),
  };
}

export async function loadNodeDockerStats(
  nodeId: string,
): Promise<NodeDockerStats | null> {
  const response = await rpcCall<{ stats?: NodeDockerStats }>(
    controllerProcedure(
      "/composia.controller.v1.NodeQueryService/GetNodeDockerStats",
    ),
    { nodeId },
  );
  return response.stats ?? null;
}

export async function pruneNodeDocker(
  nodeId: string,
  target = "all",
): Promise<{ taskId: string }> {
  const response = await rpcCall<{ taskId?: string; task_id?: string }>(
    controllerProcedure(
      "/composia.controller.v1.NodeMaintenanceService/PruneNodeDocker",
    ),
    { nodeId, target },
  );
  return { taskId: response.taskId ?? response.task_id ?? "" };
}

export async function forgetNodeRustic(
  options: {
    nodeId?: string;
    serviceName?: string;
    dataName?: string;
  } = {},
): Promise<{ taskId: string }> {
  const response = await rpcCall<{ taskId?: string; task_id?: string }>(
    controllerProcedure(
      "/composia.controller.v1.NodeMaintenanceService/ForgetNodeRustic",
    ),
    {
      nodeId: options.nodeId ?? "",
      serviceName: options.serviceName ?? "",
      dataName: options.dataName ?? "",
    },
  );
  return { taskId: response.taskId ?? response.task_id ?? "" };
}

export async function initNodeRustic(
  options: {
    nodeId?: string;
  } = {},
): Promise<{ taskId: string }> {
  const response = await rpcCall<{ taskId?: string; task_id?: string }>(
    controllerProcedure(
      "/composia.controller.v1.NodeMaintenanceService/InitNodeRustic",
    ),
    {
      nodeId: options.nodeId ?? "",
    },
  );
  return { taskId: response.taskId ?? response.task_id ?? "" };
}

export async function pruneNodeRustic(
  options: {
    nodeId?: string;
    serviceName?: string;
    dataName?: string;
  } = {},
): Promise<{ taskId: string }> {
  const response = await rpcCall<{ taskId?: string; task_id?: string }>(
    controllerProcedure(
      "/composia.controller.v1.NodeMaintenanceService/PruneNodeRustic",
    ),
    {
      nodeId: options.nodeId ?? "",
      serviceName: options.serviceName ?? "",
      dataName: options.dataName ?? "",
    },
  );
  return { taskId: response.taskId ?? response.task_id ?? "" };
}

export async function reloadNodeCaddy(
  nodeId: string,
): Promise<{ taskId: string }> {
  const response = await rpcCall<{ taskId?: string; task_id?: string }>(
    controllerProcedure(
      "/composia.controller.v1.NodeMaintenanceService/ReloadNodeCaddy",
    ),
    { nodeId },
  );
  return { taskId: response.taskId ?? response.task_id ?? "" };
}

export async function syncNodeCaddyFiles(
  nodeId: string,
  options: { serviceName?: string; fullRebuild?: boolean } = {},
): Promise<{ taskId: string }> {
  const response = await rpcCall<{ taskId?: string; task_id?: string }>(
    controllerProcedure(
      "/composia.controller.v1.NodeMaintenanceService/SyncNodeCaddyFiles",
    ),
    {
      nodeId,
      serviceName: options.serviceName ?? "",
      fullRebuild: options.fullRebuild ?? false,
    },
  );
  return { taskId: response.taskId ?? response.task_id ?? "" };
}

export type DockerContainerSummary = {
  id: string;
  name: string;
  image: string;
  state: string;
  status: string;
  created: string;
  labels: Record<string, string>;
  ports: string[];
  networks: string[];
  imageId: string;
};

export type ContainerActionResult = TaskActionResult;

export type ContainerAction = "start" | "stop" | "restart";

export type ContainerExecSession = {
  sessionId: string;
  websocketPath: string;
};

export type DockerNetworkSummary = {
  id: string;
  name: string;
  driver: string;
  scope: string;
  internal: boolean;
  attachable: boolean;
  created: string;
  labels: Record<string, string>;
  subnet: string;
  gateway: string;
  containersCount: number;
  ipv6Enabled: boolean;
};

export type DockerVolumeSummary = {
  name: string;
  driver: string;
  mountpoint: string;
  scope: string;
  created: string;
  labels: Record<string, string>;
  sizeBytes: number | null;
  containersCount: number;
  inUse: boolean | null;
};

export type DockerImageSummary = {
  id: string;
  repoTags: string[];
  size: number;
  created: string;
  repoDigests: string[];
  virtualSize: number;
  architecture: string;
  os: string;
  author: string;
  containersCount: number;
  isDangling: boolean;
};

export type DockerListQuery = {
  page?: number;
  pageSize?: number;
  search?: string;
  sortBy?: string;
  sortDesc?: boolean;
};

export type DockerVolumeListQuery = DockerListQuery & {
  includeSizes?: boolean;
};

const dockerVolumeSizeRpcTimeoutMs = 310_000;

export function controllerErrorStatus(error: unknown, fallback = 500): number {
  if (error instanceof ControllerRpcError) {
    return error.status;
  }
  return fallback;
}

export function controllerErrorCode(error: unknown): string | null {
  if (error instanceof ControllerRpcError) {
    return error.code;
  }
  return null;
}

function toNumber(value: unknown): number {
  if (typeof value === "number") {
    return value;
  }
  if (typeof value === "string") {
    const parsed = Number(value);
    return Number.isFinite(parsed) ? parsed : 0;
  }
  return 0;
}

export async function listNodeContainers(
  nodeId: string,
  query: DockerListQuery = {},
): Promise<PaginatedResult<DockerContainerSummary>> {
  const response = await rpcCall<{
    containers?: Array<{
      id: string;
      name: string;
      image: string;
      state: string;
      status: string;
      created: string;
      labels: Record<string, string>;
      ports: string[];
      networks: string[];
      imageId?: string;
      image_id?: string;
    }>;
    totalCount?: number;
    total_count?: number;
  }>(
    controllerProcedure(
      "/composia.controller.v1.DockerQueryService/ListNodeContainers",
    ),
    {
      nodeId,
      page: query.page ?? 0,
      pageSize: query.pageSize ?? 0,
      search: query.search ?? "",
      sortBy: query.sortBy ?? "",
      sortDesc: query.sortDesc ?? false,
    },
  );
  return {
    items: (response.containers ?? []).map((c) => ({
      id: c.id,
      name: c.name,
      image: c.image,
      state: c.state,
      status: c.status,
      created: c.created,
      labels: c.labels,
      ports: c.ports ?? [],
      networks: c.networks ?? [],
      imageId: c.imageId ?? c.image_id ?? "",
    })),
    totalCount: response.totalCount ?? response.total_count ?? 0,
  };
}

export async function inspectNodeContainer(
  nodeId: string,
  containerId: string,
): Promise<string> {
  const response = await rpcCall<{ rawJson?: string; raw_json?: string }>(
    controllerProcedure(
      "/composia.controller.v1.DockerQueryService/InspectNodeContainer",
    ),
    { nodeId, containerId },
  );
  return response.rawJson ?? response.raw_json ?? "{}";
}

export async function runContainerAction(
  nodeId: string,
  containerId: string,
  action: ContainerAction,
): Promise<ContainerActionResult> {
  return callTaskAction(
    controllerProcedure(
      "/composia.controller.v1.DockerCommandService/RunContainerAction",
    ),
    { nodeId, containerId, action: toContainerActionEnum(action) },
  );
}

export async function removeNodeContainer(
  nodeId: string,
  containerId: string,
  options: ContainerRemoveOptions = {},
): Promise<ContainerActionResult> {
  return callTaskAction(
    controllerProcedure(
      "/composia.controller.v1.DockerCommandService/RemoveContainer",
    ),
    {
      nodeId,
      containerId,
      force: options.force ?? false,
      removeVolumes: options.removeVolumes ?? false,
    },
  );
}

export async function openContainerExec(
  nodeId: string,
  containerId: string,
  command: string[] = [],
  rows = 24,
  cols = 80,
): Promise<ContainerExecSession> {
  return rpcCall<ContainerExecSession>(
    controllerProcedure(
      "/composia.controller.v1.DockerCommandService/OpenContainerExec",
    ),
    { nodeId, containerId, command, rows, cols },
  );
}

export async function listNodeNetworks(
  nodeId: string,
  query: DockerListQuery = {},
): Promise<PaginatedResult<DockerNetworkSummary>> {
  const response = await rpcCall<{
    networks?: Array<{
      id: string;
      name: string;
      driver: string;
      scope: string;
      internal: boolean;
      attachable: boolean;
      created: string;
      labels: Record<string, string>;
      subnet: string;
      gateway: string;
      containersCount?: number;
      containers_count?: number;
      ipv6Enabled?: boolean;
      ipv6_enabled?: boolean;
    }>;
    totalCount?: number;
    total_count?: number;
  }>(
    controllerProcedure(
      "/composia.controller.v1.DockerQueryService/ListNodeNetworks",
    ),
    {
      nodeId,
      page: query.page ?? 0,
      pageSize: query.pageSize ?? 0,
      search: query.search ?? "",
      sortBy: query.sortBy ?? "",
      sortDesc: query.sortDesc ?? false,
    },
  );
  return {
    items: (response.networks ?? []).map((n) => ({
      id: n.id,
      name: n.name,
      driver: n.driver,
      scope: n.scope,
      internal: n.internal,
      attachable: n.attachable,
      created: n.created,
      labels: n.labels,
      subnet: n.subnet,
      gateway: n.gateway,
      containersCount: n.containersCount ?? n.containers_count ?? 0,
      ipv6Enabled: n.ipv6Enabled ?? n.ipv6_enabled ?? false,
    })),
    totalCount: response.totalCount ?? response.total_count ?? 0,
  };
}

export async function inspectNodeNetwork(
  nodeId: string,
  networkId: string,
): Promise<string> {
  const response = await rpcCall<{ rawJson?: string; raw_json?: string }>(
    controllerProcedure(
      "/composia.controller.v1.DockerQueryService/InspectNodeNetwork",
    ),
    { nodeId, networkId },
  );
  return response.rawJson ?? response.raw_json ?? "{}";
}

export async function removeNodeNetwork(
  nodeId: string,
  networkId: string,
): Promise<ContainerActionResult> {
  return callTaskAction(
    controllerProcedure(
      "/composia.controller.v1.DockerCommandService/RemoveNetwork",
    ),
    { nodeId, networkId },
  );
}

export async function listNodeVolumes(
  nodeId: string,
  query: DockerVolumeListQuery = {},
): Promise<PaginatedResult<DockerVolumeSummary>> {
  const response = await rpcCall<{
    volumes?: Array<{
      name: string;
      driver: string;
      mountpoint: string;
      scope: string;
      created: string;
      labels: Record<string, string>;
      sizeBytes?: number | string;
      size_bytes?: number | string;
      containersCount?: number;
      containers_count?: number;
      inUse?: boolean;
      in_use?: boolean;
      sizeKnown?: boolean;
      size_known?: boolean;
      usageKnown?: boolean;
      usage_known?: boolean;
    }>;
    totalCount?: number;
    total_count?: number;
  }>(
    controllerProcedure(
      "/composia.controller.v1.DockerQueryService/ListNodeVolumes",
    ),
    {
      nodeId,
      page: query.page ?? 0,
      pageSize: query.pageSize ?? 0,
      search: query.search ?? "",
      sortBy: query.sortBy ?? "",
      sortDesc: query.sortDesc ?? false,
      includeSizes: query.includeSizes ?? false,
    },
    {},
    query.includeSizes ? dockerVolumeSizeRpcTimeoutMs : undefined,
  );
  return {
    items: (response.volumes ?? []).map((v) => {
      // The wire format can omit a reported scalar zero.
      const rawSize = v.sizeBytes ?? v.size_bytes ?? 0;
      const size =
        typeof rawSize === "number" || (typeof rawSize === "string" && rawSize.trim())
          ? Number(rawSize)
          : NaN;
      return {
        name: v.name,
        driver: v.driver,
        mountpoint: v.mountpoint,
        scope: v.scope,
        created: v.created,
        labels: v.labels,
        sizeBytes: (v.sizeKnown ?? v.size_known) && Number.isFinite(size) && size >= 0 ? size : null,
        containersCount: v.containersCount ?? v.containers_count ?? 0,
        inUse: (v.usageKnown ?? v.usage_known) ? (v.inUse ?? v.in_use ?? false) : null,
      };
    }),
    totalCount: response.totalCount ?? response.total_count ?? 0,
  };
}

export async function inspectNodeVolume(
  nodeId: string,
  volumeName: string,
): Promise<string> {
  const response = await rpcCall<{ rawJson?: string; raw_json?: string }>(
    controllerProcedure(
      "/composia.controller.v1.DockerQueryService/InspectNodeVolume",
    ),
    { nodeId, volumeName },
  );
  return response.rawJson ?? response.raw_json ?? "{}";
}

export async function removeNodeVolume(
  nodeId: string,
  volumeName: string,
): Promise<ContainerActionResult> {
  return callTaskAction(
    controllerProcedure(
      "/composia.controller.v1.DockerCommandService/RemoveVolume",
    ),
    { nodeId, volumeName },
  );
}

export async function listNodeImages(
  nodeId: string,
  query: DockerListQuery = {},
): Promise<PaginatedResult<DockerImageSummary>> {
  const response = await rpcCall<{
    images?: Array<{
      id: string;
      repoTags?: string[];
      repo_tags?: string[];
      size: number | string;
      created: string;
      repoDigests?: string[];
      repo_digests?: string[];
      virtualSize?: number | string;
      virtual_size?: number | string;
      architecture: string;
      os: string;
      author: string;
      containersCount?: number;
      containers_count?: number;
      isDangling?: boolean;
      is_dangling?: boolean;
    }>;
    totalCount?: number;
    total_count?: number;
  }>(
    controllerProcedure(
      "/composia.controller.v1.DockerQueryService/ListNodeImages",
    ),
    {
      nodeId,
      page: query.page ?? 0,
      pageSize: query.pageSize ?? 0,
      search: query.search ?? "",
      sortBy: query.sortBy ?? "",
      sortDesc: query.sortDesc ?? false,
    },
  );
  return {
    items: (response.images ?? []).map((i) => ({
      id: i.id,
      repoTags: i.repoTags ?? i.repo_tags ?? [],
      size: toNumber(i.size),
      created: i.created,
      repoDigests: i.repoDigests ?? i.repo_digests ?? [],
      virtualSize: toNumber(i.virtualSize ?? i.virtual_size),
      architecture: i.architecture,
      os: i.os,
      author: i.author,
      containersCount: i.containersCount ?? i.containers_count ?? 0,
      isDangling: i.isDangling ?? i.is_dangling ?? false,
    })),
    totalCount: response.totalCount ?? response.total_count ?? 0,
  };
}

export async function inspectNodeImage(
  nodeId: string,
  imageId: string,
): Promise<string> {
  const response = await rpcCall<{ rawJson?: string; raw_json?: string }>(
    controllerProcedure(
      "/composia.controller.v1.DockerQueryService/InspectNodeImage",
    ),
    { nodeId, imageId },
  );
  return response.rawJson ?? response.raw_json ?? "{}";
}

export async function removeNodeImage(
  nodeId: string,
  imageId: string,
  force = false,
): Promise<ContainerActionResult> {
  return callTaskAction(
    controllerProcedure(
      "/composia.controller.v1.DockerCommandService/RemoveImage",
    ),
    { nodeId, imageId, force },
  );
}

type TaskStepResponse = {
  taskId?: string;
  task_id?: string;
  stepName?: unknown;
  step_name?: unknown;
  status?: unknown;
  startedAt?: string;
  started_at?: string;
  finishedAt?: string;
  finished_at?: string;
  steps?: TaskStepResponse[];
};

function normalizeTaskStep(step: TaskStepResponse): TaskStepSummary {
  return {
    taskId: step.taskId ?? step.task_id ?? "",
    stepName: normalizeTaskStepName(step.stepName ?? step.step_name),
    status: normalizeTaskStatus(step.status),
    startedAt: step.startedAt ?? step.started_at ?? "",
    finishedAt: step.finishedAt ?? step.finished_at ?? "",
    steps: (step.steps ?? []).map(normalizeTaskStep),
  };
}

type TaskDetailResponse = TaskSummaryResponse & {
  restore?: Partial<TaskDetail["restore"]> & {
    backup_ids?: string[];
    source_revision?: string;
    previous_revision?: string;
  };
  migration?: Partial<TaskDetail["migration"]> & {
    source_node_id?: string;
    target_node_id?: string;
    source_runtime?: string;
    target_runtime?: string;
    config_only?: boolean;
    source_guarded?: boolean;
    target_may_have_writes?: boolean;
    resume_source?: CapabilityInput;
    acknowledge_migration?: CapabilityInput;
    reconciled_by?: string;
  };
  operationId?: string;
  operation_id?: string;
  source?: unknown;
  originalRevision?: string;
  original_revision?: string;
  attempts?: TaskDetailResponse[];
  nodes?: { nodeId?: string; node_id?: string; attempts?: TaskDetailResponse[] }[];
  startedAt?: string;
  started_at?: string;
  finishedAt?: string;
  finished_at?: string;
  repoRevision?: string;
  repo_revision?: string;
  errorSummary?: string;
  error_summary?: string;
  triggeredBy?: string;
  triggered_by?: string;
  resultRevision?: string;
  result_revision?: string;
  attemptOfTaskId?: string;
  attempt_of_task_id?: string;
  steps?: TaskStepResponse[];
};

function normalizeTaskDetail(response: TaskDetailResponse): TaskDetail {
  const { restore, migration } = response;
  return {
    ...normalizeTaskSummary(response),
    restore: restore && {
      mode: restore.mode ?? "",
      action: restore.action ?? "",
      phase: restore.phase ?? "",
      targets: restore.targets ?? {},
      backupIds: restore.backupIds ?? restore.backup_ids ?? [],
      sourceRevision: restore.sourceRevision ?? restore.source_revision ?? "",
      previousRevision: restore.previousRevision ?? restore.previous_revision ?? "",
    },
    migration: migration && {
      sourceNodeId: migration.sourceNodeId ?? migration.source_node_id ?? "",
      targetNodeId: migration.targetNodeId ?? migration.target_node_id ?? "",
      sourceRuntime: migration.sourceRuntime ?? migration.source_runtime ?? "",
      targetRuntime: migration.targetRuntime ?? migration.target_runtime ?? "",
      sourceGuarded: migration.sourceGuarded ?? migration.source_guarded ?? false,
      configOnly: migration.configOnly ?? migration.config_only ?? false,
      targetMayHaveWrites: migration.targetMayHaveWrites ?? migration.target_may_have_writes ?? false,
      reconciledBy: migration.reconciledBy ?? migration.reconciled_by ?? "",
      resumeSource: parseCapability(migration.resumeSource ?? migration.resume_source),
      acknowledgeMigration: parseCapability(migration.acknowledgeMigration ?? migration.acknowledge_migration),
    },
    operationId: response.operationId ?? response.operation_id ?? "",
    originalRevision: response.originalRevision ?? response.original_revision ?? "",
    source: normalizeTaskSource(response.source),
    attempts: (response.attempts ?? []).map(normalizeTaskDetail),
    nodes: (response.nodes ?? []).map((node) => ({
      nodeId: node.nodeId ?? node.node_id ?? "",
      attempts: (node.attempts ?? []).map(normalizeTaskDetail),
    })),
    startedAt: response.startedAt ?? response.started_at ?? "",
    finishedAt: response.finishedAt ?? response.finished_at ?? "",
    repoRevision: response.repoRevision ?? response.repo_revision ?? "",
    errorSummary: response.errorSummary ?? response.error_summary ?? "",
    triggeredBy: response.triggeredBy ?? response.triggered_by ?? "",
    resultRevision: response.resultRevision ?? response.result_revision ?? "",
    attemptOfTaskId:
      response.attemptOfTaskId ?? response.attempt_of_task_id ?? "",
    steps: (response.steps ?? []).map(normalizeTaskStep),
  };
}

export async function loadTaskDetail(taskId: string): Promise<TaskDetail> {
  const response = await rpcCall<TaskDetailResponse>(
    controllerProcedure("/composia.controller.v1.TaskService/GetTask"),
    { taskId },
  );
  return normalizeTaskDetail({ ...response, taskId: response.taskId ?? response.task_id ?? taskId });
}

export async function runTaskAgain(taskId: string): Promise<TaskActionResult> {
  return callTaskAction(
    controllerProcedure("/composia.controller.v1.TaskService/RunTaskAgain"),
    {
      taskId,
    },
  );
}

export async function resolveTaskConfirmation(
  taskId: string,
  decision: TaskDecision,
  comment = "",
): Promise<TaskActionResult> {
  return callTaskAction(
    controllerProcedure(
      "/composia.controller.v1.TaskService/ResolveTaskConfirmation",
    ),
    {
      taskId,
      decision: `TASK_CONFIRMATION_DECISION_${decision.toUpperCase()}`,
      comment,
    },
  );
}

export async function resumeMigrationSource(taskId: string): Promise<TaskActionResult> {
  return callTaskAction(
    controllerProcedure("/composia.controller.v1.TaskService/CreateMigrationRollback"),
    { taskId, deploySource: true },
  );
}

type TaskActionResponse = {
  taskId?: string;
  task_id?: string;
  operationId?: string;
  operation_id?: string;
  status?: string;
  repoRevision?: string;
  repo_revision?: string;
};

function normalizeTaskAction(response: TaskActionResponse): TaskActionResult {
  return {
    taskId: response.taskId ?? response.task_id ?? "",
    operationId: response.operationId ?? response.operation_id ?? "",
    status: normalizeTaskStatus(response.status),
    repoRevision: response.repoRevision ?? response.repo_revision ?? "",
  };
}

async function callServiceAction(
  procedure: string,
  body: RpcRequest,
): Promise<ServiceActionResult> {
  const response = await rpcCall<{
    tasks?: TaskActionResponse[];
    repoWrite?: {
      commitId?: string;
      commit_id?: string;
      syncStatus?: string;
      sync_status?: string;
      pushError?: string;
      push_error?: string;
      lastSuccessfulPullAt?: string;
      last_successful_pull_at?: string;
    };
    repo_write?: {
      commitId?: string;
      commit_id?: string;
      syncStatus?: string;
      sync_status?: string;
      pushError?: string;
      push_error?: string;
      lastSuccessfulPullAt?: string;
      last_successful_pull_at?: string;
    };
  }>(procedure, body);

  const repoWrite = response.repoWrite ?? response.repo_write;
  return {
    tasks: (response.tasks ?? []).map(normalizeTaskAction),
    repoWrite: repoWrite
      ? {
          commitId: repoWrite.commitId ?? repoWrite.commit_id ?? "",
          syncStatus: repoWrite.syncStatus ?? repoWrite.sync_status ?? "",
          pushError: repoWrite.pushError ?? repoWrite.push_error ?? "",
          lastSuccessfulPullAt:
            repoWrite.lastSuccessfulPullAt ??
            repoWrite.last_successful_pull_at ??
            "",
        }
      : undefined,
  };
}

async function callTaskAction(
  procedure: string,
  body: RpcRequest,
): Promise<TaskActionResult> {
  return normalizeTaskAction(await rpcCall<TaskActionResponse>(procedure, body));
}

function toServiceActionEnum(action: ServiceAction): number {
  switch (action) {
    case "deploy":
      return 1;
    case "update":
      return 2;
    case "stop":
      return 3;
    case "restart":
      return 4;
    case "backup":
      return 5;
    case "image_check":
      return 9;
    case "dns_update":
      return 6;
    case "caddy_sync":
      return 7;
    case "cloudflare_tunnel_sync":
      return 8;
  }
}

function toComposeRecreateModeEnum(mode: ComposeRecreateMode): number {
  switch (mode) {
    case "no_recreate":
      return 2;
    case "force_recreate":
      return 3;
    case "auto":
    default:
      return 1;
  }
}

function toContainerActionEnum(action: ContainerAction): number {
  switch (action) {
    case "start":
      return 1;
    case "stop":
      return 2;
    case "restart":
      return 3;
  }
}

async function rpcCall<T>(
  procedure: string,
  body: RpcRequest,
  extraHeaders: Record<string, string> = {},
  timeoutMs?: number,
): Promise<T> {
  return controllerRpcCall<T>({
    procedure,
    body,
    extraHeaders,
    timeoutMs,
  });
}
