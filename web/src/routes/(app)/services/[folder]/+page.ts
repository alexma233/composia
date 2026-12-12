import type { PageLoad } from "./$types";

import { loadRepoHead } from "$lib/api/controller";
import { loadServiceWorkspaces } from "$lib/api/service-index";
import { defaultServiceFilePath } from "$lib/service-workspace";
import { loadServiceWorkspaceFile, sameCleanRepoRevision } from "$lib/api/service-workspace";
import { loadServiceWorkspaceSummary } from "$lib/api/service-workspace-route";

export const load: PageLoad = async ({ params, url, parent }) => {
  await parent();
  const folder = params.folder;
  const [summary, repoHead, services] = await Promise.all([
    loadServiceWorkspaceSummary(folder).catch(() => null),
    loadRepoHead().catch(() => null),
    loadServiceWorkspaces().catch(() => null),
  ]);
  const requestedFile = url.searchParams.get("file");
  const initialFilePath =
    requestedFile ?? defaultServiceFilePath(summary?.fileTree ?? []);
  const initialFile =
    initialFilePath && summary
      ? await loadServiceWorkspaceFile(folder, initialFilePath).catch(
          () => null,
        )
      : null;

  const verifiedRepoHead = initialFile && repoHead &&
      !sameCleanRepoRevision(repoHead, await loadRepoHead().catch(() => null))
    ? null
    : repoHead;

  return {
    folder,
    summary,
    repoHead: verifiedRepoHead,
    services,
    initialFilePath: initialFile?.path ?? initialFilePath,
    initialFile,
  };
};
