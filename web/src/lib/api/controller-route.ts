import { controllerErrorStatus } from "$lib/api/controller";
import type { Dictionary } from "$lib/i18n";

export function controllerErrorMessage(
  error: unknown,
  messages: Dictionary,
  fallback: string,
) {
  return controllerErrorStatus(error) === 401
    ? messages.apiError.authenticationRequired
    : fallback;
}
