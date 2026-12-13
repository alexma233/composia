import { json } from "@sveltejs/kit";

import { loadBackupDetail, restoreBackup, type RestoreSelection } from "$lib/api/controller";
import {
  jsonApiError,
  jsonCapabilityError,
  jsonControllerError,
} from "$lib/api/controller-route";

export async function queueRestore(id: string, body: RestoreSelection, appliedFingerprint: string) {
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

    const target = backup.restoreTargets.find((item) => item.nodeId === nodeId);
    if (
      !target?.modes.includes(body.mode) || target.appliedFingerprint !== appliedFingerprint ||
      body.additionalBackupIds.some((id) => !target.additionalItems.some((item) =>
        item.backupId === id && item.modes.includes(body.mode),
      ))
    ) {
      return jsonCapabilityError("missing_restore_target_node", "Restore selection is no longer available.");
    }
    return json(await restoreBackup(id, body));
  } catch (error) {
    return jsonControllerError(error, "Failed to start restore.");
  }
}
