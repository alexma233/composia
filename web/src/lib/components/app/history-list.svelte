<script lang="ts">
  import { goto, invalidate } from "$app/navigation";
  import { page } from "$app/state";
  import { Filter } from "@lucide/svelte";
  import { onMount, type Snippet } from "svelte";
  import type { BackupSummary, TaskSummary } from "$lib/api/controller";
  import type { loadListFilterOptions } from "$lib/api/list-filter-options";
  import {
    Alert,
    AlertDescription,
    AlertTitle,
  } from "$lib/components/ui/alert";
  import { Badge } from "$lib/components/ui/badge";
  import { Button } from "$lib/components/ui/button";
  import {
    Card,
    CardContent,
    CardHeader,
    CardTitle,
  } from "$lib/components/ui/card";
  import * as Popover from "$lib/components/ui/popover";
  import {
    buildFilterPageUrl,
    historyStatuses,
    type QueryFilterValues,
  } from "$lib/filter-query";
  import { getMessages } from "$lib/i18n";
  import { taskStatusLabel, taskTypeLabel } from "$lib/presenters";
  import { hasActiveOperations, startPolling } from "$lib/refresh";
  import HistoryFilter from "./history-filter.svelte";
  import ListPagination from "./list-pagination.svelte";

  interface Props {
    data: {
      filters: QueryFilterValues;
      filterOptions: ReturnType<typeof loadListFilterOptions>;
      page: number;
      totalCount: number | null;
      error: boolean;
    } & (
      | { backups: BackupSummary[] }
      | { tasks: TaskSummary[]; actionable: TaskSummary[] }
    );
    children: Snippet;
  }

  let { data, children }: Props = $props();
  const messages = getMessages();
  const labels = $derived($messages.tasks.filters);
  const backups = $derived("backups" in data ? data.backups : null);
  const rows = $derived(
    "backups" in data ? data.backups : [...data.actionable, ...data.tasks],
  );
  const pageSize = 20;

  const taskTypeOptions = [
    "deploy",
    "update",
    "restart",
    "stop",
    "backup",
    "restore",
    "migrate",
    "migrate_rollback",
    "dns_update",
    "cloudflare_tunnel_sync",
    "caddy_sync",
    "caddy_reload",
    "image_check",
    "rustic_init",
    "prune",
    "rustic_forget",
    "rustic_prune",
    "docker_start",
    "docker_stop",
    "docker_restart",
    "docker_remove_container",
    "docker_remove_network",
    "docker_remove_volume",
    "docker_remove_image",
  ];

  onMount(() =>
    startPolling(() => invalidate(backups ? "app:backups" : "app:tasks"), {
      intervalMs: () =>
        hasActiveOperations(rows.map((row) => row.status)) ? 5000 : 30000,
    }),
  );

  let filterOptions = $state<Awaited<Props["data"]["filterOptions"]> | null>(
    null,
  );
  $effect(() => {
    let current = true;
    void data.filterOptions.then((options) => {
      if (current) filterOptions = options;
    });
    return () => {
      current = false;
    };
  });

  let open = $state(false);
  let draft = $state<QueryFilterValues>({});
  let modes = $state<Record<string, "include" | "exclude">>({
    status: "include",
    service: "include",
    node: "include",
    extra: "include",
  });
  const activeCount = $derived.by(() => {
    const f = data.filters;
    return [
      f.status.length || f.excludeStatus.length,
      f.serviceName.length || f.excludeServiceName.length,
      f.nodeId.length || f.excludeNodeId.length,
      backups
        ? f.dataName.length || f.excludeDataName.length
        : f.type.length || f.excludeType.length,
    ].filter(Boolean).length;
  });

  const statuses = $derived(
    historyStatuses.map((value) => {
      const label = taskStatusLabel(value, $messages);
      return { value, label, keywords: [label] };
    }),
  );
  const services = $derived(
    (filterOptions?.services ?? []).map(({ name }) => ({
      value: name,
      label: name,
    })),
  );
  const nodes = $derived(
    (filterOptions?.nodes ?? []).map(({ nodeId, displayName }) => ({
      value: nodeId,
      label: displayName,
      secondary: nodeId,
      search: `${displayName} ${nodeId ?? ""}`,
    })),
  );
  const types = $derived(
    taskTypeOptions.map((value) => {
      const label = taskTypeLabel(value, $messages);
      return { value, label, search: `${label} ${value}` };
    }),
  );
  const dataNames = $derived.by(() => {
    const names = [
      ...(draft.dataName ?? []),
      ...(draft.excludeDataName ?? []),
      ...(backups ?? []).map((backup) => backup.dataName),
    ];
    return Array.from(new Set(names.filter(Boolean)))
      .sort((a, b) => a.localeCompare(b))
      .map((value) => ({ value, label: value }));
  });

  function reset() {
    open = false;
    void goto(page.url.pathname);
  }

  function apply() {
    open = false;
    void goto(buildFilterPageUrl(page.url.pathname, 1, draft));
  }
</script>

<div class="page-shell">
  <Card>
    <CardHeader>
      <div class="page-header">
        <div class="page-heading">
          <CardTitle class="page-title" level="1">
            {backups ? $messages.backups.title : $messages.tasks.taskHistory}
          </CardTitle>
        </div>
        <div class="flex items-center gap-2">
          <Popover.Root
            bind:open
            onOpenChange={(next) => {
              if (next) draft = { ...data.filters };
            }}
          >
            <Popover.Trigger class="inline-flex">
              {#snippet child({ props })}
                <Button
                  type="button"
                  variant="outline"
                  class="gap-2"
                  {...props}
                >
                  <Filter class="size-4" />
                  {$messages.common.filter}
                  {#if activeCount}
                    <Badge variant="secondary">{activeCount}</Badge>
                  {/if}
                </Button>
              {/snippet}
            </Popover.Trigger>
            <Popover.Content
              class="w-[min(92vw,52rem)] p-4"
              align="end"
              sideOffset={8}
              role="dialog"
              aria-label={$messages.common.filter}
            >
              <div class="grid gap-3 md:grid-cols-2 xl:grid-cols-4">
                <HistoryFilter
                  label={$messages.common.status}
                  all={labels.allStatuses}
                  placeholder={labels.searchStatusPlaceholder}
                  empty={labels.noStatusesFound}
                  width="w-[min(92vw,20rem)]"
                  options={statuses}
                  bind:include={draft.status}
                  bind:exclude={draft.excludeStatus}
                  bind:mode={modes.status}
                />
                <HistoryFilter
                  label={labels.serviceName}
                  all={labels.allServices}
                  placeholder={labels.searchServicePlaceholder}
                  empty={labels.noServicesFound}
                  options={services}
                  bind:include={draft.serviceName}
                  bind:exclude={draft.excludeServiceName}
                  bind:mode={modes.service}
                />
                <HistoryFilter
                  label={labels.nodeId}
                  all={labels.allNodes}
                  placeholder={labels.searchNodePlaceholder}
                  empty={labels.noNodesFound}
                  options={nodes}
                  bind:include={draft.nodeId}
                  bind:exclude={draft.excludeNodeId}
                  bind:mode={modes.node}
                />
                {#if backups}
                  <HistoryFilter
                    label={$messages.backups.dataName}
                    all={$messages.backups.filters.allDataNames}
                    placeholder={$messages.backups.filters
                      .searchDataPlaceholder}
                    empty={$messages.backups.filters.noDataFound}
                    options={dataNames}
                    bind:include={draft.dataName}
                    bind:exclude={draft.excludeDataName}
                    bind:mode={modes.extra}
                  />
                {:else}
                  <HistoryFilter
                    label={labels.type}
                    all={labels.allTypes}
                    placeholder={labels.searchTypePlaceholder}
                    empty={labels.noTypesFound}
                    width="w-[min(92vw,24rem)]"
                    options={types}
                    bind:include={draft.type}
                    bind:exclude={draft.excludeType}
                    bind:mode={modes.extra}
                  />
                {/if}
              </div>
              <div class="mt-4 flex items-center justify-end gap-2">
                <Button type="button" variant="outline" onclick={reset}>
                  {$messages.common.reset}
                </Button>
                <Button type="button" onclick={apply}>
                  {$messages.common.apply}
                </Button>
              </div>
            </Popover.Content>
          </Popover.Root>
          {#if data.totalCount !== null}<Badge variant="outline">
              {data.totalCount}
            </Badge>{/if}
        </div>
      </div>
      {#if data.error}
        <Alert variant="destructive">
          <AlertTitle>{$messages.error.loadFailed}</AlertTitle>
        </Alert>
      {/if}
      {#if filterOptions?.unavailable}
        <Alert>
          <AlertDescription>
            {$messages.error.filterOptionsUnavailable}
          </AlertDescription>
        </Alert>
      {/if}
    </CardHeader>
    <CardContent>
      {#if rows.length}
        {@render children()}
      {:else if !data.error}
        <div class="empty-state">
          {#if activeCount}
            {backups
              ? $messages.backups.noBackupsForFilter
              : $messages.tasks.noTasksForFilter}
            <Button variant="link" size="sm" onclick={reset}>
              {$messages.common.reset}
            </Button>
          {:else}
            {backups ? $messages.backups.noBackups : $messages.tasks.noTasks}
          {/if}
        </div>
      {/if}
      {#if data.totalCount !== null && data.totalCount > pageSize}
        <div class="mt-6">
          <ListPagination
            count={data.totalCount}
            perPage={pageSize}
            page={data.page}
            onPageChange={(next) =>
              void goto(
                buildFilterPageUrl(page.url.pathname, next, data.filters),
              )}
          />
        </div>
      {/if}
    </CardContent>
  </Card>
</div>
