import { assertEquals } from "jsr:@std/assert@1.0.19/equals";

import { buildFilterPageUrl } from "./filter-query.ts";

Deno.test("pagination preserves filters and omits the default page", () => {
  assertEquals(buildFilterPageUrl("/tasks", 1, {}), "/tasks");
  assertEquals(
    buildFilterPageUrl("/tasks", 1, { status: ["running"], nodeId: ["n1"] }),
    "/tasks?status=running&nodeId=n1",
  );
  assertEquals(
    buildFilterPageUrl("/tasks", 2, { status: ["running"], nodeId: ["n1"] }),
    "/tasks?page=2&status=running&nodeId=n1",
  );
});
