import { json } from "@sveltejs/kit";

import { removeNodeVolume } from "$lib/api/controller";
import { jsonControllerError } from "$lib/api/controller-route";

export async function removeVolume(id: string, vol: string) {
  try {
    return json(await removeNodeVolume(id, vol));
  } catch (error) {
    return jsonControllerError(error, "Failed to remove volume");
  }
}
