import { json } from "@sveltejs/kit";
import { controllerEditErrorCode } from "$lib/api/controller-edit-error";

import {
  controllerErrorCode,
  controllerErrorStatus,
} from "$lib/api/controller";

export function jsonControllerError(
  error: unknown,
  fallback: string,
  payload: Record<string, unknown> = {},
  fallbackStatus = 500,
) {
  const code = controllerErrorCode(error);
  const status = controllerErrorStatus(error, fallbackStatus);
  return json(
    {
      ...payload,
      error: fallback,
      ...(status === 401 ? { errorCode: "AUTHENTICATION_REQUIRED" } : {}),
      ...(code ? { code } : {}),
    },
    { status },
  );
}

export function jsonApiError(errorCode: string, status = 400) {
  return json({ errorCode }, { status });
}

export function jsonCapabilityError(reasonCode: string, fallback: string) {
  return json(
    {
      error: fallback,
      reasonCode,
    },
    { status: 412 },
  );
}

export function jsonControllerEditError(error: unknown, newProcedure = false) {
  const errorCode = controllerEditErrorCode(error, newProcedure);
  const status = errorCode === "EDIT_INVALID" ? 400 : controllerErrorStatus(error);
  return jsonApiError(errorCode, status);
}
