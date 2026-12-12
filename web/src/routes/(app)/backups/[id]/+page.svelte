<script lang="ts">
  import { queueRestore } from "./restore/actions";
  import { goto } from "$app/navigation";
  import { toast } from "svelte-sonner";

  import {
    actionErrorMessage,
    LocalizedActionError,
    backupActionCapability,
    capabilityReasonMessage,
  } from "$lib/capabilities";
  import type { PageData } from "./$types";
  import type { NodeSummary } from "$lib/api/controller";
  import { getMessages } from "$lib/i18n";

  const messages = getMessages();

  import {
    Alert,
    AlertDescription,
    AlertTitle,
  } from "$lib/components/ui/alert";
  import DisabledReasonButton from "$lib/components/app/disabled-reason-button.svelte";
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
  import { Label } from "$lib/components/ui/label";
  import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
  } from "$lib/components/ui/select";
  import {
    formatTimestamp,
    taskStatusLabel,
    taskStatusTone,
  } from "$lib/presenters";
  interface Props {
    data: PageData;
  }

  let { data }: Props = $props();

  let targetNodeId = $state("");
  let restoring = $state(false);
  let restoreDialogOpen = $state(false);
  let eligibleRestoreNodes = $derived(
    (data.nodes ?? []).filter((node: NodeSummary) => node.enabled && node.isOnline && node.actions.rusticMaintenance.enabled),
  );
  let defaultRestoreNodeId = $derived(
    eligibleRestoreNodes.find((node) => node.nodeId === data.backup?.nodeId)
      ?.nodeId ?? "",
  );
  let restoreWarning = $derived(
    $messages.backups.restoreWarning.replace("{nodeId}", targetNodeId || "-"),
  );
  let restoreCapability = $derived(
    backupActionCapability(data.backup?.actions, "restore"),
  );
  let restoreReason = $derived(
    data.nodes === null
      ? $messages.backups.restoreNodesUnavailable
      : restoreCapability.enabled
      ? ""
      : capabilityReasonMessage(restoreCapability.reasonCode, $messages),
  );

  $effect(() => {
    if (
      !targetNodeId ||
      !eligibleRestoreNodes.some((node) => node.nodeId === targetNodeId)
    ) {
      targetNodeId = defaultRestoreNodeId;
    }
  });

  function openRestoreDialog() {
    if (
      !data.backup?.backupId ||
      !targetNodeId ||
      restoring ||
      !restoreCapability.enabled
    ) {
      return;
    }
    restoreDialogOpen = true;
  }

  async function startRestore() {
    if (
      !data.backup?.backupId ||
      !targetNodeId ||
      restoring ||
      !restoreCapability.enabled
    ) {
      return;
    }

    restoring = true;

    try {
      const response = await queueRestore(data.backup.backupId, { nodeId: targetNodeId });
      const payload = (await response.json()) as {
        taskId?: string;
        error?: string;
        reasonCode?: string;
      };
      if (!response.ok || !payload.taskId) {
        throw new LocalizedActionError(
          actionErrorMessage(
            payload,
            $messages,
            $messages.backups.restoreFailed,
          ),
        );
      }

      toast.success(
        $messages.backups.restoreQueued.replace("{taskId}", payload.taskId),
      );
      restoreDialogOpen = false;
      goto(`/tasks/${payload.taskId}`);
    } catch (error) {
      toast.error(
        error instanceof LocalizedActionError
          ? error.message
          : $messages.backups.restoreFailed,
      );
    } finally {
      restoring = false;
    }
  }
</script>

<svelte:head>
  <title>{$messages.backups.detailsTitle} - {$messages.app.name}</title>
</svelte:head>

<div class="page-shell" aria-busy={restoring}>
  <div class="page-stack">
    <Card>
      <CardHeader>
      <div class="page-header">
        <div class="page-heading">
          <CardTitle class="page-title" level="1"
            >{$messages.backups.detailsTitle}</CardTitle
          >
          {#if data.backup}
            <div class="page-meta">
              {data.backup.serviceName} / {data.backup.dataName}
            </div>
          {/if}
        </div>
        {#if data.backup}
          <Badge variant={taskStatusTone(data.backup.status)}>
            {taskStatusLabel(data.backup.status, $messages)}
          </Badge>
        {/if}
      </div>

      {#if data.error}
        <Alert variant="destructive">
          <AlertTitle>{$messages.error.loadFailed}</AlertTitle>
        </Alert>
      {/if}
    </CardHeader>

    {#if data.backup}
      <CardContent class="space-y-4">
        <div class="summary-grid">
          <div class="metric-card">
            <div class="metric-label">{$messages.backups.backupId}</div>
            <div class="mt-2 break-all text-sm text-foreground">
              {data.backup.backupId}
            </div>
          </div>
          {#if !data.backup.errorSummary && data.backup.taskId}
            <div class="metric-card">
              <div class="metric-label">{$messages.backups.sourceTask}</div>
              <div class="mt-2 text-sm text-foreground">
                <a href={`/tasks/${encodeURIComponent(data.backup.taskId)}`} class="hover:text-primary">{data.backup.taskId}</a>
              </div>
            </div>
          {/if}
          <div class="metric-card">
            <div class="metric-label">{$messages.common.started}</div>
            <div class="mt-2 text-sm text-foreground">
              {formatTimestamp(data.backup.startedAt)}
            </div>
          </div>
          <div class="metric-card">
            <div class="metric-label">{$messages.common.finished}</div>
            <div class="mt-2 text-sm text-foreground">
              {formatTimestamp(data.backup.finishedAt)}
            </div>
          </div>
        </div>

        <div class="inset-card">
          <div class="metric-label">{$messages.backups.artifactRef}</div>
          <div class="mt-2 break-all text-sm text-foreground">
            {data.backup.artifactRef || $messages.backups.noArtifact}
          </div>
        </div>

        {#if data.backup.errorSummary}
          <Alert variant="destructive">
            <AlertTitle>{$messages.common.error}</AlertTitle>
            <AlertDescription>
              {#if data.backup.taskId}
                <a class="underline" href={`/tasks/${encodeURIComponent(data.backup.taskId)}`}>
                  {$messages.backups.sourceTask}
                </a>
              {:else}
                {$messages.backups.noSourceTask}
              {/if}
            </AlertDescription>
          </Alert>
        {/if}

        <div class="inset-card space-y-3">
          <div class="flex items-center justify-between gap-3">
            <div>
              <div class="metric-label">{$messages.backups.restore}</div>
              <div class="mt-1 text-sm text-muted-foreground">
                {$messages.backups.targetNode}
              </div>
            </div>
            <DisabledReasonButton
              reason={restoreReason}
              type="button"
              onclick={openRestoreDialog}
              disabled={restoring ||
                !targetNodeId ||
                data.backup.status !== "succeeded" ||
                !data.backup.artifactRef ||
                !restoreCapability.enabled}
            >
              {restoring
                ? $messages.backups.restoring
                : $messages.backups.restore}
            </DisabledReasonButton>
          </div>

          <div class="space-y-2">
            <div class="text-sm text-muted-foreground">
              {$messages.backups.sourceNode}: {data.backup.nodeId ||
                $messages.common.na}
            </div>
            <Label for="restore-target-node"
              >{$messages.backups.selectTargetNode}</Label
            >
            {#if data.nodes === null}
              <p role="status" class="text-sm text-muted-foreground">{$messages.backups.restoreNodesUnavailable}</p>
            {/if}
            <Select type="single" bind:value={targetNodeId as any} disabled={data.nodes === null}>
              <SelectTrigger id="restore-target-node" class="w-full">
                {targetNodeId || $messages.backups.selectTargetNode}
              </SelectTrigger>
              <SelectContent>
                {#each eligibleRestoreNodes as node}
                  <SelectItem value={node.nodeId} label={node.displayName}>
                    {node.displayName} ({node.nodeId})
                  </SelectItem>
                {/each}
              </SelectContent>
            </Select>
          </div>
        </div>

        <Dialog bind:open={restoreDialogOpen}>
          <DialogOverlay />
          <DialogContent class="max-w-md">
            <DialogHeader>
              <DialogTitle>{$messages.backups.restoreConfirmTitle}</DialogTitle>
              <DialogDescription>{restoreWarning}</DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onclick={() => (restoreDialogOpen = false)}
              >
                {$messages.common.cancel}
              </Button>
              <Button
                type="button"
                variant="destructive"
                onclick={startRestore}
                disabled={restoring || !targetNodeId}
              >
                {restoring
                  ? $messages.backups.restoring
                  : $messages.backups.restore}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      </CardContent>
    {/if}
    </Card>
  </div>
</div>
