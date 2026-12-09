import { json } from "@sveltejs/kit";

import { createMigrationRollback } from "$lib/api/controller";
import { jsonApiError, jsonControllerError } from "$lib/api/controller-route";

export async function rollbackTask(
  id: string,
  body: {
    rollbackDns: boolean;
    deploySource: boolean;
    stopTarget: boolean;
    cleanupTarget: boolean;
  },
) {
  try {
    const rollbackDns = body?.rollbackDns === true;
    const deploySource = body?.deploySource === true;
    const stopTarget = body?.stopTarget === true;
    const cleanupTarget = body?.cleanupTarget === true;
    if (!rollbackDns && !deploySource && !stopTarget && !cleanupTarget) {
      return jsonApiError("ROLLBACK_ACTION_REQUIRED");
    }

    const result = await createMigrationRollback(id, {
      rollbackDns,
      deploySource,
      stopTarget,
      cleanupTarget,
    });
    return json({
      taskId: result.taskId,
      status: result.status,
      repoRevision: result.repoRevision,
    });
  } catch (error) {
    return jsonControllerError(error, "Failed to create migration rollback.");
  }
}
