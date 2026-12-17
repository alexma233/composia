import { assertEquals } from "jsr:@std/assert@1.0.19";
import { controllerEditErrorCode } from "./controller-edit-error.ts";
import { ControllerRpcError } from "./controller-rpc.ts";

Deno.test(
  "controllerEditErrorCode distinguishes stale revisions from other preconditions",
  () => {
    const failed = (message) =>
      new ControllerRpcError({
        procedure: "/edit",
        status: 400,
        code: "failed_precondition",
        message,
      });
    assertEquals(
      controllerEditErrorCode(
        failed("base_revision does not match current HEAD"),
      ),
      "EDIT_STALE_REVISION",
    );
    assertEquals(
      controllerEditErrorCode(
        failed('base_revision "old" does not match current HEAD "new"'),
      ),
      "EDIT_STALE_REVISION",
    );
    assertEquals(
      controllerEditErrorCode(
        failed(
          'base_revision "old" does not match current config revision "new"',
        ),
      ),
      "EDIT_STALE_REVISION",
    );
    assertEquals(
      controllerEditErrorCode(
        failed("controller config changed while the edit was being validated"),
      ),
      "EDIT_STALE_REVISION",
    );
    assertEquals(
      controllerEditErrorCode(failed('service "test" has an active task')),
      "EDIT_BLOCKED",
    );
    assertEquals(
      controllerEditErrorCode(
        failed("queue controller config reload: private detail"),
      ),
      "EDIT_RETRY",
    );
    assertEquals(
      controllerEditErrorCode(failed("repo path already exists")),
      "EDIT_PATH_EXISTS",
    );
  },
);

Deno.test(
  "controllerEditErrorCode does not include response messages in edit errors",
  () => {
    const rpcError = (status, code) =>
      new ControllerRpcError({
        procedure: "/edit",
        status,
        code,
        message: "private config fragment",
      });
    assertEquals(
      controllerEditErrorCode(rpcError(400, "invalid_argument")),
      "EDIT_INVALID",
    );
    assertEquals(
      controllerEditErrorCode(rpcError(503, "unavailable")),
      "EDIT_RETRY",
    );
    assertEquals(
      controllerEditErrorCode(rpcError(404, null), true),
      "EDIT_UPGRADE_REQUIRED",
    );
    assertEquals(
      controllerEditErrorCode(rpcError(501, "unimplemented"), true),
      "EDIT_UPGRADE_REQUIRED",
    );
  },
);
