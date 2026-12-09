import { json } from "@sveltejs/kit";

import { runContainerAction, type ContainerAction } from "$lib/api/controller";
import { jsonControllerError } from "$lib/api/controller-route";

export async function submitContainerAction(
  id: string,
  cid: string,
  action: string,
) {
  try {
    if (!isContainerAction(action)) {
      return json({ error: `Unsupported action: ${action}` }, { status: 400 });
    }

    return json(await runContainerAction(id, cid, action));
  } catch (error) {
    return jsonControllerError(error, "Failed to run container action");
  }
}

function isContainerAction(action: string): action is ContainerAction {
  return action === "start" || action === "stop" || action === "restart";
}
