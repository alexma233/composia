import { json } from "@sveltejs/kit";

import { requireWorkspace } from "$lib/api/service-workspace-route";
import { saveServiceWorkspaceFile } from "$lib/api/service-workspace";
import { jsonApiError, jsonControllerEditError } from "$lib/api/controller-route";
import { normalizeWorkspaceWritePath } from "$lib/service-workspace";

export async function saveWorkspaceFile(
  folder: string,
  payload: {
    path?: string;
    content?: string;
    baseRevision?: string;
    createOnly?: boolean;
  },
) {
  try {
    if (!payload.path || !payload.baseRevision) {
      return jsonApiError("PATH_REVISION_REQUIRED");
    }

    await requireWorkspace(folder);
    const path = normalizeWorkspaceWritePath(payload.path);
    const result = await saveServiceWorkspaceFile(
      folder,
      path,
      payload.content ?? "",
      payload.baseRevision,
      payload.createOnly === true,
    );
    return json(result);
  } catch (error) {
    if (error instanceof Response) return jsonApiError("EDIT_BLOCKED", error.status);
    return jsonControllerEditError(error, payload.createOnly === true);
  }
}
