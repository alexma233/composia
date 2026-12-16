<script lang="ts">
  import type { DockerVolumeSummary } from "$lib/api/controller";
  import { removeVolume } from "./[vol]/remove/actions";
  import { toast } from 'svelte-sonner';
  import type { PageData } from './$types';
  import { Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from '$lib/components/ui/table';
  import { Badge } from '$lib/components/ui/badge';
  import { Button } from '$lib/components/ui/button';
  import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogOverlay,
    DialogTitle,
  } from '$lib/components/ui/dialog';
  import { formatBytes, formatDockerTimestamp } from '$lib/presenters';
  import CopyButton from '$lib/components/app/copy-button.svelte';
  import DockerListShell from '$lib/components/app/docker-list-shell.svelte';
  import SortableTableHead from '$lib/components/app/sortable-table-head.svelte';
  import { actionErrorMessage, LocalizedActionError } from '$lib/capabilities';
  import { getMessages } from '$lib/i18n';

  const messages = getMessages();

  interface Props {
    data: PageData;
  }

  let { data }: Props = $props();

  let list: ReturnType<typeof DockerListShell>;
  const volumes = $derived(data.volumes);
  let removeBusyId = $state('');
  let removeDialogOpen = $state(false);
  let removeTarget = $state<DockerVolumeSummary | null>(null);

  function openRemoveDialog(volume: DockerVolumeSummary) {
    removeTarget = volume;
    removeDialogOpen = true;
  }

  async function queueVolumeRemove() {
    if (!removeTarget) {
      return;
    }

    const volume = removeTarget;
    removeBusyId = volume.name;
    removeDialogOpen = false;
    try {
      const response = await removeVolume(data.nodeId, volume.name);
      const payload = await response.json();
      if (!response.ok) {
        throw new LocalizedActionError(actionErrorMessage(payload, $messages, $messages.docker.volumes.removeFailed));
      }
      toast.success($messages.docker.volumes.removeQueued.replace('{taskId}', payload.taskId?.slice(0, 12) ?? 'task'));
      await list?.refresh();
    } catch (error) {
      toast.error(error instanceof LocalizedActionError ? error.message : $messages.docker.volumes.removeFailed);
    } finally {
      removeBusyId = '';
      removeTarget = null;
    }
  }

  let removeDescription = $derived(
    removeTarget ? $messages.docker.volumes.removeConfirm.replace('{name}', removeTarget.name) : '',
  );

  let removeActionLabel = $derived($messages.common.delete);
</script>

<svelte:head>
  <title>{$messages.docker.volumes.title} - {$messages.app.name}</title>
</svelte:head>

<div class="page-shell">
  <div class="page-stack">
    <DockerListShell
      bind:this={list}
      {data}
      resource="volumes"
      itemCount={volumes.length}
      searchId="volume-search"
      emptyText={$messages.docker.volumes.noVolumes}
    >
      {#snippet children(sort)}
          <Table>
            <TableCaption class="sr-only">{$messages.docker.volumes.tableCaption}</TableCaption>
            <TableHeader>
              <TableRow>
                <SortableTableHead field="name" label={$messages.common.name} {...sort} />
                <SortableTableHead field="driver" label={$messages.docker.volumes.driver} {...sort} />
                {#if data.showSizes}<TableHead>{$messages.docker.volumes.size}</TableHead>{/if}
                <TableHead>{$messages.docker.volumes.usage}</TableHead>
                <TableHead>{$messages.docker.volumes.mountpoint}</TableHead>
                <TableHead>{$messages.docker.volumes.scope}</TableHead>
                <SortableTableHead field="created" label={$messages.common.created} {...sort} />
                <TableHead>{$messages.common.actions}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {#each volumes as volume}
                <TableRow class="hover:bg-accent/50">
                  <TableCell>
                    <div class="space-y-0.5">
                        <a
                          href="/nodes/{data.nodeId}/docker/volumes/{encodeURIComponent(volume.name)}"
                          class="font-medium truncate max-w-[180px] block hover:underline"
                          title={volume.name}
                        >
                          {volume.name}
                        </a>
                      {#if volume.labels && Object.keys(volume.labels).length > 0}
                        <div class="flex flex-wrap gap-1">
                          {#each Object.entries(volume.labels).slice(0, 2) as [key, value]}
                            <span class="text-xs text-muted-foreground bg-muted/50 px-1 rounded" aria-label="{key}={value}" title="{key}={value}">
                              {key}
                            </span>
                          {/each}
                          {#if Object.keys(volume.labels).length > 2}
                            <span class="text-xs text-muted-foreground">+{Object.keys(volume.labels).length - 2}</span>
                          {/if}
                        </div>
                      {/if}
                    </div>
                  </TableCell>
                  <TableCell>
                    <Badge variant="outline">{volume.driver}</Badge>
                  </TableCell>
                  {#if data.showSizes}
                    <TableCell>
                      <span class="text-sm">{volume.sizeBytes === null ? $messages.common.unavailable : formatBytes(volume.sizeBytes)}</span>
                    </TableCell>
                  {/if}
                  <TableCell>
                    {#if volume.inUse === null}
                      <Badge variant="outline">{$messages.common.unavailable}</Badge>
                    {:else if volume.inUse}
                      <Badge variant="default">{volume.containersCount} {$messages.docker.containers.title}</Badge>
                    {:else}
                      <Badge variant="secondary">{$messages.docker.volumes.unused}</Badge>
                    {/if}
                  </TableCell>
                  <TableCell>
                    <div class="flex items-center gap-1">
                      <code class="text-xs text-muted-foreground bg-muted px-1 py-0.5 rounded truncate max-w-[200px]" title={volume.mountpoint}>
                        {volume.mountpoint}
                      </code>
                      <CopyButton text={volume.mountpoint} label={$messages.common.copy} />
                    </div>
                  </TableCell>
                  <TableCell>
                    <span class="text-sm">{volume.scope}</span>
                  </TableCell>
                  <TableCell>
                    <div class="text-sm text-muted-foreground" title={volume.created}>
                      {formatDockerTimestamp(volume.created)}
                    </div>
                  </TableCell>
                  <TableCell>
                    <Button
                      variant="destructive"
                      size="sm"
                      onclick={() => openRemoveDialog(volume)}
                      disabled={removeBusyId === volume.name}
                    >
                          {$messages.common.delete}
                    </Button>
                  </TableCell>
                </TableRow>
              {/each}
            </TableBody>
          </Table>
      {/snippet}
    </DockerListShell>

    <Dialog bind:open={removeDialogOpen}>
      <DialogOverlay />
      <DialogContent class="max-w-md">
        <DialogHeader>
          <DialogTitle>{$messages.docker.volumes.removeDialogTitle}</DialogTitle>
          <DialogDescription>{removeDescription}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button type="button" variant="outline" onclick={() => (removeDialogOpen = false)}>
            {$messages.common.cancel}
          </Button>
          <Button type="button" variant="destructive" onclick={() => void queueVolumeRemove()} disabled={!removeTarget || removeBusyId === removeTarget.name}>
            {$messages.common.delete}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
</div>
