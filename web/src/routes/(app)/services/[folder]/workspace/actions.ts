import { json } from "@sveltejs/kit";

import {
  loadServiceWorkspaceFiles,
  loadServiceWorkspaceSummary,
  requireWorkspace,
} from "$lib/api/service-workspace-route";
import { jsonControllerError } from "$lib/api/controller-route";
import { loadServiceWorkspaceFile } from "$lib/api/service-workspace";
import { normalizeServiceRelativePath } from "$lib/service-workspace";

export async function getWorkspace(
  folder: string,
  query = new URLSearchParams(),
) {
  try {
    const path = query.get("path");
    const normalizedPath = path ? normalizeServiceRelativePath(path) : "";
    if (normalizedPath) {
      await requireWorkspace(folder);
      return json({ file: await loadServiceWorkspaceFile(folder, normalizedPath) });
    }
    return json(await loadServiceWorkspaceSummary(folder));
  } catch (error) {
    if (error instanceof Response) {
      return error;
    }
    return jsonControllerError(error, "Failed to load service workspace.");
  }
}

export async function getWorkspaceFiles(folder: string) {
  try {
    return json(await loadServiceWorkspaceFiles(folder));
  } catch (error) {
    if (error instanceof Response) return error;
    return jsonControllerError(error, "Failed to load workspace files.");
  }
}
