import { ControllerRpcError } from "./controller-rpc.ts";

export function controllerEditErrorCode(error: unknown, newProcedure = false) {
  if (error instanceof RangeError) return "EDIT_INVALID";
  if (!(error instanceof ControllerRpcError)) return "EDIT_RETRY";
  if (error.reasonCode) return error.reasonCode;
  const code = error.code?.toLowerCase();
  if (newProcedure && (code === "unimplemented" || error.status === 404)) {
    return "EDIT_UPGRADE_REQUIRED";
  }
  if (code === "invalid_argument") return "EDIT_INVALID";
  if (code === "already_exists") return "EDIT_PATH_EXISTS";
  if (code === "failed_precondition") {
    // Older controllers share this code across unrelated preconditions.
    if (
      error.message === "base_revision does not match current HEAD" ||
      /^base_revision "[^"\n]*" does not match current (HEAD|config revision) /.test(
        error.message,
      ) ||
      error.message ===
        "controller config changed while the edit was being validated"
    )
      return "EDIT_STALE_REVISION";
    if (error.message === "repo path already exists") return "EDIT_PATH_EXISTS";
    if (
      error.message.startsWith("encrypted and plaintext files cannot coexist:")
    ) {
      return "EDIT_ENCRYPTED_CONFLICT";
    }
    if (error.message === "controller secrets are not configured") {
      return "EDIT_MISSING_SECRETS";
    }
    if (error.message.startsWith("queue controller config reload:"))
      return "EDIT_RETRY";
    return "EDIT_BLOCKED";
  }
  if (error.status === 401) return "AUTHENTICATION_REQUIRED";
  return error.status === 429 || error.status >= 500
    ? "EDIT_RETRY"
    : "EDIT_BLOCKED";
}
