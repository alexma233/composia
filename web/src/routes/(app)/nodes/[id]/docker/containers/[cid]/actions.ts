import { json } from "@sveltejs/kit";

import { inspectNodeContainer } from "$lib/api/controller";
import { jsonControllerError } from "$lib/api/controller-route";

export async function getContainerDetails(id: string, cid: string) {
  try {
    const rawJson = await inspectNodeContainer(id, cid);
    return json({ rawJson });
  } catch (error) {
    return jsonControllerError(error, "Failed to inspect container", {
      rawJson: null,
    });
  }
}
