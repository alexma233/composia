<script lang="ts">
  import { loadBackupDetail, restoreBackup } from "$lib/api/controller";
  import { controllerErrorMessage } from "$lib/api/controller-route";
  import { goto } from "$app/navigation";
  import { toast } from "svelte-sonner";

  import {
    actionErrorMessage,
    backupActionCapability,
    capabilityReasonMessage,
  } from "$lib/capabilities";
  import type { PageData } from "./$types";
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
    restoreModeLabel,
    taskStatusLabel,
    taskStatusTone,
  } from "$lib/presenters";
  interface Props {
    data: PageData;
  }

  let { data }: Props = $props();

  let restoring = $state(false);
  let restoreDialogOpen = $state(false);
  let targets = $derived(data.backup?.restoreTargets ?? []);
  let targetNodeId = $derived(targets.find((node) => node.nodeId === data.backup?.nodeId)?.nodeId ?? "");
  let target = $derived(targets.find((node) => node.nodeId === targetNodeId));
  let mode = $derived(target?.modeRequired ? "" : target?.modes[0] ?? "");
  let isImport = $derived(data.backup?.sourceStrategy === "database.pgdumpall");
  let choices = $derived(isImport ? [] : target?.additionalItems.filter((item) => item.modes.includes(mode)) ?? []);
  let selectedIds = $state<string[]>([]);
  let selected = $derived(choices.filter((item) => selectedIds.includes(item.backupId)));
  let restoreCapability = $derived(backupActionCapability(data.backup?.actions, "restore"));
  let restoreReason = $derived(!restoreCapability.enabled
    ? capabilityReasonMessage(restoreCapability.reasonCode, $messages)
    : !targets.length ? $messages.backups.restoreNodesUnavailable : "");
  let canRestore = $derived(!restoring && restoreCapability.enabled && target?.modes.includes(mode)
    && data.backup?.status === "succeeded" && !!data.backup.artifactRef);

  $effect(() => {
    if (data.backup) {
      selectedIds = [];
      restoreDialogOpen = false;
    }
  });

  async function startRestore() {
    if (!data.backup?.backupId || !target || !canRestore) return;

    restoring = true;

    try {
      const { backupId } = data.backup;
      const { appliedFingerprint } = target;
      const selection = {
        nodeId: targetNodeId,
        mode,
        additionalBackupIds: selected.map((item) => item.backupId),
      };
      if (!selection.nodeId.trim()) {
        toast.error($messages.apiError.nodeIdRequired);
        return;
      }

      const backup = await loadBackupDetail(backupId);
      if (!backup.actions.restore.enabled) {
        toast.error(
          actionErrorMessage(
            backup.actions.restore,
            $messages,
            $messages.backups.restoreFailed,
          ),
        );
        return;
      }

      const current = backup.restoreTargets.find(
        (item) => item.nodeId === selection.nodeId,
      );
      if (
        !current?.modes.includes(selection.mode) ||
        current.appliedFingerprint !== appliedFingerprint ||
        selection.additionalBackupIds.some(
          (id) =>
            !current.additionalItems.some(
              (item) =>
                item.backupId === id && item.modes.includes(selection.mode),
            ),
        )
      ) {
        toast.error(
          capabilityReasonMessage("missing_restore_target_node", $messages),
        );
        return;
      }

      const { taskId } = await restoreBackup(backupId, selection);
      if (!taskId) throw new Error();
      toast.success(
        $messages.backups.restoreQueued.replace("{taskId}", taskId),
      );
      restoreDialogOpen = false;
      goto(`/tasks/${taskId}`);
    } catch (error) {
      toast.error(
        controllerErrorMessage(
          error,
          $messages,
          $messages.backups.restoreFailed,
        ),
      );
    } finally {
      restoring = false;
    }
  }
</script>

{#snippet risks()}
  <div class="space-y-1 text-sm text-destructive">
    {#if isImport}
      <p>{$messages.backups.importWarning}</p>
    {:else}
      <p>{$messages.backups.restoreWarning}</p>
      {#if mode === "backup_config" || target?.modeRequired}<p>{$messages.backups.unselectedWarning}</p>{/if}
      {#if selected.length}<p>{$messages.backups.batchWarning}</p>{/if}
    {/if}
  </div>
{/snippet}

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
          {#if !data.backup.errorSummary && data.backup.attemptId}
            <div class="metric-card">
              <div class="metric-label">{$messages.backups.sourceTask}</div>
              <div class="mt-2 text-sm text-foreground">
                <a href={`/tasks/${encodeURIComponent(data.backup.attemptId)}`} class="hover:text-primary">{data.backup.attemptId}</a>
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

        <div class="inset-card space-y-1 break-all text-sm">
          <div class="metric-label">{$messages.backups.sourceNode}: {data.backup.nodeId || $messages.common.na}</div>
          <p>{$messages.backups.sourceRevision}: {data.backup.sourceRevision || $messages.common.unknown}</p>
          <p>{$messages.backups.sourceFingerprint}: {data.backup.sourceFingerprint || $messages.common.unknown}</p>
          <div class="metric-label">{$messages.backups.artifactRef}</div>
          <div class="mt-2 break-all text-sm text-foreground">
            {data.backup.artifactRef || $messages.backups.noArtifact}
          </div>
        </div>

        {#if data.backup.errorSummary}
          <Alert variant="destructive">
            <AlertTitle>{$messages.common.error}</AlertTitle>
            <AlertDescription>
              {#if data.backup.attemptId}
                <a class="underline" href={`/tasks/${encodeURIComponent(data.backup.attemptId)}`}>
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
              onclick={() => (restoreDialogOpen = true)}
              disabled={!canRestore}
            >
              {restoring ? $messages.backups.restoring : $messages.backups.restore}
            </DisabledReasonButton>
          </div>

          <div class="space-y-2 text-sm">
            <Label for="restore-target-node">{$messages.backups.selectTargetNode}</Label>
            {#if restoreReason}
              <p role="status" class="text-muted-foreground">{restoreReason}</p>
            {/if}
            <Select type="single" bind:value={targetNodeId} disabled={!targets.length || restoring}
              onValueChange={() => (selectedIds = [])}>
              <SelectTrigger id="restore-target-node" class="w-full">
                {targetNodeId || $messages.backups.selectTargetNode}
              </SelectTrigger>
              <SelectContent>
                {#each targets as node}
                  <SelectItem value={node.nodeId}>{node.nodeId}</SelectItem>
                {/each}
              </SelectContent>
            </Select>
            {#if target}
              {#if target.appliedRevision}
                <p class="break-all">{$messages.services.instances.appliedRevision}: {target.appliedRevision}</p>
                <p class="break-all">{$messages.services.instances.appliedFingerprint}: {target.appliedFingerprint || $messages.common.unknown}</p>
              {:else}
                <p>{$messages.backups.newTarget}</p>
              {/if}
              {#if target.modeRequired}
                <p class="text-destructive">{$messages.backups.mismatch} {mode ? "" : $messages.backups.unselectedWarning}</p>
              {/if}
              {#if target.modeRequired || target.modes.length > 1}
                <Label for="restore-mode">{$messages.backups.chooseMode}</Label>
                <Select type="single" bind:value={mode} disabled={restoring} onValueChange={() => (selectedIds = [])}>
                  <SelectTrigger id="restore-mode" class="w-full">{restoreModeLabel(mode, $messages)}</SelectTrigger>
                  <SelectContent>
                    {#each target.modes as option}
                      <SelectItem value={option}>{restoreModeLabel(option, $messages)}</SelectItem>
                    {/each}
                  </SelectContent>
                </Select>
              {:else if mode}
                <p>{restoreModeLabel(mode, $messages)}</p>
              {/if}
              {#if choices.length}
                <Label for="restore-items">{$messages.backups.additionalItems}</Label>
                <Select type="multiple" bind:value={selectedIds} disabled={restoring}>
                  <SelectTrigger id="restore-items" class="w-full">
                    {selected.map((item) => item.dataName).join(", ") || $messages.backups.additionalItems}
                  </SelectTrigger>
                  <SelectContent>
                    {#each choices as item}
                      <SelectItem value={item.backupId} label={item.dataName}>{item.dataName}</SelectItem>
                    {/each}
                  </SelectContent>
                </Select>
              {/if}
              {#if mode}
                {@render risks()}
              {/if}
            {/if}
          </div>
        </div>

        <Dialog bind:open={restoreDialogOpen}>
          <DialogContent class="max-h-[85vh] max-w-md overflow-y-auto">
            <DialogHeader>
              <DialogTitle>{$messages.backups.restoreConfirmTitle}</DialogTitle>
              <DialogDescription>{data.backup.serviceName} → {targetNodeId} · {restoreModeLabel(mode, $messages)}</DialogDescription>
            </DialogHeader>
            <p class="break-all text-sm">{$messages.backups.dataName}: {[data.backup.dataName, ...selected.map((item) => item.dataName)].join(", ")}</p>
            {@render risks()}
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
                disabled={!canRestore}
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
