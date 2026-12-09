import { json } from "@sveltejs/kit";

import { forgetNodeRustic, loadSystemCapabilities } from "$lib/api/controller";
import {
  jsonCapabilityError,
  jsonControllerError,
} from "$lib/api/controller-route";

export async function forgetRustic() {
  try {
    const capabilities = await loadSystemCapabilities();
    if (!capabilities.global.rusticMaintenance.enabled) {
      return jsonCapabilityError(
        capabilities.global.rusticMaintenance.reasonCode,
        "Rustic maintenance is unavailable.",
      );
    }
    const result = await forgetNodeRustic();
    return json({ taskId: result.taskId });
  } catch (error) {
    return jsonControllerError(error, "Failed to start rustic forget.");
  }
}
