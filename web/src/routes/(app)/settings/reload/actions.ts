import { json } from "@sveltejs/kit";

import { reloadControllerConfig } from "$lib/api/controller";
import { jsonControllerError } from "$lib/api/controller-route";

export async function requestControllerReload() {
  try {
    const result = await reloadControllerConfig();
    return json({ accepted: result.accepted });
  } catch (error) {
    return jsonControllerError(error, "Failed to reload controller config.");
  }
}
