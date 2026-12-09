import { json } from "@sveltejs/kit";

import { removeNodeContainer } from "$lib/api/controller";
import { jsonControllerError } from "$lib/api/controller-route";

export async function removeContainer(
  id: string,
  cid: string,
  payload: { force?: boolean; removeVolumes?: boolean },
) {
  try {
    return json(
      await removeNodeContainer(id, cid, {
        force: payload.force === true,
        removeVolumes: payload.removeVolumes === true,
      }),
    );
  } catch (error) {
    return jsonControllerError(error, "Failed to remove container");
  }
}
