<script lang="ts">
  import { rerunTask } from "./rerun/actions";
  import { confirmTask } from "./confirmation/actions";
  import { resumeSource } from "./rollback/actions";
  import { onDestroy } from 'svelte';
  import { RotateCcw } from '@lucide/svelte';
  import { toast } from 'svelte-sonner';
  import { goto, invalidate } from '$app/navigation';

  import type { PageData } from './$types';
  import { runServiceAction, type TaskAttempt, type TaskDetail, type TaskStepSummary } from '$lib/api/controller';
  import { getMessages } from '$lib/i18n';
  import { logLiveMode } from '$lib/log-accessibility';

  const messages = getMessages();
  import { actionErrorMessage, LocalizedActionError, taskRecoveryActions, type TaskRecovery } from '$lib/capabilities';

  import TaskStatus from '$lib/components/app/task-status.svelte';
  import TerminalSurface from '$lib/components/app/terminal-surface.svelte';
  import TerminalColumnControl from '$lib/components/app/terminal-column-control.svelte';
  import { Alert, AlertDescription, AlertTitle } from '$lib/components/ui/alert';
  import { Badge } from '$lib/components/ui/badge';
  import { Button } from '$lib/components/ui/button';
  import { Card, CardContent, CardHeader, CardTitle } from '$lib/components/ui/card';
  import * as Dialog from '$lib/components/ui/dialog';
  import { startPolling } from '$lib/refresh';
  import { terminalColumns } from '$lib/preferences';
  import { enumLabel, formatTimestamp, restoreModeLabel, runtimeStatusLabel, taskStatusLabel, taskStatusTone, taskStepNameLabel, taskTypeLabel } from '$lib/presenters';
  interface Props {
    data: PageData;
  }

  let { data }: Props = $props();

  function hasFailedStep(step: TaskStepSummary): boolean {
    return step.status === "failed" || !!step.delegated?.steps.some(hasFailedStep);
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
  let logStreamRound = $state(0);
  let logStreamController = $state<AbortController | null>(null);
  let rerunning = $state(false);
  let resolvingConfirmation = $state(false);
  let logStreamAction = $state('');
  let recoveries = $derived(data.task ? taskRecoveryActions(data.task) : []);
  let recovery = $state<{ taskId: string; decision: TaskRecovery } | null>(null);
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
    if (data.failure ? data.failure !== 'retrying' : isTerminalStatus(taskStatus)) {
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

  function restorePhaseLabel(phase: string) {
    const phases = $messages.tasks.restorePhases;
    return Object.hasOwn(phases, phase) ? phases[phase as keyof typeof phases] : $messages.common.unknown;
  }

  function stepLabel(stepName: string, topLevel: boolean): string {
    const kind = task?.type;
    if (topLevel && (kind === 'migrate' || kind === 'migrate_rollback')) {
      if (stepName === 'compose_up') return taskTypeLabel('deploy', $messages);
      if (stepName === 'compose_down') return taskTypeLabel('stop', $messages);
    }
    return taskStepNameLabel(stepName, $messages);
  }

  let canRunAgain = $derived(!data.failure && task?.status === 'failed' && task.retry.enabled);

  async function runAgain() {
    if (!task?.taskId || !canRunAgain || rerunning) {
      return;
    }

    rerunning = true;

    try {
      const operationId = task.operationId || task.taskId;
      const response = await rerunTask(operationId);
      const payload = await response.json();
      if (data.taskId !== operationId) return;
      if (!response.ok || !payload.taskId) {
        await invalidate('app:task-detail');
        throw new LocalizedActionError(actionErrorMessage(payload, $messages, $messages.tasks.rerunFailed));
      }

      toast.success($messages.tasks.rerunStarted.replace('{taskId}', operationId.slice(0, 12)));
      await invalidate('app:task-detail');
    } catch (error) {
      toast.error(error instanceof LocalizedActionError ? error.message : $messages.tasks.rerunFailed);
    } finally {
      rerunning = false;
    }
  }

  async function runTargetAction(nodeId: string, action: 'stop' | 'restart' | 'backup') {
    if (!task || !nodeId || rerunning || resolvingConfirmation) return;
    resolvingConfirmation = true;
    try {
      const { tasks } = await runServiceAction(task.serviceName, action, { nodeIds: [nodeId] });
      await goto(`/tasks/${tasks[0].operationId || tasks[0].taskId}`);
    } catch {
      toast.error($messages.services.actions.runFailed.replace('{action}', taskTypeLabel(action, $messages)));
    } finally {
      resolvingConfirmation = false;
    }
  }

  async function resolveRecovery() {
    if (!task || !recovery || recovery.taskId !== task.taskId || !recoveries.includes(recovery.decision) || resolvingConfirmation) return;
    const { taskId, decision } = recovery;
    resolvingConfirmation = true;
    try {
      const response = decision === 'resume_source'
        ? await resumeSource(taskId)
        : await confirmTask(taskId, { decision });
      const payload = await response.json();
      if (data.taskId !== taskId) return;
      recovery = null;
      if (!response.ok || !payload.taskId) {
        await invalidate('app:task-detail');
        throw new LocalizedActionError(actionErrorMessage(payload, $messages, $messages.tasks.resolveConfirmationFailed));
      }
      if (decision === 'resume_source') {
        await goto(`/tasks/${payload.operationId || payload.taskId}`);
      } else {
        await invalidate('app:task-detail');
      }
    } catch (error) {
      toast.error(error instanceof LocalizedActionError ? error.message : $messages.tasks.resolveConfirmationFailed);
    } finally {
      resolvingConfirmation = false;
    }
  }

  $effect(() => {
    const action = task?.restore?.action ?? '';
    if (task && (task.taskId !== logStreamTaskId || task.round !== logStreamRound || action !== logStreamAction)) {
      logStreamAction = action;
      logStreamRound = task.round;
      void startLogStream(task.taskId);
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
                {task.taskId} · {task.serviceName || $messages.tasks.nodeLevel}
                {#if task.nodeId} · {task.nodeId}{/if}
                {#if task.operationId && task.operationId !== task.taskId}
                  · <a href={`/tasks/${task.operationId}`} class="underline">{$messages.tasks.operation}</a>
                {/if}
              </div>
            </div>
            <div class="flex flex-wrap items-center gap-2">
              <TaskStatus {task} />
              {#if canRunAgain}
                <Button type="button" variant="outline" size="sm" onclick={runAgain} disabled={rerunning || resolvingConfirmation}>
                  <RotateCcw class="mr-2 size-4" />
                  {rerunning ? $messages.tasks.running : task.type === 'migrate' ? $messages.tasks.retryPublication : $messages.tasks.runAgain}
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
          {#if task.restore}
            {@const restore = task.restore}
            <div class="inset-card space-y-2 break-all text-sm">
              <div class="font-medium">
                {restoreModeLabel(restore.mode, $messages)}
                {#if restore.action === 'rollback'} · {$messages.tasks.recovery.rollback.label}{/if}
                {#if restore.action === 'confirm'} · {$messages.tasks.recovery.approve.label}{/if}
                {#if restore.phase} · {restorePhaseLabel(restore.phase)}{/if}
              </div>
              <p>{$messages.backups.sourceRevision}: {restore.sourceRevision || $messages.common.unknown}</p>
              <p>{$messages.tasks.previousRevision}: {restore.previousRevision || $messages.backups.newTarget}</p>
              {#if restore.backupIds.length}
                <p>{$messages.backups.backupId}:
                  {#each restore.backupIds as id}
                    <a class="mr-2 underline" href={`/backups/${encodeURIComponent(id)}`}>{id}</a>
                  {/each}
                </p>
              {/if}
              {#each Object.entries(restore.targets) as [path, phase]}
                <p>{path} · {restorePhaseLabel(phase)}</p>
              {/each}
              {#if restore.action === 'import'}
                <p>{$messages.backups.importWarning}</p>
              {:else if task.status === 'awaiting_confirmation'}
                {#if task.errorSummary && restore.action === 'apply' && restore.phase === 'switched'}
                  <p class="text-destructive">{$messages.tasks.startupWarning}</p>
                {/if}
                <p>{$messages.tasks.verifyRestore}</p>
                {#if data.verification}
                  {@const target = data.verification}
                  <div class="flex flex-wrap gap-2">
                    {#each (['restart', 'backup', 'stop'] as const) as action}
                      {#if action === 'stop' || target.actions[action].enabled}
                        <Button size="sm" variant="outline" disabled={resolvingConfirmation}
                          onclick={() => runTargetAction(target.nodeId, action)}>
                          {$messages.tasks.types[action]} · {target.nodeId}
                        </Button>
                      {/if}
                    {/each}
                  </div>
                {/if}
              {/if}
            </div>
          {/if}
          {#if task.migration}
            {@const migration = task.migration}
            <div class="inset-card space-y-2 text-sm">
              <p class="font-medium">
                {migration.sourceNodeId} ({runtimeStatusLabel(migration.sourceRuntime, $messages)}) →
                {migration.targetNodeId} ({runtimeStatusLabel(migration.targetRuntime, $messages)})
              </p>
              {#if migration.configOnly}<p>{$messages.services.operations.migrate.configOnly}</p>{/if}
              {#if migration.sourceGuarded}
                <p class="text-destructive">{$messages.tasks.sourceGuarded}</p>
                {#if task.status === 'failed' && migration.targetRuntime !== 'stopped'}
                  <Button size="sm" variant="outline" disabled={resolvingConfirmation || rerunning}
                    onclick={() => runTargetAction(migration.targetNodeId, 'stop')}>
                    {$messages.tasks.types.stop} · {migration.targetNodeId}
                  </Button>
                {/if}
              {:else if task.status === 'failed' && migration.targetMayHaveWrites && !migration.reconciledBy}
                <p class="text-destructive">{$messages.tasks.possibleWrites}</p>
              {/if}
              {#if migration.reconciledBy}<p>{$messages.tasks.reconciledBy}: {migration.reconciledBy}</p>{/if}
            </div>
          {/if}
          {#if recoveries.length}
            <div class="flex flex-wrap gap-2">
              {#each recoveries as decision}
                <Button type="button" size="sm" variant={decision === 'rollback' ? 'destructive' : 'outline'}
                  disabled={rerunning || resolvingConfirmation} onclick={() => recovery = { taskId: data.taskId, decision }}>
                  {$messages.tasks.recovery[decision].label}
                </Button>
              {/each}
            </div>
          {/if}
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

          {#if task.originalRevision && task.originalRevision !== task.repoRevision}
            <div class="inset-card">
              <div class="metric-label">{$messages.tasks.originalRevision}</div>
              <div class="mt-2 break-all text-sm text-foreground">{task.originalRevision}</div>
            </div>
          {/if}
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

    {#snippet attempts(nodeId: string, entries: TaskAttempt[])}
      <section class="space-y-2">
        {#if nodeId}<h3 class="text-sm font-medium">{nodeId}</h3>{/if}
        {#each entries as entry (entry.attemptId)}
          <a href={`/tasks/${entry.attemptId}`} class="list-row flex flex-wrap items-center justify-between gap-2 text-sm">
            <span class="break-all">{$messages.tasks.round.replace('{round}', String(entry.round))} · {entry.attemptId}</span>
            <span class="text-xs text-muted-foreground">{formatTimestamp(entry.createdAt)}</span>
            <Badge variant={taskStatusTone(entry.status)}>{taskStatusLabel(entry.status, $messages)}</Badge>
          </a>
        {/each}
      </section>
    {/snippet}

    {#if task && (task.attempts.length || task.nodes.length)}
      <Card>
        <CardHeader>
          <CardTitle class="section-title" level="2">{$messages.tasks.attempts}</CardTitle>
        </CardHeader>
        <CardContent class="space-y-4">
          {#each task.nodes as node (node.nodeId)}
            {@render attempts(node.nodeId, node.attempts)}
          {:else}
            {@render attempts(task.nodeId, task.attempts)}
          {/each}
        </CardContent>
      </Card>
    {/if}

    {#snippet stepLine(step: TaskStepSummary, topLevel: boolean)}
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="text-sm font-medium">
          {stepLabel(step.stepName, topLevel)}
          {#if step.delegated?.attemptId}
            · <a class="underline" href={`/tasks/${step.delegated?.attemptId}#task-logs`}>{$messages.common.logs}</a>
          {/if}
        </div>
        <Badge variant={taskStatusTone(step.status)}>{taskStatusLabel(step.status, $messages)}</Badge>
      </div>
      <div class="mt-2 text-sm text-muted-foreground">
        {formatTimestamp(step.startedAt)} {$messages.common.to} {formatTimestamp(step.finishedAt)}
      </div>
    {/snippet}

    {#if !task?.nodes.length}
      {#if task?.current && (task.current.executions.length || task.current.phase)}
        <Card>
          <CardHeader>
            <CardTitle class="section-title" level="2">{$messages.tasks.executions}</CardTitle>
          </CardHeader>
          <CardContent class="space-y-3">
            {#if task.current.phase}
              <p class="text-sm">{enumLabel(task.current.phase, $messages.tasks.phases, $messages.status.unknown)}</p>
            {/if}
            {#each task.current.executions as execution (execution.executionId)}
              <div class="inset-card flex flex-wrap items-center justify-between gap-2 text-sm">
                <span class="break-all font-mono text-xs">{execution.executionId}</span>
                <Badge variant="outline">{enumLabel(execution.state, $messages.tasks.executionStates, $messages.status.unknown)}</Badge>
                {#if execution.result}
                  <Badge variant={taskStatusTone(execution.result)}>{taskStatusLabel(execution.result, $messages)}</Badge>
                {:else if execution.leaseExpiresAt}
                  <span class="text-xs text-muted-foreground">{$messages.tasks.leaseDeadline}: {formatTimestamp(execution.leaseExpiresAt)}</span>
                {/if}
              </div>
            {/each}
          </CardContent>
        </Card>
      {/if}
      <Card>
        <CardHeader>
          <CardTitle class="section-title" level="2">{$messages.tasks.taskSteps}</CardTitle>
        </CardHeader>
        <CardContent>
          <div class="space-y-3">
            {#each task?.steps ?? [] as step, index}
              <div class="inset-card scroll-mt-24" id={index === failedStepIndex ? "failed-step" : undefined} tabindex="-1">
                {@render stepLine(step, true)}
                {#if step.delegated?.steps.length}
                  <ul class="mt-3 space-y-3 border-l border-border pl-3">
                    {#each step.delegated.steps as child}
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
    {/if}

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

{#if recovery && recovery.taskId === data.taskId && recoveries.includes(recovery.decision)}
  {@const prompt = $messages.tasks.recovery[recovery.decision]}
  <Dialog.Root open onOpenChange={(open) => { if (!open) recovery = null; }}>
    <Dialog.Content>
      <Dialog.Header>
        <Dialog.Title>{prompt.label}</Dialog.Title>
        <Dialog.Description>{prompt.warning}</Dialog.Description>
      </Dialog.Header>
      <Dialog.Footer>
        <Button type="button" variant="outline" onclick={() => recovery = null} disabled={resolvingConfirmation}>
          {$messages.common.cancel}
        </Button>
        <Button type="button" variant="destructive" onclick={resolveRecovery} disabled={resolvingConfirmation}>
          {resolvingConfirmation ? $messages.tasks.resolving : prompt.label}
        </Button>
      </Dialog.Footer>
    </Dialog.Content>
  </Dialog.Root>
{/if}
