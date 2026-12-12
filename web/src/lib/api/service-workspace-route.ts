import {
  loadBackups,
  loadServiceImageUpdateChecks,
  loadServiceInstances,
  loadTasks,
  type BackupSummary,
  type ImageUpdateCheckSummary,
  type ServiceInstanceDetail,
  type TaskSummary,
} from "$lib/api/controller";
import {
  loadServiceWorkspace,
  type ServiceWorkspaceSummary,
} from "$lib/api/service-index";
import { loadServiceFileTree } from "$lib/api/service-workspace";
import type { ServiceFileNode } from "$lib/service-workspace";

export type ServiceWorkspaceSummaryData = {
  workspace: ServiceWorkspaceSummary;
  tasks?: TaskSummary[];
  backups?: BackupSummary[];
  instances?: ServiceInstanceDetail[];
  imageUpdateChecks?: ImageUpdateCheckSummary[];
  fileTree?: ServiceFileNode[];
};

export type ServiceWorkspaceFilesData = {
  workspace: ServiceWorkspaceSummary;
  fileTree: ServiceFileNode[];
};

export async function requireWorkspace(folder: string) {
  const workspace = await loadServiceWorkspace(folder);
  if (!workspace) {
    throw new Response(JSON.stringify({ error: "Service folder not found." }), {
      status: 404,
      headers: { "content-type": "application/json" },
    });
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
): Promise<ServiceWorkspaceSummaryData> {
  const workspace = await requireWorkspace(folder);
  const service = workspace.isDeclared ? workspace.serviceName : "";
  const [tasks, backups, instances, imageUpdateChecks, fileTree] =
    await Promise.all([
      service
        ? loadTasks(1, 20, { serviceName: [service] })
            .then((result) => result.items)
            .catch(() => undefined)
        : [],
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
    ]);
  return {
    workspace,
    tasks,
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
  const fileTree = await loadServiceFileTree(folder);
  return { workspace, fileTree };
}
