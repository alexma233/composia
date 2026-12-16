<script lang="ts">
  import { removeNetwork } from "./[nid]/remove/actions";
  import { toast } from 'svelte-sonner';
  import type { PageData } from './$types';
  import { Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from '$lib/components/ui/table';
  import { Badge, type BadgeVariant } from '$lib/components/ui/badge';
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
  import type { DockerNetworkSummary } from "$lib/api/controller";
  import { formatDockerTimestamp, formatShortId } from '$lib/presenters';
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
  const networks = $derived(data.networks);
  let removeBusyId = $state('');
  let removeDialogOpen = $state(false);
  let removeTarget = $state<DockerNetworkSummary | null>(null);

  function openRemoveDialog(network: DockerNetworkSummary) {
    removeTarget = network;
    removeDialogOpen = true;
  }

  async function queueNetworkRemove() {
    if (!removeTarget) {
      return;
    }

    const network = removeTarget;
    removeBusyId = network.id;
    removeDialogOpen = false;
    try {
      const response = await removeNetwork(data.nodeId, network.id);
      const payload = await response.json();
      if (!response.ok) {
        throw new LocalizedActionError(actionErrorMessage(payload, $messages, $messages.docker.networks.removeFailed));
      }
      toast.success($messages.docker.networks.removeQueued.replace('{taskId}', payload.taskId?.slice(0, 12) ?? 'task'));
      await list?.refresh();
    } catch (error) {
      toast.error(error instanceof LocalizedActionError ? error.message : $messages.docker.networks.removeFailed);
    } finally {
      removeBusyId = '';
      removeTarget = null;
    }
  }

  let removeDescription = $derived(
    removeTarget ? $messages.docker.networks.removeConfirm.replace('{name}', removeTarget.name) : '',
  );

  function isSystemNetwork(name: string): boolean {
    return name === 'bridge' || name === 'host' || name === 'none';
  }

  function getDriverVariant(driver: string): BadgeVariant {
    const d = driver.toLowerCase();
    if (d === 'bridge' || d === 'host') return 'default';
    if (d === 'overlay') return 'outline';
    if (d === 'macvlan') return 'secondary';
    return 'outline';
  }
</script>

<svelte:head>
  <title>{$messages.docker.networks.title} - {$messages.app.name}</title>
</svelte:head>

<div class="page-shell">
  <div class="page-stack">
    <DockerListShell
      bind:this={list}
      {data}
      resource="networks"
      itemCount={networks.length}
      searchId="network-search"
      emptyText={$messages.docker.networks.noNetworks}
    >
      {#snippet children(sort)}
          <Table>
            <TableCaption class="sr-only">{$messages.docker.networks.tableCaption}</TableCaption>
            <TableHeader>
              <TableRow>
                <SortableTableHead field="name" label={$messages.common.name} {...sort} />
                <SortableTableHead field="driver" label={$messages.docker.networks.driver} {...sort} />
                <TableHead>{$messages.docker.networks.scope}</TableHead>
                <TableHead>{$messages.docker.networks.subnet}</TableHead>
                <TableHead>{$messages.docker.networks.containers}</TableHead>
                <SortableTableHead field="created" label={$messages.common.created} {...sort} />
                <TableHead>{$messages.common.actions}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {#each networks as network}
                <TableRow class="hover:bg-accent/50">
                  <TableCell>
                    <div class="space-y-0.5">
                      <div class="flex items-center gap-2">
                        <a
                          href="/nodes/{data.nodeId}/docker/networks/{encodeURIComponent(network.id)}"
                          class="font-medium hover:underline"
                        >
                          {network.name}
                        </a>
                        {#if isSystemNetwork(network.name)}
                          <Badge variant="secondary" class="text-xs">{$messages.docker.networks.system}</Badge>
                        {/if}
                      </div>
                      <div class="flex items-center gap-1.5">
                        <code class="text-xs text-muted-foreground bg-muted px-1 py-0.5 rounded">
                          {formatShortId(network.id)}
                        </code>
                        <CopyButton text={network.id} label={$messages.common.copy} />
                      </div>
                    </div>
                  </TableCell>
                  <TableCell>
                    <Badge variant={getDriverVariant(network.driver)}>{network.driver}</Badge>
                  </TableCell>
                  <TableCell>
                    <span class="text-sm">{network.scope}</span>
                  </TableCell>
                  <TableCell>
                    {#if network.subnet}
                      <code class="text-xs bg-muted px-1 py-0.5 rounded">{network.subnet}</code>
                    {:else}
                      <span class="text-muted-foreground">-</span>
                    {/if}
                  </TableCell>
                  <TableCell>
                    {#if network.containersCount > 0}
                      <Badge variant="default">{network.containersCount} {$messages.nodes.docker.containers}</Badge>
                    {:else}
                      <Badge variant="secondary">{$messages.docker.networks.unused}</Badge>
                    {/if}
                  </TableCell>
                  <TableCell>
                    <div class="text-sm text-muted-foreground" title={network.created}>
                      {formatDockerTimestamp(network.created)}
                    </div>
                  </TableCell>
                  <TableCell>
                    <Button
                      variant="destructive"
                      size="sm"
                      onclick={() => openRemoveDialog(network)}
                      disabled={removeBusyId === network.id || isSystemNetwork(network.name)}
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
          <DialogTitle>{$messages.docker.networks.removeDialogTitle}</DialogTitle>
          <DialogDescription>{removeDescription}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button type="button" variant="outline" onclick={() => (removeDialogOpen = false)}>
            {$messages.common.cancel}
          </Button>
          <Button type="button" variant="destructive" onclick={() => void queueNetworkRemove()} disabled={!removeTarget || removeBusyId === removeTarget.id}>
            {$messages.common.delete}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
</div>
