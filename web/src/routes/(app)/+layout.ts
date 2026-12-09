import { redirect } from "@sveltejs/kit";
import type { LayoutLoad } from "./$types";

import { loadSystemCapabilities } from "$lib/api/controller";
import { loadSession, loginPath } from "$lib/api/session";

export const load: LayoutLoad = async ({ depends, fetch, url }) => {
  depends("app:capabilities");
  const user = await loadSession(fetch);
  if (!user) redirect(303, loginPath(url));

  return {
    user,
    capabilities: loadSystemCapabilities().catch(() => null),
  };
};
