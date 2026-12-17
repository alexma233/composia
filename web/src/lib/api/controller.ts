import type { Message } from "@bufbuild/protobuf";

import type * as Backup from "../gen/proto/composia/controller/v1/backup_pb.ts";
import type * as Container from "../gen/proto/composia/controller/v1/container_pb.ts";
import type * as Config from "../gen/proto/composia/controller/v1/controller_config_pb.ts";
import type * as Node from "../gen/proto/composia/controller/v1/node_pb.ts";
import type * as Repo from "../gen/proto/composia/controller/v1/repo_pb.ts";
import type * as Service from "../gen/proto/composia/controller/v1/service_pb.ts";
import type * as System from "../gen/proto/composia/controller/v1/system_pb.ts";
import type * as Task from "../gen/proto/composia/controller/v1/task_pb.ts";
import { serviceConsistency } from "../service-consistency.ts";
import { ControllerRpcError } from "./controller-rpc.ts";

export { ControllerRpcError, controllerProcedure } from "./controller-rpc.ts";

export function controllerErrorStatus(error: unknown, fallback = 500): number {
  return error instanceof ControllerRpcError ? error.status : fallback;
}

export function controllerErrorCode(error: unknown): string | null {
  return error instanceof ControllerRpcError ? error.code : null;
}

export type PaginatedResult<T> = { items: T[]; totalCount: number };

// Route data must be plain JSON, without protobuf metadata, bigint or Timestamp objects.
type Fields<T extends Message> = Omit<T, keyof Message>;

function fields<T extends Message>({
  $typeName,
  $unknown,
  ...data
}: T): Fields<T> {
  return data;
}

function byteCount(value: bigint) {
  const n = Number(value);
  return Number.isSafeInteger(n) ? n : value.toString();
}

type ActionName<T> = Lowercase<Exclude<keyof T & string, "UNSPECIFIED">>;

function enumValue(values: Record<string, string | number>, name: string) {
  const value = values[name.trim().toUpperCase()];
  if (typeof value !== "number")
    throw new RangeError(`Unknown enum value: ${name}`);
  return value;
}

function enumName(values: Record<number, string>, value = 0) {
  return value ? (values[value]?.toLowerCase() ?? "") : "";
}

const systemSchema = () =>
  import("../gen/proto/composia/controller/v1/system_pb.ts");

// Keep Connect and the feature descriptors out of the login and initial route bundles.
async function feature<T>(schema: Promise<T>) {
  const [
    pb,
    { controllerClient: client, timestamp },
    { CapabilityReasonCode },
  ] = await Promise.all([
    schema,
    import("./controller-transport.ts"),
    systemSchema(),
  ]);
  const capability = (value?: System.Capability) => ({
    enabled: value?.enabled ?? false,
    reasonCode: enumName(CapabilityReasonCode, value?.reasonCode),
  });
  return { pb, client, capability, timestamp };
}

type CapabilityReader = (value?: System.Capability) => Capability;
export type Capability = { enabled: boolean; reasonCode: string };
export type GlobalCapabilities = Record<
  keyof Fields<System.GlobalCapabilities>,
  Capability
>;
export type SystemCapabilities = { global: GlobalCapabilities };
export type SystemStatus = Awaited<ReturnType<typeof loadSystemStatus>>;
export type GitConfigSummary = Fields<System.GitConfigSummary>;
export type NodeConfigSummary = Fields<System.NodeConfigSummary>;
export type AccessTokenSummary = Fields<System.AccessTokenSummary>;
export type CurrentConfig = {
  listenAddr: string;
  git?: GitConfigSummary;
  nodes: NodeConfigSummary[];
  accessTokens: AccessTokenSummary[];
};
export type EditableControllerConfig = Fields<Config.GetEditableConfigResponse>;

async function system() {
  const { pb, client, capability, timestamp } = await feature(systemSchema());
  return { api: client(pb.SystemService), capability, timestamp };
}

export async function loadSystemStatus() {
  const { api, timestamp } = await system();
  const status = await api.getSystemStatus({});
  return {
    version: status.version,
    now: timestamp(status.now),
    configuredNodeCount: String(status.configuredNodeCount),
    onlineNodeCount: String(status.onlineNodeCount),
    serviceCount: String(status.serviceCount),
    runningServiceCount: String(status.runningServiceCount),
  };
}

export async function loadCurrentConfig(): Promise<CurrentConfig> {
  const { api } = await system();
  const { listenAddr, git, nodes, accessTokens } = await api.getCurrentConfig(
    {},
  );
  return {
    listenAddr,
    git: git && fields(git),
    nodes: nodes.map(fields),
    accessTokens: accessTokens.map(fields),
  };
}

export async function reloadControllerConfig() {
  const { api } = await system();
  return fields(await api.reloadControllerConfig({}));
}

async function config() {
  const { pb, client } = await feature(
    import("../gen/proto/composia/controller/v1/controller_config_pb.ts"),
  );
  return client(pb.ControllerConfigService);
}

export async function loadEditableControllerConfig(): Promise<EditableControllerConfig> {
  return (await config()).getEditableConfig({}).then(fields);
}

export async function updateEditableControllerConfig(
  yaml: string,
  baseRevision: string,
) {
  return (await config())
    .updateEditableConfig({ yaml, baseRevision })
    .then(fields);
}

export async function loadSystemCapabilities(): Promise<SystemCapabilities> {
  const { api, capability } = await system();
  const { global } = await api.getCapabilities({});
  return {
    global: {
      backup: capability(global?.backup),
      dns: capability(global?.dns),
      secrets: capability(global?.secrets),
      rusticMaintenance: capability(global?.rusticMaintenance),
    },
  };
}

export type ServiceSummary = Fields<Service.ServiceSummary> & {
  folder?: string;
};
export type ServiceActionCapabilities = ReturnType<typeof serviceActions>;
export type ServiceWorkspaceSummary = ReturnType<typeof workspaceSummary>;
export type ServiceInstanceSummary = Omit<ServiceInstanceDetail, "containers">;
export type ServiceContainerSummary = Fields<Service.ServiceContainerSummary>;
export type ServiceInstanceDetail = ReturnType<typeof instanceDetail>;
export type ImageUpdateCheckSummary =
  Fields<Service.ServiceImageUpdateCheckSummary>;
export type ImageUpdateSelection = {
  imageName: string;
  targetTag?: string;
  useDetected?: boolean;
};
export type ServiceAction = ActionName<typeof Service.ServiceAction>;
export type ComposeRecreateMode = ActionName<
  typeof Service.ComposeRecreateMode
>;
export type ServiceActionResult = {
  tasks: TaskActionResult[];
  repoWrite?: RepoWriteResult;
};

const services = () =>
  feature(import("../gen/proto/composia/controller/v1/service_pb.ts"));

function serviceActions(
  value: Service.ServiceActionCapabilities | undefined,
  capability: CapabilityReader,
) {
  return {
    update: capability(value?.update),
    restart: capability(value?.restart),
    imageCheck: capability(value?.imageCheck),
    backup: capability(value?.backup),
    restore: capability(value?.restore),
    migrate: capability(value?.migrate),
    migrateConfigOnly: value?.migrateConfigOnly ?? false,
    dnsUpdate: capability(value?.dnsUpdate),
    caddySync: capability(value?.caddySync),
    cloudflareTunnelSync: capability(value?.cloudflareTunnelSync),
  };
}

export async function loadServices(
  page = 1,
  pageSize = 50,
): Promise<PaginatedResult<ServiceSummary>> {
  const { pb, client } = await services();
  const result = await client(pb.ServiceQueryService).listServices({
    page,
    pageSize,
  });
  return { items: result.services.map(fields), totalCount: result.totalCount };
}

function workspaceSummary(
  workspace: Service.ServiceWorkspaceSummary,
  capability: CapabilityReader,
) {
  return {
    ...fields(workspace),
    displayName: workspace.displayName || workspace.folder,
    runtimeStatus: workspace.runtimeStatus || "unknown",
    actions: serviceActions(workspace.actions, capability),
  };
}

export async function loadServiceWorkspaces(): Promise<
  ServiceWorkspaceSummary[]
> {
  const { pb, client, capability } = await services();
  const { workspaces } = await client(
    pb.ServiceQueryService,
  ).listServiceWorkspaces({});
  return workspaces.map((workspace) => workspaceSummary(workspace, capability));
}

export async function loadServiceWorkspace(
  folder: string,
): Promise<ServiceWorkspaceSummary | null> {
  const { pb, client, capability } = await services();
  const { workspace } = await client(
    pb.ServiceQueryService,
  ).getServiceWorkspace({ folder });
  return workspace ? workspaceSummary(workspace, capability) : null;
}

export async function loadWorkspaceSnapshot(
  folder: string,
  includeIndex = false,
) {
  const { pb, client, capability } = await services();
  const { workspace, snapshot } = await client(
    pb.ServiceQueryService,
  ).getServiceWorkspace({ folder, includeSnapshot: true, includeIndex });
  if (!workspace) throw new Error("Service folder not found.");
  const summary = workspaceSummary(workspace, capability);
  if (!snapshot) return { workspace: summary, panels: null };
  const rpc = await operations();
  const mapTasks = (page?: Task.ListOperationsResponse) =>
    page?.operations.map((task) => taskSummary(task, rpc));
  const { serviceName, isDeclared } = workspace;
  return {
    workspace: summary,
    panels: {
      repoHead: snapshot.head && fields(snapshot.head),
      services: snapshot.index?.workspaces.map(fields),
      entries: snapshot.files?.entries.map(repoFile),
      ...separateTasks(
        isDeclared ? mapTasks(snapshot.history) : [],
        isDeclared ? mapTasks(snapshot.actionable) : [],
      ),
      backups: isDeclared ? snapshot.backups?.backups.map(fields) : [],
      instances: isDeclared
        ? snapshot.instances?.instances.map((instance) =>
            instanceDetail(instance, capability, serviceName),
          )
        : [],
      imageUpdateChecks: isDeclared
        ? snapshot.images?.checks.map((check) => imageCheck(check, serviceName))
        : [],
    },
  };
}

function instanceDetail(
  instance: Service.ServiceInstanceSummary | Service.ServiceInstanceDetail,
  capability: CapabilityReader,
  serviceName: string,
  nodeId = "",
) {
  const { version } = instance;
  return {
    serviceName: instance.serviceName || serviceName,
    nodeId: instance.nodeId || nodeId,
    runtimeStatus: instance.runtimeStatus || "unknown",
    updatedAt: instance.updatedAt,
    isDeclared: instance.isDeclared,
    version: {
      status: version?.status || "unknown",
      desiredFingerprint: version?.desiredFingerprint ?? "",
      appliedFingerprint: version?.appliedFingerprint ?? "",
      appliedRevision: version?.appliedRevision ?? "",
    },
    actions: serviceActions(instance.actions, capability),
    consistency: serviceConsistency(instance.consistency),
    containers:
      "containers" in instance
        ? instance.containers.map((container) => ({
            ...fields(container),
            state: container.state || "unknown",
          }))
        : [],
  };
}

export async function loadServiceInstances(
  serviceName: string,
): Promise<ServiceInstanceDetail[]> {
  const { pb, client, capability } = await services();
  const { instances } = await client(
    pb.ServiceInstanceService,
  ).listServiceInstances({ serviceName });
  return instances.map((instance) =>
    instanceDetail(instance, capability, serviceName),
  );
}

export async function loadServiceInstance(
  serviceName: string,
  nodeId: string,
  includeContainers = false,
): Promise<ServiceInstanceDetail | null> {
  const { pb, client, capability } = await services();
  const { instance } = await client(
    pb.ServiceInstanceService,
  ).getServiceInstance({
    serviceName,
    nodeId,
    includeContainers,
  });
  return instance
    ? instanceDetail(instance, capability, serviceName, nodeId)
    : null;
}

export async function loadServiceImageUpdateChecks(
  serviceName: string,
  nodeId?: string,
): Promise<ImageUpdateCheckSummary[]> {
  const { pb, client } = await services();
  const { checks } = await client(
    pb.ServiceQueryService,
  ).getServiceImageUpdateChecks({ serviceName, nodeId });
  return checks.map((check) => imageCheck(check, serviceName));
}

function imageCheck(
  check: Service.ServiceImageUpdateCheckSummary,
  serviceName: string,
) {
  return {
    ...fields(check),
    serviceName: check.serviceName || serviceName,
    checkStatus: check.checkStatus || "unknown",
  };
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
  const { pb, client } = await services();
  const { attempts, repoWrite } = await client(
    pb.ServiceCommandService,
  ).runServiceAction({
    ...options,
    serviceName,
    action: enumValue(pb.ServiceAction, action),
    composeRecreateMode: enumValue(
      pb.ComposeRecreateMode,
      options.composeRecreateMode ?? "auto",
    ),
  });
  return {
    tasks: await Promise.all(attempts.map(taskAction)),
    repoWrite: repoWrite && fields(repoWrite),
  };
}

export async function migrateService(
  serviceName: string,
  sourceNodeId: string,
  targetNodeId: string,
): Promise<TaskActionResult> {
  const { pb, client } = await services();
  return client(pb.ServiceCommandService)
    .migrateService({ serviceName, sourceNodeId, targetNodeId })
    .then(taskAction);
}

export type TaskFilter = Partial<
  Omit<
    Fields<Task.ListOperationsRequest>,
    "page" | "pageSize" | "type" | "excludeType" | "status" | "excludeStatus"
  >
> & {
  type?: string[];
  excludeType?: string[];
  status?: string[];
  excludeStatus?: string[];
};
export type TaskDecision =
  "approve" | "rollback" | "acknowledge_migration_reconciled";
export type TaskSummary = ReturnType<typeof taskSummary>;
export type TaskAttempt = ReturnType<typeof taskAttempt>;
export type TaskStepSummary = {
  delegated?: TaskAttempt;
  stepName: string;
  status: string;
  startedAt: string;
  finishedAt: string;
};
export type TaskDetail = Awaited<ReturnType<typeof loadTaskDetail>>;
export type TaskActionResult = Awaited<ReturnType<typeof taskAction>>;

const taskSchema = () =>
  import("../gen/proto/composia/controller/v1/task_pb.ts");
const operations = () => feature(taskSchema());
type Operations = Awaited<ReturnType<typeof operations>>;

async function taskAction(response: Task.OperationActionResponse) {
  const { TaskStatus } = await taskSchema();
  return {
    taskId: response.attemptId || response.operationId,
    operationId: response.operationId,
    status: enumName(TaskStatus, response.status),
    repoRevision: response.repoRevision,
  };
}

function taskSummary(
  task: Task.OperationSummary | Task.Operation,
  { pb, timestamp, capability }: Operations,
) {
  return {
    taskId: task.operationId,
    type: enumName(pb.TaskType, task.type),
    status: enumName(pb.TaskStatus, task.status),
    serviceName: task.serviceName,
    nodeId: task.nodeId,
    createdAt: timestamp(task.createdAt),
    totalCount: task.totalCount || 1,
    succeededCount: task.succeededCount,
    failedCount: task.failedCount,
    round: task.round || 1,
    retry: capability(task.retry),
  };
}

export async function loadTasks(
  page = 1,
  pageSize = 50,
  filter: TaskFilter = {},
): Promise<PaginatedResult<TaskSummary>> {
  const rpc = await operations();
  const { client, pb } = rpc;
  const status = (name: string) => enumValue(pb.TaskStatus, name);
  const type = (name: string) => enumValue(pb.TaskType, name);
  const result = await client(pb.OperationService).listOperations({
    ...filter,
    page,
    pageSize,
    status: filter.status?.map(status),
    type: filter.type?.map(type),
    excludeStatus: filter.excludeStatus?.map(status),
    excludeType: filter.excludeType?.map(type),
  });
  return {
    items: result.operations.map((task) => taskSummary(task, rpc)),
    totalCount: result.totalCount,
  };
}

export async function loadTaskLists(page: number, filter: TaskFilter) {
  // The controller returns all actionable operations regardless of history pagination.
  const [history, actionable] = await Promise.all([
    loadTasks(page, 20, filter).catch(() => null),
    loadTasks(1, 0, { ...filter, actionableOnly: true }).catch(() => null),
  ]);
  return {
    ...separateTasks(history?.items, actionable?.items),
    totalCount: history?.totalCount,
  };
}

function separateTasks(history?: TaskSummary[], actionable?: TaskSummary[]) {
  const pinned = new Set(actionable?.map((task) => task.taskId));
  return {
    actionable,
    tasks: history?.filter((task) => !pinned.has(task.taskId)),
  };
}

function taskAttempt(attempt: Task.Attempt, rpc: Operations) {
  const { pb, timestamp } = rpc;
  const { previousAttemptId, ...data } = fields(attempt);
  return {
    ...data,
    type: enumName(pb.TaskType, attempt.type),
    status: enumName(pb.TaskStatus, attempt.status),
    phase: enumName(pb.AttemptPhase, attempt.phase),
    source: enumName(pb.TaskSource, attempt.source),
    round: attempt.round || 1,
    createdAt: timestamp(attempt.createdAt),
    startedAt: timestamp(attempt.startedAt),
    finishedAt: timestamp(attempt.finishedAt),
    steps: attempt.steps.map((step): TaskStepSummary => ({
      stepName: enumName(pb.TaskStepName, step.stepName),
      status: enumName(pb.TaskStatus, step.status),
      startedAt: timestamp(step.startedAt),
      finishedAt: timestamp(step.finishedAt),
      delegated: step.delegated && taskAttempt(step.delegated, rpc),
    })),
    executions: attempt.executions.map((execution) => ({
      executionId: execution.executionId,
      state: enumName(pb.ExecutionState, execution.state),
      leaseExpiresAt: timestamp(execution.leaseExpiresAt),
      result: enumName(pb.TaskStatus, execution.result),
    })),
  };
}

function restoreState(state: Task.RestoreState, { pb }: Operations) {
  const { wasRunning, decisions, ...data } = fields(state);
  return {
    ...data,
    decisions: decisions
      .map((value) => enumName(pb.TaskConfirmationDecision, value))
      .filter(
        (action): action is "approve" | "rollback" =>
          action === "approve" || action === "rollback",
      ),
  };
}

function migrationState(
  state: Task.MigrationState,
  capability: CapabilityReader,
) {
  const { sourceWasRunning, ...data } = fields(state);
  return {
    ...data,
    resumeSource: capability(state.resumeSource),
    acknowledgeMigration: capability(state.acknowledgeMigration),
  };
}

export async function loadTaskDetail(taskId: string) {
  const rpc = await operations();
  const { pb, client, capability, timestamp } = rpc;
  const operation = await client(pb.OperationService).getOperation({
    id: taskId,
  });
  const operationId = operation.operationId || taskId;
  const attempts = operation.attempts.map((attempt) =>
    taskAttempt(attempt, rpc),
  );
  const selected =
    taskId !== operationId
      ? attempts
          .flatMap((a) => [a, ...a.steps.map((step) => step.delegated)])
          .find((a) => a?.attemptId === taskId)
      : undefined;
  const groups = new Map<string, TaskAttempt[]>();
  for (const a of attempts) {
    const group = groups.get(a.nodeId);
    if (group) group.push(a);
    else groups.set(a.nodeId, [a]);
  }
  const multi = !selected && groups.size > 1;
  const current =
    selected ?? (multi ? undefined : attempts.find((a) => a.latest));
  const { restore, migration } = selected ? {} : operation;
  return {
    ...taskSummary(operation, rpc),
    taskId,
    operationId,
    current,
    nodes: multi
      ? Array.from(groups, ([nodeId, attempts]) => ({ nodeId, attempts }))
      : [],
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
      retry: capability(),
      createdAt: selected.createdAt,
    }),
    restore: restore && restoreState(restore, rpc),
    migration: migration && migrationState(migration, capability),
    originalRevision: selected?.originalRevision ?? operation.originalRevision,
    source: selected?.source ?? enumName(pb.TaskSource, operation.source),
    startedAt: selected?.startedAt ?? timestamp(operation.startedAt),
    finishedAt: selected?.finishedAt ?? timestamp(operation.finishedAt),
    repoRevision: selected?.repoRevision ?? operation.repoRevision,
    errorSummary: selected?.errorSummary ?? operation.errorSummary,
    triggeredBy: selected?.triggeredBy ?? operation.triggeredBy,
  };
}

export async function runTaskAgain(taskId: string): Promise<TaskActionResult> {
  const { pb, client } = await operations();
  return client(pb.OperationService)
    .retryOperation({ operationId: taskId })
    .then(taskAction);
}

export async function resolveTaskConfirmation(
  taskId: string,
  decision: TaskDecision,
  comment = "",
): Promise<TaskActionResult> {
  const { pb, client } = await operations();
  return client(pb.OperationService)
    .resolveOperationConfirmation({
      operationId: taskId,
      decision: enumValue(pb.TaskConfirmationDecision, decision),
      comment,
    })
    .then(taskAction);
}

export async function resumeMigrationSource(
  taskId: string,
): Promise<TaskActionResult> {
  const { pb, client } = await operations();
  return client(pb.OperationService)
    .createMigrationRollback({ operationId: taskId, deploySource: true })
    .then(taskAction);
}

export type BackupFilter = Partial<
  Omit<Fields<Backup.ListBackupsRequest>, "page" | "pageSize">
>;
export type BackupSummary = Omit<
  Fields<Backup.BackupSummary>,
  "sourceRevision" | "sourceFingerprint"
>;
export type BackupActionCapabilities = { restore: Capability };
export type BackupDetail = Awaited<ReturnType<typeof loadBackupDetail>>;
export type RestoreSelection = Omit<
  Fields<Backup.RestoreBackupRequest>,
  "backupId"
>;

const backups = () =>
  feature(import("../gen/proto/composia/controller/v1/backup_pb.ts"));

export async function loadBackups(
  page = 1,
  pageSize = 100,
  filter?: BackupFilter,
): Promise<PaginatedResult<BackupSummary>> {
  const { pb, client } = await backups();
  const result = await client(pb.BackupQueryService).listBackups({
    ...filter,
    page,
    pageSize,
  });
  return { items: result.backups.map(fields), totalCount: result.totalCount };
}

export async function loadBackupDetail(backupId: string) {
  const { pb, client, capability } = await backups();
  const backup = await client(pb.BackupQueryService).getBackup({ backupId });
  return {
    ...fields(backup),
    backupId: backup.backupId || backupId,
    restoreTargets: backup.restoreTargets.map((target) => ({
      ...fields(target),
      modes: target.modes.filter(
        (mode): boolean => mode === "backup_config" || mode === "data_only",
      ),
      additionalItems: target.additionalItems.map(fields),
    })),
    actions: { restore: capability(backup.actions?.restore) },
  };
}

export async function restoreBackup(
  backupId: string,
  selection: RestoreSelection,
): Promise<TaskActionResult> {
  const { pb, client } = await backups();
  return client(pb.BackupCommandService)
    .restoreBackup({ ...selection, backupId })
    .then(taskAction);
}

export type RepoFileEntry = ReturnType<typeof repoFile<Repo.RepoFileEntry>>;
export type RepoFileContent = ReturnType<
  typeof repoFile<Repo.GetRepoFileResponse>
>;
export type RepoHead = Fields<Repo.GetRepoHeadResponse>;
export type RepoWriteResult = Fields<Repo.RepoWriteResult>;
export type RepoSyncResult = Fields<Repo.SyncRepoResponse>;
export type RepoCommitSummary = Fields<Repo.RepoCommitSummary>;

async function repo() {
  const { pb, client } = await feature(
    import("../gen/proto/composia/controller/v1/repo_pb.ts"),
  );
  return {
    query: client(pb.RepoQueryService),
    command: client(pb.RepoCommandService),
  };
}

function repoFile<T extends Repo.RepoFileEntry | Repo.GetRepoFileResponse>(
  file: T,
) {
  const { size, ...data } = fields(file);
  return { ...data, size: byteCount(size) };
}

export async function loadRepoHead(): Promise<RepoHead> {
  const { query } = await repo();
  return query.getRepoHead({}).then(fields);
}

export async function listRepoCommits(
  pageSize: number,
  cursor = "",
): Promise<{ commits: RepoCommitSummary[]; nextCursor: string }> {
  const { query } = await repo();
  const { commits, nextCursor } = await query.listRepoCommits({
    pageSize,
    cursor,
  });
  return { commits: commits.map(fields), nextCursor };
}

export async function loadRepoEntries(
  path = "",
  options: { recursive?: boolean } = {},
): Promise<RepoFileEntry[]> {
  const { query } = await repo();
  const { entries } = await query.listRepoFiles({
    path,
    recursive: options.recursive,
  });
  return entries.map(repoFile);
}

export async function loadRepoFile(path: string): Promise<RepoFileContent> {
  const { query } = await repo();
  return repoFile(await query.getRepoFile({ path }));
}

export async function updateRepoFiles(
  files: Fields<Repo.RepoFileUpdate>[],
  baseRevision: string,
): Promise<RepoWriteResult> {
  const { command } = await repo();
  return command
    .updateRepoFile(
      files.length === 1
        ? { ...files[0], baseRevision }
        : { files, baseRevision },
    )
    .then(fields);
}

export async function createRepoFile(
  path: string,
  content: string,
  baseRevision: string,
): Promise<RepoWriteResult> {
  const { command } = await repo();
  return command.createRepoFile({ path, content, baseRevision }).then(fields);
}

export async function createRepoServiceFolder(
  path: string,
  baseRevision: string,
): Promise<RepoWriteResult> {
  const { command } = await repo();
  return command.createRepoServiceFolder({ path, baseRevision }).then(fields);
}

export async function createRepoDirectory(
  path: string,
  baseRevision: string,
  commitMessage = "",
): Promise<RepoWriteResult> {
  const { command } = await repo();
  return command
    .createRepoDirectory({ path, baseRevision, commitMessage })
    .then(fields);
}

export async function moveRepoPath(
  sourcePath: string,
  destinationPath: string,
  baseRevision: string,
  commitMessage = "",
): Promise<RepoWriteResult> {
  const { command } = await repo();
  return command
    .moveRepoPath({ sourcePath, destinationPath, baseRevision, commitMessage })
    .then(fields);
}

export async function deleteRepoPath(
  path: string,
  baseRevision: string,
  commitMessage = "",
): Promise<RepoWriteResult> {
  const { command } = await repo();
  return command
    .deleteRepoPath({ path, baseRevision, commitMessage })
    .then(fields);
}

export async function syncRepo(): Promise<RepoSyncResult> {
  const { command } = await repo();
  return command.syncRepo({}).then(fields);
}

export type NodeSummary = ReturnType<typeof nodeSummary>;
export type NodeActionCapabilities = NodeSummary["actions"];
export type NodeDockerStats = NonNullable<
  Awaited<ReturnType<typeof loadNodeDockerStats>>
>;

const nodes = () =>
  feature(import("../gen/proto/composia/controller/v1/node_pb.ts"));

function nodeSummary(
  node: Node.NodeSummary,
  capability: CapabilityReader,
  fallback = "",
) {
  const nodeId = node.nodeId || fallback;
  return {
    ...fields(node),
    nodeId,
    displayName: node.displayName || nodeId,
    actions: {
      caddySync: capability(node.actions?.caddySync),
      caddyReload: capability(node.actions?.caddyReload),
      rusticMaintenance: capability(node.actions?.rusticMaintenance),
    },
  };
}

export async function loadNodes(): Promise<NodeSummary[]> {
  const { pb, client, capability } = await nodes();
  const result = await client(pb.NodeQueryService).listNodes({});
  return result.nodes.map((node) => nodeSummary(node, capability));
}

export async function loadNodeDetail(
  nodeId: string,
): Promise<NodeSummary | null> {
  const { pb, client, capability } = await nodes();
  const { node } = await client(pb.NodeQueryService).getNode({ nodeId });
  return node ? nodeSummary(node, capability, nodeId) : null;
}

export async function loadNodeDockerStats(nodeId: string) {
  const { pb, client } = await nodes();
  const { stats } = await client(pb.NodeQueryService).getNodeDockerStats({
    nodeId,
  });
  if (!stats) return null;
  return {
    ...fields(stats),
    volumesSizeBytes: byteCount(stats.volumesSizeBytes),
    disksUsageBytes: byteCount(stats.disksUsageBytes),
  };
}

async function nodeMaintenance() {
  const { pb, client } = await nodes();
  return client(pb.NodeMaintenanceService);
}

export async function pruneNodeDocker(nodeId: string, target = "all") {
  return (await nodeMaintenance())
    .pruneNodeDocker({ nodeId, target })
    .then(taskAction);
}

type RusticOptions = Partial<Fields<Node.ForgetNodeRusticRequest>>;

export async function forgetNodeRustic(options: RusticOptions = {}) {
  return (await nodeMaintenance()).forgetNodeRustic(options).then(taskAction);
}

export async function initNodeRustic(options: { nodeId?: string } = {}) {
  return (await nodeMaintenance()).initNodeRustic(options).then(taskAction);
}

export async function pruneNodeRustic(options: RusticOptions = {}) {
  return (await nodeMaintenance()).pruneNodeRustic(options).then(taskAction);
}

export async function reloadNodeCaddy(nodeId: string) {
  return (await nodeMaintenance()).reloadNodeCaddy({ nodeId }).then(taskAction);
}

export async function syncNodeCaddyFiles(
  nodeId: string,
  options: { serviceName?: string; fullRebuild?: boolean } = {},
) {
  return (await nodeMaintenance())
    .syncNodeCaddyFiles({ ...options, nodeId })
    .then(taskAction);
}

export type DockerContainerSummary = Fields<Node.ContainerInfo>;
export type DockerNetworkSummary = Fields<Node.NetworkInfo>;
export type DockerVolumeSummary = ReturnType<typeof volumeSummary>;
export type DockerImageSummary = ReturnType<typeof imageSummary>;
export type DockerListQuery = Partial<
  Omit<Fields<Node.ListNodeContainersRequest>, "nodeId">
>;
export type DockerVolumeListQuery = DockerListQuery & {
  includeSizes?: boolean;
};
export type ContainerActionResult = TaskActionResult;
export type ContainerAction = ActionName<typeof Container.ContainerAction>;
export type ContainerRemoveOptions = {
  force?: boolean;
  removeVolumes?: boolean;
};
export type ContainerExecSession = Fields<Container.OpenContainerExecResponse>;

const dockerVolumeSizeRpcTimeoutMs = 310_000;

async function dockerQuery() {
  const { pb, client } = await nodes();
  return client(pb.DockerQueryService);
}

const containers = () =>
  feature(import("../gen/proto/composia/controller/v1/container_pb.ts"));

async function dockerCommand() {
  const { pb, client } = await containers();
  return client(pb.DockerCommandService);
}

export async function listNodeContainers(
  nodeId: string,
  query: DockerListQuery = {},
): Promise<PaginatedResult<DockerContainerSummary>> {
  const api = await dockerQuery();
  const { containers, totalCount } = await api.listNodeContainers({
    ...query,
    nodeId,
  });
  return { items: containers.map(fields), totalCount };
}

export async function inspectNodeContainer(
  nodeId: string,
  containerId: string,
): Promise<string> {
  const api = await dockerQuery();
  const { rawJson } = await api.inspectNodeContainer({ nodeId, containerId });
  return rawJson || "{}";
}

export async function runContainerAction(
  nodeId: string,
  containerId: string,
  action: ContainerAction,
): Promise<ContainerActionResult> {
  const { pb, client } = await containers();
  return client(pb.DockerCommandService)
    .runContainerAction({
      nodeId,
      containerId,
      action: enumValue(pb.ContainerAction, action),
    })
    .then(taskAction);
}

export async function removeNodeContainer(
  nodeId: string,
  containerId: string,
  options: ContainerRemoveOptions = {},
): Promise<ContainerActionResult> {
  return (await dockerCommand())
    .removeContainer({ ...options, nodeId, containerId })
    .then(taskAction);
}

export async function openContainerExec(
  nodeId: string,
  containerId: string,
  command: string[] = [],
  rows = 24,
  cols = 80,
): Promise<ContainerExecSession> {
  return (await dockerCommand())
    .openContainerExec({ nodeId, containerId, command, rows, cols })
    .then(fields);
}

export async function listNodeNetworks(
  nodeId: string,
  query: DockerListQuery = {},
): Promise<PaginatedResult<DockerNetworkSummary>> {
  const api = await dockerQuery();
  const { networks, totalCount } = await api.listNodeNetworks({
    ...query,
    nodeId,
  });
  return { items: networks.map(fields), totalCount };
}

export async function inspectNodeNetwork(
  nodeId: string,
  networkId: string,
): Promise<string> {
  const api = await dockerQuery();
  const { rawJson } = await api.inspectNodeNetwork({ nodeId, networkId });
  return rawJson || "{}";
}

export async function removeNodeNetwork(
  nodeId: string,
  networkId: string,
): Promise<ContainerActionResult> {
  return (await dockerCommand())
    .removeNetwork({ nodeId, networkId })
    .then(taskAction);
}

function volumeSummary(volume: Node.VolumeInfo) {
  const { sizeKnown, usageKnown, sizeBytes, inUse, ...data } = fields(volume);
  return {
    ...data,
    sizeBytes: sizeKnown && sizeBytes >= 0n ? byteCount(sizeBytes) : null,
    inUse: usageKnown ? inUse : null,
  };
}

export async function listNodeVolumes(
  nodeId: string,
  query: DockerVolumeListQuery = {},
): Promise<PaginatedResult<DockerVolumeSummary>> {
  const api = await dockerQuery();
  const { volumes, totalCount } = await api.listNodeVolumes(
    { ...query, nodeId },
    {
      timeoutMs: query.includeSizes ? dockerVolumeSizeRpcTimeoutMs : undefined,
    },
  );
  return { items: volumes.map(volumeSummary), totalCount };
}

export async function inspectNodeVolume(
  nodeId: string,
  volumeName: string,
): Promise<string> {
  const api = await dockerQuery();
  const { rawJson } = await api.inspectNodeVolume({ nodeId, volumeName });
  return rawJson || "{}";
}

export async function removeNodeVolume(
  nodeId: string,
  volumeName: string,
): Promise<ContainerActionResult> {
  return (await dockerCommand())
    .removeVolume({ nodeId, volumeName })
    .then(taskAction);
}

function imageSummary(image: Node.ImageInfo) {
  return {
    ...fields(image),
    size: byteCount(image.size),
    virtualSize: byteCount(image.virtualSize),
  };
}

export async function listNodeImages(
  nodeId: string,
  query: DockerListQuery = {},
): Promise<PaginatedResult<DockerImageSummary>> {
  const api = await dockerQuery();
  const { images, totalCount } = await api.listNodeImages({ ...query, nodeId });
  return { items: images.map(imageSummary), totalCount };
}

export async function inspectNodeImage(
  nodeId: string,
  imageId: string,
): Promise<string> {
  const api = await dockerQuery();
  const { rawJson } = await api.inspectNodeImage({ nodeId, imageId });
  return rawJson || "{}";
}

export async function removeNodeImage(
  nodeId: string,
  imageId: string,
  force = false,
): Promise<ContainerActionResult> {
  return (await dockerCommand())
    .removeImage({ nodeId, imageId, force })
    .then(taskAction);
}
