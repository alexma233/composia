import { json } from "@sveltejs/kit";

import { loadTaskDetail } from "$lib/api/controller";
import { jsonControllerError } from "$lib/api/controller-route";

export async function getTask(id: string) {
  try {
    return json({ task: await loadTaskDetail(id) });
  } catch (error) {
    return jsonControllerError(error, "Failed to load task detail.", {
      task: null,
    });
  }
}
