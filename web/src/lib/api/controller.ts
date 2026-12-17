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

export type TaskAttempt = {
  attemptId: string;
  nodeId: string;
  type: string;
  round: number;
  latest: boolean;
  phase: string;
  status: string;
  source: string;
  createdAt: string;
  startedAt: string;
  finishedAt: string;
  triggeredBy: string;
  repoRevision: string;
  originalRevision: string;
  resultRevision: string;
  errorSummary: string;
  steps: TaskStepSummary[];
  executions: { executionId: string; state: string; leaseExpiresAt: string; result: string }[];
};

export type TaskStepSummary = {
  delegated?: TaskAttempt;
  stepName: string;
  status: string;
  startedAt: string;
  finishedAt: string;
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
  attempts: TaskAttempt[];
  nodes: { nodeId: string; attempts: TaskAttempt[] }[];
  current?: TaskAttempt;
  source: string;
  startedAt: string;
  finishedAt: string;
  repoRevision: string;
  errorSummary: string;
  triggeredBy: string;
  resultRevision: string;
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
    "ServiceCommandService/MigrateService",
    { serviceName, sourceNodeId, targetNodeId },
  );
}

export type BackupSummary = {
  backupId: string;
  attemptId: string;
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

// Protobuf JSON can omit defaults and use either JSON or proto field names.
type SnakeCase<S extends string> = S extends `${infer First}${infer Rest}`
  ? `${First extends Lowercase<First> ? First : `_${Lowercase<First>}`}${SnakeCase<Rest>}`
  : S;

type Wire<T> = T extends (infer Item)[]
  ? Wire<Item>[]
  : T extends object
    ? string extends keyof T
      ? T
      : { [K in keyof T as K | SnakeCase<K & string>]?: Wire<T[K]> }
    : T;

function parseCapability(capability?: Wire<Capability> | null): Capability {
  return {
    enabled: capability?.enabled === true,
    reasonCode: normalizeCapabilityReasonCode(
      capability?.reasonCode ?? capability?.reason_code,
    ),
  };
}

function normalizeEnumSuffix(prefix: string, value: unknown): string {
  const text = typeof value === "string" ? value.trim() : "";
  return (text.startsWith(prefix) ? text.slice(prefix.length) : text).toLowerCase();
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

function parseServiceActionCapabilities(actions?: Wire<ServiceActionCapabilities>): ServiceActionCapabilities {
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

function parseNodeActionCapabilities(actions?: Wire<NodeActionCapabilities>): NodeActionCapabilities {
  return {
    caddySync: parseCapability(actions?.caddySync ?? actions?.caddy_sync),
    caddyReload: parseCapability(actions?.caddyReload ?? actions?.caddy_reload),
    rusticMaintenance: parseCapability(
      actions?.rusticMaintenance ?? actions?.rustic_maintenance,
    ),
  };
}

export async function loadSystemStatus(): Promise<SystemStatus> {
  return rpcCall<SystemStatus>("SystemService/GetSystemStatus");
}

export async function loadCurrentConfig(): Promise<CurrentConfig> {
  const response = await rpcCall<Wire<CurrentConfig>>("SystemService/GetCurrentConfig");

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
  return rpcCall<{ accepted: boolean }>("SystemService/ReloadControllerConfig");
}

export async function loadEditableControllerConfig(): Promise<EditableControllerConfig> {
  const response = await rpcCall<{
    yaml?: string;
    revision?: string;
  }>("ControllerConfigService/GetEditableConfig");
  return { yaml: response.yaml ?? "", revision: response.revision ?? "" };
}

export async function updateEditableControllerConfig(
  yaml: string,
  baseRevision: string,
): Promise<{ revision: string }> {
  const response = await rpcCall<{ revision?: string }>(
    "ControllerConfigService/UpdateEditableConfig",
    { yaml, baseRevision },
  );
  return { revision: response.revision ?? "" };
}

export async function loadSystemCapabilities(): Promise<SystemCapabilities> {
  const { global } = await rpcCall<Wire<SystemCapabilities>>("SystemService/GetCapabilities");
  return {
    global: {
      backup: parseCapability(global?.backup),
      dns: parseCapability(global?.dns),
      secrets: parseCapability(global?.secrets),
      rusticMaintenance: parseCapability(
        global?.rusticMaintenance ?? global?.rustic_maintenance,
      ),
    },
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
  }>("ServiceQueryService/ListServices", { page, pageSize });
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

type WorkspaceResponse = Wire<ServiceWorkspaceSummary> & { folder: string };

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
  const response = await rpcCall<{ workspaces?: WorkspaceResponse[] }>("ServiceQueryService/ListServiceWorkspaces");
  return (response.workspaces ?? []).map(parseWorkspace);
}

export async function loadServiceWorkspace(
  folder: string,
): Promise<ServiceWorkspaceSummary | null> {
  const response = await rpcCall<{ workspace?: WorkspaceResponse }>("ServiceQueryService/GetServiceWorkspace", { folder });
  return response.workspace ? parseWorkspace(response.workspace) : null;
}

function normalizeNode(node: Wire<NodeSummary>, fallback = ""): NodeSummary {
  const nodeId = node.nodeId ?? node.node_id ?? fallback;
  return {
    nodeId,
    displayName: node.displayName ?? node.display_name ?? nodeId,
    enabled: node.enabled ?? false,
    isOnline: node.isOnline ?? node.is_online ?? false,
    lastHeartbeat: node.lastHeartbeat ?? node.last_heartbeat ?? "",
    actions: parseNodeActionCapabilities(node.actions),
  };
}

export async function loadNodes(): Promise<NodeSummary[]> {
  const response = await rpcCall<{ nodes?: Wire<NodeSummary>[] }>("NodeQueryService/ListNodes");
  return (response.nodes ?? []).map((node) => normalizeNode(node));
}

type HistoryFilter = {
  serviceName?: string[];
  nodeId?: string[];
  status?: string[];
  excludeServiceName?: string[];
  excludeNodeId?: string[];
  excludeStatus?: string[];
};

export type TaskFilter = HistoryFilter & {
  actionableOnly?: boolean;
  type?: string[];
  excludeType?: string[];
};

export type BackupFilter = HistoryFilter & {
  dataName?: string[];
  excludeDataName?: string[];
};

type OperationSummary = Omit<TaskSummary, "taskId"> & { operationId: string };

function normalizeTaskSummary(task: Wire<OperationSummary>): TaskSummary {
  return {
    taskId: task.operationId ?? task.operation_id ?? "",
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
    operations?: Wire<OperationSummary>[];
    totalCount?: number;
  }>("OperationService/ListOperations", {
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
    items: (response.operations ?? []).map(normalizeTaskSummary),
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
    "BackupQueryService/ListBackups",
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

export async function loadBackupDetail(
  backupId: string,
): Promise<BackupDetail> {
  const response = await rpcCall<Wire<BackupDetail>>("BackupQueryService/GetBackup", { backupId });
  return {
    backupId: response.backupId ?? response.backup_id ?? backupId,
    attemptId: response.attemptId ?? response.attempt_id ?? "",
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
    actions: { restore: parseCapability(response.actions?.restore) },
  };
}

export async function restoreBackup(
  backupId: string,
  selection: RestoreSelection,
): Promise<TaskActionResult> {
  return callTaskAction(
    "BackupCommandService/RestoreBackup",
    { backupId, ...selection },
  );
}

export async function loadRepoHead(): Promise<RepoHead> {
  return rpcCall<RepoHead>("RepoQueryService/GetRepoHead");
}

export async function listRepoCommits(
  pageSize: number,
  cursor = "",
): Promise<{ commits: RepoCommitSummary[]; nextCursor: string }> {
  const response = await rpcCall<{
    commits?: RepoCommitSummary[];
    nextCursor?: string;
    next_cursor?: string;
  }>("RepoQueryService/ListRepoCommits", { pageSize, cursor });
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
    "RepoQueryService/ListRepoFiles",
    { path, recursive: options.recursive ?? false },
  );
  return response.entries ?? [];
}

export async function loadRepoFile(path: string): Promise<RepoFileContent> {
  return rpcCall<RepoFileContent>("RepoQueryService/GetRepoFile", { path });
}

export async function updateRepoFiles(
  files: { path: string; content: string }[],
  baseRevision: string,
): Promise<RepoWriteResult> {
  return rpcCall<RepoWriteResult>(
    "RepoCommandService/UpdateRepoFile",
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
    "RepoCommandService/CreateRepoFile",
    { path, content, baseRevision },
  );
}

export async function createRepoServiceFolder(path: string, baseRevision: string) {
  return rpcCall<RepoWriteResult>(
    "RepoCommandService/CreateRepoServiceFolder",
    { path, baseRevision },
  );
}

export async function createRepoDirectory(
  path: string,
  baseRevision: string,
  commitMessage = "",
): Promise<RepoWriteResult> {
  return rpcCall<RepoWriteResult>(
    "RepoCommandService/CreateRepoDirectory",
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
    "RepoCommandService/MoveRepoPath",
    { sourcePath, destinationPath, baseRevision, commitMessage },
  );
}

export async function deleteRepoPath(
  path: string,
  baseRevision: string,
  commitMessage = "",
): Promise<RepoWriteResult> {
  return rpcCall<RepoWriteResult>(
    "RepoCommandService/DeleteRepoPath",
    { path, baseRevision, commitMessage },
  );
}

export async function syncRepo(): Promise<RepoSyncResult> {
  return rpcCall<RepoSyncResult>("RepoCommandService/SyncRepo");
}

type InstanceResponse = Wire<Omit<ServiceInstanceDetail, "consistency">> & {
  consistency?: ServiceConsistencyResponse;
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
    "ServiceInstanceService/ListServiceInstances",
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
    "ServiceInstanceService/GetServiceInstance",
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
    "ServiceCommandService/RunServiceAction",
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
  const response = await rpcCall<{ checks?: Wire<ImageUpdateCheckSummary>[] }>(
    "ServiceQueryService/GetServiceImageUpdateChecks",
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
  const { node } = await rpcCall<{ node?: Wire<NodeSummary> }>("NodeQueryService/GetNode", { nodeId });
  return node ? normalizeNode(node, nodeId) : null;
}

export async function loadNodeDockerStats(
  nodeId: string,
): Promise<NodeDockerStats | null> {
  const response = await rpcCall<{ stats?: NodeDockerStats }>("NodeQueryService/GetNodeDockerStats", { nodeId });
  return response.stats ?? null;
}

async function nodeMaintenance(action: string, body: RpcRequest) {
  return callTaskAction(`NodeMaintenanceService/${action}`, body);
}

export async function pruneNodeDocker(nodeId: string, target = "all") {
  return nodeMaintenance("PruneNodeDocker", { nodeId, target });
}

type RusticOptions = { nodeId?: string; serviceName?: string; dataName?: string };

function rusticMaintenance(action: "ForgetNodeRustic" | "PruneNodeRustic", options: RusticOptions) {
  return nodeMaintenance(action, {
    nodeId: options.nodeId ?? "",
    serviceName: options.serviceName ?? "",
    dataName: options.dataName ?? "",
  });
}

export async function forgetNodeRustic(options: RusticOptions = {}) {
  return rusticMaintenance("ForgetNodeRustic", options);
}

export async function initNodeRustic(options: { nodeId?: string } = {}) {
  return nodeMaintenance("InitNodeRustic", { nodeId: options.nodeId ?? "" });
}

export async function pruneNodeRustic(options: RusticOptions = {}) {
  return rusticMaintenance("PruneNodeRustic", options);
}

export async function reloadNodeCaddy(nodeId: string) {
  return nodeMaintenance("ReloadNodeCaddy", { nodeId });
}

export async function syncNodeCaddyFiles(
  nodeId: string,
  options: { serviceName?: string; fullRebuild?: boolean } = {},
) {
  return nodeMaintenance("SyncNodeCaddyFiles", {
    nodeId,
    serviceName: options.serviceName ?? "",
    fullRebuild: options.fullRebuild ?? false,
  });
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

type DockerListResponse<K extends string, T> = Partial<Record<K, T[]>> & Wire<{ totalCount: number }>;

function dockerListRequest(nodeId: string, query: DockerListQuery) {
  return {
    nodeId,
    page: query.page ?? 0,
    pageSize: query.pageSize ?? 0,
    search: query.search ?? "",
    sortBy: query.sortBy ?? "",
    sortDesc: query.sortDesc ?? false,
  };
}

async function inspectDockerResource(procedure: string, body: RpcRequest) {
  const response = await rpcCall<Wire<{ rawJson: string }>>(procedure, body);
  return response.rawJson ?? response.raw_json ?? "{}";
}

export async function listNodeContainers(
  nodeId: string,
  query: DockerListQuery = {},
): Promise<PaginatedResult<DockerContainerSummary>> {
  type Container = Omit<DockerContainerSummary, "imageId"> & Wire<{ imageId: string }>;
  const response = await rpcCall<DockerListResponse<"containers", Container>>(
    "DockerQueryService/ListNodeContainers",
    dockerListRequest(nodeId, query),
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
  return inspectDockerResource("DockerQueryService/InspectNodeContainer", { nodeId, containerId });
}

export async function runContainerAction(
  nodeId: string,
  containerId: string,
  action: ContainerAction,
): Promise<ContainerActionResult> {
  return callTaskAction(
    "DockerCommandService/RunContainerAction",
    { nodeId, containerId, action: toContainerActionEnum(action) },
  );
}

export async function removeNodeContainer(
  nodeId: string,
  containerId: string,
  options: ContainerRemoveOptions = {},
): Promise<ContainerActionResult> {
  return callTaskAction(
    "DockerCommandService/RemoveContainer",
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
    "DockerCommandService/OpenContainerExec",
    { nodeId, containerId, command, rows, cols },
  );
}

export async function listNodeNetworks(
  nodeId: string,
  query: DockerListQuery = {},
): Promise<PaginatedResult<DockerNetworkSummary>> {
  type Network = Omit<DockerNetworkSummary, "containersCount" | "ipv6Enabled"> &
    Wire<{ containersCount: number; ipv6Enabled: boolean }>;
  const response = await rpcCall<DockerListResponse<"networks", Network>>(
    "DockerQueryService/ListNodeNetworks",
    dockerListRequest(nodeId, query),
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
  return inspectDockerResource("DockerQueryService/InspectNodeNetwork", { nodeId, networkId });
}

export async function removeNodeNetwork(
  nodeId: string,
  networkId: string,
): Promise<ContainerActionResult> {
  return callTaskAction("DockerCommandService/RemoveNetwork", { nodeId, networkId });
}

export async function listNodeVolumes(
  nodeId: string,
  query: DockerVolumeListQuery = {},
): Promise<PaginatedResult<DockerVolumeSummary>> {
  type Volume = Omit<DockerVolumeSummary, "sizeBytes" | "containersCount" | "inUse"> &
    Wire<{ sizeBytes: number | string; containersCount: number; inUse: boolean; sizeKnown: boolean; usageKnown: boolean }>;
  const response = await rpcCall<DockerListResponse<"volumes", Volume>>(
    "DockerQueryService/ListNodeVolumes",
    { ...dockerListRequest(nodeId, query), includeSizes: query.includeSizes ?? false },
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
  return inspectDockerResource("DockerQueryService/InspectNodeVolume", { nodeId, volumeName });
}

export async function removeNodeVolume(
  nodeId: string,
  volumeName: string,
): Promise<ContainerActionResult> {
  return callTaskAction("DockerCommandService/RemoveVolume", { nodeId, volumeName });
}

export async function listNodeImages(
  nodeId: string,
  query: DockerListQuery = {},
): Promise<PaginatedResult<DockerImageSummary>> {
  type Image = Pick<DockerImageSummary, "id" | "created" | "architecture" | "os" | "author"> &
    Wire<{
      repoTags: string[];
      repoDigests: string[];
      size: number | string;
      virtualSize: number | string;
      containersCount: number;
      isDangling: boolean;
    }>;
  const response = await rpcCall<DockerListResponse<"images", Image>>(
    "DockerQueryService/ListNodeImages",
    dockerListRequest(nodeId, query),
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
  return inspectDockerResource("DockerQueryService/InspectNodeImage", { nodeId, imageId });
}

export async function removeNodeImage(
  nodeId: string,
  imageId: string,
  force = false,
): Promise<ContainerActionResult> {
  return callTaskAction(
    "DockerCommandService/RemoveImage",
    { nodeId, imageId, force },
  );
}

function normalizeAttempt(attempt: Wire<TaskAttempt>): TaskAttempt {
  return {
    attemptId: attempt.attemptId ?? attempt.attempt_id ?? "",
    nodeId: attempt.nodeId ?? attempt.node_id ?? "",
    type: normalizeTaskType(attempt.type),
    status: normalizeTaskStatus(attempt.status),
    phase: normalizeEnumSuffix("ATTEMPT_PHASE_", attempt.phase),
    source: normalizeTaskSource(attempt.source),
    round: attempt.round ?? 1,
    latest: attempt.latest === true,
    createdAt: attempt.createdAt ?? attempt.created_at ?? "",
    startedAt: attempt.startedAt ?? attempt.started_at ?? "",
    finishedAt: attempt.finishedAt ?? attempt.finished_at ?? "",
    triggeredBy: attempt.triggeredBy ?? attempt.triggered_by ?? "",
    repoRevision: attempt.repoRevision ?? attempt.repo_revision ?? "",
    originalRevision: attempt.originalRevision ?? attempt.original_revision ?? "",
    resultRevision: attempt.resultRevision ?? attempt.result_revision ?? "",
    errorSummary: attempt.errorSummary ?? attempt.error_summary ?? "",
    steps: (attempt.steps ?? []).map((step) => ({
      stepName: normalizeTaskStepName(step.stepName ?? step.step_name),
      status: normalizeTaskStatus(step.status),
      startedAt: step.startedAt ?? step.started_at ?? "",
      finishedAt: step.finishedAt ?? step.finished_at ?? "",
      delegated: step.delegated && normalizeAttempt(step.delegated),
    })),
    executions: (attempt.executions ?? []).map((e) => ({
      executionId: e.executionId ?? e.execution_id ?? "",
      state: normalizeEnumSuffix("EXECUTION_STATE_", e.state),
      leaseExpiresAt: e.leaseExpiresAt ?? e.lease_expires_at ?? "",
      result: normalizeTaskStatus(e.result),
    })),
  };
}

export async function loadTaskDetail(taskId: string): Promise<TaskDetail> {
  const response = await rpcCall<Wire<TaskDetail>>("OperationService/GetOperation", { id: taskId });
  const operationId = response.operationId ?? response.operation_id ?? taskId;
  const attempts = (response.attempts ?? []).map(normalizeAttempt);
  const selected = taskId !== operationId
    ? attempts.flatMap((a) => [a, ...a.steps.map((step) => step.delegated)]).find((a) => a?.attemptId === taskId)
    : undefined;
  const groups = new Map<string, TaskAttempt[]>();
  for (const a of attempts) {
    const group = groups.get(a.nodeId);
    if (group) group.push(a);
    else groups.set(a.nodeId, [a]);
  }
  const multi = !selected && groups.size > 1;
  const current = selected ?? (multi ? undefined : attempts.find((a) => a.latest));
  const { restore, migration } = selected ? {} : response;
  return {
    ...normalizeTaskSummary(response),
    taskId,
    operationId,
    current,
    nodes: multi ? Array.from(groups, ([nodeId, attempts]) => ({ nodeId, attempts })) : [],
    attempts: multi || selected ? [] : attempts,
    steps: current?.steps ?? [],
    resultRevision: current?.resultRevision ?? "",
    ...(selected && {
      type: selected.type,
      nodeId: selected.nodeId,
      status: selected.status,
      round: selected.round,
      totalCount: 1,
      succeededCount: Number(selected.status === "succeeded"),
      failedCount: Number(selected.status === "failed"),
      retry: parseCapability(null),
      createdAt: selected.createdAt,
    }),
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
    originalRevision: selected?.originalRevision ?? response.originalRevision ?? response.original_revision ?? "",
    source: selected?.source ?? normalizeTaskSource(response.source),
    startedAt: selected?.startedAt ?? response.startedAt ?? response.started_at ?? "",
    finishedAt: selected?.finishedAt ?? response.finishedAt ?? response.finished_at ?? "",
    repoRevision: selected?.repoRevision ?? response.repoRevision ?? response.repo_revision ?? "",
    errorSummary: selected?.errorSummary ?? response.errorSummary ?? response.error_summary ?? "",
    triggeredBy: selected?.triggeredBy ?? response.triggeredBy ?? response.triggered_by ?? "",
  };
}

export async function runTaskAgain(taskId: string): Promise<TaskActionResult> {
  return callTaskAction(
    "OperationService/RetryOperation",
    { operationId: taskId },
  );
}

export async function resolveTaskConfirmation(
  taskId: string,
  decision: TaskDecision,
  comment = "",
): Promise<TaskActionResult> {
  return callTaskAction(
    "OperationService/ResolveOperationConfirmation",
    {
      operationId: taskId,
      decision: `TASK_CONFIRMATION_DECISION_${decision.toUpperCase()}`,
      comment,
    },
  );
}

export async function resumeMigrationSource(taskId: string): Promise<TaskActionResult> {
  return callTaskAction(
    "OperationService/CreateMigrationRollback",
    { operationId: taskId, deploySource: true },
  );
}

type OperationAction = Omit<TaskActionResult, "taskId"> & { attemptId: string };

function normalizeTaskAction(response: Wire<OperationAction>): TaskActionResult {
  const operationId = response.operationId ?? response.operation_id ?? "";
  return {
    taskId: response.attemptId ?? response.attempt_id ?? operationId,
    operationId,
    status: normalizeTaskStatus(response.status),
    repoRevision: response.repoRevision ?? response.repo_revision ?? "",
  };
}

async function callServiceAction(
  procedure: string,
  body: RpcRequest,
): Promise<ServiceActionResult> {
  const response = await rpcCall<Wire<{ attempts: OperationAction[]; repoWrite?: RepoWriteResult }>>(procedure, body);

  const repoWrite = response.repoWrite ?? response.repo_write;
  return {
    tasks: (response.attempts ?? []).map(normalizeTaskAction),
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
  return normalizeTaskAction(await rpcCall<Wire<OperationAction>>(procedure, body));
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
  body: RpcRequest = {},
  timeoutMs?: number,
): Promise<T> {
  return controllerRpcCall<T>({
    procedure: controllerProcedure(`/composia.controller.v1.${procedure}`),
    body,
    timeoutMs,
  });
}
