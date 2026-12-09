import { json } from "@sveltejs/kit";

import {
  jsonError,
  loadServiceWorkspaceSummary,
} from "$lib/api/service-workspace-route";
import { loadServiceWorkspaceFile } from "$lib/api/service-workspace";
import { normalizeServiceRelativePath } from "$lib/service-workspace";

export async function getWorkspace(
  folder: string,
  query = new URLSearchParams(),
) {
  try {
    const summary = await loadServiceWorkspaceSummary(folder);
    const path = query.get("path");
    const normalizedPath = path ? normalizeServiceRelativePath(path) : "";
    const file = normalizedPath
      ? await loadServiceWorkspaceFile(folder, normalizedPath)
      : null;

    return json({ ...summary, file });
  } catch (error) {
    if (error instanceof Response) {
      return error;
    }
    return jsonError(error, "Failed to load service workspace.");
  }
}
