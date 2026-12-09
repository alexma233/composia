import {
  loadNodeDetail,
  pruneNodeDocker,
  reloadNodeCaddy,
  syncNodeCaddyFiles,
} from "$lib/api/controller";

export const nodeActions = {
  syncCaddyFiles: async (id: string) => {
    try {
      const node = await loadNodeDetail(id);
      if (!node?.actions.caddySync.enabled) {
        return {
          success: false,
          errorCode: node?.actions.caddySync.reasonCode ?? "",
        };
      }
      const result = await syncNodeCaddyFiles(id, { fullRebuild: true });
      return { success: true, taskId: result.taskId };
    } catch (error) {
      return {
        success: false,
        error:
          error instanceof Error ? error.message : "Caddy file sync failed",
      };
    }
  },
  reloadCaddy: async (id: string) => {
    try {
      const node = await loadNodeDetail(id);
      if (!node?.actions.caddyReload.enabled) {
        return {
          success: false,
          errorCode: node?.actions.caddyReload.reasonCode ?? "",
        };
      }
      const result = await reloadNodeCaddy(id);
      return { success: true, taskId: result.taskId };
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : "Caddy reload failed",
      };
    }
  },
  prune: async (id: string, target: string) => {
    try {
      const result = await pruneNodeDocker(id, target);
      return { success: true, taskId: result.taskId };
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : "Prune failed",
      };
    }
  },
};
