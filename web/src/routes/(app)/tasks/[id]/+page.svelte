<script lang="ts">
  import { rerunTask } from "./rerun/actions";
  import { confirmTask } from "./confirmation/actions";
  import { rollbackTask } from "./rollback/actions";
  import { onDestroy } from 'svelte';
  import { RotateCcw } from '@lucide/svelte';
  import { toast } from 'svelte-sonner';
  import { goto, invalidate } from '$app/navigation';

  import type { PageData } from './$types';
  import type { TaskDetail, TaskStepSummary } from '$lib/api/controller';
  import { getMessages } from '$lib/i18n';
  import { logLiveMode } from '$lib/log-accessibility';

  const messages = getMessages();
  import { actionErrorMessage, LocalizedActionError } from '$lib/capabilities';

  import TerminalSurface from '$lib/components/app/terminal-surface.svelte';
  import TerminalColumnControl from '$lib/components/app/terminal-column-control.svelte';
  import { Alert, AlertDescription, AlertTitle } from '$lib/components/ui/alert';
  import { Badge } from '$lib/components/ui/badge';
  import { Button } from '$lib/components/ui/button';
  import { Card, CardContent, CardHeader, CardTitle } from '$lib/components/ui/card';
  import * as Dialog from '$lib/components/ui/dialog';
  import { Label } from '$lib/components/ui/label';
  import { startPolling } from '$lib/refresh';
  import { terminalColumns } from '$lib/preferences';
  import { formatTimestamp, taskStatusLabel, taskStatusTone, taskStepNameLabel, taskTypeLabel } from '$lib/presenters';
  interface Props {
    data: PageData;
  }

  let { data }: Props = $props();

  function hasFailedStep(step: TaskStepSummary): boolean {
    return step.status === "failed" || step.steps.some(hasFailedStep);
  }

  let lastTask = $state<TaskDetail | null>(null);
  let task = $derived(data.task ?? (data.failure === 'retrying' && lastTask?.taskId === data.taskId ? lastTask : null));

  $effect(() => {
    if (data.task || data.failure !== 'retrying' || lastTask?.taskId !== data.taskId) {
      lastTask = data.task;
    }
  });

  let failedStepIndex = $derived(task?.steps.findIndex(hasFailedStep) ?? -1);

  let logContent = $state('');
  let accessibleLogChunks = $state<string[]>([]);
  let logState = $state('idle');
  let logStreamTaskId = $state('');
  let logStreamController = $state<AbortController | null>(null);
  let rerunning = $state(false);
  let resolvingConfirmation = $state(false);
  let rollbackDialogOpen = $state(false);
  let creatingRollback = $state(false);
  let rollbackDns = $state(true);
  let deploySource = $state(false);
  let stopTarget = $state(false);
  let stopTaskRefreshHandle: null | (() => void) = null;
  let taskRefreshTaskId = '';
  let pendingAccessibleLogChunk = '';
  let logAccessibilityTimer: ReturnType<typeof setTimeout> | null = null;

  function isTerminalStatus(status: string): boolean {
    return status === 'succeeded' || status === 'failed' || status === 'cancelled';
  }

  function logStateLabel(state: string): string {
    switch (state) {
      case 'idle':
        return $messages.tasks.logStreamStatus.idle;
      case 'connecting':
        return $messages.tasks.logStreamStatus.connecting;
      case 'streaming':
        return $messages.tasks.logStreamStatus.streaming;
      case 'completed':
        return $messages.tasks.logStreamStatus.completed;
      case 'failed':
        return $messages.tasks.logStreamStatus.failed;
      default:
        return state;
    }
  }

  function appendLogContent(chunk: string) {
    logContent += chunk;
    queueAccessibleLogUpdate(chunk);
  }

  function queueAccessibleLogUpdate(chunk: string) {
    pendingAccessibleLogChunk += chunk;
    if (logAccessibilityTimer) {
      return;
    }

    logAccessibilityTimer = setTimeout(flushAccessibleLogUpdate, 1000);
  }

  function flushAccessibleLogUpdate() {
    if (logAccessibilityTimer) {
      clearTimeout(logAccessibilityTimer);
      logAccessibilityTimer = null;
    }
    if (pendingAccessibleLogChunk) {
      accessibleLogChunks = [...accessibleLogChunks, pendingAccessibleLogChunk];
      pendingAccessibleLogChunk = '';
    }
  }

  function resetAccessibleLog() {
    if (logAccessibilityTimer) {
      clearTimeout(logAccessibilityTimer);
      logAccessibilityTimer = null;
    }
    pendingAccessibleLogChunk = '';
    accessibleLogChunks = [];
  }

  $effect(() => {
    const taskId = data.taskId;
    const taskStatus = task?.status ?? '';
    if ((data.failure && data.failure !== 'retrying') || isTerminalStatus(taskStatus)) {
      stopTaskRefresh();
      return;
    }

    if (taskRefreshTaskId === taskId && stopTaskRefreshHandle) {
      return;
    }

    startTaskRefresh(taskId);
  });

  function startTaskRefresh(taskId: string) {
    stopTaskRefresh();
    taskRefreshTaskId = taskId;
    stopTaskRefreshHandle = startPolling(() => invalidate('app:task-detail'), {
      intervalMs: 2500,
      errorIntervalMs: 4000,
      initialDelayMs: 1200,
    });
  }

  function stopTaskRefresh() {
    stopTaskRefreshHandle?.();
    stopTaskRefreshHandle = null;
    taskRefreshTaskId = '';
  }

  function isAwaitingMigrationConfirmation(): boolean {
    return task?.type === 'migrate' && task?.status === 'awaiting_confirmation';
  }

  function canCreateMigrationRollback(): boolean {
    return (
      task?.type === 'migrate' &&
      ['awaiting_confirmation', 'cancelled', 'failed'].includes(task.status)
    );
  }

  function hasSucceededStep(stepName: string): boolean {
    return task?.steps?.some((step) => step.stepName === stepName && step.status === 'succeeded') ?? false;
  }

  function canRollbackDns(): boolean {
    return hasSucceededStep('dns_update');
  }

  function canDeploySource(): boolean {
    return migrationRuntimeChanged('compose_down');
  }

  function canStopTarget(): boolean {
    return migrationRuntimeChanged('compose_up');
  }

  function migrationRuntimeChanged(stepName: string): boolean {
    const operation = task?.steps.find((step) => step.stepName === stepName);
    return operation?.status === 'succeeded' || (operation?.steps.some((step) =>
      (step.stepName === stepName && step.status === 'succeeded') ||
      ['caddy_sync', 'caddy_reload', 'cloudflare_tunnel_sync'].includes(step.stepName),
    ) ?? false);
  }

  function stepLabel(stepName: string, topLevel: boolean): string {
    const kind = task?.type;
    if (topLevel && (kind === 'migrate' || kind === 'migrate_rollback')) {
      if (stepName === 'compose_up') return taskTypeLabel('deploy', $messages);
      if (stepName === 'compose_down') return taskTypeLabel('stop', $messages);
    }
    return taskStepNameLabel(stepName, $messages);
  }

  function openRollbackDialog() {
    rollbackDns = canRollbackDns();
    deploySource = false;
    stopTarget = false;
    rollbackDialogOpen = true;
  }

  let canRunAgain = $derived(Boolean(
    task?.serviceName && isTerminalStatus(task.status) &&
      ["deploy", "update", "stop", "restart", "backup"].includes(task.type),
  ));

  async function runAgain() {
    if (!task?.taskId || !canRunAgain || rerunning) {
      return;
    }

    rerunning = true;

    try {
      const response = await rerunTask(task.taskId);

      const payload = await response.json();
      if (!response.ok || !payload.taskId) {
        throw new LocalizedActionError(actionErrorMessage(payload, $messages, $messages.tasks.rerunFailed));
      }

      toast.success($messages.tasks.rerunStarted.replace('{taskId}', payload.taskId.slice(0, 12)));
      goto(`/tasks/${payload.taskId}`);
    } catch (error) {
      toast.error(error instanceof LocalizedActionError ? error.message : $messages.tasks.rerunFailed);
    } finally {
      rerunning = false;
    }
  }

  async function resolveConfirmation(decision: 'approve' | 'reject') {
    if (!task?.taskId || resolvingConfirmation) {
      return;
    }

    resolvingConfirmation = true;

    try {
      const response = await confirmTask(task.taskId, { decision });

      const payload = await response.json();
      if (!response.ok || !payload.taskId) {
        throw new LocalizedActionError(actionErrorMessage(payload, $messages, $messages.tasks.resolveConfirmationFailed));
      }

      if (decision === 'approve') {
        toast.success($messages.tasks.resumed.replace('{taskId}', payload.taskId.slice(0, 12)));
      } else {
        toast.success($messages.tasks.cancelledWithTaskId.replace('{taskId}', payload.taskId.slice(0, 12)));
      }
      goto(`/tasks/${payload.taskId}`);
    } catch (error) {
      toast.error(error instanceof LocalizedActionError ? error.message : $messages.tasks.resolveConfirmationFailed);
    } finally {
      resolvingConfirmation = false;
    }
  }

  async function createRollback() {
    if (!task?.taskId || creatingRollback) {
      return;
    }

    creatingRollback = true;

    try {
      const response = await rollbackTask(task.taskId, {
          rollbackDns,
          deploySource,
          stopTarget,
          cleanupTarget: false,
        });

      const payload = await response.json();
      if (!response.ok || !payload.taskId) {
        throw new LocalizedActionError(actionErrorMessage(payload, $messages, $messages.tasks.rollbackFailed));
      }

      toast.success($messages.tasks.rollbackQueued.replace('{taskId}', payload.taskId.slice(0, 12)));
      rollbackDialogOpen = false;
      goto(`/tasks/${payload.taskId}`);
    } catch (error) {
      toast.error(error instanceof LocalizedActionError ? error.message : $messages.tasks.rollbackFailed);
    } finally {
      creatingRollback = false;
    }
  }

  $effect(() => {
    const nextTaskId = task?.taskId ?? '';
    if (nextTaskId && nextTaskId !== logStreamTaskId) {
      void startLogStream(nextTaskId);
    }
  });

  $effect(() => {
    if (task?.taskId || !logStreamTaskId) {
      return;
    }
    stopLogStream();
    logStreamTaskId = '';
    logContent = '';
    logState = 'idle';
    resetAccessibleLog();
  });

  onDestroy(() => {
    stopTaskRefresh();
    stopLogStream();
    resetAccessibleLog();
  });

  async function startLogStream(taskId: string) {
    stopLogStream();
    const controller = new AbortController();
    logStreamController = controller;
    logStreamTaskId = taskId;
    logContent = '';
    logState = 'connecting';
    resetAccessibleLog();

    try {
      const { streamTaskLogs } = await import('$lib/api/log-stream');
      for await (const message of streamTaskLogs(taskId, controller.signal)) {
        if (controller.signal.aborted) return;
        logState = 'streaming';
        if (message.content) appendLogContent(message.content);
      }
      if (controller.signal.aborted) return;
      flushAccessibleLogUpdate();
      logState = 'completed';
    } catch {
      if (controller.signal.aborted) {
        return;
      }
      flushAccessibleLogUpdate();
      logState = 'failed';
    } finally {
      if (logStreamController === controller) {
        logStreamController = null;
      }
    }
  }

  function retryLogStream() {
    const taskId = task?.taskId ?? logStreamTaskId;
    if (taskId) {
      void startLogStream(taskId);
    }
  }

  function stopLogStream() {
    logStreamController?.abort();
    logStreamController = null;
  }
</script>

<svelte:head>
  <title>{task?.type ? `${taskTypeLabel(task.type, $messages)} - ` : ''}{$messages.tasks.pageTitle}</title>
</svelte:head>

<div class="page-shell">
  <div class="page-stack">
		<Card>
			<CardHeader>
        {#if task}
          <div class="page-header">
            <div class="page-heading">
              <CardTitle class="page-title" level="1">{taskTypeLabel(task.type, $messages)}</CardTitle>
              <div class="page-meta">
                {task.taskId} · {task.serviceName || `${$messages.tasks.nodeLevel}: ${task.nodeId || $messages.common.na}`}
              </div>
            </div>
            <div class="flex items-center gap-2">
              <Badge variant={taskStatusTone(task.status)}>
                {taskStatusLabel(task.status, $messages)}
              </Badge>
              {#if isTerminalStatus(task.status)}
                {#if canCreateMigrationRollback()}
                  <Button type="button" variant="outline" size="sm" onclick={openRollbackDialog}>
                    {$messages.tasks.rollback}
                  </Button>
                {/if}
                {#if canRunAgain}
                  <Button type="button" variant="outline" size="sm" onclick={runAgain} disabled={rerunning}>
                    <RotateCcw class="mr-2 size-4" />
                    {rerunning ? $messages.tasks.running : $messages.tasks.runAgain}
                  </Button>
                {/if}
              {:else if isAwaitingMigrationConfirmation()}
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onclick={openRollbackDialog}
                  disabled={resolvingConfirmation}
                >
                  {$messages.tasks.rollback}
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onclick={() => resolveConfirmation('reject')}
                  disabled={resolvingConfirmation}
                >
                  {resolvingConfirmation ? $messages.tasks.resolving : $messages.tasks.reject}
                </Button>
                <Button
                  type="button"
                  size="sm"
                  onclick={() => resolveConfirmation('approve')}
                  disabled={resolvingConfirmation}
                >
                  {resolvingConfirmation ? $messages.tasks.resolving : $messages.tasks.approve}
                </Button>
              {/if}
            </div>
          </div>
        {/if}

        {#if data.failure}
          <Alert variant="destructive">
            <AlertTitle>{$messages.error.loadFailed}</AlertTitle>
            <AlertDescription>{data.failure === 'notFound' ? $messages.tasks.detailNotFound : data.failure === 'retrying' ? $messages.tasks.detailRetrying : $messages.error.loadFailed}</AlertDescription>
          </Alert>
        {/if}
      </CardHeader>

      {#if task}
        <CardContent class="space-y-4">
          <div class="summary-grid">
            <div class="metric-card">
              <div class="metric-label">{$messages.tasks.taskDetails.source}</div>
              <div class="mt-2 text-sm text-foreground">{task.source || $messages.common.na}</div>
            </div>
            <div class="metric-card">
              <div class="metric-label">{$messages.tasks.taskDetails.triggeredBy}</div>
              <div class="mt-2 text-sm text-foreground">{task.triggeredBy || $messages.common.na}</div>
            </div>
            <div class="metric-card">
              <div class="metric-label">{$messages.tasks.taskDetails.created}</div>
              <div class="mt-2 text-sm text-foreground">{formatTimestamp(task.createdAt)}</div>
            </div>
            <div class="metric-card">
              <div class="metric-label">{$messages.tasks.taskDetails.finished}</div>
              <div class="mt-2 text-sm text-foreground">{formatTimestamp(task.finishedAt)}</div>
            </div>
          </div>

          <div class="grid gap-4 xl:grid-cols-2">
            <div class="inset-card">
              <div class="metric-label">{$messages.tasks.taskDetails.repoRevision}</div>
              <div class="mt-2 break-all text-sm text-foreground">{task.repoRevision || $messages.common.na}</div>
            </div>
            <div class="inset-card">
              <div class="metric-label">{$messages.tasks.taskDetails.resultRevision}</div>
              <div class="mt-2 break-all text-sm text-foreground">{task.resultRevision || $messages.common.na}</div>
            </div>
          </div>
          {#if task.errorSummary}
            <Alert variant="destructive">
              <AlertTitle>{$messages.error.taskError}</AlertTitle>
              <AlertDescription>
                <a class="underline" href={failedStepIndex >= 0 ? "#failed-step" : "#task-logs"}>
                  {failedStepIndex >= 0 ? $messages.tasks.taskSteps : $messages.tasks.taskLogs}
                </a>
              </AlertDescription>
            </Alert>
          {/if}
        </CardContent>
      {/if}
    </Card>

    {#snippet stepLine(step: TaskStepSummary, topLevel: boolean)}
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="text-sm font-medium">{stepLabel(step.stepName, topLevel)}</div>
        <Badge variant={taskStatusTone(step.status)}>{taskStatusLabel(step.status, $messages)}</Badge>
      </div>
      <div class="mt-2 text-sm text-muted-foreground">
        {formatTimestamp(step.startedAt)} {$messages.common.to} {formatTimestamp(step.finishedAt)}
      </div>
    {/snippet}

		<Card>
      <CardHeader>
        <CardTitle class="section-title" level="2">{$messages.tasks.taskSteps}</CardTitle>
      </CardHeader>
      <CardContent>
        <div class="space-y-3">
          {#each task?.steps ?? [] as step, index}
            <div class="inset-card scroll-mt-24" id={index === failedStepIndex ? "failed-step" : undefined} tabindex="-1">
              {@render stepLine(step, true)}
              {#if step.steps.length}
                <ul class="mt-3 space-y-3 border-l border-border pl-3">
                  {#each step.steps as child}
                    <li>{@render stepLine(child, false)}</li>
                  {/each}
                </ul>
              {/if}
            </div>
          {/each}
          {#if !(task?.steps?.length ?? 0)}
            <div class="empty-state">{$messages.common.noData}</div>
          {/if}
        </div>
      </CardContent>
    </Card>

		<Card>
      <CardHeader class="section-header">
        <CardTitle class="section-title scroll-mt-24" level="2" id="task-logs" tabindex={-1}>{$messages.tasks.taskLogs}</CardTitle>
        <div class="flex items-center gap-2">
          <TerminalColumnControl />
          <div class="metric-label">{logStateLabel(logState)}</div>
        </div>
      </CardHeader>
      <CardContent class="space-y-4">
        {#if logState === 'failed'}
          <Alert variant="destructive">
            <AlertTitle>{$messages.error.logStreamFailed}</AlertTitle>
            <Button type="button" variant="outline" size="sm" class="mt-3" onclick={retryLogStream}>
              {$messages.tasks.retryLogStream}
            </Button>
          </Alert>
        {/if}

        <!-- svelte-ignore a11y_no_noninteractive_tabindex -- Focusable read-only logs let keyboard users inspect streamed output. -->
        <pre
          class="task-log-accessible"
          role="log"
          tabindex="0"
          aria-label={$messages.tasks.accessibleLogLabel}
          aria-live={logLiveMode(logState, accessibleLogChunks.length > 0)}
          aria-relevant="additions text"
          aria-atomic="false"
        >{#if accessibleLogChunks.length}{#each accessibleLogChunks as chunk}{chunk}{/each}{:else}{$messages.tasks.waitingForOutput}{/if}</pre>

        <TerminalSurface
          active
          content={logContent}
          emptyText={$messages.tasks.waitingForOutput}
          fixedCols={$terminalColumns}
          heightClass="h-[360px] sm:h-[560px]"
        />
      </CardContent>
    </Card>
  </div>
</div>

<Dialog.Root bind:open={rollbackDialogOpen}>
  <Dialog.Content>
    <Dialog.Header>
      <Dialog.Title>{$messages.tasks.rollbackTitle}</Dialog.Title>
      <Dialog.Description>{$messages.tasks.rollbackDescription}</Dialog.Description>
    </Dialog.Header>
    <div class="space-y-3 py-2">
      <Label class="flex items-center gap-3 rounded-md border border-border/60 p-3 text-sm">
        <input type="checkbox" bind:checked={rollbackDns} disabled={!canRollbackDns()} />
        <span>{$messages.tasks.rollbackDns}</span>
      </Label>
      <Label class="flex items-center gap-3 rounded-md border border-border/60 p-3 text-sm">
        <input type="checkbox" bind:checked={deploySource} disabled={!canDeploySource()} />
        <span>{$messages.tasks.deploySource}</span>
      </Label>
      <Label class="flex items-center gap-3 rounded-md border border-border/60 p-3 text-sm">
        <input type="checkbox" bind:checked={stopTarget} disabled={!canStopTarget()} />
        <span>{$messages.tasks.stopTarget}</span>
      </Label>
      <Label class="flex items-center gap-3 rounded-md border border-border/60 p-3 text-sm text-muted-foreground">
        <input type="checkbox" disabled />
        <span>{$messages.tasks.cleanupTarget} · {$messages.tasks.cleanupUnavailable}</span>
      </Label>
    </div>
    <Dialog.Footer>
      <Button type="button" variant="outline" onclick={() => (rollbackDialogOpen = false)} disabled={creatingRollback}>
        {$messages.common.cancel}
      </Button>
      <Button type="button" onclick={createRollback} disabled={creatingRollback || (!rollbackDns && !deploySource && !stopTarget)}>
        {creatingRollback ? $messages.tasks.rollbackCreating : $messages.tasks.rollbackCreate}
      </Button>
    </Dialog.Footer>
  </Dialog.Content>
</Dialog.Root>
