import { json } from "@sveltejs/kit";

import { resumeMigrationSource } from "$lib/api/controller";
import { jsonControllerError } from "$lib/api/controller-route";

export async function resumeSource(id: string) {
  try {
    return json(await resumeMigrationSource(id));
  } catch (error) {
    return jsonControllerError(error, "Failed to resume the migration source.");
  }
}
