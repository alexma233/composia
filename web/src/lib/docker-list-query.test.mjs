import { assertEquals } from "jsr:@std/assert@1.0.19/equals";

import {
  buildDockerListPageUrl,
  debouncedDockerListSearchState,
  dockerSearchDebounceMs,
  loadDockerList,
} from "./docker-list-query.ts";

Deno.test(
  "Docker list loading keeps the requested page and valid sort even on failure",
  async () => {
    const url = new URL(
      "https://example.com/?page=2&search=cache&sortBy=driver&sortDesc=true",
    );
    let request;
    const page = await loadDockerList(
      "edge",
      url,
      ["name", "driver"],
      async (nodeId, query) => {
        request = { nodeId, query };
        throw new Error("offline");
      },
      true,
    );
    assertEquals(request, {
      nodeId: "edge",
      query: {
        page: 2,
        pageSize: 20,
        search: "cache",
        sortBy: "driver",
        sortDesc: true,
        includeSizes: true,
      },
    });
    assertEquals(page.error, true);
    assertEquals(page.items, []);
    assertEquals(page.page, 2);
    assertEquals(page.sortDirection, "desc");
  },
);

Deno.test(
  "Docker list URL builder keeps debounced search state shareable",
  () => {
    assertEquals(dockerSearchDebounceMs, 300);
    assertEquals(
      buildDockerListPageUrl(
        "/nodes/n1/docker/containers",
        {
          page: 1,
          search: "redis",
          sortBy: "name",
          sortDirection: "asc",
        },
        "name",
      ),
      "/nodes/n1/docker/containers?search=redis",
    );
  },
);

Deno.test(
  "Docker list debounced search resets page with applied search",
  () => {
    assertEquals(debouncedDockerListSearchState("redis", ""), {
      page: 1,
      search: "redis",
    });
    assertEquals(debouncedDockerListSearchState("redis", "redis"), null);
  },
);
