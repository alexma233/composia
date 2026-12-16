<script lang="ts">
  import { ArrowUpRight, ChevronRight } from "@lucide/svelte";
  import type { BackupSummary, TaskSummary } from "$lib/api/controller";
  import TaskStatus from "$lib/components/app/task-status.svelte";
  import { Badge } from "$lib/components/ui/badge";
  import { Button } from "$lib/components/ui/button";
  import { getMessages } from "$lib/i18n";
  import {
    formatTimestamp,
    taskStatusLabel,
    taskStatusTone,
    taskTypeLabel,
  } from "$lib/presenters";

  interface Props {
    serviceName: string;
    tasks: TaskSummary[];
    backups: BackupSummary[];
    tasksUnavailable?: boolean;
    backupsUnavailable?: boolean;
  }
  let {
    serviceName,
    tasks,
    backups,
    tasksUnavailable,
    backupsUnavailable,
  }: Props = $props();
  const messages = getMessages();
</script>

{#snippet list(
  title: string,
  route: string,
  entries: TaskSummary[] | BackupSummary[],
  unavailable: boolean | undefined,
  empty: string,
)}
  <section class="min-w-0">
    <div class="flex min-h-10 items-center justify-between gap-2">
      <h3 class="text-sm font-medium">{title}</h3>
      {#if serviceName}
        <Button
          variant="link"
          size="sm"
          class="px-0 text-xs"
          href={route + "?serviceName=" + encodeURIComponent(serviceName)}
        >
          {$messages.common.viewAll}<ArrowUpRight class="size-3.5" />
        </Button>
      {/if}
    </div>
    {#if unavailable}
      <p role="status" class="text-sm text-muted-foreground">
        {$messages.error.loadFailed}
      </p>
    {/if}
    <div class="divide-y border-t">
      {#each entries as entry}
        {@const task = "type" in entry}
        {@const date = task
          ? entry.createdAt
          : entry.finishedAt || entry.startedAt}
        {@const id = task ? entry.taskId : entry.backupId}
        <a
          href={route + "/" + encodeURIComponent(id)}
          title={id}
          class="flex min-h-12 items-center gap-2 py-2 hover:bg-muted"
        >
          <div class="grid min-w-0 flex-1 gap-0.5">
            <span class="truncate font-medium">
              {task ? taskTypeLabel(entry.type, $messages) : entry.dataName}
            </span>
            <span class="truncate text-xs text-muted-foreground">
              {#if entry.nodeId}{entry.nodeId} ·
              {/if}{formatTimestamp(date)}
            </span>
          </div>
          {#if task}
            <div class="max-w-[48%]"><TaskStatus task={entry} /></div>
          {:else}
            <Badge variant={taskStatusTone(entry.status)}>
              {taskStatusLabel(entry.status, $messages)}
            </Badge>
          {/if}
          <ChevronRight class="size-4 shrink-0 text-muted-foreground" />
        </a>
      {:else}
        {#if !unavailable}<p class="py-3 text-sm text-muted-foreground">
            {empty}
          </p>{/if}
      {/each}
    </div>
  </section>
{/snippet}

<div class="grid gap-4 lg:grid-cols-2 lg:gap-10">
  {@render list(
    $messages.services.recentTasks,
    "/tasks",
    tasks,
    tasksUnavailable,
    $messages.tasks.noTasks,
  )}
  {@render list(
    $messages.services.recentBackups,
    "/backups",
    backups,
    backupsUnavailable,
    $messages.backups.noBackups,
  )}
</div>
