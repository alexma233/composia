<script lang="ts">
  import { invalidate } from "$app/navigation";
  import type { PageData } from "./$types";
  import {
    loadNodeDetail,
    pruneNodeDocker,
    reloadNodeCaddy,
    syncNodeCaddyFiles,
  } from "$lib/api/controller";
  import { onMount } from "svelte";

  import {
    capabilityReasonMessage,
    nodeActionCapability,
  } from "$lib/capabilities";
  import DisabledReasonButton from "$lib/components/app/disabled-reason-button.svelte";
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
  import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogOverlay,
    DialogTitle,
  } from "$lib/components/ui/dialog";
  import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuTrigger,
  } from "$lib/components/ui/dropdown-menu";
  import { ChevronDown } from "@lucide/svelte";
  import { hasActiveOperations, startPolling } from "$lib/refresh";
  import {
    formatBytes,
    formatTimestamp,
    onlineStatusTone,
  } from "$lib/presenters";
  import { getMessages } from "$lib/i18n";

  const messages = getMessages();
  import TaskRow from "$lib/components/app/task-row.svelte";
  import {
    Table,
    TableBody,
    TableCaption,
    TableHead,
    TableHeader,
    TableRow,
  } from "$lib/components/ui/table";
  interface Props {
    data: PageData;
  }

  type PruneTarget =
    | "containers"
    | "images"
    | "images_all"
    | "networks"
    | "volumes"
    | "system"
    | "system_all"
    | "system_all_volumes";

  let { data }: Props = $props();
  let actionError = $state("");
  let queuedTaskId = $state("");
  let taskRefreshFailed = $state(false);
  let actionPending = $state(false);
  let imagePruneTarget = $state<"images_all" | "images">("images_all");
  let systemPruneTarget = $state<"system_all_volumes" | "system_all" | "system">(
    "system",
  );
  let pruneDialogOpen = $state(false);
  let pendingPruneTarget = $state<PruneTarget | null>(null);
  let caddySyncCapability = $derived(
    nodeActionCapability(data.node?.actions, "caddySync"),
  );
  let caddyReloadCapability = $derived(
    nodeActionCapability(data.node?.actions, "caddyReload"),
  );
  let caddySyncReason = $derived(
    caddySyncCapability.enabled
      ? ""
      : capabilityReasonMessage(caddySyncCapability.reasonCode, $messages),
  );
  let caddyReloadReason = $derived(
    caddyReloadCapability.enabled
      ? ""
      : capabilityReasonMessage(caddyReloadCapability.reasonCode, $messages),
  );
  let activeNodeId = $derived(data.nodeId);
  $effect(() => {
    if (activeNodeId) {
      actionPending = false;
      actionError = "";
      queuedTaskId = "";
      taskRefreshFailed = false;
      pendingPruneTarget = null;
      pruneDialogOpen = false;
    }
  });

  onMount(() =>
    startPolling(() => invalidate("app:node-detail"), {
      intervalMs: () =>
        hasActiveOperations(data.tasks.map((task) => task.status))
          ? 5000
          : 30000,
    }),
  );

  function pruneLabel(target: PruneTarget) {
    switch (target) {
      case "containers":
        return $messages.nodes.docker.prune.containers;
      case "images":
        return $messages.nodes.docker.prune.images;
      case "images_all":
        return $messages.nodes.docker.prune.imagesAll;
      case "networks":
        return $messages.nodes.docker.prune.networks;
      case "volumes":
        return $messages.nodes.docker.prune.volumes;
      case "system_all":
        return $messages.nodes.docker.prune.systemAll;
      case "system_all_volumes":
        return $messages.nodes.docker.prune.systemAllVolumes;
      case "system":
      default:
        return $messages.nodes.docker.prune.system;
    }
  }

  function requiresPruneWarning(target: PruneTarget) {
    return (
      target === "containers" ||
      target === "images_all" ||
      target === "volumes" ||
      target === "system" ||
      target === "system_all" ||
      target === "system_all_volumes"
    );
  }

  async function runAction(action: (nodeId: string) => Promise<{ taskId: string } | { reasonCode?: string }>) {
    if (!data.node || actionPending) return;
    const { nodeId } = data;
    actionPending = true;
    actionError = "";
    taskRefreshFailed = false;
    try {
      const result = await action(nodeId);
      if (nodeId !== data.nodeId) return;
      if ("taskId" in result && result.taskId) {
        queuedTaskId = result.taskId;
        void invalidate("app:node-detail").catch(() => {
          if (nodeId === data.nodeId) taskRefreshFailed = true;
        });
      } else {
        actionError = "reasonCode" in result && result.reasonCode
          ? capabilityReasonMessage(result.reasonCode, $messages)
          : $messages.nodes.docker.actionFailed;
      }
    } catch {
      if (nodeId === data.nodeId) actionError = $messages.nodes.docker.actionFailed;
    } finally {
      if (nodeId === data.nodeId) actionPending = false;
    }
  }

  function runCaddyAction(action: "caddySync" | "caddyReload") {
    return runAction(async (nodeId) => {
      const node = await loadNodeDetail(nodeId);
      const capability = node?.actions[action];
      if (!capability?.enabled) return { reasonCode: capability?.reasonCode };
      return action === "caddySync"
        ? syncNodeCaddyFiles(nodeId, { fullRebuild: true })
        : reloadNodeCaddy(nodeId);
    });
  }

  function requestPrune(target: PruneTarget) {
    if (actionPending) return;
    if (requiresPruneWarning(target)) {
      pendingPruneTarget = target;
      pruneDialogOpen = true;
      return;
    }
    void runAction((nodeId) => pruneNodeDocker(nodeId, target));
  }

  function confirmPrune() {
    const target = pendingPruneTarget;
    if (!target) return;
    pruneDialogOpen = false;
    pendingPruneTarget = null;
    void runAction((nodeId) => pruneNodeDocker(nodeId, target));
  }

  let pruneWarningDescription = $derived.by(() => {
    const target = pendingPruneTarget;
    const nodeId = data.node?.nodeId ?? data.node?.displayName ?? "";
    if (!target) {
      return "";
    }
    switch (target) {
      case "containers":
        return $messages.nodes.docker.prune.containersWarning.replace(
          "{nodeId}",
          nodeId,
        );
      case "images_all":
        return $messages.nodes.docker.prune.imagesAllWarning.replace("{nodeId}", nodeId);
      case "volumes":
        return $messages.nodes.docker.prune.volumesWarning.replace(
          "{nodeId}",
          nodeId,
        );
      case "system_all":
        return $messages.nodes.docker.prune.systemAllWarning.replace(
          "{nodeId}",
          nodeId,
        );
      case "system_all_volumes":
        return $messages.nodes.docker.prune.systemAllVolumesWarning.replace(
          "{nodeId}",
          nodeId,
        );
      case "system":
      default:
        return $messages.nodes.docker.prune.systemWarning.replace(
          "{nodeId}",
          nodeId,
        );
    }
  });
</script>

<svelte:head>
  <title
    >{data.node?.displayName ?? $messages.nodes.title} - {$messages.app
      .name}</title
  >
</svelte:head>

<div class="page-shell">
  <div class="page-stack">
    <Card>
      <CardHeader>
        {#if data.node}
          <div class="page-header">
            <div class="page-heading">
              <CardTitle class="page-title" level="1"
                >{data.node.displayName}</CardTitle
              >
              {#if data.node.displayName !== data.node.nodeId}
                <p class="page-meta">
                  {data.node.nodeId} · {$messages.dashboard.lastHeartbeat}
                  {formatTimestamp(data.node.lastHeartbeat)}
                </p>
              {:else}
                <p class="page-meta">
                  {$messages.dashboard.lastHeartbeat}
                  {formatTimestamp(data.node.lastHeartbeat)}
                </p>
              {/if}
            </div>
            <Badge variant={onlineStatusTone(data.node.isOnline)}>
              {data.node.isOnline
                ? $messages.status.online
                : $messages.status.offline}
            </Badge>
          </div>
        {/if}

        {#if actionError}
          <Alert variant="destructive"><AlertDescription>{actionError}</AlertDescription></Alert>
        {/if}
        {#if queuedTaskId}
          <Alert>
            <AlertDescription>
              <span role="status">{$messages.nodes.docker.actionQueued}</span>
              <a class="underline" href={`/tasks/${encodeURIComponent(queuedTaskId)}`}>
                {$messages.docker.containers.viewActionTask}
              </a>
            </AlertDescription>
          </Alert>
        {/if}
        {#if taskRefreshFailed}
          <Alert variant="destructive"><AlertDescription>{$messages.error.loadFailed}</AlertDescription></Alert>
        {/if}
        {#if data.error}
          <Alert variant="destructive">
            <AlertTitle>{$messages.error.loadFailed}</AlertTitle>
          </Alert>
        {/if}
      </CardHeader>
    </Card>

    <Card>
      <CardHeader>
        <CardTitle class="section-title" level="2"
          >{$messages.nodes.docker.title}</CardTitle
        >
      </CardHeader>
      <CardContent>
        {#if data.dockerStats}
          <div class="space-y-4">
            <div class="summary-grid sm:grid-cols-4 xl:grid-cols-4">
              <a
                href="/nodes/{data.node?.nodeId}/docker/containers"
                class="stat-link"
              >
                <div class="text-2xl font-semibold">
                  {data.dockerStats.containersRunning}/{data.dockerStats
                    .containersTotal}
                </div>
                <div class="text-xs text-muted-foreground">
                  {$messages.nodes.docker.containers}
                </div>
              </a>
              <a
                href="/nodes/{data.node?.nodeId}/docker/images"
                class="stat-link"
              >
                <div class="text-2xl font-semibold">
                  {data.dockerStats.images}
                </div>
                <div class="text-xs text-muted-foreground">
                  {$messages.nodes.docker.images}
                </div>
              </a>
              <a
                href="/nodes/{data.node?.nodeId}/docker/networks"
                class="stat-link"
              >
                <div class="text-2xl font-semibold">
                  {data.dockerStats.networks}
                </div>
                <div class="text-xs text-muted-foreground">
                  {$messages.nodes.docker.networks}
                </div>
              </a>
              <a
                href="/nodes/{data.node?.nodeId}/docker/volumes"
                class="stat-link"
              >
                <div class="text-2xl font-semibold">
                  {data.dockerStats.volumes}
                </div>
                <div class="text-xs text-muted-foreground">
                  {$messages.nodes.docker.volumes}
                </div>
              </a>
            </div>

            <div class="text-sm text-muted-foreground">
              {$messages.nodes.docker.version}
              {data.dockerStats.dockerServerVersion || $messages.common.unknown}
              {#if Number(data.dockerStats.volumesSizeBytes) > 0}
                · {formatBytes(data.dockerStats.volumesSizeBytes)}
                {$messages.nodes.docker.volumesSize}
              {/if}
              {#if Number(data.dockerStats.disksUsageBytes) > 0}
                · {formatBytes(data.dockerStats.disksUsageBytes)}
                {$messages.nodes.docker.diskUsage}
              {/if}
            </div>

            {#if data.node?.isOnline}
              <div class="flex flex-wrap gap-2">
                <DisabledReasonButton
                  reason={caddySyncReason}
                  variant="outline"
                  size="sm"
                  type="button"
                  onclick={() => runCaddyAction("caddySync")}
                  disabled={actionPending || !caddySyncCapability.enabled}
                  >{$messages.nodes.docker.rebuildCaddy}</DisabledReasonButton
                >
                <DisabledReasonButton
                  reason={caddyReloadReason}
                  variant="outline"
                  size="sm"
                  type="button"
                  onclick={() => runCaddyAction("caddyReload")}
                  disabled={actionPending || !caddyReloadCapability.enabled}
                  >{$messages.nodes.docker.reloadCaddy}</DisabledReasonButton
                >
                <Button
                  variant="outline"
                  size="sm"
                  type="button"
                  disabled={actionPending}
                  onclick={() => requestPrune("containers")}
                >
                  {$messages.nodes.docker.prune.containers}
                </Button>
                <div class="flex items-center">
                  <Button
                    variant="outline"
                    size="sm"
                    type="button"
                    class="rounded-r-none border-r-0"
                    disabled={actionPending}
                    onclick={() => requestPrune(imagePruneTarget)}
                  >
                    {imagePruneTarget === "images_all"
                      ? $messages.nodes.docker.prune.imagesAll
                      : $messages.nodes.docker.prune.images}
                  </Button>
                  <DropdownMenu>
                    <DropdownMenuTrigger>
                      {#snippet child({ props })}
                        <Button
                          {...props}
                          variant="outline"
                          size="sm"
                          type="button"
                          class="rounded-l-none px-2"
                          disabled={actionPending}
                          aria-label={`${pruneLabel(imagePruneTarget)} — ${$messages.nodes.docker.prune.menuLabel}`}
                        >
                          <ChevronDown class="size-4" aria-hidden="true" />
                        </Button>
                      {/snippet}
                    </DropdownMenuTrigger>
                    <DropdownMenuContent>
                      <DropdownMenuItem
                        onclick={() => (imagePruneTarget = "images_all")}
                      >
                        {$messages.nodes.docker.prune.imagesAll}
                      </DropdownMenuItem>
                      <DropdownMenuItem
                        onclick={() => (imagePruneTarget = "images")}
                      >
                        {$messages.nodes.docker.prune.images}
                      </DropdownMenuItem>
                    </DropdownMenuContent>
                  </DropdownMenu>
                </div>
                <Button
                  variant="outline"
                  size="sm"
                  type="button"
                  disabled={actionPending}
                  onclick={() => requestPrune("networks")}
                >
                  {$messages.nodes.docker.prune.networks}
                </Button>
                <Button
                  variant="outline"
                  size="sm"
                  type="button"
                  disabled={actionPending}
                  onclick={() => requestPrune("volumes")}
                >
                  {$messages.nodes.docker.prune.volumes}
                </Button>
                <div class="flex items-center">
                  <Button
                    variant="outline"
                    size="sm"
                    type="button"
                    class="rounded-r-none border-r-0"
                    disabled={actionPending}
                    onclick={() => requestPrune(systemPruneTarget)}
                  >
                    {systemPruneTarget === "system_all_volumes"
                      ? $messages.nodes.docker.prune.systemAllVolumes
                      : systemPruneTarget === "system_all"
                        ? $messages.nodes.docker.prune.systemAll
                        : $messages.nodes.docker.prune.system}
                  </Button>
                  <DropdownMenu>
                    <DropdownMenuTrigger>
                      {#snippet child({ props })}
                        <Button
                          {...props}
                          variant="outline"
                          size="sm"
                          type="button"
                          class="rounded-l-none px-2"
                          disabled={actionPending}
                          aria-label={`${pruneLabel(systemPruneTarget)} — ${$messages.nodes.docker.prune.menuLabel}`}
                        >
                          <ChevronDown class="size-4" aria-hidden="true" />
                        </Button>
                      {/snippet}
                    </DropdownMenuTrigger>
                    <DropdownMenuContent>
                      <DropdownMenuItem
                        onclick={() =>
                          (systemPruneTarget = "system_all_volumes")}
                      >
                        {$messages.nodes.docker.prune.systemAllVolumes}
                      </DropdownMenuItem>
                      <DropdownMenuItem
                        onclick={() => (systemPruneTarget = "system_all")}
                      >
                        {$messages.nodes.docker.prune.systemAll}
                      </DropdownMenuItem>
                      <DropdownMenuItem
                        onclick={() => (systemPruneTarget = "system")}
                      >
                        {$messages.nodes.docker.prune.system}
                      </DropdownMenuItem>
                    </DropdownMenuContent>
                  </DropdownMenu>
                </div>
              </div>
            {:else}
              <div class="text-sm text-muted-foreground">
                {$messages.nodes.docker.nodeOffline}
              </div>
            {/if}
          </div>
        {:else}
          <div class="text-sm text-muted-foreground">
            {$messages.nodes.docker.noStats}
          </div>
        {/if}
      </CardContent>
    </Card>

    <Dialog bind:open={pruneDialogOpen}>
      <DialogOverlay />
      <DialogContent class="max-w-md">
        <DialogHeader>
          <DialogTitle>{$messages.nodes.docker.prune.dialogTitle}</DialogTitle>
          <DialogDescription>{pruneWarningDescription}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            onclick={() => {
              pruneDialogOpen = false;
              pendingPruneTarget = null;
            }}
          >
            {$messages.common.cancel}
          </Button>
          <Button
            type="button"
            variant="destructive"
            onclick={() => confirmPrune()}
            disabled={!pendingPruneTarget || actionPending}
          >
            {$messages.nodes.docker.prune.confirmAction}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>

    <Card>
      <CardHeader class="section-header">
        <div class="section-heading">
          <CardTitle class="section-title" level="2">
            {#if data.node}
              <a
                class="hover:text-foreground/80 transition-colors"
                href={`/tasks?nodeId=${encodeURIComponent(data.node.nodeId)}`}
              >
                {$messages.dashboard.recentTasks}
              </a>
            {:else}
              {$messages.dashboard.recentTasks}
            {/if}
          </CardTitle>
        </div>
      </CardHeader>
      <CardContent>
        {#if data.tasks.length}
          <Table>
            <TableCaption class="sr-only"
              >{$messages.tasks.tableCaption}</TableCaption
            >
            <TableHeader>
              <TableRow>
                <TableHead>{$messages.common.type}</TableHead>
                <TableHead>{$messages.services.service}</TableHead>
                <TableHead>{$messages.common.status}</TableHead>
                <TableHead class="w-52">{$messages.common.created}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {#each data.tasks as task}
                <TaskRow {task} showService />
              {/each}
            </TableBody>
          </Table>
        {:else}
          <div class="empty-state">{data.tasksUnavailable ? $messages.error.loadFailed : $messages.tasks.noTasks}</div>
        {/if}
      </CardContent>
    </Card>
  </div>
</div>
