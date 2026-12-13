<script lang="ts">
  import type { TaskSummary } from "$lib/api/controller";
  import { Badge } from "$lib/components/ui/badge";
  import { getMessages } from "$lib/i18n";
  import { taskStatusLabel, taskStatusTone } from "$lib/presenters";

  interface Props {
    task: TaskSummary;
  }

  let { task }: Props = $props();
  const messages = getMessages();
</script>

<div class="flex flex-wrap items-center gap-2">
  <Badge variant={taskStatusTone(task.status)}>
    {task.status === "failed" && task.succeededCount > 0
      ? $messages.tasks.partialFailure
      : taskStatusLabel(task.status, $messages)}
  </Badge>
  {#if task.totalCount > 1}
    <span class="text-xs text-muted-foreground">
      {$messages.tasks.counts
        .replace("{total}", String(task.totalCount))
        .replace("{succeeded}", String(task.succeededCount))
        .replace("{failed}", String(task.failedCount))}
    </span>
  {/if}
  {#if task.round > 1}
    <span class="text-xs text-muted-foreground">
      {$messages.tasks.round.replace("{round}", String(task.round))}
    </span>
  {/if}
</div>
