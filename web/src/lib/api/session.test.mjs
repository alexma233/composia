import { assertEquals } from "jsr:@std/assert@1.0.19";

import { afterLoginPath, loginPath } from "./session.ts";

Deno.test("returns to the original local route after login", () => {
  const original = new URL("https://composia.example.com/tasks?status=running");
  const login = new URL(loginPath(original), original.origin);
  assertEquals(afterLoginPath(login), "/tasks?status=running");
});

Deno.test("ignores a nonlocal or unsafe login destination", () => {
  const login = new URL("https://composia.example.com/login");
  for (const target of [
    "https://example.com/",
    "//example.com/",
    "/\\example.com/",
    "/.//example.com/",
    "/login",
  ]) {
    login.searchParams.set("next", target);
    assertEquals(afterLoginPath(login), "/", target);
  }
});
