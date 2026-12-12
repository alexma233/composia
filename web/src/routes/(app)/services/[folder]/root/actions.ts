import { json } from "@sveltejs/kit";

import { deleteRepoPath, moveRepoPath } from "$lib/api/controller";
import { jsonApiError, jsonControllerEditError } from "$lib/api/controller-route";
import { normalizeWorkspaceWritePath } from "$lib/service-workspace";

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
    return json({ write, redirectTo: `/services/${encodeURIComponent(nextFolder)}` });
  } catch (error) {
    return jsonControllerEditError(error);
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
    return jsonControllerEditError(error);
  }
}

function normalizeServiceRootFolder(input: string) {
  const folder = normalizeWorkspaceWritePath(input);
  if (!folder || folder.includes("/")) {
    throw new RangeError("Service folder must stay a single top-level directory.");
  }
  return folder;
}
