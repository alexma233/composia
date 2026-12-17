<script lang="ts">
  import { goto, invalidate } from "$app/navigation";
  import { onMount } from "svelte";
  import type { PageData } from "./$types";
  import { createRepoServiceFolder } from "$lib/api/controller";
  import { controllerEditErrorCode } from "$lib/api/controller-edit-error";
  import { normalizeServiceFolder } from "./service-folder";

  import { Plus } from "@lucide/svelte";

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
  import { Input } from "$lib/components/ui/input";
  import { startPolling } from "$lib/refresh";
  import * as Popover from "$lib/components/ui/popover";
  import {
    Table,
    TableBody,
    TableCaption,
    TableHead,
    TableHeader,
    TableRow,
  } from "$lib/components/ui/table";
  import { actionErrorMessage } from "$lib/capabilities";
  import { getMessages } from "$lib/i18n";

  const messages = getMessages();
  import ServiceRow from "$lib/components/app/service-row.svelte";
  interface Props {
    data: Awaited<PageData["content"]>;
    repoHeadRead: PageData["repoHead"];
  }

  let { data, repoHeadRead }: Props = $props();
  let repoHead = $state<Awaited<PageData["repoHead"]>>();

  $effect(() => {
    let current = true;
    void repoHeadRead.then((head) => { if (current) repoHead = head; });
    return () => { current = false; };
  });

  let showDialog = $state(false);
  let newFolder = $state("");

  let createError = $state("");
  let creating = $state(false);

  async function createService(event: SubmitEvent) {
    event.preventDefault();
    if (creating || !repoHead?.headRevision) return;
    creating = true;
    createError = "";
    try {
      const folder = normalizeServiceFolder(newFolder);
      const write = await createRepoServiceFolder(
        folder,
        repoHead.headRevision,
      );
      if (!write.commitId) {
        createError = $messages.apiError.editRetry;
        return;
      }
      await goto(`/services/${encodeURIComponent(folder)}`);
    } catch (error) {
      const errorCode = controllerEditErrorCode(error, true);
      createError = actionErrorMessage(
        { errorCode },
        $messages,
        $messages.error.createFailed,
      );
      if (errorCode === "EDIT_STALE_REVISION")
        void invalidate("app:services").catch(() => {});
    } finally {
      creating = false;
    }
  }

  onMount(() =>
    startPolling(() => invalidate("app:services"), { intervalMs: 15000 }),
  );
</script>

<div class="page-shell">
  <Card>
    <CardHeader>
      <div class="page-header">
        <div class="page-heading">
          <CardTitle class="page-title" level="1"
            >{$messages.services.title}</CardTitle
          >
        </div>
        <div class="flex items-center gap-3">
          {#if repoHead?.headRevision}
            <Popover.Root bind:open={showDialog}>
              <Popover.Trigger class="inline-flex">
                {#snippet child({ props: triggerProps })}
                  <Button type="button" {...triggerProps}>
                    <Plus class="mr-2 size-4" />
                    {$messages.services.createService}
                  </Button>
                {/snippet}
              </Popover.Trigger>
              <Popover.Content
                class="w-80"
                align="end"
                sideOffset={8}
                role="dialog"
                aria-label={$messages.services.createService}
              >
                <form onsubmit={createService}>
                  <div class="space-y-4">
                    <p class="text-sm font-medium">
                      {$messages.services.createService}
                    </p>
                    <div class="grid gap-2">
                      <label for="folder" class="text-sm font-medium"
                        >{$messages.services.folderName}</label
                      >
                      <Input
                        id="folder"
                        name="folder"
                        bind:value={newFolder}
                        placeholder={$messages.services.files
                          .newServiceFolderPlaceholder}
                      />
                    </div>
                    {#if createError}
                      <Alert variant="destructive">
                        <AlertTitle>{$messages.error.createFailed}</AlertTitle>
                        <AlertDescription>{createError}</AlertDescription>
                      </Alert>
                    {/if}
                    <div class="flex justify-end gap-2">
                      <Button type="submit" size="sm" disabled={creating}
                        >{$messages.common.create}</Button
                      >
                    </div>
                  </div>
                </form>
              </Popover.Content>
            </Popover.Root>
          {/if}
          {#if !data.error}
            <Badge variant="outline">{data.services.length}</Badge>
          {/if}
        </div>
      </div>

      {#if repoHead !== undefined && !repoHead?.headRevision}
        <Alert>
          <AlertDescription>{$messages.services.createNeedsRevision}</AlertDescription>
        </Alert>
      {/if}
      {#if data.error}
        <Alert variant="destructive">
          <AlertTitle>{$messages.error.loadFailed}</AlertTitle>
        </Alert>
      {/if}
    </CardHeader>

    <CardContent>
      {#if data.error}
        <!-- Load failure is already rendered in the header. -->
      {:else if data.services.length}
        <Table>
          <TableCaption class="sr-only"
            >{$messages.services.tableCaption}</TableCaption
          >
          <TableHeader>
            <TableRow>
              <TableHead>{$messages.services.service}</TableHead>
              <TableHead>{$messages.services.folder}</TableHead>
              <TableHead>{$messages.nodes.node}</TableHead>
              <TableHead>{$messages.common.status}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {#each data.services as service (service.folder)}
              <ServiceRow {service} />
            {/each}
          </TableBody>
        </Table>
      {:else}
        <div class="empty-state">{$messages.services.noServices}</div>
      {/if}
    </CardContent>
  </Card>
</div>
