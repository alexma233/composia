import { json } from "@sveltejs/kit";

import {
  runServiceAction,
  type ComposeRecreateMode,
  type ImageUpdateSelection,
  type ServiceAction,
} from "$lib/api/controller";
import {
  jsonApiError,
  jsonCapabilityError,
  jsonControllerError,
} from "$lib/api/controller-route";
import { requireDeclaredWorkspace } from "$lib/api/service-workspace-route";

export async function queueServiceAction(
  folder: string,
  action: string,
  payload: {
    recreateMode?: string;
    imageUpdates?: ImageUpdateSelection[];
    useAllDetectedImageUpdates?: boolean;
    backupBeforeUpdate?: boolean;
    baseRevision?: string;
    commitMessage?: string;
  },
) {
  try {
    const workspace = await requireDeclaredWorkspace(folder);

    if (!isServiceAction(action)) {
      return jsonApiError("UNSUPPORTED_SERVICE_ACTION");
    }

    const guardedAction = serviceCapabilityAction(action);
    if (guardedAction) {
      const capability = workspace.actions[guardedAction];
      if (!capability.enabled) {
        return jsonCapabilityError(
          capability.reasonCode,
          "Service action is unavailable.",
        );
      }
    }

    return json(
      await runServiceAction(workspace.serviceName, action, {
        composeRecreateMode: parseComposeRecreateMode(payload.recreateMode),
        imageUpdates: payload.imageUpdates,
        useAllDetectedImageUpdates: payload.useAllDetectedImageUpdates,
        baseRevision: payload.baseRevision,
        commitMessage: payload.commitMessage,
        backupBeforeUpdate:
          typeof payload.backupBeforeUpdate === "boolean"
            ? payload.backupBeforeUpdate
            : undefined,
      }),
    );
  } catch (error) {
    return jsonControllerError(error, "Failed to run action.", {}, 400);
  }
}

function parseComposeRecreateMode(
  value: string | undefined,
): ComposeRecreateMode {
  switch (value) {
    case "no_recreate":
    case "force_recreate":
      return value;
    case "auto":
    default:
      return "auto";
  }
}

function serviceCapabilityAction(
  action: ServiceAction,
): "backup" | "dnsUpdate" | "caddySync" | "cloudflareTunnelSync" | null {
  switch (action) {
    case "backup":
      return "backup";
    case "dns_update":
      return "dnsUpdate";
    case "caddy_sync":
      return "caddySync";
    case "cloudflare_tunnel_sync":
      return "cloudflareTunnelSync";
    default:
      return null;
  }
}

function isServiceAction(action: string): action is ServiceAction {
  return (
    action === "deploy" ||
    action === "update" ||
    action === "stop" ||
    action === "restart" ||
    action === "backup" ||
    action === "image_check" ||
    action === "dns_update" ||
    action === "caddy_sync" ||
    action === "cloudflare_tunnel_sync"
  );
}
