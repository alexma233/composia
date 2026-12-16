<script lang="ts">
  import type { PageData } from "./$types";

  import HistoryList from "$lib/components/app/history-list.svelte";
  import BackupRow from "$lib/components/app/backup-row.svelte";
  import {
    Table,
    TableBody,
    TableCaption,
    TableHead,
    TableHeader,
    TableRow,
  } from "$lib/components/ui/table";
  import ListPageSkeleton from "$lib/components/app/list-page-skeleton.svelte";
  import { getMessages } from "$lib/i18n";

  interface Props {
    data: PageData;
  }

  let { data }: Props = $props();
  const messages = getMessages();
</script>

<svelte:head>
  <title>{$messages.backups.title} - {$messages.app.name}</title>
  <meta name="description" content={$messages.backups.pageDescription} />
</svelte:head>

{#await data.content}
  <ListPageSkeleton
    title={$messages.backups.title}
    label={$messages.common.loadingWithDots}
    columns={5}
  />
{:then content}
  <HistoryList data={content}>
    <Table>
      <TableCaption class="sr-only">
        {$messages.backups.tableCaption}
      </TableCaption>
      <TableHeader>
        <TableRow>
          <TableHead>{$messages.backups.backup}</TableHead>
          <TableHead>{$messages.common.status}</TableHead>
          <TableHead>{$messages.nav.tasks}</TableHead>
          <TableHead class="w-56">{$messages.common.finished}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {#each content.backups as backup (backup.backupId)}
          <BackupRow {backup} />
        {/each}
      </TableBody>
    </Table>
  </HistoryList>
{/await}
