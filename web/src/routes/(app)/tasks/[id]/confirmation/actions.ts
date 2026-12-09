import { json } from "@sveltejs/kit";

import { resolveTaskConfirmation } from "$lib/api/controller";
import { jsonApiError, jsonControllerError } from "$lib/api/controller-route";

export async function confirmTask(id: string, body: { decision: string }) {
  try {
    const decision = body?.decision;
    if (decision !== "approve" && decision !== "reject") {
      return jsonApiError("INVALID_CONFIRMATION_DECISION");
    }

    const result = await resolveTaskConfirmation(id, decision);
    return json({
      taskId: result.taskId,
      status: result.status,
      repoRevision: result.repoRevision,
    });
  } catch (error) {
    return jsonControllerError(error, "Failed to resolve task confirmation.");
  }
}
