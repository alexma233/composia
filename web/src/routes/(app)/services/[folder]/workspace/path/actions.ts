import { json } from "@sveltejs/kit";

import {
  deleteServiceWorkspacePath,
  moveServiceWorkspacePath,
} from "$lib/api/service-workspace";
import { jsonApiError, jsonControllerEditError } from "$lib/api/controller-route";
import { normalizeWorkspaceWritePath } from "$lib/service-workspace";

export async function moveWorkspacePath(
  folder: string,
  payload: {
    sourcePath?: string;
    destinationPath?: string;
    baseRevision?: string;
  },
) {
  try {
    if (
      !payload.sourcePath ||
      !payload.destinationPath ||
      !payload.baseRevision
    ) {
      return jsonApiError("SOURCE_DEST_REVISION_REQUIRED");
    }

    const write = await moveServiceWorkspacePath(
      folder,
      normalizeWorkspaceWritePath(payload.sourcePath),
      normalizeWorkspaceWritePath(payload.destinationPath),
      payload.baseRevision,
    );
    return json({ write });
  } catch (error) {
    return jsonControllerEditError(error);
  }
}

export async function deleteWorkspacePath(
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

    const write = await deleteServiceWorkspacePath(
      folder,
      normalizeWorkspaceWritePath(payload.path),
      payload.baseRevision,
    );
    return json({ write });
  } catch (error) {
    return jsonControllerEditError(error);
  }
}
