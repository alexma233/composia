import { json } from "@sveltejs/kit";

import { loadServiceWorkspaceFiles } from "$lib/api/service-workspace-route";
import { createServiceWorkspaceDirectory } from "$lib/api/service-workspace";
import { jsonApiError } from "$lib/api/controller-route";
import { normalizeServiceRelativePath } from "$lib/service-workspace";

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
      normalizeServiceRelativePath(payload.path),
      payload.baseRevision,
    );
    const { workspace, fileTree } = await loadServiceWorkspaceFiles(folder);
    return json({ write, workspace, fileTree });
  } catch (error) {
    return json(
      {
        error:
          error instanceof Error
            ? error.message
            : "Failed to create directory.",
        errorCode: "CREATE_DIRECTORY_FAILED",
      },
      { status: 400 },
    );
  }
}
