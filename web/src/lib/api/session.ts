const sessionPath = "/api/controller/session";

export type SessionUser = { name: string };

export async function loadSession(request: typeof fetch) {
  const response = await request(sessionPath, { cache: "no-store" });
  if (response.status === 401) return null;
  if (!response.ok) throw new Error("Failed to load session.");
  const user = (await response.json()) as SessionUser | null;
  if (typeof user?.name !== "string" || !user.name) {
    throw new Error("Invalid session response.");
  }
  return user;
}

export function signIn(key: string) {
  return fetch(sessionPath, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ key }),
  });
}

export async function signOut() {
  const response = await fetch(sessionPath, { method: "DELETE" });
  if (!response.ok) throw new Error("Failed to sign out.");
}

export function loginPath(url: URL) {
  return `/login?next=${encodeURIComponent(url.pathname + url.search)}`;
}

export function afterLoginPath(url: URL) {
  const next = url.searchParams.get("next");
  if (
    !next?.startsWith("/") ||
    next.startsWith("//") ||
    /[\\\u0000-\u001f]/.test(next)
  ) {
    return "/";
  }
  const target = new URL(next, url);
  return target.origin === url.origin &&
    !target.pathname.startsWith("//") &&
    target.pathname !== "/login"
    ? `${target.pathname}${target.search}${target.hash}`
    : "/";
}
