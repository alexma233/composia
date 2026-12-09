import { json } from "@sveltejs/kit";
import { listRepoCommits } from "$lib/api/controller";
import { jsonControllerError } from "$lib/api/controller-route";

export async function getCommitPage(query = new URLSearchParams()) {
  try {
    const pageSize = Math.min(
      Math.max(1, parseInt(query.get("pageSize") ?? "20", 10) || 20),
      100,
    );
    const cursor = query.get("cursor") ?? "";
    const result = await listRepoCommits(pageSize, cursor);
    return json(result);
  } catch (error) {
    return jsonControllerError(error, "Failed to load commit history.");
  }
}
