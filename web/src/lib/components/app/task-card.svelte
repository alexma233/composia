<script lang="ts">
  import TaskStatus from './task-status.svelte';
  import { getMessages } from '$lib/i18n';

  const messages = getMessages();
  import { formatTimestamp, taskTypeLabel } from '$lib/presenters';
  import type { TaskSummary } from '$lib/api/controller';
  interface Props {
    task: TaskSummary;
    showService?: boolean;
    showNode?: boolean;
  }

  let { task, showService = true, showNode = false }: Props = $props();
</script>

<a
  href={`/tasks/${task.taskId}`}
  class="list-row"
>
  <div class="flex flex-wrap items-center justify-between gap-3">
    <div class="min-w-0 flex-1 basis-36">
      <div class="truncate text-sm font-medium">
        {taskTypeLabel(task.type, $messages)}
        {#if showService && task.serviceName}
          <span class="text-muted-foreground">{$messages.common.for} {task.serviceName}</span>
        {/if}
        {#if showNode && task.nodeId}
          <span class="text-muted-foreground">{$messages.common.on} {task.nodeId}</span>
        {/if}
      </div>
      <div class="truncate text-xs text-muted-foreground">{task.taskId}</div>
    </div>
    <TaskStatus {task} />
  </div>
  <div class="mt-2 text-xs text-muted-foreground">{formatTimestamp(task.createdAt)}</div>
</a>
