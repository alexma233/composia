import { json } from "@sveltejs/kit";

import {
  loadServiceWorkspaceFiles,
  requireWorkspace,
} from "$lib/api/service-workspace-route";
import { saveServiceWorkspaceFile } from "$lib/api/service-workspace";
import { jsonApiError } from "$lib/api/controller-route";
import { normalizeServiceRelativePath } from "$lib/service-workspace";

export async function saveWorkspaceFile(
  folder: string,
  payload: {
    path?: string;
    content?: string;
    baseRevision?: string;
  },
) {
  try {
    const workspace = await requireWorkspace(folder);
    if (!payload.path || !payload.baseRevision) {
      return jsonApiError("PATH_REVISION_REQUIRED");
    }

    const path = normalizeServiceRelativePath(payload.path);
    const result = await saveServiceWorkspaceFile(
      folder,
      path,
      payload.content ?? "",
      payload.baseRevision,
    );
    const { fileTree } = await loadServiceWorkspaceFiles(folder);

    return json({
      file: result.file,
      write: result.write,
      workspace,
      fileTree,
    });
  } catch (error) {
    return json(
      {
        error: error instanceof Error ? error.message : "Failed to save file.",
        errorCode: "SAVE_FILE_FAILED",
      },
      { status: 400 },
    );
  }
}
