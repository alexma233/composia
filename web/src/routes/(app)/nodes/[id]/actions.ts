import {
  loadNodeDetail,
  pruneNodeDocker,
  reloadNodeCaddy,
  syncNodeCaddyFiles,
} from "$lib/api/controller";

export const nodeActions = {
  syncCaddyFiles: async (id: string) => {
    const node = await loadNodeDetail(id);
    if (!node?.actions.caddySync.enabled) {
      return { reasonCode: node?.actions.caddySync.reasonCode };
    }
    return syncNodeCaddyFiles(id, { fullRebuild: true });
  },
  reloadCaddy: async (id: string) => {
    const node = await loadNodeDetail(id);
    if (!node?.actions.caddyReload.enabled) {
      return { reasonCode: node?.actions.caddyReload.reasonCode };
    }
    return reloadNodeCaddy(id);
  },
  prune: pruneNodeDocker,
};
