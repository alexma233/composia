import { json } from "@sveltejs/kit";

import {
  controllerErrorCode,
  controllerErrorStatus,
  loadEditableControllerConfig,
  updateEditableControllerConfig,
} from "$lib/api/controller";

export async function getEditableConfig() {
  try {
    return json(await loadEditableControllerConfig());
  } catch (error) {
    return controllerConfigError(error, "CONTROLLER_CONFIG_LOAD_FAILED");
  }
}

export async function saveEditableConfig(body: {
  yaml?: unknown;
  revision?: unknown;
}) {
  try {
    if (typeof body.yaml !== "string" || typeof body.revision !== "string") {
      return json(
        { errorCode: "CONTROLLER_CONFIG_INVALID_REQUEST" },
        { status: 400 },
      );
    }
    return json(await updateEditableControllerConfig(body.yaml, body.revision));
  } catch (error) {
    return controllerConfigError(error, "CONTROLLER_CONFIG_SAVE_FAILED");
  }
}

function controllerConfigError(error: unknown, errorCode: string) {
  const code = controllerErrorCode(error);
  return json(
    { errorCode, ...(code ? { code } : {}) },
    { status: controllerErrorStatus(error) },
  );
}
