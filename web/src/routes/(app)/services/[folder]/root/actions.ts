import { json } from "@sveltejs/kit";

import { deleteRepoPath, moveRepoPath } from "$lib/api/controller";
import { jsonApiError, jsonControllerError } from "$lib/api/controller-route";
import { normalizeServiceRelativePath } from "$lib/service-workspace";

export async function renameServiceRoot(
  folder: string,
  payload: {
    folder?: string;
    baseRevision?: string;
  },
) {
  try {
    if (!payload.baseRevision) {
      return jsonApiError("BASE_REVISION_REQUIRED");
    }

    const nextFolder = normalizeServiceRootFolder(payload.folder ?? "");
    const write = await moveRepoPath(folder, nextFolder, payload.baseRevision);
    return json({ write, redirectTo: `/services/${nextFolder}` });
  } catch (error) {
    return jsonControllerError(
      error,
      "Failed to rename service folder.",
      {},
      400,
    );
  }
}

export async function deleteServiceRoot(
  folder: string,
  payload: { baseRevision?: string },
) {
  try {
    if (!payload.baseRevision) {
      return jsonApiError("BASE_REVISION_REQUIRED");
    }

    const write = await deleteRepoPath(folder, payload.baseRevision);
    return json({ write, redirectTo: "/services" });
  } catch (error) {
    return jsonControllerError(
      error,
      "Failed to delete service folder.",
      {},
      400,
    );
  }
}

function normalizeServiceRootFolder(input: string) {
  const folder = normalizeServiceRelativePath(input);
  if (!folder || folder.includes("/")) {
    throw new Error("Service folder must stay a single top-level directory.");
  }
  return folder;
}
