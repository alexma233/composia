import { error, redirect } from "@sveltejs/kit";
import type { LayoutLoad } from "./$types";

import { loadSystemCapabilities } from "$lib/api/controller";
import { loadSession, loginPath } from "$lib/api/session";

export const load: LayoutLoad = async ({ depends, fetch, parent, url }) => {
  depends("app:capabilities");
  const user = await loadSession(fetch).catch(async () => {
    const { dictionary } = await parent();
    error(503, dictionary.error.sessionUnavailable);
  });
  if (!user) redirect(303, loginPath(url));

  return {
    user,
    capabilities: loadSystemCapabilities().catch(() => null),
  };
};
