import { json } from "@sveltejs/kit";
import { syncRepo } from "$lib/api/controller";
import { jsonControllerError } from "$lib/api/controller-route";

export async function queueRepoSync() {
  try {
    const result = await syncRepo();
    return json({
      headRevision: result.headRevision,
      branch: result.branch,
      syncStatus: result.syncStatus,
      lastSyncError: result.lastSyncError,
      lastSuccessfulPullAt: result.lastSuccessfulPullAt,
    });
  } catch (error) {
    return jsonControllerError(error, "Failed to sync repo.");
  }
}
