import { json } from "@sveltejs/kit";
import { WEB_BROWSER_CONTROLLER_ADDR } from "$app/env/private";
import type { RequestHandler } from "./$types";

import { svelteKitRouteParam } from "$lib/server/docker-route";

import { controllerConfig, openContainerExec } from "$lib/server/controller";
import { jsonControllerError } from "$lib/server/controller-route";

export const POST: RequestHandler = async ({ params, request, url }) => {
  const config = controllerConfig();
  if (!config.ready) {
    return json({ error: config.reason }, { status: 503 });
  }

  try {
    const payload = (await request.json().catch(() => ({}))) as {
      command?: string[];
      rows?: number;
      cols?: number;
    };
    const session = await openContainerExec(
      params.id,
      svelteKitRouteParam(params.cid),
      payload.command ?? [],
      payload.rows ?? 24,
      payload.cols ?? 80,
      url.origin,
    );
    const browserControllerBaseUrl =
      WEB_BROWSER_CONTROLLER_ADDR?.trim() || config.baseUrl;
    const controllerUrl = new URL(browserControllerBaseUrl);
    const wsProtocol = controllerUrl.protocol === "https:" ? "wss:" : "ws:";
    const websocketUrl = `${wsProtocol}//${controllerUrl.host}${session.websocketPath}`;
    return json({ ...session, websocketUrl });
  } catch (error) {
    return jsonControllerError(error, "Failed to open terminal");
  }
};
