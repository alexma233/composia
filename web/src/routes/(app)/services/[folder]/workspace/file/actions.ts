import { json } from "@sveltejs/kit";

import { requireWorkspace } from "$lib/api/service-workspace-route";
import { saveServiceWorkspaceFiles } from "$lib/api/service-workspace";
import { jsonApiError, jsonControllerEditError } from "$lib/api/controller-route";
import { normalizeWorkspaceWritePath } from "$lib/service-workspace";

export async function saveWorkspaceFiles(
  folder: string,
  payload: {
    files: { path: string; content: string }[];
    baseRevision?: string;
    createOnly?: boolean;
  },
) {
  try {
    if (!payload.files.length || !payload.baseRevision || (payload.createOnly && payload.files.length !== 1)) {
      return jsonApiError("PATH_REVISION_REQUIRED");
    }

    await requireWorkspace(folder);
    const files = payload.files.map(({ path, content }) => ({
      path: normalizeWorkspaceWritePath(path),
      content,
    }));
    const write = await saveServiceWorkspaceFiles(folder, files, payload.baseRevision, payload.createOnly === true);
    return json({ write });
  } catch (error) {
    if (error instanceof Response) return jsonApiError("EDIT_BLOCKED", error.status);
    return jsonControllerEditError(error, payload.createOnly === true);
  }
}
