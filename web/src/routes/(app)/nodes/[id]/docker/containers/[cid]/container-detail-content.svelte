<script lang="ts">
  import { getContainerDetails } from "./actions";
  import { getTask } from "../../../../../tasks/[id]/actions";
  import { submitContainerAction } from "./actions/[action]/actions";
  import { goto } from "$app/navigation";
  import { page } from "$app/state";
  import { onDestroy, untrack } from "svelte";
  import { toast } from "svelte-sonner";
  import type { PageData } from "./$types";
  import {
    Alert,
    AlertDescription,
    AlertTitle,
  } from "$lib/components/ui/alert";
  import {
    Card,
    CardContent,
    CardDescription,
    CardHeader,
    CardTitle,
  } from "$lib/components/ui/card";
  import {
    Tabs,
    TabsContent,
    TabsList,
    TabsTrigger,
  } from "$lib/components/ui/tabs";
  import { Badge, type BadgeVariant } from "$lib/components/ui/badge";
  import { Button } from "$lib/components/ui/button";
  import { Input } from "$lib/components/ui/input";
  import * as Select from "$lib/components/ui/select";
  import TerminalColumnControl from "$lib/components/app/terminal-column-control.svelte";
  import TerminalSurface from "$lib/components/app/terminal-surface.svelte";
  import { getMessages } from "$lib/i18n";

  const messages = getMessages();
  import { actionErrorMessage, LocalizedActionError } from "$lib/capabilities";
  import { openContainerExec } from "$lib/api/controller";
  import {
    containerStateTone,
    formatBytes,
    formatDuration,
    formatTimestamp,
  } from "$lib/presenters";
  import { startPolling } from "$lib/refresh";
  import { terminalColumns } from "$lib/preferences";
  interface Props {
    data: PageData;
  }

  let { data }: Props = $props();

  const containerTabs = [
    "info",
    "logs",
    "terminal",
    "config",
    "env",
    "network",
    "volumes",
    "labels",
    "raw",
  ] as const;

  type ContainerTab = (typeof containerTabs)[number];

  let containerData = $state<any>(null);
  let parseError = $state<string | null>(null);
  let activeTab = $state<ContainerTab>("info");
  let logs = $state("");
  let logsState = $state("idle");
  let logTail = $state("200");
  let logStreamController = $state<AbortController | null>(null);
  let actionBusy = $state("");
  let actionOutcome = $state<{ taskId: string; status: "failed" | "cancelled" } | null>(null);
  const terminalShellOptions = ["sh", "bash", "ash", "dash", "zsh", "fish"] as const;
  type TerminalShell = (typeof terminalShellOptions)[number] | "custom";

  let terminalShell = $state<TerminalShell>("sh");
  let terminalCustomCommand = $state("");
  let terminalConnecting = $state(false);
  let terminalError = $state("");
  let terminalOutput = $state("");
  let terminalSessionId = $state("");
  let terminalSocket = $state<WebSocket | null>(null);
  let terminalConnection = 0;
  let active = true;
  let terminalRows = $state(32);
  let refreshingTaskId = "";
  let stopActionRefreshHandle = $state<null | (() => void)>(null);
  const terminalInputEncoder = new TextEncoder();

  $effect(() => {
    applyContainerRawJson(data.rawJson);
  });

  function applyContainerRawJson(rawJson: string | null) {
    if (!rawJson) {
      containerData = null;
      parseError = null;
      return;
    }

    try {
      const parsed = JSON.parse(rawJson);
      containerData = Array.isArray(parsed) ? parsed[0] : parsed;
      parseError = null;
    } catch {
      parseError = $messages.error.parseFailed;
      containerData = null;
    }
  }

  function normalizeContainerTab(value: string | null | undefined): ContainerTab {
    return containerTabs.includes(value as ContainerTab)
      ? (value as ContainerTab)
      : "info";
  }

  function formatDate(timestamp: string): string {
    return formatTimestamp(timestamp);
  }

  function actionLabel(action: "start" | "stop" | "restart"): string {
    switch (action) {
      case "start":
        return $messages.docker.containers.start;
      case "stop":
        return $messages.docker.containers.stop;
      case "restart":
        return $messages.docker.containers.restart;
    }
  }

  function getStateVariant(state: string): BadgeVariant {
    const s = (state || "").toLowerCase();
    if (s === "running") return "default";
    if (s === "created" || s === "starting") return "outline";
    if (s === "paused") return "secondary";
    if (s === "restarting" || s === "unhealthy") return "outline";
    if (s === "exited" || s === "dead" || s === "removing")
      return "destructive";
    return "default";
  }

  async function startLogStream() {
    stopLogStream();
    const controller = new AbortController();
    const { nodeId, containerId } = data;
    const tail = logTail;
    logStreamController = controller;
    logs = "";
    logsState = "connecting";

    try {
      const { streamContainerLogs } = await import("$lib/api/log-stream");
      if (controller.signal.aborted) return;
      for await (const message of streamContainerLogs(nodeId, containerId, tail, controller.signal)) {
        if (controller.signal.aborted) return;
        logsState = "streaming";
        logs += message.content;
      }
      if (!controller.signal.aborted) logsState = "completed";
    } catch {
      if (controller.signal.aborted) {
        return;
      }
      logsState = "failed";
    } finally {
      if (logStreamController === controller) {
        logStreamController = null;
      }
    }
  }

  function stopLogStream() {
    logStreamController?.abort();
    logStreamController = null;
  }

  async function refreshContainerDetails(nodeId: string, containerId: string) {
    const response = await getContainerDetails(nodeId, containerId);
    const payload = await response.json();
    if (!response.ok) {
      throw new LocalizedActionError(
        actionErrorMessage(payload, $messages, $messages.docker.containers.inspectFailed),
      );
    }

    if (active && data.nodeId === nodeId && data.containerId === containerId) {
      applyContainerRawJson(payload.rawJson ?? null);
    }
  }

  function isTerminalTaskStatus(status: string | undefined) {
    return (
      status === "succeeded" || status === "failed" || status === "cancelled"
    );
  }

  function stopActionRefresh() {
    refreshingTaskId = "";
    stopActionRefreshHandle?.();
    stopActionRefreshHandle = null;
  }

  function startActionRefresh(taskId: string) {
    stopActionRefresh();
    const { nodeId, containerId } = data;
    refreshingTaskId = taskId;
    let finished = false;
    const isCurrent = () => refreshingTaskId === taskId && data.nodeId === nodeId && data.containerId === containerId;

    stopActionRefreshHandle = startPolling(
      async () => {
        if (!finished) {
          const response = await getTask(taskId);
          if (!response.ok) throw new Error();
          const { task } = await response.json();
          if (!isCurrent()) return false;
          const status = task?.status;
          if (status === "failed" || status === "cancelled") {
            actionOutcome = {
              taskId, status,
            };
          }
          finished = isTerminalTaskStatus(status);
        }
        if (!isCurrent()) return false;
        if (!finished) return true;
        await refreshContainerDetails(nodeId, containerId);
        return false;
      },
      {
        intervalMs: 2500,
        errorIntervalMs: 4000,
        initialDelayMs: 1200,
      },
    );
  }

  async function queueContainerAction(action: "start" | "stop" | "restart") {
    if (actionBusy) return;
    const { nodeId, containerId } = data;
    actionBusy = action;
    actionOutcome = null;
    try {
      const response = await submitContainerAction(nodeId, containerId, action);
      const payload = await response.json();
      if (!active) return;
      if (!response.ok || !payload.taskId) {
        throw new LocalizedActionError(
          actionErrorMessage(
            payload,
            $messages,
            $messages.docker.containers.actionFailed.replace(
              "{action}",
              actionLabel(action),
            ),
          ),
        );
      }
      toast.success(
        $messages.docker.containers.actionQueued
          .replace("{action}", actionLabel(action))
          .replace("{taskId}", payload.taskId.slice(0, 12)),
      );
      startActionRefresh(payload.taskId);
    } catch (error) {
      if (!active) return;
      toast.error(
        error instanceof LocalizedActionError
          ? error.message
          : $messages.docker.containers.actionFailed.replace(
              "{action}",
              actionLabel(action),
            ),
      );
    } finally {
      if (active) actionBusy = "";
    }
  }

  function disconnectTerminal() {
    terminalConnection++;
    const socket = terminalSocket;
    terminalSocket = null;
    terminalSessionId = "";
    terminalConnecting = false;
    socket?.close();
  }

  function appendTerminalOutput(value: string) {
    terminalOutput = `${terminalOutput}${value}`;
  }

  function appendTerminalNotice(value: string) {
    const prefix = terminalOutput && !terminalOutput.endsWith("\n") ? "\n" : "";
    terminalOutput = `${terminalOutput}${prefix}${value}\n`;
  }

  async function connectTerminal() {
    disconnectTerminal();
    const connection = terminalConnection;
    const isCurrent = () => active && connection === terminalConnection;
    terminalConnecting = true;
    terminalError = "";
    terminalOutput = "";
    try {
      const commandText =
        terminalShell === "custom" ? terminalCustomCommand.trim() : terminalShell;
      const command = commandText
        ? commandText.split(/\s+/)
        : [];
      const payload = await openContainerExec(
        data.nodeId, data.containerId, command, terminalRows, $terminalColumns,
      );
      if (!isCurrent()) return;
      const socket = new WebSocket(payload.websocketPath);
      terminalSessionId = payload.sessionId ?? "";
      socket.binaryType = "arraybuffer";
      socket.onopen = () => { if (isCurrent()) resizeTerminal(terminalRows, $terminalColumns); };
      socket.onmessage = (event) => {
        if (!isCurrent()) return;
        if (typeof event.data === "string") {
          try {
            const message = JSON.parse(event.data) as {
              type?: string;
              message?: string;
            };
            if (message.type === "error" && message.message) {
              terminalError = $messages.docker.containers.terminal.connectionFailed;
            }
            if (message.type === "closed") {
              appendTerminalNotice(
                $messages.docker.containers.terminal.sessionClosed,
              );
            }
          } catch {
            appendTerminalOutput(event.data);
          }
          return;
        }
        const text = new TextDecoder().decode(
          event.data instanceof ArrayBuffer ? event.data : new Uint8Array(),
        );
        appendTerminalOutput(text);
      };
      socket.onerror = () => {
        if (!isCurrent()) return;
        terminalError = $messages.docker.containers.terminal.connectionFailed;
      };
      socket.onclose = () => {
        if (!isCurrent()) return;
        terminalSocket = null;
      };
      terminalSocket = socket;
    } catch {
      if (isCurrent()) terminalError = $messages.docker.containers.terminal.connectionFailed;
    } finally {
      if (isCurrent()) terminalConnecting = false;
    }
  }

  function sendTerminalData(data: string) {
    if (!terminalSocket || terminalSocket.readyState !== WebSocket.OPEN) {
      return;
    }
    terminalSocket.send(terminalInputEncoder.encode(data));
  }

  function resizeTerminal(rows: number, cols: number) {
    terminalRows = rows;

    if (!terminalSocket || terminalSocket.readyState !== WebSocket.OPEN) {
      return;
    }

    terminalSocket.send(JSON.stringify({ type: "resize", rows, cols }));
  }

  onDestroy(() => {
    active = false;
    stopLogStream();
    stopActionRefresh();
    disconnectTerminal();
  });

  $effect(() => {
    const urlTab = normalizeContainerTab(page.url.searchParams.get("tab"));
    if (urlTab !== untrack(() => activeTab)) {
      activeTab = urlTab;
    }
  });

  $effect(() => {
    const urlTab = normalizeContainerTab(page.url.searchParams.get("tab"));
    if (activeTab !== urlTab) {
      const url = new URL(page.url.href);
      url.searchParams.set("tab", activeTab);
      void goto(`${url.pathname}${url.search}${url.hash}`, {
        reset: false,
        replace: true,
      });
    }

    if (
      activeTab === "logs" &&
      !logs &&
      !logStreamController &&
      logsState === "idle"
    ) {
      void startLogStream();
    }
  });
</script>

<svelte:head>
  <title>{containerData?.Name?.replace(/^\//, "") || data.containerId} - {$messages.app.name}</title>
</svelte:head>

<div class="page-shell">
  <div class="page-stack">
    <Card>
      <CardHeader>
        <div class="page-header">
          <div class="page-heading">
            <CardTitle class="page-title" level="1">
              {#if containerData}
                {containerData.Name?.replace(/^\//, "") || data.containerId}
              {:else}
                {$messages.docker.containers.container}
              {/if}
            </CardTitle>
            <p class="page-description">
              {#if containerData}
                <code class="text-xs bg-muted px-1 py-0.5 rounded"
                  >{containerData.Id}</code
                >
              {:else}
                {data.containerId}
              {/if}
            </p>
          </div>
          <div class="flex items-center gap-2">
            {#if containerData}
              <Badge
                variant={getStateVariant(containerData.State?.Status)}
              >
                {containerData.State?.Status || $messages.common.unknown}
              </Badge>
            {/if}
            <a
              href="/nodes/{data.nodeId}/docker/containers"
              class="text-sm text-muted-foreground transition-colors hover:text-foreground"
            >
              {$messages.docker.containers.backToContainers}
            </a>
          </div>
        </div>

        <div class="flex flex-wrap gap-2">
          <Button
            variant="outline"
            size="sm"
            onclick={() => void queueContainerAction("start")}
            disabled={actionBusy !== "" ||
              containerData?.State?.Status?.toLowerCase() === "running"}
            >{$messages.docker.containers.start}</Button
          >
          <Button
            variant="outline"
            size="sm"
            onclick={() => void queueContainerAction("stop")}
            disabled={actionBusy !== "" ||
              containerData?.State?.Status?.toLowerCase() !== "running"}
            >{$messages.docker.containers.stop}</Button
          >
          <Button
            variant="outline"
            size="sm"
            onclick={() => void queueContainerAction("restart")}
            disabled={actionBusy !== ""}
            >{$messages.docker.containers.restart}</Button
          >
        </div>
      </CardHeader>

      <CardContent>
        {#if actionOutcome}
          <Alert variant={actionOutcome.status === "failed" ? "destructive" : "default"}>
            <AlertTitle>{actionOutcome.status === "failed"
              ? $messages.docker.containers.actionTaskFailed
              : $messages.docker.containers.actionTaskCancelled}</AlertTitle>
            <AlertDescription>
              <a class="underline" href={`/tasks/${encodeURIComponent(actionOutcome.taskId)}`}>
                {$messages.docker.containers.viewActionTask}
              </a>
            </AlertDescription>
          </Alert>
        {/if}

        {#if data.error}
          <Alert variant="destructive">
            <AlertTitle>{$messages.error.loadFailed}</AlertTitle>
            <AlertDescription>{$messages.docker.containers.inspectFailed}</AlertDescription>
          </Alert>
        {:else if parseError}
          <Alert variant="destructive">
            <AlertTitle>{$messages.error.parseFailed}</AlertTitle>
            <AlertDescription
              >{parseError}</AlertDescription
            >
          </Alert>
        {:else if containerData}
          <Tabs bind:value={activeTab} class="w-full">
            <div class="mb-4 overflow-x-auto pb-1 scrollbar-none">
              <TabsList class="min-w-max">
                <TabsTrigger value="info"
                  >{$messages.docker.containers.info}</TabsTrigger
                >
                <TabsTrigger value="logs"
                  >{$messages.docker.containers.logsLabel}</TabsTrigger
                >
                <TabsTrigger value="terminal"
                  >{$messages.docker.containers.terminalLabel}</TabsTrigger
                >
                <TabsTrigger value="config"
                  >{$messages.docker.containers.config}</TabsTrigger
                >
                <TabsTrigger value="env"
                  >{$messages.docker.containers.environment}</TabsTrigger
                >
                <TabsTrigger value="network"
                  >{$messages.docker.containers.network}</TabsTrigger
                >
                <TabsTrigger value="volumes"
                  >{$messages.docker.containers.volumes}</TabsTrigger
                >
                <TabsTrigger value="labels"
                  >{$messages.docker.containers.labels}</TabsTrigger
                >
                <TabsTrigger value="raw"
                  >{$messages.docker.containers.json}</TabsTrigger
                >
              </TabsList>
            </div>

            <TabsContent value="info" class="space-y-4">
              <div class="grid gap-4 md:grid-cols-2">
                <Card>
                  <CardHeader class="pb-3">
                    <CardTitle class="text-base" level="2"
                      >{$messages.docker.containers.general}</CardTitle
                    >
                  </CardHeader>
                  <CardContent class="space-y-2 text-sm">
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.id}</span
                      >
                      <code class="text-xs bg-muted px-1 py-0.5 rounded"
                        >{containerData.Id?.substring(0, 12)}</code
                      >
                    </div>
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.common.name}</span
                      >
                      <span class="break-all sm:text-right"
                        >{containerData.Name?.replace(/^\//, "") || "-"}</span
                      >
                    </div>
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-start sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.image}</span
                      >
                      <span
                        class="break-all sm:max-w-[20rem] sm:text-right"
                        title={containerData.Config?.Image}
                      >
                        {containerData.Config?.Image || "-"}
                      </span>
                    </div>
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.platform}</span
                      >
                      <span class="break-all sm:text-right"
                        >{containerData.Platform || "-"}</span
                      >
                    </div>
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.driver}</span
                      >
                      <span class="break-all sm:text-right"
                        >{containerData.Driver || "-"}</span
                      >
                    </div>
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.created}</span
                      >
                      <span class="sm:text-right"
                        >{formatTimestamp(containerData.Created)}</span
                      >
                    </div>
                  </CardContent>
                </Card>

                <Card>
                  <CardHeader class="pb-3">
                    <CardTitle class="text-base" level="2"
                      >{$messages.docker.containers.runtime}</CardTitle
                    >
                  </CardHeader>
                  <CardContent class="space-y-2 text-sm">
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.common.status}</span
                      >
                      <Badge
                        variant={containerStateTone(containerData.State?.Status)}
                      >
                        {containerData.State?.Status ||
                          $messages.common.unknown}
                      </Badge>
                    </div>
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.running}</span
                      >
                      <span class="sm:text-right"
                        >{containerData.State?.Running
                          ? $messages.docker.containers.yes
                          : $messages.docker.containers.no}</span
                      >
                    </div>
                    {#if containerData.State?.Running}
                      <div
                        class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                      >
                        <span class="text-muted-foreground"
                          >{$messages.docker.containers.uptime}</span
                        >
                        <span class="sm:text-right"
                          >{formatDuration(
                            containerData.State?.StartedAt,
                          )}</span
                        >
                      </div>
                      <div
                        class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                      >
                        <span class="text-muted-foreground"
                          >{$messages.docker.containers.started}</span
                        >
                        <span class="sm:text-right"
                          >{formatTimestamp(containerData.State?.StartedAt)}</span
                        >
                      </div>
                    {:else}
                      <div
                        class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                      >
                        <span class="text-muted-foreground"
                          >{$messages.docker.containers.exitCode}</span
                        >
                        <span class="sm:text-right"
                          >{containerData.State?.ExitCode ?? "-"}</span
                        >
                      </div>
                      <div
                        class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                      >
                        <span class="text-muted-foreground"
                          >{$messages.docker.containers.finished}</span
                        >
                        <span class="sm:text-right"
                          >{formatTimestamp(containerData.State?.FinishedAt)}</span
                        >
                      </div>
                    {/if}
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.restartCount}</span
                      >
                      <span class="sm:text-right"
                        >{containerData.RestartCount || 0}</span
                      >
                    </div>
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.oomKilled}</span
                      >
                      <span class="sm:text-right"
                        >{containerData.State?.OOMKilled
                          ? $messages.docker.containers.yes
                          : $messages.docker.containers.no}</span
                      >
                    </div>
                  </CardContent>
                </Card>
              </div>

              <Card>
                <CardHeader class="pb-3">
                  <CardTitle class="text-base" level="2"
                    >{$messages.docker.containers.process}</CardTitle
                  >
                </CardHeader>
                <CardContent class="space-y-2 text-sm">
                  <div class="grid gap-4 md:grid-cols-3">
                    <div>
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.command}</span
                      >
                      <code
                        class="block mt-1 text-xs bg-muted p-2 rounded break-all"
                      >
                        {containerData.Config?.Cmd?.join(" ") || "-"}
                      </code>
                    </div>
                    <div>
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.entrypoint}</span
                      >
                      <code
                        class="block mt-1 text-xs bg-muted p-2 rounded break-all"
                      >
                        {containerData.Config?.Entrypoint?.join(" ") || "-"}
                      </code>
                    </div>
                    <div>
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.workingDir}</span
                      >
                      <code
                        class="block mt-1 text-xs bg-muted p-2 rounded break-all"
                      >
                        {containerData.Config?.WorkingDir || "/"}
                      </code>
                    </div>
                  </div>
                </CardContent>
              </Card>
            </TabsContent>

            <TabsContent value="logs" class="space-y-4">
              <Card>
                <CardHeader class="pb-3">
                  <div
                    class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between"
                  >
                    <div>
                      <CardTitle class="text-base" level="2"
                        >{$messages.docker.containers.containerLogs}</CardTitle
                      >
                      <CardDescription
                        >{$messages.docker.containers.logs
                          .description}</CardDescription
                      >
                    </div>
                    <div
                      class="flex w-full flex-col gap-2 sm:w-auto sm:flex-row sm:items-center"
                    >
                      <Input bind:value={logTail} class="w-full sm:w-24" aria-label={$messages.docker.containers.containerLogs} />
                      <TerminalColumnControl />
                      <Button
                        variant="outline"
                        size="sm"
                        onclick={() => void startLogStream()}
                        disabled={logsState === "connecting"}
                        >{$messages.docker.containers.logs.refresh}</Button
                      >
                    </div>
                  </div>
                </CardHeader>
                <CardContent>
                  {#if logsState === "failed"}
                    <Alert variant="destructive">
                      <AlertDescription>{$messages.docker.containers.logs.loadFailed}</AlertDescription>
                    </Alert>
                  {/if}

                  {#if activeTab === "logs"}
                    <TerminalSurface
                      active
                      content={logsState === "connecting" && !logs
                        ? $messages.common.loadingWithDots
                        : logs}
                      emptyText={$messages.docker.containers.logs.noLogs}
                      fixedCols={$terminalColumns}
                      heightClass="h-[360px] sm:h-[560px]"
                    />
                  {/if}
                </CardContent>
              </Card>
            </TabsContent>

            <TabsContent value="terminal" class="space-y-4">
              <Card>
                <CardHeader class="pb-3">
                  <CardTitle class="text-base" level="2"
                    >{$messages.docker.containers.terminal.title}</CardTitle
                  >
                  <CardDescription
                    >{$messages.docker.containers.terminal
                      .description}</CardDescription
                  >
                </CardHeader>
                <CardContent class="space-y-4">
                  <div class="flex flex-col gap-2 sm:flex-row sm:items-center">
                    <TerminalColumnControl />
                    <Select.Root type="single" bind:value={terminalShell}>
                      <Select.Trigger
                        class="w-full sm:w-40"
                        aria-label={$messages.docker.containers.terminal.shell}
                      >
                        {terminalShell === "custom"
                          ? $messages.docker.containers.terminal.custom
                          : terminalShell}
                      </Select.Trigger>
                      <Select.Content>
                        {#each terminalShellOptions as shell}
                          <Select.Item value={shell}>{shell}</Select.Item>
                        {/each}
                        <Select.Item value="custom">
                          {$messages.docker.containers.terminal.custom}
                        </Select.Item>
                      </Select.Content>
                    </Select.Root>
                    {#if terminalShell === "custom"}
                      <Input
                        bind:value={terminalCustomCommand}
                        placeholder={$messages.docker.containers.terminal
                          .placeholder}
                        aria-label={$messages.docker.containers.terminal
                          .placeholder}
                        class="w-full sm:min-w-[220px] sm:flex-1"
                      />
                    {/if}
                    <Button
                      class="w-full sm:w-auto"
                      onclick={() => void connectTerminal()}
                      disabled={terminalConnecting ||
                        (terminalShell === "custom" &&
                          !terminalCustomCommand.trim())}
                    >
                      {terminalSocket
                        ? $messages.docker.containers.terminal.reconnect
                        : $messages.docker.containers.terminal.connect}
                    </Button>
                    <Button
                      class="w-full sm:w-auto"
                      variant="outline"
                      onclick={disconnectTerminal}
                      disabled={!terminalSocket}
                      >{$messages.docker.containers.terminal.disconnect}</Button
                    >
                  </div>

                  {#if terminalError}
                    <Alert variant="destructive">
                      <AlertDescription>{terminalError}</AlertDescription>
                    </Alert>
                  {/if}

                  {#if activeTab === "terminal"}
                    <TerminalSurface
                      active
                      content={terminalOutput}
                      emptyText={terminalConnecting
                        ? $messages.docker.containers.terminal.connecting
                        : terminalSocket
                          ? ""
                          : $messages.docker.containers.terminal.description}
                      heightClass="h-[300px] sm:h-[380px]"
                      fixedCols={$terminalColumns}
                      interactive={true}
                      onData={sendTerminalData}
                      onResize={resizeTerminal}
                    />
                  {/if}

                  {#if terminalSessionId}
                    <div class="text-xs text-muted-foreground">
                      {$messages.docker.containers.session}
                      {terminalSessionId}
                    </div>
                  {/if}
                </CardContent>
              </Card>
            </TabsContent>

            <TabsContent value="config" class="space-y-4">
              <div class="grid gap-4 md:grid-cols-2">
                <Card>
                  <CardHeader class="pb-3">
                    <CardTitle class="text-base" level="2"
                      >{$messages.docker.containers.configuration}</CardTitle
                    >
                  </CardHeader>
                  <CardContent class="space-y-2 text-sm">
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.hostname}</span
                      >
                      <span class="break-all sm:text-right"
                        >{containerData.Config?.Hostname || "-"}</span
                      >
                    </div>
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.domainname}</span
                      >
                      <span class="break-all sm:text-right"
                        >{containerData.Config?.Domainname || "-"}</span
                      >
                    </div>
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.user}</span
                      >
                      <span class="break-all sm:text-right"
                        >{containerData.Config?.User ||
                          $messages.common.root}</span
                      >
                    </div>
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.attachStdin}</span
                      >
                      <span class="sm:text-right"
                        >{containerData.Config?.AttachStdin
                          ? $messages.docker.containers.yes
                          : $messages.docker.containers.no}</span
                      >
                    </div>
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.attachStdout}</span
                      >
                      <span class="sm:text-right"
                        >{containerData.Config?.AttachStdout
                          ? $messages.docker.containers.yes
                          : $messages.docker.containers.no}</span
                      >
                    </div>
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.attachStderr}</span
                      >
                      <span class="sm:text-right"
                        >{containerData.Config?.AttachStderr
                          ? $messages.docker.containers.yes
                          : $messages.docker.containers.no}</span
                      >
                    </div>
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.tty}</span
                      >
                      <span class="sm:text-right"
                        >{containerData.Config?.Tty
                          ? $messages.docker.containers.yes
                          : $messages.docker.containers.no}</span
                      >
                    </div>
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.openStdin}</span
                      >
                      <span class="sm:text-right"
                        >{containerData.Config?.OpenStdin
                          ? $messages.docker.containers.yes
                          : $messages.docker.containers.no}</span
                      >
                    </div>
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.stdinOnce}</span
                      >
                      <span class="sm:text-right"
                        >{containerData.Config?.StdinOnce
                          ? $messages.docker.containers.yes
                          : $messages.docker.containers.no}</span
                      >
                    </div>
                  </CardContent>
                </Card>

                <Card>
                  <CardHeader class="pb-3">
                    <CardTitle class="text-base" level="2"
                      >{$messages.docker.containers.hostConfig}</CardTitle
                    >
                  </CardHeader>
                  <CardContent class="space-y-2 text-sm">
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.networkMode}</span
                      >
                      <span class="break-all sm:text-right"
                        >{containerData.HostConfig?.NetworkMode ||
                          $messages.common.defaultValue}</span
                      >
                    </div>
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.privileged}</span
                      >
                      <span class="sm:text-right"
                        >{containerData.HostConfig?.Privileged
                          ? $messages.docker.containers.yes
                          : $messages.docker.containers.no}</span
                      >
                    </div>
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.autoRemove}</span
                      >
                      <span class="sm:text-right"
                        >{containerData.HostConfig?.AutoRemove
                          ? $messages.docker.containers.yes
                          : $messages.docker.containers.no}</span
                      >
                    </div>
                    <div
                      class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <span class="text-muted-foreground"
                        >{$messages.docker.containers.readonlyRootfs}</span
                      >
                      <span class="sm:text-right"
                        >{containerData.HostConfig?.ReadonlyRootfs
                          ? $messages.docker.containers.yes
                          : $messages.docker.containers.no}</span
                      >
                    </div>
                    {#if containerData.HostConfig?.Memory}
                      <div
                        class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                      >
                        <span class="text-muted-foreground"
                          >{$messages.docker.containers.memoryLimit}</span
                        >
                        <span class="sm:text-right"
                          >{formatBytes(containerData.HostConfig.Memory)}</span
                        >
                      </div>
                    {/if}
                    {#if containerData.HostConfig?.CpuShares}
                      <div
                        class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                      >
                        <span class="text-muted-foreground"
                          >{$messages.docker.containers.cpuShares}</span
                        >
                        <span class="sm:text-right"
                          >{containerData.HostConfig.CpuShares}</span
                        >
                      </div>
                    {/if}
                    {#if containerData.HostConfig?.RestartPolicy?.Name}
                      <div
                        class="flex flex-col gap-1 sm:flex-row sm:items-start sm:justify-between"
                      >
                        <span class="text-muted-foreground"
                          >{$messages.docker.containers.restartPolicy}</span
                        >
                        <span class="break-all sm:text-right">
                          {containerData.HostConfig.RestartPolicy.Name}
                          {#if containerData.HostConfig.RestartPolicy.MaximumRetryCount > 0}
                            (max {containerData.HostConfig.RestartPolicy
                              .MaximumRetryCount})
                          {/if}
                        </span>
                      </div>
                    {/if}
                  </CardContent>
                </Card>
              </div>
            </TabsContent>

            <TabsContent value="env" class="space-y-4">
              <Card>
                <CardHeader class="pb-3">
                  <CardTitle class="text-base" level="2"
                    >{$messages.docker.containers.environment}</CardTitle
                  >
                </CardHeader>
                <CardContent>
                  {#if containerData.Config?.Env && containerData.Config.Env.length > 0}
                    <div class="space-y-1">
                      {#each containerData.Config.Env as env}
                        {@const [key, ...valueParts] = env.split("=")}
                        {@const value = valueParts.join("=")}
                        <div
                          class="flex flex-col gap-1 border-b border-border/50 py-1.5 font-mono text-xs last:border-0 sm:flex-row sm:gap-2"
                        >
                          <span class="text-foreground font-medium shrink-0"
                            >{key}=</span
                          >
                          <span class="text-muted-foreground break-all"
                            >{value}</span
                          >
                        </div>
                      {/each}
                    </div>
                  {:else}
                    <div class="text-sm text-muted-foreground">
                      {$messages.docker.containers.noEnvVars}
                    </div>
                  {/if}
                </CardContent>
              </Card>
            </TabsContent>

            <TabsContent value="network" class="space-y-4">
              <Card>
                <CardHeader class="pb-3">
                  <CardTitle class="text-base" level="2"
                    >{$messages.docker.containers.portBindings}</CardTitle
                  >
                </CardHeader>
                <CardContent>
                  {#if containerData.HostConfig?.PortBindings && Object.keys(containerData.HostConfig.PortBindings).length > 0}
                    <div class="space-y-2">
                      {#each Object.entries(containerData.HostConfig.PortBindings) as [containerPort, bindings]}
                        {@const typedBindings = (bindings || []) as Array<{
                          HostIp?: string;
                          HostPort?: string;
                        }>}
                        <div
                          class="flex flex-col gap-2 border-b border-border/50 py-2 text-sm last:border-0 sm:flex-row sm:items-center sm:gap-3"
                        >
                          <div class="flex items-center gap-3">
                            <Badge variant="secondary">{containerPort}</Badge>
                            <span class="text-muted-foreground">→</span>
                          </div>
                          <div class="flex flex-wrap gap-2">
                            {#each typedBindings as binding}
                              <span class="font-mono text-xs">
                                {binding.HostIp || "0.0.0.0"}:{binding.HostPort}
                              </span>
                            {/each}
                          </div>
                        </div>
                      {/each}
                    </div>
                  {:else}
                    <div class="text-sm text-muted-foreground">
                      {$messages.docker.containers.noPortBindings}
                    </div>
                  {/if}
                </CardContent>
              </Card>

              <Card>
                <CardHeader class="pb-3">
                  <CardTitle class="text-base" level="2"
                    >{$messages.docker.containers.exposedPorts}</CardTitle
                  >
                </CardHeader>
                <CardContent>
                  {#if containerData.Config?.ExposedPorts && Object.keys(containerData.Config.ExposedPorts).length > 0}
                    <div class="flex flex-wrap gap-2">
                      {#each Object.keys(containerData.Config.ExposedPorts) as port}
                        <Badge variant="outline">{port}</Badge>
                      {/each}
                    </div>
                  {:else}
                    <div class="text-sm text-muted-foreground">
                      {$messages.docker.containers.noExposedPorts}
                    </div>
                  {/if}
                </CardContent>
              </Card>

              <Card>
                <CardHeader class="pb-3">
                  <CardTitle class="text-base" level="2"
                    >{$messages.docker.containers.networkSettings}</CardTitle
                  >
                </CardHeader>
                <CardContent class="space-y-2 text-sm">
                  <div
                    class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                  >
                    <span class="text-muted-foreground"
                      >{$messages.docker.containers.gateway}</span
                    >
                    <span class="break-all sm:text-right"
                      >{containerData.NetworkSettings?.Gateway || "-"}</span
                    >
                  </div>
                  <div
                    class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                  >
                    <span class="text-muted-foreground"
                      >{$messages.docker.containers.ipAddress}</span
                    >
                    <span class="break-all sm:text-right"
                      >{containerData.NetworkSettings?.IPAddress || "-"}</span
                    >
                  </div>
                  <div
                    class="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between"
                  >
                    <span class="text-muted-foreground"
                      >{$messages.docker.containers.macAddress}</span
                    >
                    <span class="break-all sm:text-right"
                      >{containerData.NetworkSettings?.MacAddress || "-"}</span
                    >
                  </div>
                </CardContent>
              </Card>
            </TabsContent>

            <TabsContent value="volumes" class="space-y-4">
              <Card>
                <CardHeader class="pb-3">
                  <CardTitle class="text-base" level="2"
                    >{$messages.docker.containers.mounts}</CardTitle
                  >
                </CardHeader>
                <CardContent>
                  {#if containerData.Mounts && containerData.Mounts.length > 0}
                    <div class="space-y-3">
                      {#each containerData.Mounts as mount}
                        <div
                          class="border-b border-border/50 last:border-0 pb-3 last:pb-0"
                        >
                          <div class="mb-1 flex flex-wrap items-center gap-2">
                            <Badge variant="outline">{mount.Type}</Badge>
                            <Badge variant="secondary"
                              >{mount.Mode || "rw"}</Badge
                            >
                          </div>
                          <div class="grid gap-1 text-sm">
                            <div
                              class="flex flex-col gap-1 sm:flex-row sm:gap-2"
                            >
                              <span class="text-muted-foreground w-16 shrink-0"
                                >{$messages.common.source}:</span
                              >
                              <code
                                class="text-xs bg-muted px-1 py-0.5 rounded break-all"
                                >{mount.Source}</code
                              >
                            </div>
                            <div
                              class="flex flex-col gap-1 sm:flex-row sm:gap-2"
                            >
                              <span class="text-muted-foreground w-16 shrink-0"
                                >{$messages.common.target}:</span
                              >
                              <code
                                class="text-xs bg-muted px-1 py-0.5 rounded break-all"
                                >{mount.Destination}</code
                              >
                            </div>
                          </div>
                        </div>
                      {/each}
                    </div>
                  {:else}
                    <div class="text-sm text-muted-foreground">
                      {$messages.docker.containers.noMounts}
                    </div>
                  {/if}
                </CardContent>
              </Card>
            </TabsContent>

            <TabsContent value="labels" class="space-y-4">
              <Card>
                <CardHeader class="pb-3">
                  <CardTitle class="text-base" level="2"
                    >{$messages.docker.containers.containerLabels}</CardTitle
                  >
                </CardHeader>
                <CardContent>
                  {#if containerData.Config?.Labels && Object.keys(containerData.Config.Labels).length > 0}
                    <div class="space-y-1">
                      {#each Object.entries(containerData.Config.Labels) as [key, value]}
                        <div
                          class="flex flex-col gap-1 border-b border-border/50 py-1.5 text-sm last:border-0 sm:flex-row sm:gap-2"
                        >
                          <code
                            class="text-xs bg-muted px-1 py-0.5 rounded shrink-0"
                            >{key}</code
                          >
                          <span class="text-muted-foreground break-all"
                            >{value}</span
                          >
                        </div>
                      {/each}
                    </div>
                  {:else}
                    <div class="text-sm text-muted-foreground">
                      {$messages.docker.containers.noLabels}
                    </div>
                  {/if}
                </CardContent>
              </Card>
            </TabsContent>

            <TabsContent value="raw">
              <Card>
                <CardHeader class="pb-3">
                  <CardTitle class="text-base" level="2"
                    >{$messages.docker.containers.rawJson}</CardTitle
                  >
                  <CardDescription>
                    {$messages.docker.containers.rawJsonDescription}
                  </CardDescription>
                </CardHeader>
                <CardContent>
                  <!-- svelte-ignore a11y_no_noninteractive_tabindex -- Keyboard users scroll long raw output. -->
                  <pre
                    class="code-surface max-h-[360px] overflow-auto break-all sm:max-h-[600px]"
                    tabindex="0">{JSON.stringify(
                      containerData,
                      null,
                      2,
                    )}</pre>
                </CardContent>
              </Card>
            </TabsContent>
          </Tabs>
        {:else}
          <div class="text-sm text-muted-foreground">
            {$messages.common.loadingWithDots}
          </div>
        {/if}
      </CardContent>
    </Card>
  </div>
</div>
