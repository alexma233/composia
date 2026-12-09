import type { PageLoad } from "./$types";

import { loadRepoHead } from "$lib/api/controller";
import { loadServiceWorkspaces } from "$lib/api/service-index";
import {
  defaultServiceFilePath,
  normalizeServiceRelativePath,
} from "$lib/service-workspace";
import { loadServiceWorkspaceFile } from "$lib/api/service-workspace";
import { loadServiceWorkspaceSummary } from "$lib/api/service-workspace-route";
import { isEncryptedFilePath } from "$lib/service-workspace";

export const load: PageLoad = async ({ params, url, parent }) => {
  await parent();

  try {
    const [summary, repoHead, services] = await Promise.all([
      loadServiceWorkspaceSummary(params.folder),
      loadRepoHead(),
      loadServiceWorkspaces(),
    ]);
    const {
      workspace,
      tasks,
      backups,
      serviceDetail,
      imageUpdateChecks,
      fileTree,
    } = summary;
    const nodeContainers = serviceDetail?.instances ?? [];
    const requestedFile = url.searchParams.get("file") ?? "";
    const activeFilePath = requestedFile
      ? normalizeServiceRelativePath(requestedFile)
      : defaultServiceFilePath(fileTree);
    const initialFile = activeFilePath
      ? await loadServiceWorkspaceFile(workspace.folder, activeFilePath)
      : null;

    return {
      ready: true,
      error: null,
      workspace,
      tasks,
      backups,
      serviceDetail,
      imageUpdateChecks,
      services,
      nodeContainers,
      repoHead,
      fileTree,
      initialFile,
    };
  } catch (error) {
    const message =
      error instanceof Response
        ? await error.text()
        : error instanceof Error
          ? error.message
          : "Failed to load service detail.";
    return {
      ready: true,
      error: message,
      workspace: null,
      tasks: [],
      backups: [],
      serviceDetail: null,
      imageUpdateChecks: [],
      services: [],
      nodeContainers: [],
      repoHead: null,
      fileTree: [],
      initialFile: null,
    };
  }
};
