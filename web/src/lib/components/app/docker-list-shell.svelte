<script lang="ts">
  import { Search } from "@lucide/svelte";
  import { onDestroy, type Snippet } from "svelte";
  import { goto, invalidate } from "$app/navigation";
  import { page } from "$app/state";
  import {
    buildDockerListPageUrl,
    debouncedDockerListSearchState,
    dockerSearchDebounceMs,
    type DockerListSortDirection,
    type loadDockerList,
  } from "$lib/docker-list-query";

  import { Alert, AlertDescription } from "$lib/components/ui/alert";
  import { Badge } from "$lib/components/ui/badge";
  import { Button } from "$lib/components/ui/button";
  import {
    Card,
    CardContent,
    CardHeader,
    CardTitle,
  } from "$lib/components/ui/card";
  import { Input } from "$lib/components/ui/input";
  import { Skeleton } from "$lib/components/ui/skeleton";
  import ListPagination from "$lib/components/app/list-pagination.svelte";
  import { getMessages } from "$lib/i18n";

  const messages = getMessages();

  interface Props {
    resource: "containers" | "images" | "networks" | "volumes";
    data: Omit<Awaited<ReturnType<typeof loadDockerList>>, "items"> & {
      showSizes?: boolean;
    };
    itemCount: number;
    searchId: string;
    emptyText: string;
    children: Snippet<
      [
        {
          sortField: string;
          sortDirection: DockerListSortDirection;
          onSort: (field: string) => void;
        },
      ]
    >;
  }

  let { resource, data, itemCount, searchId, emptyText, children }: Props =
    $props();
  const labels = $derived($messages.docker[resource]);
  const countSummary = $derived(
    labels.countSummary
      .replace("{shown}", String(itemCount))
      .replace("{total}", String(data.totalCount)),
  );

  let searchQuery = $state("");
  let appliedSearch = $state("");
  let searchTimer: ReturnType<typeof setTimeout> | undefined;
  let sortField = $state("name");
  let sortDirection = $state<DockerListSortDirection>("asc");
  let currentPage = $state(1);
  let showSizes = $state(false);
  let refreshing = $state(false);
  const loading = $derived(!data.ready || refreshing);
  const loadingText = $derived(
    showSizes
      ? $messages.docker.volumes.loadingWithUsage
      : `${$messages.common.loading} ${labels.title}...`,
  );

  $effect(() => {
    refreshing = false;
    currentPage = data.page;
    searchQuery = appliedSearch = data.search;
    sortField = data.sortBy;
    sortDirection = data.sortDirection;
    showSizes = data.showSizes ?? false;
  });

  $effect(() => {
    if (!data.ready) return;
    const replace =
      appliedSearch !== data.search ||
      sortField !== data.sortBy ||
      sortDirection !== data.sortDirection;
    if (
      !replace &&
      currentPage === data.page &&
      showSizes === (data.showSizes ?? false)
    )
      return;

    let url = buildDockerListPageUrl(
      page.url.pathname,
      {
        page: currentPage,
        search: appliedSearch,
        sortBy: sortField,
        sortDirection,
      },
      "name",
    );
    if (showSizes)
      url += url.includes("?") ? "&showSizes=true" : "?showSizes=true";
    refreshing = true;
    void goto(url, { reset: false, replace });
  });

  onDestroy(() => clearTimeout(searchTimer));

  export async function refresh() {
    if (!data.ready) return;
    refreshing = true;
    try {
      await invalidate(`app:docker-${resource}`);
    } finally {
      refreshing = false;
    }
  }

  function onSort(field: string) {
    clearTimeout(searchTimer);
    appliedSearch = searchQuery;
    sortDirection =
      sortField === field && sortDirection === "asc" ? "desc" : "asc";
    sortField = field;
    currentPage = 1;
  }

  function onSearchInput() {
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      const next = debouncedDockerListSearchState(searchQuery, appliedSearch);
      if (next) {
        currentPage = next.page;
        appliedSearch = next.search;
      }
    }, dockerSearchDebounceMs);
  }

  function onClearSearch() {
    clearTimeout(searchTimer);
    searchQuery = appliedSearch = "";
    currentPage = 1;
  }

  function toggleSizes() {
    showSizes = !showSizes;
    currentPage = 1;
  }
</script>

<Card>
  <CardHeader>
    <div class="page-header">
      <div class="page-heading">
        <CardTitle class="page-title" level="1">{labels.title}</CardTitle>
        <p class="page-description">
          {labels.titleOnNode.replace("{nodeId}", data.nodeId)}
          {#if !loading && !data.error}
            <Badge variant="outline" class="ml-2">{data.totalCount}</Badge>
          {/if}
        </p>
      </div>
      <a
        href="/nodes/{data.nodeId}"
        class="text-sm text-muted-foreground transition-colors hover:text-foreground"
      >
        {$messages.common.back}
      </a>
    </div>

    <div class="flex flex-wrap items-center gap-3">
      <div class="relative w-full max-w-sm sm:flex-1">
        <label class="sr-only" for={searchId}>{labels.searchPlaceholder}</label>
        <Search
          class="absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground"
        />
        <Input
          id={searchId}
          type="text"
          placeholder={labels.searchPlaceholder}
          aria-label={labels.searchPlaceholder}
          class="pl-9"
          bind:value={searchQuery}
          oninput={onSearchInput}
        />
      </div>
      {#if searchQuery}
        <Button variant="ghost" size="sm" onclick={onClearSearch}>
          {$messages.common.cancel}
        </Button>
      {/if}
      {#if resource === "volumes"}
        <Button
          variant={showSizes ? "secondary" : "outline"}
          size="sm"
          aria-pressed={showSizes}
          onclick={toggleSizes}
          disabled={loading}
        >
          {$messages.docker.volumes.showSizes}
        </Button>
      {/if}
      <Button
        variant="outline"
        size="sm"
        onclick={() => void refresh()}
        disabled={loading}
      >
        {#if loading}{$messages.common.loading}...{:else}{$messages.common
            .refresh}{/if}
      </Button>
    </div>
  </CardHeader>
  <CardContent aria-busy={loading}>
    {#if data.error}
      <Alert variant="destructive">
        <AlertDescription>{$messages.error.loadFailed}</AlertDescription>
      </Alert>
    {:else if loading}
      <div class="min-h-80 space-y-3 py-2" role="status" aria-live="polite">
        <span class="sr-only">{loadingText}</span>
        {#each Array(7) as _}
          <div
            class="grid min-h-12 grid-cols-4 items-center gap-4 border-b py-3"
          >
            <Skeleton class="h-4 w-4/5" />
            <Skeleton class="h-4 w-3/5" />
            <Skeleton class="h-4 w-2/3" />
            <Skeleton class="h-8 w-20 justify-self-end" />
          </div>
        {/each}
      </div>
    {:else if itemCount > 0}
      {@render children({ sortField, sortDirection, onSort })}

      {#if data.totalCount > itemCount && countSummary}
        <div class="mt-3 text-center text-xs text-muted-foreground">
          {countSummary}
        </div>
      {/if}

      {#if data.totalCount > data.pageSize}
        <div class="mt-6">
          <ListPagination
            count={data.totalCount}
            perPage={data.pageSize}
            bind:page={currentPage}
          />
        </div>
      {/if}
    {:else if searchQuery}
      <div class="empty-state">
        {$messages.common.noData}
      </div>
    {:else}
      <div class="empty-state">{emptyText}</div>
    {/if}
  </CardContent>
</Card>
