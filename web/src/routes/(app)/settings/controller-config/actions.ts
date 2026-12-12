import { json } from "@sveltejs/kit";

import { loadEditableControllerConfig, updateEditableControllerConfig } from "$lib/api/controller";
import { jsonApiError, jsonControllerEditError } from "$lib/api/controller-route";

export async function getEditableConfig() {
  try {
    return json(await loadEditableControllerConfig());
  } catch (error) {
    return jsonControllerEditError(error);
  }
}

export async function saveEditableConfig(body: { yaml?: unknown; revision?: unknown }) {
  if (typeof body.yaml !== "string" || typeof body.revision !== "string" || !body.revision) {
    return jsonApiError("EDIT_INVALID");
  }
  try {
    return json(await updateEditableControllerConfig(body.yaml, body.revision));
  } catch (error) {
    return jsonControllerEditError(error);
  }
}
