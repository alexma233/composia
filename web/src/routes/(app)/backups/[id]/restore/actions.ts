import { json } from "@sveltejs/kit";

import { loadBackupDetail, restoreBackup } from "$lib/api/controller";
import {
  jsonApiError,
  jsonCapabilityError,
  jsonControllerError,
} from "$lib/api/controller-route";

export async function queueRestore(id: string, body: { nodeId: string }) {
  try {
    const nodeId = body?.nodeId;
    if (typeof nodeId !== "string" || !nodeId.trim()) {
      return jsonApiError("NODE_ID_REQUIRED");
    }

    const backup = await loadBackupDetail(id);
    if (!backup.actions.restore.enabled) {
      return jsonCapabilityError(
        backup.actions.restore.reasonCode,
        "Restore is unavailable.",
      );
    }

    const result = await restoreBackup(id, nodeId.trim());
    return json({
      taskId: result.taskId,
      status: result.status,
      repoRevision: result.repoRevision,
    });
  } catch (error) {
    return jsonControllerError(error, "Failed to start restore.");
  }
}
