import { json } from "@sveltejs/kit";

import {
  controllerErrorCode,
  controllerErrorMessage,
  controllerErrorStatus,
} from "$lib/api/controller";

export function jsonControllerError(
  error: unknown,
  fallback: string,
  payload: Record<string, unknown> = {},
  fallbackStatus = 500,
) {
  const code = controllerErrorCode(error);
  return json(
    {
      ...payload,
      error: controllerErrorMessage(error, fallback),
      ...(code ? { code } : {}),
    },
    { status: controllerErrorStatus(error, fallbackStatus) },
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
