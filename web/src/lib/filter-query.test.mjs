import { assertEquals } from "jsr:@std/assert@1.0.19/equals";

import { buildFilterPageUrl, parseHistoryFilters } from "./filter-query.ts";

Deno.test(
  "history filters retain repeated values and only accept the current list's fields",
  () => {
    const params = new URLSearchParams(
      "page=4&status=unknown&status=failed&excludeStatus=running&nodeId=a&nodeId=+b+" +
        "&serviceName=+&type=deploy&excludeDataName=media",
    );
    for (const kind of ["tasks", "backups"]) {
      const filters = parseHistoryFilters(params, kind);
      const last = kind === "tasks" ? "type=deploy" : "excludeDataName=media";
      assertEquals(
        buildFilterPageUrl("/" + kind, 1, filters),
        `/${kind}?status=failed&excludeStatus=running&nodeId=a&nodeId=b&${last}`,
      );
    }
  },
);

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
