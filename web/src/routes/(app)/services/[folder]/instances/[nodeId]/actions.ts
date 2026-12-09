import { json } from "@sveltejs/kit";

import { loadServiceInstance } from "$lib/api/controller";
import { jsonApiError, jsonControllerError } from "$lib/api/controller-route";
import { requireWorkspace } from "$lib/api/service-workspace-route";

export async function getInstance(folder: string, nodeId: string) {
  try {
    const workspace = await requireWorkspace(folder);
    if (!workspace.isDeclared || !workspace.serviceName) {
      return jsonApiError("SERVICE_NOT_DECLARED", 404);
    }

    const instance = await loadServiceInstance(
      workspace.serviceName,
      nodeId,
      true,
    );
    if (!instance) {
      return jsonApiError("SERVICE_INSTANCE_NOT_FOUND", 404);
    }
    return json({ instance });
  } catch (error) {
    if (error instanceof Response) {
      return error;
    }
    return jsonControllerError(error, "Failed to load service instance.");
  }
}
