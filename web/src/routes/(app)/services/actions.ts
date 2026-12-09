import { updateRepoFile } from "$lib/api/controller";
import { normalizeServiceRelativePath } from "$lib/service-workspace";

export async function createServiceFolder(form: FormData) {
  const folderInput = String(form.get("folder") ?? "");
  const baseRevision = String(form.get("baseRevision") ?? "");

  if (!baseRevision) {
    return {
      error: "Missing base revision.",
      folder: folderInput,
    };
  }

  let folder = "";
  try {
    folder = normalizeServiceRelativePath(folderInput);
  } catch (error) {
    return {
      error: error instanceof Error ? error.message : "Invalid folder name.",
      folder: folderInput,
    };
  }

  if (!folder || folder.includes("/")) {
    return {
      error: "New services must be created as a single top-level folder.",
      folder: folderInput,
    };
  }

  try {
    const composeWrite = await updateRepoFile(
      `${folder}/docker-compose.yaml`,
      "",
      baseRevision,
    );
    await updateRepoFile(
      `${folder}/composia-meta.yaml`,
      "",
      composeWrite.commitId,
    );
  } catch (error) {
    return {
      error:
        error instanceof Error
          ? error.message
          : "Failed to create service files.",
      folder: folderInput,
    };
  }

  return { redirectTo: `/services/${folder}` };
}
