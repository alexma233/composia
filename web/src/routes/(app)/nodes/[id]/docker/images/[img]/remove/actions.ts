import { json } from "@sveltejs/kit";

import { removeNodeImage } from "$lib/api/controller";
import { jsonControllerError } from "$lib/api/controller-route";

export async function removeImage(
  id: string,
  img: string,
  payload: { force?: boolean },
) {
  try {
    return json(await removeNodeImage(id, img, payload.force === true));
  } catch (error) {
    return jsonControllerError(error, "Failed to remove image");
  }
}
