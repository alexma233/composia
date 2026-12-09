import { json } from "@sveltejs/kit";
import { runTaskAgain } from "$lib/api/controller";
import { jsonControllerError } from "$lib/api/controller-route";

export async function rerunTask(id: string) {
  try {
    const result = await runTaskAgain(id);
    return json({
      taskId: result.taskId,
      status: result.status,
      repoRevision: result.repoRevision,
    });
  } catch (error) {
    return jsonControllerError(error, "Failed to run task again.");
  }
}
