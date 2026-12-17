import {
  migrateService,
  runServiceAction,
  type ServiceAction,
  type ServiceWorkspaceSummary,
} from "$lib/api/controller";
import { controllerEditErrorCode } from "$lib/api/controller-edit-error";
import { requireDeclaredWorkspace } from "$lib/api/service-workspace-route";

export type Deployment = {
  baseRevision: string;
  deployTarget: Pick<ServiceWorkspaceSummary, "serviceName" | "nodes">;
};

const capabilityKeys = {
  deploy: null,
  stop: null,
  restart: "restart",
  update: "update",
  backup: "backup",
  image_check: "imageCheck",
  dns_update: "dnsUpdate",
  caddy_sync: "caddySync",
  cloudflare_tunnel_sync: "cloudflareTunnelSync",
} as const;

export async function queueServiceAction(
  folder: string,
  action: ServiceAction,
  options: NonNullable<Parameters<typeof runServiceAction>[2]>,
  deployTarget?: Deployment["deployTarget"],
) {
  try {
    const workspace = await requireDeclaredWorkspace(folder);
    if (action === "deploy") {
      if (!options.baseRevision || !deployTarget) {
        return { errorCode: "EDIT_STALE_REVISION" };
      }
      // Saving metadata can change the service or its targets after confirmation.
      if (
        workspace.serviceName !== deployTarget.serviceName ||
        workspace.nodes.length !== deployTarget.nodes.length ||
        workspace.nodes.some((node) => !deployTarget.nodes.includes(node))
      ) {
        return { changedDeployTarget: workspace };
      }
    }

    const { actions } = workspace;
    if (
      action === "update" &&
      options.backupBeforeUpdate &&
      !actions.backup.enabled
    ) {
      return { reasonCode: actions.backup.reasonCode };
    }
    const key = capabilityKeys[action];
    if (key && !actions[key].enabled)
      return { reasonCode: actions[key].reasonCode };

    return await runServiceAction(workspace.serviceName, action, {
      ...options,
      nodeIds: action === "deploy" ? workspace.nodes : undefined,
    });
  } catch (error) {
    if (
      action === "restart" &&
      controllerEditErrorCode(error) === "RESTART_CONFIG_ONLY_SERVICE"
    ) {
      return { errorCode: "RESTART_CONFIG_ONLY_SERVICE" };
    }
    if (
      (action === "deploy" || action === "update") &&
      controllerEditErrorCode(error) === "EDIT_STALE_REVISION"
    ) {
      return { errorCode: "EDIT_STALE_REVISION" };
    }
    throw error;
  }
}

export async function queueMigration(
  folder: string,
  sourceNodeId: string,
  targetNodeId: string,
) {
  if (!sourceNodeId || !targetNodeId)
    return { errorCode: "SOURCE_TARGET_NODE_REQUIRED" };
  const workspace = await requireDeclaredWorkspace(folder);
  const { migrate } = workspace.actions;
  if (!migrate.enabled) return { reasonCode: migrate.reasonCode };
  return migrateService(workspace.serviceName, sourceNodeId, targetNodeId);
}
