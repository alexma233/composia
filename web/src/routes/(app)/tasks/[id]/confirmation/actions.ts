import { json } from "@sveltejs/kit";

import { resolveTaskConfirmation, type TaskDecision } from "$lib/api/controller";
import { jsonApiError, jsonControllerError } from "$lib/api/controller-route";

export async function confirmTask(id: string, body: { decision: TaskDecision }) {
  try {
    const decision = body?.decision;
    if (decision !== "approve" && decision !== "rollback" && decision !== "acknowledge_migration_reconciled") {
      return jsonApiError("INVALID_CONFIRMATION_DECISION");
    }

    return json(await resolveTaskConfirmation(id, decision));
  } catch (error) {
    return jsonControllerError(error, "Failed to resolve task confirmation.");
  }
}
