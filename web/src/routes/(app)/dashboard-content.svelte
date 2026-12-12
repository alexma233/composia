<script lang="ts">
  import { invalidate } from "$app/navigation";
  import { onMount } from "svelte";
  import type { PageData } from "./$types";

  import { Badge } from "$lib/components/ui/badge";
  import {
    Card,
    CardContent,
    CardHeader,
    CardTitle,
  } from "$lib/components/ui/card";
  import { hasActiveOperations, startPolling } from "$lib/refresh";
  import { getMessages } from "$lib/i18n";

  const messages = getMessages();
  import BackupCard from "$lib/components/app/backup-card.svelte";
  import TaskCard from "$lib/components/app/task-card.svelte";
  interface Props {
    data: Awaited<PageData["content"]>;
  }

  let { data }: Props = $props();

  let recentTasks = $derived(data.tasks?.items ?? []);
  let recentBackups = $derived(data.backups?.items ?? []);

  onMount(() =>
    startPolling(() => invalidate("app:dashboard"), {
      intervalMs: () =>
        hasActiveOperations([
          ...recentTasks.map((task) => task.status),
          ...recentBackups.map((backup) => backup.status),
        ])
          ? 5000
          : 30000,
    }),
  );
</script>

<div class="page-shell">
  <div class="page-stack">
    <div class="page-header">
      <div class="page-heading">
        <CardTitle class="page-title" level="1"
          >{$messages.dashboard.title}</CardTitle
        >
      </div>
    </div>

    <div class="grid gap-4 sm:grid-cols-2">
      <a href="/services" class="no-underline">
        <Card class="transition-colors hover:bg-accent/50">
          <CardHeader class="pb-2">
            <CardTitle class="text-sm font-medium text-muted-foreground">
              {$messages.dashboard.services}
            </CardTitle>
          </CardHeader>
          <CardContent>
            <div class="text-3xl font-bold tabular-nums">
              {data.system
                ? $messages.dashboard.serviceStatRunning
                    .replace("{running}", String(data.system.runningServiceCount ?? 0))
                    .replace("{total}", String(data.system.serviceCount ?? 0))
                : $messages.common.unknown}
            </div>
          </CardContent>
        </Card>
      </a>

      <a href="/nodes" class="no-underline">
        <Card class="transition-colors hover:bg-accent/50">
          <CardHeader class="pb-2">
            <CardTitle class="text-sm font-medium text-muted-foreground">
              {$messages.dashboard.nodes}
            </CardTitle>
          </CardHeader>
          <CardContent>
            <div class="text-3xl font-bold tabular-nums">
              {data.system
                ? $messages.dashboard.nodeStatOnline
                    .replace("{online}", String(data.system.onlineNodeCount ?? 0))
                    .replace("{total}", String(data.system.configuredNodeCount ?? 0))
                : $messages.common.unknown}
            </div>
          </CardContent>
        </Card>
      </a>
    </div>

    <div class="grid gap-4 lg:grid-cols-2">
      <Card>
        <CardHeader>
          <div class="flex items-center justify-between gap-3">
            <CardTitle class="section-title" level="2">
              <a
                class="hover:text-foreground/80 transition-colors"
                href="/tasks">{$messages.dashboard.tasks}</a
              >
            </CardTitle>
            <Badge variant="outline">{data.tasks?.totalCount ?? $messages.common.unknown}</Badge>
          </div>
        </CardHeader>
        <CardContent>
          <div class="space-y-3">
            {#if recentTasks.length}
              {#each recentTasks as task (task.taskId)}
                <TaskCard {task} showService />
              {/each}
            {:else}
              <div class="empty-state">{data.tasks ? $messages.tasks.noTasks : $messages.error.loadFailed}</div>
            {/if}
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <div class="flex items-center justify-between gap-3">
            <CardTitle class="section-title" level="2">
              <a
                class="hover:text-foreground/80 transition-colors"
                href="/backups">{$messages.nav.backups}</a
              >
            </CardTitle>
            <Badge variant="outline">{data.backups?.totalCount ?? $messages.common.unknown}</Badge>
          </div>
        </CardHeader>
        <CardContent>
          <div class="space-y-3">
            {#if recentBackups.length}
              {#each recentBackups as backup (backup.backupId)}
                <BackupCard {backup} />
              {/each}
            {:else}
              <div class="empty-state">{data.backups ? $messages.backups.noBackups : $messages.error.loadFailed}</div>
            {/if}
          </div>
        </CardContent>
      </Card>
    </div>
  </div>
</div>
