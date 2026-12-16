<script lang="ts">
  import type { PageData } from "./$types";

  import ListPageSkeleton from "$lib/components/app/list-page-skeleton.svelte";
  import { getMessages } from "$lib/i18n";
  import type { TaskSummary } from "$lib/api/controller";
  import HistoryList from "$lib/components/app/history-list.svelte";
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

  let { data }: Props = $props();
  const messages = getMessages();
</script>

<svelte:head>
  <title>{$messages.tasks.title} - {$messages.app.name}</title>
  <meta name="description" content={$messages.tasks.pageDescription} />
</svelte:head>

{#snippet taskTable(tasks: TaskSummary[], caption: string)}
  <Table>
    <TableCaption class="sr-only">{caption}</TableCaption>
    <TableHeader>
      <TableRow>
        <TableHead>{$messages.nav.tasks}</TableHead>
        <TableHead>{$messages.common.status}</TableHead>
        <TableHead class="w-56">{$messages.common.created}</TableHead>
      </TableRow>
    </TableHeader>
    <TableBody>
      {#each tasks as task (task.taskId)}
        <TaskRow {task} showService showNode />
      {/each}
    </TableBody>
  </Table>
{/snippet}

{#await data.content}
  <ListPageSkeleton
    title={$messages.tasks.title}
    label={$messages.common.loadingWithDots}
    columns={5}
  />
{:then content}
  <HistoryList data={content}>
    {#if content.actionable.length}
      <h2 class="section-title">{$messages.tasks.actionable}</h2>
      {@render taskTable(content.actionable, $messages.tasks.actionable)}
    {/if}
    {#if content.tasks.length}
      {#if content.actionable.length}
        <h2 class="section-title mt-6">{$messages.tasks.tableCaption}</h2>
      {/if}
      {@render taskTable(content.tasks, $messages.tasks.tableCaption)}
    {/if}
  </HistoryList>
{/await}
