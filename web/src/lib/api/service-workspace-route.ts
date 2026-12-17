import {
  loadBackups,
  loadRepoHead,
  loadServiceWorkspaces,
  loadWorkspaceSnapshot,
  loadServiceImageUpdateChecks,
  loadServiceInstances,
  loadServiceWorkspace,
  loadTaskLists,
  type BackupSummary,
  type ImageUpdateCheckSummary,
  type ServiceInstanceDetail,
  type ServiceWorkspaceSummary,
  type TaskSummary,
} from "$lib/api/controller";
import { loadServiceFileTree } from "$lib/api/service-workspace";
import type { ServiceFileNode } from "$lib/service-workspace";

export type ServiceWorkspaceSummaryData = {
  workspace: ServiceWorkspaceSummary;
  tasks?: TaskSummary[];
  actionable?: TaskSummary[];
  backups?: BackupSummary[];
  instances?: ServiceInstanceDetail[];
  imageUpdateChecks?: ImageUpdateCheckSummary[];
  fileTree?: ServiceFileNode[];
};

export type ServiceWorkspaceFilesData = {
  instances?: ServiceInstanceDetail[];
  workspace: ServiceWorkspaceSummary;
  fileTree: ServiceFileNode[];
};

export async function requireWorkspace(folder: string) {
  const workspace = await loadServiceWorkspace(folder);
  if (!workspace) {
    throw new Error("Service folder not found.");
  }
  return workspace;
}

export async function requireDeclaredWorkspace(folder: string) {
  const workspace = await requireWorkspace(folder);
  if (!workspace.isDeclared || !workspace.serviceName) {
    throw new Error(
      "Add a valid composia-meta.yaml for this folder before running service actions.",
    );
  }
  return workspace;
}

export async function loadServiceWorkspaceSummary(
  folder: string,
  includeIndex = false,
) {
  const { workspace, panels } = await loadWorkspaceSnapshot(
    folder,
    includeIndex,
  );
  if (panels) {
    const { entries, repoHead, services, ...activity } = panels;
    const fileTree = entries
      ? await loadServiceFileTree(folder, entries).catch(() => undefined)
      : undefined;
    return { workspace, ...activity, fileTree, repoHead, services };
  }
  // Controllers predating the snapshot extension expose the panels as separate reads.
  const service = workspace.isDeclared ? workspace.serviceName : "";
  const [
    taskLists,
    backups,
    instances,
    imageUpdateChecks,
    fileTree,
    repoHead,
    services,
  ] = await Promise.all([
    service
      ? loadTaskLists(1, { serviceName: [service] })
      : { tasks: [], actionable: [] },
    service
      ? loadBackups(1, 20, { serviceName: [service] })
          .then((result) => result.items)
          .catch(() => undefined)
      : [],
    service ? loadServiceInstances(service).catch(() => undefined) : [],
    service && workspace.actions.imageCheck.enabled
      ? loadServiceImageUpdateChecks(service).catch(() => undefined)
      : [],
    loadServiceFileTree(folder).catch(() => undefined),
    includeIndex ? loadRepoHead().catch(() => undefined) : undefined,
    includeIndex ? loadServiceWorkspaces().catch(() => undefined) : undefined,
  ]);
  return {
    workspace,
    repoHead,
    services,
    tasks: taskLists.tasks,
    actionable: taskLists.actionable,
    backups,
    instances,
    imageUpdateChecks,
    fileTree,
  };
}

export async function loadServiceWorkspaceFiles(
  folder: string,
): Promise<ServiceWorkspaceFilesData> {
  const workspace = await requireWorkspace(folder);
  const [fileTree, instances] = await Promise.all([
    loadServiceFileTree(folder),
    workspace.isDeclared && workspace.serviceName
      ? loadServiceInstances(workspace.serviceName).catch(() => undefined)
      : [],
  ]);
  return { workspace, fileTree, instances };
}
