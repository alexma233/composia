import { json } from "@sveltejs/kit";

import { createServiceWorkspaceDirectory } from "$lib/api/service-workspace";
import { jsonApiError, jsonControllerEditError } from "$lib/api/controller-route";
import { normalizeWorkspaceWritePath } from "$lib/service-workspace";

export async function createWorkspaceDirectory(
  folder: string,
  payload: {
    path?: string;
    baseRevision?: string;
  },
) {
  try {
    if (!payload.path || !payload.baseRevision) {
      return jsonApiError("PATH_REVISION_REQUIRED");
    }

    const write = await createServiceWorkspaceDirectory(
      folder,
      normalizeWorkspaceWritePath(payload.path),
      payload.baseRevision,
    );
    return json({ write });
  } catch (error) {
    return jsonControllerEditError(error);
  }
}
