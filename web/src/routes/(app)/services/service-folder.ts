import { normalizeWorkspaceWritePath } from "$lib/service-workspace";

export function normalizeServiceFolder(input: string) {
  const folder = normalizeWorkspaceWritePath(input);
  if (folder.includes("/")) {
    throw new RangeError(
      "Service folder must stay a single top-level directory.",
    );
  }
  return folder;
}
