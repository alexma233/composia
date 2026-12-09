import { json } from "@sveltejs/kit";

import { loadServiceWorkspaceFiles } from "$lib/api/service-workspace-route";
import {
  deleteServiceWorkspacePath,
  moveServiceWorkspacePath,
} from "$lib/api/service-workspace";
import { jsonApiError } from "$lib/api/controller-route";
import { normalizeServiceRelativePath } from "$lib/service-workspace";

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
      normalizeServiceRelativePath(payload.sourcePath),
      normalizeServiceRelativePath(payload.destinationPath),
      payload.baseRevision,
    );
    const { workspace, fileTree } = await loadServiceWorkspaceFiles(folder);
    return json({ write, workspace, fileTree });
  } catch (error) {
    return json(
      {
        error: error instanceof Error ? error.message : "Failed to move path.",
        errorCode: "MOVE_PATH_FAILED",
      },
      { status: 400 },
    );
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
      normalizeServiceRelativePath(payload.path),
      payload.baseRevision,
    );
    const { workspace, fileTree } = await loadServiceWorkspaceFiles(folder);
    return json({ write, workspace, fileTree });
  } catch (error) {
    return json(
      {
        error:
          error instanceof Error ? error.message : "Failed to delete path.",
        errorCode: "DELETE_PATH_FAILED",
      },
      { status: 400 },
    );
  }
}
