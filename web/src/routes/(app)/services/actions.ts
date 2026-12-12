import { createRepoServiceFolder } from "$lib/api/controller";
import { controllerEditErrorCode } from "$lib/api/controller-edit-error";
import { normalizeWorkspaceWritePath } from "$lib/service-workspace";

export async function createServiceFolder(form: FormData) {
  const baseRevision = String(form.get("baseRevision") ?? "");
  if (!baseRevision) return { errorCode: "BASE_REVISION_REQUIRED" };

  try {
    const folder = normalizeWorkspaceWritePath(String(form.get("folder") ?? ""));
    if (folder.includes("/")) return { errorCode: "EDIT_INVALID" };
    const write = await createRepoServiceFolder(folder, baseRevision);
    if (!write.commitId) return { errorCode: "EDIT_RETRY" };
    return { redirectTo: `/services/${encodeURIComponent(folder)}` };
  } catch (error) {
    return { errorCode: controllerEditErrorCode(error, true) };
  }
}
