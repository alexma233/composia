import { json } from "@sveltejs/kit";

import {
  controllerErrorCode,
  runServiceAction,
  type ComposeRecreateMode,
  type ImageUpdateSelection,
  type ServiceAction,
} from "$lib/api/controller";
import { controllerEditErrorCode } from "$lib/api/controller-edit-error";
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
    deployTarget?: { serviceName: string; nodes: string[] };
    commitMessage?: string;
  },
) {
  try {
    const workspace = await requireDeclaredWorkspace(folder);

    if (!isServiceAction(action)) {
      return jsonApiError("UNSUPPORTED_SERVICE_ACTION");
    }

    if (action === "deploy") {
      const target = payload.deployTarget;
      if (!payload.baseRevision || !target) return jsonApiError("EDIT_STALE_REVISION", 412);
      // Saving metadata can change the service or its targets after confirmation.
      if (workspace.serviceName !== target.serviceName ||
          workspace.nodes.length !== target.nodes.length ||
          workspace.nodes.some((node) => !target.nodes.includes(node))) {
        return json({ changedDeployTarget: workspace }, { status: 409 });
      }
    }

    if (action === "update" && payload.backupBeforeUpdate && !workspace.actions.backup.enabled) {
      return jsonCapabilityError(workspace.actions.backup.reasonCode, "Backup is unavailable.");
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
        nodeIds: action === "deploy" ? workspace.nodes : undefined,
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
    if (action === "restart" && controllerErrorCode(error) === "failed_precondition" &&
      error instanceof Error && /^service "[^"\n]*" declares infra\.config and cannot be restarted$/.test(error.message)) {
      return jsonApiError("RESTART_CONFIG_ONLY_SERVICE", 412);
    }
    if ((action === "deploy" || action === "update") && controllerEditErrorCode(error) === "EDIT_STALE_REVISION") {
      return jsonApiError("EDIT_STALE_REVISION", 412);
    }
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
): "restart" | "imageCheck" | "update" | "backup" | "dnsUpdate" | "caddySync" | "cloudflareTunnelSync" | null {
  switch (action) {
    case "update":
    case "restart":
    case "backup":
      return action;
    case "image_check":
      return "imageCheck";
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
