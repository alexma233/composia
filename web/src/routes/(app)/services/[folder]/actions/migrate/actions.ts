import { json } from "@sveltejs/kit";

import { migrateService } from "$lib/api/controller";
import {
  jsonApiError,
  jsonCapabilityError,
  jsonControllerError,
} from "$lib/api/controller-route";
import { requireDeclaredWorkspace } from "$lib/api/service-workspace-route";

export async function queueMigration(
  folder: string,
  payload: {
    sourceNodeId?: string;
    targetNodeId?: string;
  },
) {
  try {
    if (!payload.sourceNodeId || !payload.targetNodeId) {
      return jsonApiError("SOURCE_TARGET_NODE_REQUIRED");
    }

    const workspace = await requireDeclaredWorkspace(folder);
    if (!workspace.actions.migrate.enabled) {
      return jsonCapabilityError(
        workspace.actions.migrate.reasonCode,
        "Migrate is unavailable.",
      );
    }
    return json(
      await migrateService(
        workspace.serviceName,
        payload.sourceNodeId,
        payload.targetNodeId,
      ),
    );
  } catch (error) {
    return jsonControllerError(error, "Failed to migrate service.", {}, 400);
  }
}
