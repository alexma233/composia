import { json } from "@sveltejs/kit";

import { removeNodeNetwork } from "$lib/api/controller";
import { jsonControllerError } from "$lib/api/controller-route";

export async function removeNetwork(id: string, nid: string) {
  try {
    return json(await removeNodeNetwork(id, nid));
  } catch (error) {
    return jsonControllerError(error, "Failed to remove network");
  }
}
