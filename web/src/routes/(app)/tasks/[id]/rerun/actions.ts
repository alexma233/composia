import { json } from "@sveltejs/kit";
import { runTaskAgain } from "$lib/api/controller";
import { jsonControllerError } from "$lib/api/controller-route";

export async function rerunTask(id: string) {
  try {
    return json(await runTaskAgain(id));
  } catch (error) {
    return jsonControllerError(error, "Failed to run task again.");
  }
}
