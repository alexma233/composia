import { redirect } from "@sveltejs/kit";
import { afterLoginPath, loadSession } from "$lib/api/session";
import type { PageLoad } from "./$types";

export const load: PageLoad = async ({ fetch, url }) => {
  const next = afterLoginPath(url);
  if (await loadSession(fetch).catch(() => null)) redirect(303, next);
  return { next };
};
