<script lang="ts">
  import { getInstance } from "./instances/[nodeId]/actions";
  import { getWorkspace, getWorkspaceFiles } from "./workspace/actions";
  import { saveWorkspaceFiles } from "./workspace/file/actions";
  import { createWorkspaceDirectory } from "./workspace/directories/actions";
  import { moveWorkspacePath, deleteWorkspacePath } from "./workspace/path/actions";
  import { queueServiceAction } from "./actions/[action]/actions";
  import { queueMigration } from "./actions/migrate/actions";
  import { renameServiceRoot as moveRoot, deleteServiceRoot as deleteRoot } from "./root/actions";
  import { beforeNavigate, goto } from "$app/navigation";
  import { onDestroy, onMount, untrack } from "svelte";
  import {
    ChevronDown,
    ChevronsUpDown,
    Columns2,
    Copy,
    FilePlus,
    FolderPlus,
    Lock,
    Pencil,
    Play,
    RefreshCcw,
    Save,
    Square,
    Trash2,
    Upload,
    Wrench,
  } from "@lucide/svelte";

  import type { PageData } from "./$types";
  import {
    actionErrorMessage,
    LocalizedActionError,
    capabilityReasonMessage,
    serviceActionCapability,
  } from "$lib/capabilities";
  import DisabledReasonButton from "$lib/components/app/disabled-reason-button.svelte";
  import { getLogoutContext } from "$lib/logout";
  import { getMessages } from "$lib/i18n";
  import { latestServiceConsistency } from "$lib/service-consistency";

  const messages = getMessages();
  const logout = getLogoutContext();

  import ServiceFileTree from "$lib/components/app/service-file-tree.svelte";
  import BackupCard from "$lib/components/app/backup-card.svelte";
  import TaskCard from "$lib/components/app/task-card.svelte";
  import {
    Alert,
    AlertDescription,
    AlertTitle,
  } from "$lib/components/ui/alert";
  import { Badge } from "$lib/components/ui/badge";
  import { Button, buttonVariants } from "$lib/components/ui/button";
  import {
    Card,
    CardContent,
    CardHeader,
    CardTitle,
  } from "$lib/components/ui/card";
  import {
    Collapsible,
    CollapsibleContent,
    CollapsibleTrigger,
  } from "$lib/components/ui/collapsible";
  import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogOverlay,
    DialogTitle,
  } from "$lib/components/ui/dialog";
  import * as Command from "$lib/components/ui/command";
  import { Input } from "$lib/components/ui/input";
  import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuLabel,
    DropdownMenuRadioGroup,
    DropdownMenuRadioItem,
    DropdownMenuSeparator,
    DropdownMenuTrigger,
  } from "$lib/components/ui/dropdown-menu";
  import * as Popover from "$lib/components/ui/popover";
  import { Skeleton } from "$lib/components/ui/skeleton";
  import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
  } from "$lib/components/ui/select";
  import { toast } from "svelte-sonner";
  import {
    isTaskRecent,
    repoSyncStatusLabel,
    runtimeStatusLabel,
    runtimeStatusTone,
    serviceVersionLabel,
    taskTypeLabel,
  } from "$lib/presenters";
  import type {
    ServiceWorkspaceFilesData,
    ServiceWorkspaceSummaryData,
  } from "$lib/api/service-workspace-route";
  import { loadRepoHead } from "$lib/api/controller";
  import { sameCleanRepoRevision } from "$lib/api/service-workspace";
  import { parseManualImageTag } from "$lib/image-update-selection";
  import type {
    BackupSummary,
    ComposeRecreateMode,
    ImageUpdateCheckSummary,
    ImageUpdateSelection,
    RepoHead,
    RepoWriteResult,
    ServiceActionResult,
    ServiceInstanceDetail,
    TaskActionResult,
    TaskSummary,
  } from "$lib/api/controller";
  import type { ServiceFileNode, WorkspaceFile } from "$lib/service-workspace";
  import {
    defaultServiceFilePath,
    findNode,
    isEncryptedFilePath,
    normalizeServiceRelativePath,
    normalizeWorkspaceWritePath,
  } from "$lib/service-workspace";
  import { hasActiveOperations, startPolling } from "$lib/refresh";
  import { cn } from "$lib/utils";
  interface Props {
    data: PageData;
    folder: string;
  }

  let { data, folder }: Props = $props();
  let active = true;
  onDestroy(() => { active = false; });

  type EditorTab = WorkspaceFile & {
    savedContent: string;
    dirty: boolean;
    latestContent?: string | null;
  };

  let fileTree = $state<ServiceFileNode[]>([]);
  let collapsedPaths = $state(new Set<string>());
  let selectedNodePath = $state("");
  let selectedNodeIsDir = $state(false);
  let selectionRequest = 0;
  let openTabs = $state<EditorTab[]>([]);
  let activePath = $state("");
  let secondaryPath = $state("");
  let splitEnabled = $state(false);
  let focusedPane = $state<"primary" | "secondary">("primary");
  let headRevision = $state("");
  let syncStatus = $state("");
  let syncError = $state("");
  let lastSuccessfulPullAt = $state("");
  let tasks = $state<TaskSummary[]>([]);
  let actionable = $state<TaskSummary[]>([]);
  let backups = $state<BackupSummary[]>([]);
  let actionBusy = $state("");
  let saving = $state(false);
  let workspaceWriteError = $state("");
  let workspaceRevisionStale = $state(false);
  let reconcileCommittedFiles = $state(false);
  let lastImageRepoWrite = $state<RepoWriteResult | null>(null);
  let workspaceRefreshFailed = $state(false);
  let workspaceRefreshRequest = 0;
  let requestSequence = 0;
  let appliedSummaryRequest = 0;
  let appliedInstancesRequest = 0;
  const containerRequests = new Map<string, number>();
  let summaryUnavailable = $state(false);
  let panelsUnavailable = $state<Partial<Record<keyof ServiceWorkspaceSummaryData, boolean>>>({});
  let initialFileErrorPath = $state("");
  let errorMessage = $state("");
  let showNewFile = $state(false);
  let newFilePath = $state("");
  let showNewFolder = $state(false);
  let newFolderPath = $state("");
  let showRename = $state(false);
  let renamePath = $state("");
  let showDeleteDialog = $state(false);
  let deleteTarget = $state<{ path: string; isDir: boolean } | null>(null);
  let showServiceDeleteDialog = $state(false);
  let deployDialogOpen = $state(false);
  let unsavedChangesDialogOpen = $state(false);
  let pendingExit = $state<PendingExit | null>(null);
  let allowingNavigation = false;
  let showServiceRename = $state(false);
  let renameServiceFolder = $state("");
  let advancedOperationsOpen = $state(false);
  let imageUpdateChecks = $state<ImageUpdateCheckSummary[]>([]);
  let imageUpdateSelections = $state<Record<string, boolean>>({});
  let applyAllDetectedImages = $state(false);
  let setImageInput = $state("");
  let workspace = $state<ServiceWorkspaceSummaryData["workspace"] | null>(null);
  let canUpdate = $derived(Boolean(workspace?.isDeclared && workspace.actions.update.enabled));
  let canCheckImages = $derived(Boolean(workspace?.actions.imageCheck.enabled));
  let hasDetectedUpdates = $derived(canCheckImages && imageUpdateChecks.some(hasDetectedUpdate));
  let allDetected = $derived(applyAllDetectedImages && hasDetectedUpdates);
  let selectedDetectedImages = $derived(imageUpdateChecks.filter((check) =>
    hasDetectedUpdate(check) && check.policyType !== "digest" && imageUpdateSelections[check.imageName]
  ));
  let updateNeedsRevision = $derived(canCheckImages && (allDetected || selectedDetectedImages.length > 0 || Boolean(setImageInput.trim())));

  function hasDetectedUpdate(check: ImageUpdateCheckSummary) {
    return !panelsUnavailable.imageUpdateChecks && check.checkStatus === "ok" &&
      check.updateAvailable && (check.policyType === "digest" || Boolean(check.candidateTag));
  }
  let showInvalidImageTag = $state(false);
  let nodeContainers = $state<ServiceInstanceDetail[]>([]);
  let instanceLoadState = $state<
    Record<string, "idle" | "loading" | "loaded" | "error">
  >({});
  let instanceLoadError = $state<Record<string, string>>({});
  let stopActionRefreshHandle = $state<null | (() => void)>(null);
  let migrateSourceNode = $state("");
  let migrateTargetNode = $state("");
  let selectedInstanceNode = $state("__all__");
  let deployRecreateMode = $state<ComposeRecreateMode>("auto");
  let updateRecreateMode = $state<ComposeRecreateMode>("auto");
  let updateBackupMode = $state<"default" | "force_on" | "force_off">(
    "default",
  );
  let serviceSwitchOpen = $state(false);
  let fileTreeIconTheme = $state<"light" | "dark">("dark");
  let CodeEditor = $state<
    typeof import("$lib/components/app/code-editor.svelte").default | null
  >(null);
  let codeEditorLoading = $state(false);
  let codeEditorLoadFailed = $state(false);

  type PendingExit =
    | { kind: "tab"; path: string }
    | { kind: "navigation"; url: URL; replace: boolean }
    | { kind: "logout" };

  let initialized = false;
  $effect(() => {
    const snapshot = data;
    untrack(() => {
      appliedSummaryRequest = ++requestSequence;
      summaryUnavailable = !snapshot.summary;
      if (snapshot.summary) applyServiceSummaryState(snapshot.summary, !saving && !workspaceRefreshFailed);
      if (!initialized && snapshot.repoHead) applyRepoHead(snapshot.repoHead);
      initialized = true;
      if (snapshot.initialFilePath && !openTabs.some((tab) => tab.path === snapshot.initialFilePath)) {
        if (snapshot.initialFile) {
          if (headRevision && snapshot.repoHead?.headRevision !== headRevision && !reconcileCommittedFiles) {
            markWorkspaceRevisionStale();
          }
          openTabs = [...openTabs, createTab(snapshot.initialFile)];
          if (!activePath && selectionRequest === 0) {
            selectedNodePath = snapshot.initialFile.path;
            activePath = snapshot.initialFile.path;
          }
          initialFileErrorPath = "";
        } else {
          initialFileErrorPath = snapshot.initialFilePath;
        }
      }
    });
  });

  function createTab(file: WorkspaceFile): EditorTab {
    return {
      ...file,
      savedContent: file.content,
      dirty: false,
    };
  }

  let activeTab = $derived(
    openTabs.find((tab) => tab.path === activePath) ?? null,
  );
  let secondaryTab = $derived(
    openTabs.find((tab) => tab.path === secondaryPath) ?? null,
  );
  async function loadCodeEditor() {
    if (CodeEditor || codeEditorLoading) return;
    codeEditorLoading = true;
    codeEditorLoadFailed = false;
    try {
      const { default: component } = await import("$lib/components/app/code-editor.svelte");
      if (active) CodeEditor = component;
    } catch {
      if (active) codeEditorLoadFailed = true;
    } finally {
      if (active) codeEditorLoading = false;
    }
  }

  $effect(() => {
    if (!codeEditorLoadFailed && ((activeTab && !activeTab.unavailableReasonCode) ||
      (splitEnabled && secondaryTab && !secondaryTab.unavailableReasonCode))) {
      void loadCodeEditor();
    }
  });
  let focusedPath = $derived(
    focusedPane === "secondary" && splitEnabled ? secondaryPath : activePath,
  );
  let focusedTab = $derived(
    openTabs.find((tab) => tab.path === focusedPath) ?? null,
  );
  let editorRelatedFiles = $derived(
    Object.fromEntries(openTabs.map((tab) => [tab.path, tab.content])),
  );
  let canWriteWorkspace = $derived(Boolean(workspace && headRevision && !saving && !workspaceRevisionStale && !reconcileCommittedFiles));
  let canSave = $derived(
    Boolean(focusedTab?.dirty && !focusedTab.readOnly && focusedTab.latestContent === undefined && canWriteWorkspace),
  );
  let dirtyTabs = $derived(openTabs.filter((tab) => tab.dirty));
  let hasDirtyTabs = $derived(dirtyTabs.length > 0);
  let canSaveAll = $derived(canWriteWorkspace && hasDirtyTabs &&
    dirtyTabs.every((tab) => !tab.readOnly && tab.latestContent === undefined));
  let unsavedChangesDescription = $derived(
    pendingExit?.kind === "tab"
      ? $messages.services.files.unsavedChangesTabDescription.replace(
          "{path}",
          pendingExit.path,
        )
      : $messages.services.files.unsavedChangesDescription,
  );
  let recentTasks = $derived(
    tasks.filter((task) => isTaskRecent(task.createdAt)).slice(0, 4),
  );
  let workspaceNodesLabel = $derived(
    workspace?.nodes?.length ? workspace.nodes.join(", ") : "",
  );
  let backupCapability = $derived(
    serviceActionCapability(workspace?.actions, "backup"),
  );
  let dnsUpdateCapability = $derived(
    serviceActionCapability(workspace?.actions, "dnsUpdate"),
  );
  let caddySyncCapability = $derived(
    serviceActionCapability(workspace?.actions, "caddySync"),
  );
  let cloudflareTunnelSyncCapability = $derived(
    serviceActionCapability(workspace?.actions, "cloudflareTunnelSync"),
  );
  let migrateCapability = $derived(
    serviceActionCapability(workspace?.actions, "migrate"),
  );
  let backupReason = $derived(
    backupCapability.enabled
      ? ""
      : capabilityReasonMessage(backupCapability.reasonCode, $messages),
  );
  let dnsUpdateReason = $derived(
    dnsUpdateCapability.enabled
      ? ""
      : capabilityReasonMessage(dnsUpdateCapability.reasonCode, $messages),
  );
  let caddySyncReason = $derived(
    caddySyncCapability.enabled
      ? ""
      : capabilityReasonMessage(caddySyncCapability.reasonCode, $messages),
  );
  let cloudflareTunnelSyncReason = $derived(
    cloudflareTunnelSyncCapability.enabled
      ? ""
      : capabilityReasonMessage(
          cloudflareTunnelSyncCapability.reasonCode,
          $messages,
        ),
  );
  let migrateReason = $derived(
    migrateCapability.enabled
      ? ""
      : capabilityReasonMessage(migrateCapability.reasonCode, $messages),
  );

  onMount(() => logout.registerGuard(() => {
    if (!hasDirtyTabs) return false;
    if (!pendingExit) {
      pendingExit = { kind: "logout" };
      unsavedChangesDialogOpen = true;
    }
    return true;
  }));

  beforeNavigate(({ cancel, to, type, willUnload }) => {
    if (to?.url.pathname === "/login" && logout.isLeaving()) return;
    if (!hasDirtyTabs || allowingNavigation || (!willUnload && to?.params?.folder === folder)) {
      return;
    }

    if (willUnload) {
      cancel();
      return;
    }

    if (!to?.url) {
      return;
    }

    cancel();
    if (pendingExit) {
      return;
    }

    pendingExit = {
      kind: "navigation",
      url: to.url,
      replace: type === "popstate",
    };
    unsavedChangesDialogOpen = true;
  });

  $effect(() => {
    if (!unsavedChangesDialogOpen) {
      pendingExit = null;
    }
  });

  function fileUnavailableReason(file: WorkspaceFile | null) {
    if (!file?.unavailableReasonCode) {
      return "";
    }

    return capabilityReasonMessage(file.unavailableReasonCode, $messages);
  }

  function fileUnavailableDescription(file: WorkspaceFile | null) {
    if (!file || !isEncryptedFilePath(file.path)) {
      return "";
    }

    return $messages.services.files.encryptedUnavailableMissingSecrets;
  }

  let migrateSourceNodes = $derived((workspace?.nodes ?? []).filter((nodeId) =>
    nodeContainers.some((instance) => instance.nodeId === nodeId && instance.actions.migrate.enabled),
  ));
  let hasMultipleInstanceNodes = $derived(nodeContainers.length > 1);
  let selectedInstanceEntry = $derived(
    nodeContainers.find(
      (instance) => instance.nodeId === selectedInstanceNode,
    ) ?? null,
  );
  let visibleNodeContainers = $derived(
    !hasMultipleInstanceNodes || selectedInstanceNode === "__all__"
      ? nodeContainers
      : nodeContainers.filter(
          (instance) => instance.nodeId === selectedInstanceNode,
        ),
  );
  let serviceOptions = $derived(
    (data.services ?? []).map((service) => ({
      value: service.folder,
      label: service.displayName,
      secondary: service.folder,
    })),
  );
  let deployRecreateLabel = $derived(recreateModeLabel(deployRecreateMode));
  let updateOptionsLabel = $derived.by(() => {
    const recreateLabel = recreateModeLabel(updateRecreateMode);
    if (updateBackupMode === "default") {
      return recreateLabel;
    }
    return `${recreateLabel} · ${backupModeTriggerLabel(updateBackupMode)}`;
  });

  function applyServiceSummaryState(payload: ServiceWorkspaceSummaryData, applyTree: boolean) {
    workspace = payload.workspace;
    actionable = payload.actionable ?? [];
    tasks = payload.tasks ?? tasks.filter((task) => !actionable.some((entry) => entry.taskId === task.taskId));
    backups = payload.backups ?? backups;
    imageUpdateChecks = payload.imageUpdateChecks ?? imageUpdateChecks;
    panelsUnavailable = {
      tasks: payload.tasks === undefined || payload.actionable === undefined,
      backups: payload.backups === undefined,
      imageUpdateChecks: payload.imageUpdateChecks === undefined,
      fileTree: applyTree ? payload.fileTree === undefined : panelsUnavailable.fileTree,
    };
    if (applyTree && payload.fileTree) fileTree = payload.fileTree;
    applyInstances(payload.instances, appliedSummaryRequest);
    if (!migrateSourceNodes.includes(migrateSourceNode)) {
      migrateSourceNode = migrateSourceNodes[0] ?? "";
    }
  }

  function applyInstances(instances: ServiceInstanceDetail[] | undefined, request: number) {
    if (request < appliedInstancesRequest) return;
    panelsUnavailable.instances = instances === undefined;
    if (instances) {
      appliedInstancesRequest = request;
      const existingByNode = new Map(
        nodeContainers.map((instance) => [instance.nodeId, instance] as const),
      );
      const nextLoadState: Record<
        string,
        "idle" | "loading" | "loaded" | "error"
      > = {};
      const nextLoadError: Record<string, string> = {};

      nodeContainers = instances.map((instance) => {
        const existing = existingByNode.get(instance.nodeId);
        if (existing && (containerRequests.get(instance.nodeId) ?? 0) > request &&
            instanceLoadState[instance.nodeId] === "loaded") {
          nextLoadState[instance.nodeId] = "loaded";
          return existing;
        }
        const hasFreshContainers = instance.containers.length > 0;
        const changed =
          existing &&
          (existing.serviceName !== instance.serviceName ||
            existing.version.appliedRevision !== instance.version.appliedRevision ||
            existing.version.appliedFingerprint !== instance.version.appliedFingerprint ||
            existing.runtimeStatus !== instance.runtimeStatus ||
            existing.updatedAt !== instance.updatedAt ||
            existing.isDeclared !== instance.isDeclared);

        if (!existing || changed || hasFreshContainers) {
          containerRequests.delete(instance.nodeId);
          nextLoadState[instance.nodeId] = hasFreshContainers
            ? "loaded"
            : "idle";
          return instance;
        }

        nextLoadState[instance.nodeId] =
          instanceLoadState[instance.nodeId] ?? "idle";
        if (nextLoadState[instance.nodeId] === "error") {
          nextLoadError[instance.nodeId] =
            instanceLoadError[instance.nodeId] ?? "";
        }

        return {
          ...instance,
          containers: existing.containers,
          consistency: latestServiceConsistency(existing.consistency, instance.consistency),
        };
      });

      instanceLoadState = nextLoadState;
      instanceLoadError = nextLoadError;
    }

    if (
      selectedInstanceNode !== "__all__" &&
      !nodeContainers.some(
        (instance) => instance.nodeId === selectedInstanceNode,
      )
    ) {
      selectedInstanceNode = "__all__";
    }
  }

  async function loadInstanceContainers(nodeId: string, force = false) {
    if (!workspace?.serviceName) {
      return;
    }
    const currentState = instanceLoadState[nodeId] ?? "idle";
    if (!force && (currentState === "loading" || currentState === "loaded")) {
      return;
    }

    const request = ++requestSequence;
    containerRequests.set(nodeId, request);
    instanceLoadState = { ...instanceLoadState, [nodeId]: "loading" };
    instanceLoadError = { ...instanceLoadError, [nodeId]: "" };

    try {
      const response = await getInstance(folder, nodeId);
      const payload = (await response.json()) as {
        instance?: ServiceInstanceDetail;
        error?: string;
      };
      if (!active || containerRequests.get(nodeId) !== request) return;
      if (!response.ok || !payload.instance) {
        setInstanceError(nodeId, actionErrorMessage(payload, $messages, $messages.services.instances.loadFailed));
        return;
      }

      nodeContainers = nodeContainers.map((instance) =>
        instance.nodeId === nodeId
          ? {
              ...(request > appliedInstancesRequest ? payload.instance! : instance),
              containers: payload.instance!.containers,
            }
          : instance,
      );
      instanceLoadState = { ...instanceLoadState, [nodeId]: "loaded" };
      instanceLoadError = { ...instanceLoadError, [nodeId]: "" };
    } catch {
      if (active && containerRequests.get(nodeId) === request) {
        setInstanceError(nodeId, $messages.services.instances.loadFailed);
      }
    }
  }

  function setInstanceError(nodeId: string, message: string) {
    instanceLoadState = { ...instanceLoadState, [nodeId]: "error" };
    instanceLoadError = { ...instanceLoadError, [nodeId]: message };
  }

  $effect(() => {
    const nodesToLoad = visibleNodeContainers
      .filter(
        (instance) => (instanceLoadState[instance.nodeId] ?? "idle") === "idle",
      )
      .map((instance) => instance.nodeId);

    if (nodesToLoad.length === 0) {
      return;
    }

    for (const nodeId of nodesToLoad) {
      void loadInstanceContainers(nodeId);
    }
  });

  async function openFile(path: string) {
    const request = ++selectionRequest;
    try {
      const normalized = normalizeServiceRelativePath(path);
      const targetPane = splitEnabled && focusedPane === "secondary" ? "secondary" : "primary";
      if (!openTabs.some((tab) => tab.path === normalized)) {
        const base = headRevision;
        const before = await loadRepoHead().catch(() => null);
        const file = await readWorkspaceFile(normalized);
        const after = before && await loadRepoHead().catch(() => null);
        if (!active || base !== headRevision) return;
        if (!openTabs.some((tab) => tab.path === normalized)) {
          if (base && (before?.headRevision !== base || !sameCleanRepoRevision(before, after)) && !reconcileCommittedFiles) {
            markWorkspaceRevisionStale();
          }
          openTabs = [...openTabs, createTab(file)];
        }
      }
      if (initialFileErrorPath === normalized) initialFileErrorPath = "";
      if (request !== selectionRequest) return;
      selectNode(normalized, false);
      if (targetPane === "secondary" && normalized !== activePath) {
        secondaryPath = normalized;
      } else {
        activePath = normalized;
      }
      errorMessage = "";
    } catch (error) {
      if (active && request === selectionRequest) {
        errorMessage = error instanceof LocalizedActionError ? error.message : $messages.services.files.openFileFailed;
      }
    }
  }

  function removeTab(path: string) {
    const nextTabs = openTabs.filter((tab) => tab.path !== path);
    openTabs = nextTabs;
    if (activePath === path) {
      activePath = nextTabs[nextTabs.length - 1]?.path ?? "";
    }
    if (secondaryPath === path) {
      secondaryPath =
        nextTabs.find((tab) => tab.path !== activePath)?.path ?? "";
    }
    if (activePath && secondaryPath === activePath) {
      secondaryPath =
        nextTabs.find((tab) => tab.path !== activePath)?.path ?? "";
    }
  }

  function closeTab(path: string) {
    ++selectionRequest;
    if (openTabs.find((tab) => tab.path === path)?.dirty) {
      pendingExit = { kind: "tab", path };
      unsavedChangesDialogOpen = true;
      return;
    }

    removeTab(path);
  }

  function cancelPendingExit() {
    pendingExit = null;
    unsavedChangesDialogOpen = false;
  }

  async function discardPendingExit() {
    const exit = pendingExit;
    pendingExit = null;
    unsavedChangesDialogOpen = false;

    if (!exit) {
      return;
    }

    if (exit.kind === "tab") {
      removeTab(exit.path);
      return;
    }

    if (exit.kind === "logout") {
      await logout.confirm();
      return;
    }

    allowingNavigation = true;
    try {
      await goto(exit.url, { replace: exit.replace });
    } finally {
      allowingNavigation = false;
    }
  }

  function selectNode(path: string, isDir = findNode(fileTree, path)?.isDir ?? false) {
    ++selectionRequest;
    selectedNodePath = path;
    selectedNodeIsDir = isDir;
    showRename = false;
    if (path) {
      renamePath = path;
    }
  }

  function updateTab(path: string, content: string) {
    openTabs = openTabs.map((tab) =>
      tab.path === path
        ? {
            ...tab,
            content,
            dirty: content !== tab.savedContent,
          }
        : tab,
    );
  }

  async function saveTabs(tabs: EditorTab[]) {
    if (!canWriteWorkspace || !tabs.length ||
      tabs.some((tab) => !tab.dirty || tab.readOnly || tab.latestContent !== undefined)) return;

    const files = tabs.map(({ path, content }) => ({ path, content }));
    saving = true;
    workspaceWriteError = "";
    try {
      const result = await workspaceWriteResult(
        await saveWorkspaceFiles(folder, { files, baseRevision: headRevision }),
      );
      if (!active || !result?.write.commitId) return;
      applyFsMutation(result.write);
      const submitted = new Map(files.map(({ path, content }) => [path, content]));
      openTabs = openTabs.map((tab) => {
        const savedContent = submitted.get(tab.path);
        return savedContent === undefined ? tab :
          { ...tab, savedContent, dirty: tab.content !== savedContent, size: savedContent.length };
      });
      toast.success($messages.services.files.saved.replace("{path}", files.map((file) => file.path).join(", ")));
      return result.write.commitId;
    } catch {
      if (active) workspaceWriteError = $messages.apiError.editRetry;
    } finally {
      if (active) saving = false;
    }
  }

  async function saveTab(path: string) {
    await saveTabs(openTabs.filter((tab) => tab.path === path));
  }

  async function deploy(saveAll: boolean) {
    deployDialogOpen = false;
    const revision = saveAll ? await saveTabs(dirtyTabs) : undefined;
    if (!active || (saveAll && (!revision || hasDirtyTabs))) return;
    await triggerAction("deploy", deployRecreateMode, revision);
  }

  async function saveCurrentTab() {
    if (!focusedPath) {
      return;
    }

    await saveTab(focusedPath);
  }

  function toggleSplitEditor() {
    ++selectionRequest;
    if (splitEnabled) {
      splitEnabled = false;
      secondaryPath = "";
      focusedPane = "primary";
      return;
    }

    splitEnabled = true;
    secondaryPath = openTabs.find((tab) => tab.path !== activePath)?.path ?? "";
  }

  function openInSecondary(path: string) {
    if (path === activePath) {
      return;
    }

    selectNode(path);
    splitEnabled = true;
    secondaryPath = path;
    focusedPane = "secondary";
  }

  function focusPane(pane: "primary" | "secondary") {
    ++selectionRequest;
    focusedPane = pane;
  }

  function resolveAlternatePath(paths: string[], excludedPath: string) {
    return paths.find((path) => path !== excludedPath) ?? "";
  }

  async function createFile() {
    if (!canWriteWorkspace || !newFilePath.trim()) return;

    saving = true;
    workspaceWriteError = "";
    try {
      const normalized = normalizeWorkspaceWritePath(newFilePath);
      const targetPane = splitEnabled && focusedPane === "secondary" ? "secondary" : "primary";
      const result = await workspaceWriteResult(
        await saveWorkspaceFiles(folder, {
          files: [{ path: normalized, content: "" }], baseRevision: headRevision, createOnly: true,
        }),
      );
      if (!active || !result) return;
      applyFsMutation(result.write);
      openTabs = [...openTabs, createTab({ path: normalized, content: "", size: 0 })];
      selectNode(normalized, false);
      if (targetPane === "secondary" && normalized !== activePath) {
        secondaryPath = normalized;
      } else {
        activePath = normalized;
      }
      showNewFile = false;
      newFilePath = "";
      toast.success($messages.services.fileCreated.replace("{path}", normalized));
    } catch (error) {
      if (active) workspaceWriteError = error instanceof RangeError ? $messages.apiError.editInvalid : $messages.apiError.editRetry;
    } finally {
      if (active) saving = false;
    }
  }

  async function createDirectory() {
    if (!canWriteWorkspace || !newFolderPath.trim()) {
      return;
    }

    saving = true;
    workspaceWriteError = "";

    try {
      const normalized = normalizeWorkspaceWritePath(newFolderPath);
      const response = await createWorkspaceDirectory(folder, {
            path: normalized,
            baseRevision: headRevision,
          });
      const result = await workspaceWriteResult(response);
      if (!active || !result) return;
      applyFsMutation(result.write);
      selectNode(normalized, true);
      showNewFolder = false;
      newFolderPath = "";
      toast.success(
        $messages.services.folderCreated.replace("{path}", normalized),
      );
    } catch (error) {
      if (active) workspaceWriteError = error instanceof RangeError ? $messages.apiError.editInvalid : $messages.apiError.editRetry;
    } finally {
      if (active) saving = false;
    }
  }

  async function renameNode() {
    if (!canWriteWorkspace || !selectedNodePath || !renamePath.trim()) {
      return;
    }

    saving = true;
    workspaceWriteError = "";

    try {
      const source = selectedNodePath;
      const isDir = selectedNodeIsDir;
      const destination = normalizeWorkspaceWritePath(renamePath);
      const response = await moveWorkspacePath(folder, {
            sourcePath: source,
            destinationPath: destination,
            baseRevision: headRevision,
          });
      const result = await workspaceWriteResult(response);
      if (!active || !result) return;
      applyFsMutation(result.write);
      openTabs = openTabs.map((tab) => {
        if (
          tab.path === source ||
          tab.path.startsWith(`${source}/`)
        ) {
          const nextPath =
            destination + tab.path.slice(source.length);
          return { ...tab, path: nextPath };
        }
        return tab;
      });
      if (
        activePath === source ||
        activePath.startsWith(`${source}/`)
      ) {
        activePath = destination + activePath.slice(source.length);
      }
      if (
        secondaryPath === source ||
        secondaryPath.startsWith(`${source}/`)
      ) {
        secondaryPath =
          destination + secondaryPath.slice(source.length);
      }
      selectNode(destination, isDir);
      renamePath = destination;
      showRename = false;
      toast.success(
        $messages.services.pathRenamed.replace("{path}", destination),
      );
    } catch (error) {
      if (active) workspaceWriteError = error instanceof RangeError ? $messages.apiError.editInvalid : $messages.apiError.editRetry;
    } finally {
      if (active) saving = false;
    }
  }

  function confirmDeleteNode() {
    if (!selectedNodePath) return;
    deleteTarget = { path: selectedNodePath, isDir: selectedNodeIsDir };
    showDeleteDialog = true;
  }

  async function deleteNode(deletedPath: string) {
    if (!canWriteWorkspace) {
      return;
    }

    saving = true;
    workspaceWriteError = "";

    try {
      const response = await deleteWorkspacePath(folder, {
            path: deletedPath,
            baseRevision: headRevision,
          });
      const result = await workspaceWriteResult(response);
      if (!active || !result) return;
      applyFsMutation(result.write);
      const nextTabs = openTabs.filter(
        (tab) =>
          tab.path !== deletedPath && !tab.path.startsWith(`${deletedPath}/`),
      );
      openTabs = nextTabs;
      if (
        activePath === deletedPath ||
        activePath.startsWith(`${deletedPath}/`)
      ) {
        activePath = nextTabs[0]?.path ?? "";
      }
      if (
        secondaryPath === deletedPath ||
        secondaryPath.startsWith(`${deletedPath}/`)
      ) {
        secondaryPath = resolveAlternatePath(
          nextTabs.map((tab) => tab.path),
          activePath,
        );
      }
      if (secondaryPath === activePath) {
        secondaryPath = resolveAlternatePath(
          nextTabs.map((tab) => tab.path),
          activePath,
        );
      }
      if (selectedNodePath === deletedPath || selectedNodePath.startsWith(`${deletedPath}/`)) {
        selectedNodePath = "";
        showRename = false;
      }
      toast.success(
        $messages.services.pathDeleted.replace("{path}", deletedPath),
      );
    } catch (error) {
      if (active) workspaceWriteError = error instanceof RangeError ? $messages.apiError.editInvalid : $messages.apiError.editRetry;
    } finally {
      if (active) saving = false;
    }
  }

  async function workspaceWriteResult<T extends { write: RepoWriteResult } = { write: RepoWriteResult }>(response: Response): Promise<T | null> {
    const payload = await response.json();
    if (!active) return null;
    if (response.ok && payload.write?.commitId) return payload as T;
    if (payload.errorCode === "EDIT_STALE_REVISION") markWorkspaceRevisionStale();
    workspaceWriteError = actionErrorMessage(payload, $messages, $messages.apiError.editRetry);
    return null;
  }

  function applyFsMutation(write: RepoWriteResult) {
    headRevision = write.commitId;
    syncStatus = write.syncStatus;
    syncError = write.pushError;
    lastSuccessfulPullAt = write.lastSuccessfulPullAt;
    void refreshWorkspaceFiles();
  }

  async function readWorkspaceFiles() {
    const instanceRequest = ++requestSequence;
    const response = await getWorkspaceFiles(folder);
    if (!response.ok) throw new Error();
    const snapshot = await response.json() as ServiceWorkspaceFilesData;
    return { ...snapshot, instanceRequest };
  }

  async function refreshWorkspaceFiles() {
    const request = ++workspaceRefreshRequest;
    try {
      const snapshot = await readWorkspaceFiles();
      if (!active || request !== workspaceRefreshRequest) return;
      workspace = snapshot.workspace;
      applyInstances(snapshot.instances, snapshot.instanceRequest);
      fileTree = snapshot.fileTree;
      panelsUnavailable.fileTree = false;
      workspaceRefreshFailed = false;
    } catch {
      if (active && request === workspaceRefreshRequest) workspaceRefreshFailed = true;
    }
  }

  function markWorkspaceRevisionStale() {
    workspaceRevisionStale = true;
    workspaceWriteError = $messages.apiError.editStaleRevision;
  }

  function applyRepoHead(head: RepoHead) {
    headRevision = head.headRevision;
    syncStatus = head.syncStatus;
    syncError = head.lastSyncError;
    lastSuccessfulPullAt = head.lastSuccessfulPullAt;
  }

  async function readWorkspaceFile(path: string) {
    const response = await getWorkspace(folder, new URLSearchParams({ path }));
    const payload = await response.json();
    if (!response.ok || !payload.file) {
      throw new LocalizedActionError(actionErrorMessage(payload, $messages, $messages.services.files.openFileFailed));
    }
    return payload.file as WorkspaceFile;
  }

  async function reconcileWorkspaceRevision() {
    const head = await loadRepoHead();
    if (!head.headRevision) throw new Error();
    if (!openTabs.length && !headRevision && !reconcileCommittedFiles) {
      if (active) applyRepoHead(head);
      return;
    }

    const snapshot = await readWorkspaceFiles();
    const latestFiles = new Map(await Promise.all(openTabs.map(async ({ path, dirty, unavailableReasonCode }) => {
      const node = findNode(snapshot.fileTree, path);
      if (!node || node.isDir) return [path, null] as const;
      if (!dirty && unavailableReasonCode) return [path, undefined] as const;
      return [path, await readWorkspaceFile(path)] as const;
    })));
    const latestHead = await loadRepoHead();
    if (!active) return;
    if (!sameCleanRepoRevision(head, latestHead) || openTabs.some(({ path, dirty }) => {
      const latestFile = latestFiles.get(path);
      return !latestFiles.has(path) || (dirty && latestFile !== null &&
        (!latestFile || latestFile.readOnly || latestFile.unavailableReasonCode));
    })) {
      throw new Error();
    }

    for (const tab of openTabs) {
      if (!tab.dirty && latestFiles.get(tab.path) === null) removeTab(tab.path);
    }
    openTabs = openTabs.map((tab) => {
      const latest = latestFiles.get(tab.path);
      if (!tab.dirty) return latest ? createTab(latest) : tab;
      if (latest?.content === tab.content) return createTab(latest);
      return {
        ...tab,
        latestContent: latest?.content !== tab.savedContent ? latest?.content ?? null : undefined,
      };
    });
    ++workspaceRefreshRequest;
    workspace = snapshot.workspace;
    applyInstances(snapshot.instances, snapshot.instanceRequest);
    fileTree = snapshot.fileTree;
    panelsUnavailable.fileTree = false;
    applyRepoHead(latestHead);
    workspaceRevisionStale = false;
    workspaceRefreshFailed = false;
    reconcileCommittedFiles = false;
    workspaceWriteError = "";
  }

  async function loadLatestWorkspaceRevision() {
    if (saving) return;
    saving = true;
    try {
      await reconcileWorkspaceRevision();
    } catch {
      if (!active) return;
      if (reconcileCommittedFiles) workspaceRefreshFailed = true;
      else if (workspaceRevisionStale) workspaceWriteError = $messages.apiError.editRetry;
    } finally {
      if (active) saving = false;
    }
  }

  async function refreshWorkspaceReads() {
    if (!headRevision) await loadLatestWorkspaceRevision();
    if (summaryUnavailable) {
      const firstSummary = !workspace;
      const summary = await refreshServiceSummary().catch(() => null);
      if (active && firstSummary && !selectionRequest && !openTabs.length && summary) {
        const path = data.initialFilePath || defaultServiceFilePath(summary.fileTree ?? []);
        if (path) await openFile(path);
      }
    }
  }

  function acceptLatestWorkspaceBase(path: string) {
    openTabs = openTabs.map((tab) => tab.path === path && tab.latestContent !== undefined
      ? { ...tab, savedContent: tab.latestContent ?? "", dirty: tab.content !== tab.latestContent, latestContent: undefined }
      : tab,
    );
  }

  async function refreshServiceSummary() {
    const request = ++requestSequence;
    const treeRequest = workspaceRefreshRequest;
    try {
      const response = await getWorkspace(folder);
      if (!response.ok) throw new Error();
      const payload = await response.json() as ServiceWorkspaceSummaryData;
      if (active && request > appliedSummaryRequest) {
        appliedSummaryRequest = request;
        applyServiceSummaryState(payload, treeRequest === workspaceRefreshRequest && !saving && !workspaceRefreshFailed);
        summaryUnavailable = false;
      }
      return payload;
    } catch (error) {
      if (active && request > appliedSummaryRequest) {
        appliedSummaryRequest = request;
        summaryUnavailable = true;
      }
      throw error;
    }
  }

  function trackOperation(action: string, entry: TaskActionResult, totalCount = 1, nodeId = "") {
    const taskId = entry.operationId || entry.taskId;
    const operation: TaskSummary = {
      taskId,
      type: action,
      status: entry.status,
      serviceName: workspace?.serviceName ?? "",
      nodeId,
      createdAt: new Date().toISOString(),
      totalCount,
      succeededCount: 0,
      failedCount: 0,
      round: 1,
      retry: { enabled: false, reasonCode: "" },
    };
    appliedSummaryRequest = ++requestSequence;
    actionable = [operation, ...actionable.filter((task) => task.taskId !== taskId)];
    toast.success($messages.services.actionQueued
      .replace("{action}", taskTypeLabel(action, $messages))
      .replace("{taskId}", taskId));
    stopActionRefresh();
    stopActionRefreshHandle = startPolling(
      async () => {
        const payload = await refreshServiceSummary();
        if (!active) return false;
        if (!payload.actionable) return true;
        return payload.actionable.some((task) => task.taskId === taskId &&
          (task.status === "running" || task.status === "pending"));
      },
      {
        intervalMs: 2500,
        errorIntervalMs: 4000,
        initialDelayMs: 1200,
      },
    );
  }

  function stopActionRefresh() {
    stopActionRefreshHandle?.();
    stopActionRefreshHandle = null;
  }

  function syncFileTreeIconTheme(root: HTMLElement) {
    fileTreeIconTheme = root.classList.contains("dark") ? "dark" : "light";
  }

  onMount(() => {
    const root = document.documentElement;
    syncFileTreeIconTheme(root);

    const themeObserver = new MutationObserver(() => {
      syncFileTreeIconTheme(root);
    });
    themeObserver.observe(root, {
      attributes: true,
      attributeFilter: ["class"],
    });

    const stopAutoRefresh = startPolling(
      async () => {
        await refreshServiceSummary();
      },
      {
        intervalMs: () =>
          hasActiveOperations([...actionable, ...tasks].map((task) => task.status)) ? 5000 : 30000,
      },
    );

    return () => {
      themeObserver.disconnect();
      stopAutoRefresh();
      stopActionRefresh();
    };
  });

  async function triggerAction(
    action:
      | "deploy"
      | "update"
      | "stop"
      | "restart"
      | "backup"
      | "image_check"
      | "dns_update"
      | "caddy_sync"
      | "cloudflare_tunnel_sync",
    recreateMode: ComposeRecreateMode = "auto",
    baseRevision?: string,
  ) {
    if (!workspace?.isDeclared || actionBusy) return;
    const actionLabel = taskTypeLabel(action, $messages);
    if (action === "backup" && !backupCapability.enabled) {
      errorMessage = backupReason;
      return;
    }
    if (action === "dns_update" && !dnsUpdateCapability.enabled) {
      errorMessage = dnsUpdateReason;
      return;
    }
    if (action === "caddy_sync" && !caddySyncCapability.enabled) {
      errorMessage = caddySyncReason;
      return;
    }
    if (
      action === "cloudflare_tunnel_sync" &&
      !cloudflareTunnelSyncCapability.enabled
    ) {
      errorMessage = cloudflareTunnelSyncReason;
      return;
    }

    const manualImage = action === "update" && canCheckImages ? parseManualImageTag(setImageInput) : undefined;
    if (manualImage === null) {
      showInvalidImageTag = true;
      return;
    }
    const useAllDetected = action === "update" && allDetected;
    const imageUpdates: ImageUpdateSelection[] = action === "update" && canCheckImages && !useAllDetected
      ? selectedDetectedImages.map((check) => ({ imageName: check.imageName, useDetected: true }))
      : [];
    if (manualImage) imageUpdates.push(manualImage);
    const mayWriteRepo = useAllDetected || imageUpdates.length > 0;
    if (mayWriteRepo && !canWriteWorkspace) return;
    if (mayWriteRepo) {
      saving = true;
      workspaceWriteError = "";
    }
    actionBusy = action;
    errorMessage = "";

    try {
      const body: Record<string, unknown> = {
        recreateMode,
        baseRevision,
      };

      if (action === "update") {
        if (updateBackupMode !== "default") {
          body.backupBeforeUpdate = updateBackupMode === "force_on";
        }
        if (useAllDetected) body.useAllDetectedImageUpdates = true;
        if (imageUpdates.length) body.imageUpdates = imageUpdates;
        if (mayWriteRepo) {
          body.baseRevision = headRevision;
          body.commitMessage = buildImageUpdateCommitMessage(
            workspace?.serviceName ?? workspace?.folder ?? "service",
          );
        }
      }

      const response = await queueServiceAction(folder, action, body);
      const payload = (await response.json()) as ServiceActionResult & {
        errorCode?: string;
        error?: string;
        reasonCode?: string;
      };
      if (!active) return;
      if (!response.ok && payload.errorCode === "EDIT_STALE_REVISION") {
        markWorkspaceRevisionStale();
        return;
      }
      if (!response.ok || !(payload.tasks ?? []).length) {
        throw new LocalizedActionError(
          actionErrorMessage(
            payload,
            $messages,
            $messages.services.actions.runFailed.replace(
              "{action}",
              actionLabel,
            ),
          ),
        );
      }

      trackOperation(action, payload.tasks[0], payload.tasks.length);
      if (payload.repoWrite?.commitId) {
        lastImageRepoWrite = payload.repoWrite;
        reconcileCommittedFiles = true;
        ++workspaceRefreshRequest;
        await reconcileWorkspaceRevision().catch(() => {
          if (active) workspaceRefreshFailed = true;
        });
      }
    } catch (actionError) {
      if (!active) return;
      errorMessage =
        actionError instanceof LocalizedActionError
          ? actionError.message
          : $messages.services.actions.runFailed.replace(
              "{action}",
              actionLabel,
            );
    } finally {
      if (active) {
        actionBusy = "";
        if (mayWriteRepo) saving = false;
      }
    }
  }

  function recreateModeLabel(mode: ComposeRecreateMode) {
    switch (mode) {
      case "no_recreate":
        return $messages.services.operations.recreate.noRecreate;
      case "force_recreate":
        return $messages.services.operations.recreate.forceRecreate;
      case "auto":
      default:
        return $messages.services.operations.recreate.auto;
    }
  }

  function backupModeTriggerLabel(mode: "default" | "force_on" | "force_off") {
    switch (mode) {
      case "force_on":
        return $messages.services.operations.backupBeforeUpdate.triggerForceOn;
      case "force_off":
        return $messages.services.operations.backupBeforeUpdate.triggerForceOff;
      case "default":
      default:
        return $messages.services.operations.backupBeforeUpdate.default;
    }
  }

  async function triggerMigrate() {
    if (actionBusy) return;
    if (
      !workspace?.isDeclared ||
      !workspace?.serviceName ||
      !migrateSourceNodes.includes(migrateSourceNode) ||
      !migrateTargetNode.trim()
    ) {
      errorMessage = $messages.services.actions.selectSourceAndTarget;
      return;
    }
    if (!migrateCapability.enabled) {
      errorMessage = migrateReason;
      return;
    }
    actionBusy = "migrate";
    errorMessage = "";

    try {
      const response = await queueMigration(folder, {
            sourceNodeId: migrateSourceNode,
            targetNodeId: migrateTargetNode.trim(),
          });
      const payload = (await response.json()) as TaskActionResult & {
        error?: string;
        reasonCode?: string;
      };
      if (!active) return;
      if (!response.ok || !payload.taskId) {
        throw new LocalizedActionError(
          actionErrorMessage(
            payload,
            $messages,
            $messages.services.actions.migrateFailed,
          ),
        );
      }
      trackOperation("migrate", payload, 1, migrateSourceNode);
    } catch (actionError) {
      if (!active) return;
      errorMessage =
        actionError instanceof LocalizedActionError
          ? actionError.message
          : $messages.services.actions.migrateFailed;
    } finally {
      if (active) actionBusy = "";
    }
  }

  function buildImageUpdateCommitMessage(serviceName: string) {
    return `update images for ${serviceName}`;
  }

  async function renameServiceRoot() {
    if (!canWriteWorkspace || !renameServiceFolder.trim()) {
      return;
    }

    saving = true;
    workspaceWriteError = "";

    try {
      const response = await moveRoot(folder, {
          folder: renameServiceFolder,
          baseRevision: headRevision,
        });
      const result = await workspaceWriteResult<{ write: RepoWriteResult; redirectTo: string }>(response);
      if (active && result) {
        headRevision = result.write.commitId;
        window.location.href = result.redirectTo;
      }
    } catch {
      if (active) workspaceWriteError = $messages.apiError.editRetry;
    } finally {
      if (active) saving = false;
    }
  }

  async function deleteServiceRoot() {
    if (!canWriteWorkspace || !workspace?.folder) {
      return;
    }

    saving = true;
    workspaceWriteError = "";

    try {
      const response = await deleteRoot(folder, {
          baseRevision: headRevision,
        });
      const result = await workspaceWriteResult<{ write: RepoWriteResult; redirectTo: string }>(response);
      if (active && result) {
        headRevision = result.write.commitId;
        window.location.href = result.redirectTo;
      }
    } catch {
      if (active) workspaceWriteError = $messages.apiError.editRetry;
    } finally {
      if (active) saving = false;
    }
  }

  function toggleDirectory(path: string) {
    const next = new Set(collapsedPaths);
    if (next.has(path)) {
      next.delete(path);
    } else {
      next.add(path);
    }
    collapsedPaths = next;
  }

  async function selectService(folder: string) {
    serviceSwitchOpen = false;
    if (!folder || folder === data.folder) {
      return;
    }
    await goto(`/services/${encodeURIComponent(folder)}`);
  }
</script>

{#snippet panelUnavailable()}
  <p class="text-sm text-muted-foreground" role="status">{$messages.error.loadFailed}</p>
{/snippet}

{#snippet editorLoading()}
  {#if codeEditorLoadFailed}
    <Alert variant="destructive">
      <AlertDescription>{$messages.services.files.editorLoadFailed}</AlertDescription>
      <Button type="button" variant="outline" size="sm" onclick={loadCodeEditor}>
        {$messages.common.refresh}
      </Button>
    </Alert>
  {:else}
    <div class="h-full space-y-3 p-4" role="status">
      <span class="sr-only">{$messages.common.loadingWithDots}</span>
      {#each Array(12) as _, index}
        <Skeleton class={index % 3 === 0 ? "h-4 w-4/5" : "h-4 w-3/5"} />
      {/each}
    </div>
  {/if}
{/snippet}

<svelte:head>
  <title
    >{workspace?.displayName ?? $messages.services.title} - {$messages.app
      .name}</title
  >
</svelte:head>

<div
  class="page-shell-workbench flex min-h-[calc(100vh-72px)] flex-col"
  aria-busy={Boolean(actionBusy) || saving}
>
  <div class="page-stack flex min-h-0 flex-1 flex-col">
    <Card>
      <CardHeader class="gap-3 py-4">
        <div class="page-header">
          <div class="page-heading">
            <CardTitle class="page-title" level="1">
              <Popover.Root bind:open={serviceSwitchOpen}>
                <Popover.Trigger class="inline-flex">
                  {#snippet child({ props })}
                    <button
                      type="button"
                      class="flex items-center justify-between gap-2 rounded-md border border-input bg-background px-3 py-2 text-sm shadow-xs transition-colors hover:bg-accent hover:text-accent-foreground"
                      {...props}
                    >
                      <span
                        class="min-w-0 truncate font-semibold text-foreground"
                      >
                        {workspace?.displayName ??
                          $messages.services.selectService}
                      </span>
                      <ChevronsUpDown class="size-4 shrink-0 opacity-50" />
                    </button>
                  {/snippet}
                </Popover.Trigger>
                <Popover.Content
                  class="w-[min(92vw,28rem)] p-0"
                  align="start"
                  sideOffset={8}
                >
                  <Command.Root>
                    <Command.Input
                      placeholder={$messages.services.searchServicePlaceholder}
                    />
                    <Command.List>
                      <Command.Empty
                        >{data.services ? $messages.services.noServicesFound : $messages.error.loadFailed}</Command.Empty
                      >
                      <Command.Group>
                        {#each serviceOptions as service (service.value)}
                          <Command.Item
                            aria-checked={service.value === workspace?.folder}
                            value={`${service.label} ${service.secondary}`}
                            onSelect={() => {
                              void selectService(service.value);
                            }}
                          >
                            <div class="min-w-0">
                              <div class="truncate">{service.label}</div>
                              <div
                                class="truncate text-xs text-muted-foreground"
                              >
                                {service.secondary}
                              </div>
                            </div>
                          </Command.Item>
                        {/each}
                      </Command.Group>
                    </Command.List>
                  </Command.Root>
                </Popover.Content>
              </Popover.Root>
            </CardTitle>
            <p class="page-meta">
              {workspace?.folder ?? $messages.common.na}
            </p>
          </div>
          <Badge
            variant={runtimeStatusTone(workspace?.runtimeStatus ?? "unknown")}
          >
            {workspace && !workspace.isDeclared ? (workspace.hasMeta ? $messages.services.metaDraft : $messages.services.noMeta) : runtimeStatusLabel(workspace?.runtimeStatus ?? "", $messages)}
          </Badge>
        </div>

        <div
          class="flex flex-wrap items-center gap-x-4 gap-y-2 text-xs text-muted-foreground"
        >
          <div class="flex items-center gap-1.5">
            <span>{$messages.nodes.node}</span>
            <span class="font-medium text-foreground"
              >{workspaceNodesLabel || $messages.common.na}</span
            >
          </div>
          <Popover.Root>
            <Popover.Trigger class="inline-flex items-center gap-1.5 hover:text-foreground">
              {$messages.settings.repoSync.revision}
              <span class="font-medium text-foreground">{headRevision ? headRevision.slice(0, 12) : $messages.common.na}</span>
              <ChevronDown class="size-3" />
            </Popover.Trigger>
            <Popover.Content align="start" class="grid gap-2 text-xs">
              <div class="break-all font-mono">{headRevision || $messages.common.na}</div>
              <div>{$messages.services.syncStatus}: {repoSyncStatusLabel(syncStatus, $messages)}</div>
              <div>{$messages.services.lastPull}: {lastSuccessfulPullAt || (headRevision ? $messages.common.never : $messages.common.na)}</div>
            </Popover.Content>
          </Popover.Root>
        </div>

        {#if syncError}
          <Alert variant="destructive">
            <AlertTitle>{$messages.error.syncFailed}</AlertTitle>
          </Alert>
        {/if}

        {#if lastImageRepoWrite}
          <Alert>
            <AlertDescription>
              {$messages.services.imageUpdates.repoCommitted.replace("{revision}", lastImageRepoWrite.commitId)}
              · {repoSyncStatusLabel(lastImageRepoWrite.pushError ? "push_failed" : lastImageRepoWrite.syncStatus, $messages)}
            </AlertDescription>
          </Alert>
        {/if}

        {#if workspaceWriteError}
          <Alert variant="destructive">
            <AlertTitle>{$messages.error.workspaceError}</AlertTitle>
            <AlertDescription>{workspaceWriteError}</AlertDescription>
            {#if workspaceRevisionStale}
              <Button type="button" variant="outline" size="sm" onclick={loadLatestWorkspaceRevision} disabled={saving}>
                {$messages.apiError.loadLatestRevision}
              </Button>
            {/if}
          </Alert>
        {/if}
        {#if workspaceRefreshFailed}
          <Alert>
            <AlertDescription>{reconcileCommittedFiles
              ? $messages.services.files.committedFilesRefreshFailed
              : $messages.services.files.committedRefreshFailed}</AlertDescription>
            <Button type="button" variant="outline" size="sm" onclick={reconcileCommittedFiles ? loadLatestWorkspaceRevision : refreshWorkspaceFiles} disabled={saving}>
              {$messages.common.refresh}
            </Button>
          </Alert>
        {/if}

        {#if summaryUnavailable || !headRevision}
          <Alert variant="destructive">
            <AlertDescription>{summaryUnavailable ? $messages.services.refreshFailed : $messages.error.loadFailed}</AlertDescription>
            <Button type="button" size="sm" variant="outline" onclick={refreshWorkspaceReads} disabled={saving}>
              {$messages.common.refresh}
            </Button>
          </Alert>
        {/if}

        {#if errorMessage}
          <Alert variant="destructive">
            <AlertTitle>{$messages.error.workspaceError}</AlertTitle>
            <AlertDescription>{errorMessage}</AlertDescription>
          </Alert>
        {/if}
      </CardHeader>
    </Card>

    {#if nodeContainers.length > 0 || panelsUnavailable.instances}
      <Card>
        <CardHeader class="gap-3">
          <div class="flex flex-wrap items-start justify-between gap-3">
            <div>
              <CardTitle class="section-title" level="2"
                >{$messages.services.instances.title}</CardTitle
              >
              <div class="text-sm text-muted-foreground">
                {$messages.services.containersByNode}
              </div>
            </div>

            {#if hasMultipleInstanceNodes}
              <Select type="single" bind:value={selectedInstanceNode as any}>
                <SelectTrigger
                  class="w-[240px]"
                  aria-label={$messages.services.instances.title}
                >
                  {#if selectedInstanceNode === "__all__"}
                    <span>{$messages.services.allNodes}</span>
                  {:else}
                    <span>
                      {selectedInstanceNode}
                      {#if selectedInstanceEntry}
                        · {runtimeStatusLabel(
                          selectedInstanceEntry.runtimeStatus,
                          $messages,
                        )}
                      {/if}
                    </span>
                  {/if}
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="__all__"
                    >{$messages.services.allNodes}</SelectItem
                  >
                  {#each nodeContainers ?? [] as instance}
                    <SelectItem value={instance.nodeId}>
                      {instance.nodeId} · {runtimeStatusLabel(
                        instance.runtimeStatus,
                        $messages,
                      )}
                    </SelectItem>
                  {/each}
                </SelectContent>
              </Select>
            {/if}
          </div>
        </CardHeader>
        <CardContent class="space-y-4">
          {#if panelsUnavailable.instances}
            {@render panelUnavailable()}
          {/if}
          {#each visibleNodeContainers as instance (instance.nodeId)}
            {@const version = instance.version}
            <section class="space-y-3">
              {#if hasMultipleInstanceNodes && selectedInstanceNode === "__all__"}
                <div class="relative flex items-center justify-center">
                  <div class="absolute inset-x-0 h-px bg-border/70"></div>
                  <div
                    class="relative flex items-center gap-2 bg-card px-3 text-sm font-medium text-foreground"
                  >
                    <span>{instance.nodeId}</span>
                    <Badge variant={runtimeStatusTone(instance.runtimeStatus)}
                      >{runtimeStatusLabel(
                        instance.runtimeStatus,
                        $messages,
                      )}</Badge
                    >
                  </div>
                  <div class="h-px flex-1 bg-border/70"></div>
                </div>
              {/if}

              <Collapsible>
                <CollapsibleTrigger class="flex flex-wrap items-center gap-2 text-xs text-muted-foreground hover:text-foreground">
                  <Badge variant={version.status === "up_to_date" ? "success" : "warning"}>
                    {serviceVersionLabel(version.status, $messages)}
                  </Badge>
                  {$messages.services.instances.appliedRevision}: {version.appliedRevision.slice(0, 12) || $messages.common.na}
                  <ChevronDown class="size-3" />
                </CollapsibleTrigger>
                <CollapsibleContent class="space-y-1 break-all pt-2 text-xs text-muted-foreground">
                  <p>{$messages.services.instances.appliedRevision}: {version.appliedRevision || $messages.common.na}</p>
                  <p>{$messages.services.instances.desiredFingerprint}: {version.desiredFingerprint || $messages.common.na}</p>
                  <p>{$messages.services.instances.appliedFingerprint}: {version.appliedFingerprint || $messages.common.na}</p>
                  <p>{$messages.services.instances.availableActions}: {([
                    "restart", "backup", "imageCheck", "update", "restore", "migrate",
                    "dnsUpdate", "caddySync", "cloudflareTunnelSync",
                  ] as const).filter((key) => instance.actions[key].enabled)
                    .map((key) => $messages.tasks.types[key]).join(" · ") || $messages.common.na}</p>
                </CollapsibleContent>
              </Collapsible>

              <div
                class="space-y-2 rounded-md border border-border/60 px-3 py-2 text-sm"
              >
                <p class="font-medium">
                  {$messages.services.instances.consistency.title}
                </p>
                <div class="flex flex-wrap gap-3">
                  {#each ["files", "compose"] as stage}
                    {@const outcome =
                      stage === "files"
                        ? instance.consistency.files
                        : instance.consistency.compose}
                    <div>
                      <span
                        >{stage === "files"
                          ? $messages.services.instances.consistency.files
                          : $messages.services.instances.consistency
                              .compose}:</span
                      >
                      <Badge
                        variant={outcome.status === "drifted" ||
                        outcome.status === "error"
                          ? "warning"
                          : "secondary"}
                      >
                        {$messages.services.instances.consistency[
                          outcome.status
                        ]}
                      </Badge>

                    </div>
                  {/each}
                </div>
                {#if instance.consistency.checkedAt}
                  <dl
                    class="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground"
                  >
                    <div>
                      <dt class="inline">
                        {$messages.services.instances.consistency.checkedAt}:
                      </dt>
                      <dd class="inline">
                        <time datetime={instance.consistency.checkedAt}
                          >{instance.consistency.checkedAt}</time
                        >
                      </dd>
                    </div>
                    <div>
                      <dt class="inline">
                        {$messages.tasks.taskDetails.repoRevision}:
                      </dt>
                      <dd class="inline break-all">
                        {instance.consistency.repoRevision}
                      </dd>
                    </div>
                    <div>
                      <dt class="inline">
                        {$messages.tasks.taskDetails.title}:
                      </dt>
                      <dd class="inline">
                        <a
                          class="underline"
                          href="/tasks/{encodeURIComponent(
                            instance.consistency.taskId,
                          )}">{instance.consistency.taskId}</a
                        >
                      </dd>
                    </div>
                  </dl>
                {/if}
              </div>

              {#if instanceLoadState[instance.nodeId] === "loading"}
                <div
                  class="rounded-lg border border-dashed border-border/70 px-3 py-4 text-sm text-muted-foreground"
                >
                  {$messages.common.loadingWithDots}
                </div>
              {:else if instanceLoadState[instance.nodeId] === "error"}
                <div
                  class="rounded-lg border border-dashed border-border/70 px-3 py-4 text-sm text-muted-foreground"
                >
                  <div>
                    {instanceLoadError[instance.nodeId] ||
                      $messages.error.loadFailed}
                  </div>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    class="mt-3"
                    onclick={() =>
                      loadInstanceContainers(instance.nodeId, true)}
                  >
                    <RefreshCcw class="mr-2 size-4" />{$messages.common.refresh}
                  </Button>
                </div>
              {:else if instance.containers.length > 0}
                <div class="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
                  {#each instance.containers as container}
                    <a
                      href="/nodes/{instance.nodeId}/docker/containers/{encodeURIComponent(
                        container.containerId,
                      )}"
                      class="block rounded-md border border-border/60 bg-background px-3 py-2 transition-colors hover:bg-accent/40"
                    >
                      <div class="flex items-center justify-between gap-2">
                        <div class="font-medium">{container.name}</div>
                        <Badge variant={runtimeStatusTone(container.state)}
                          >{runtimeStatusLabel(
                            container.state,
                            $messages,
                          )}</Badge
                        >
                      </div>
                      <div class="mt-1 text-xs text-muted-foreground">
                        {container.image}
                      </div>
                      <div class="mt-1 text-xs text-muted-foreground">
                        {container.composeProject}/{container.composeService}
                      </div>
                    </a>
                  {/each}
                </div>
              {:else}
                <div
                  class="rounded-lg border border-dashed border-border/70 px-3 py-4 text-sm text-muted-foreground"
                >
                  {$messages.services.noContainersOnNode}
                </div>
              {/if}
            </section>
          {/each}
        </CardContent>
      </Card>
    {/if}

    {#if workspace}
    <div
      class="grid min-h-0 flex-1 gap-4 xl:grid-cols-[280px_minmax(0,1fr)] 2xl:grid-cols-[300px_minmax(0,1fr)_360px]"
    >
      <Card class="flex min-h-0 min-w-0 flex-col">
        <CardHeader class="section-header border-b">
          <CardTitle class="section-title" level="2"
            >{$messages.services.files.title}</CardTitle
          >
          <div class="flex flex-wrap items-center gap-2">
            <Popover.Root bind:open={showNewFile}>
              <Popover.Trigger class="inline-flex">
                {#snippet child({ props: triggerProps })}
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    {...triggerProps}
                  >
                    <FilePlus class="mr-2 size-4" />{$messages.common.newFile}
                  </Button>
                {/snippet}
              </Popover.Trigger>
              <Popover.Content class="w-80" sideOffset={8}>
                <div class="space-y-3">
                  <Input
                    bind:value={newFilePath}
                    placeholder={$messages.services.files
                      .newFilePathPlaceholder}
                    aria-label={$messages.common.newFile}
                  />
                  <div class="flex items-center justify-between gap-3">
                    <p class="text-xs text-muted-foreground">
                      {$messages.common.parentsAutoCreated}
                    </p>
                    <Button
                      type="button"
                      size="sm"
                      onclick={createFile}
                      disabled={!canWriteWorkspace}>{$messages.common.create}</Button
                    >
                  </div>
                </div>
              </Popover.Content>
            </Popover.Root>

            <Popover.Root bind:open={showNewFolder}>
              <Popover.Trigger class="inline-flex">
                {#snippet child({ props: triggerProps })}
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    {...triggerProps}
                  >
                    <FolderPlus class="mr-2 size-4" />{$messages.common
                      .newFolder}
                  </Button>
                {/snippet}
              </Popover.Trigger>
              <Popover.Content class="w-80" sideOffset={8}>
                <div class="space-y-3">
                  <Input
                    bind:value={newFolderPath}
                    placeholder={$messages.services.files
                      .newFolderPathPlaceholder}
                    aria-label={$messages.common.newFolder}
                  />
                  <div class="flex items-center justify-between gap-3">
                    <p class="text-xs text-muted-foreground">
                      {$messages.common.trackedWithGitkeep}
                    </p>
                    <Button
                      type="button"
                      size="sm"
                      onclick={createDirectory}
                      disabled={!canWriteWorkspace}>{$messages.common.create}</Button
                    >
                  </div>
                </div>
              </Popover.Content>
            </Popover.Root>

            <Button
              type="button"
              variant="outline"
              size="sm"
              onclick={() => {
                showRename = !showRename;
                renamePath = selectedNodePath;
              }}
              disabled={!selectedNodePath || !canWriteWorkspace}
            >
              <Pencil class="mr-2 size-4" />{$messages.common.rename}
            </Button>
            <Button
              type="button"
              variant="outline"
              size="sm"
              onclick={confirmDeleteNode}
              disabled={!selectedNodePath || !canWriteWorkspace}
            >
              <Trash2 class="mr-2 size-4" />{$messages.common.delete}
            </Button>
          </div>
        </CardHeader>

        {#if showRename}
          <div class="border-b px-4 py-3 text-sm">
            <div class="space-y-3">
              <Input
                bind:value={renamePath}
                placeholder={$messages.services.files.newFilePlaceholder}
                aria-label={$messages.common.rename}
              />
              <div class="flex justify-end">
                <Button
                  type="button"
                  size="sm"
                  onclick={renameNode}
                  disabled={!selectedNodePath || !canWriteWorkspace}
                  >{$messages.common.apply}</Button
                >
              </div>
            </div>
          </div>
        {/if}

        <div class="min-h-0 flex-1 overflow-auto px-2 py-3">
          {#if panelsUnavailable.fileTree}
            {@render panelUnavailable()}
          {/if}
          <ServiceFileTree
            nodes={fileTree}
            {activePath}
            selectedPath={selectedNodePath}
            {collapsedPaths}
            iconTheme={fileTreeIconTheme}
            onOpenFile={openFile}
            onSelectNode={selectNode}
            onToggle={toggleDirectory}
          />
        </div>
      </Card>

      <Card class="flex min-h-0 min-w-0 flex-col">
        <CardHeader class="border-b">
          <div class="section-header">
            <CardTitle class="section-title" level="2"
              >{$messages.services.files.editor}</CardTitle
            >
            <div class="flex items-center gap-2">
              <Button
                type="button"
                variant="outline"
                size="sm"
                class="hidden md:inline-flex"
                onclick={toggleSplitEditor}
              >
                <Columns2 class="mr-2 size-4" />
                {splitEnabled
                  ? $messages.services.files.singleView
                  : $messages.services.files.splitView}
              </Button>
              <Button
                type="button"
                size="sm"
                onclick={saveCurrentTab}
                disabled={!canSave}
              >
                <Save class="mr-2 size-4" />
                {$messages.common.save}
              </Button>
            </div>
          </div>

          <div
            class="flex flex-wrap gap-2"
            role="group"
            aria-label={$messages.services.files.editor}
          >
            {#each openTabs as tab}
              <div
                class="inline-flex items-center gap-2 rounded-md border bg-background px-3 py-1.5 text-sm"
                class:bg-secondary={tab.path === activePath ||
                  (splitEnabled && tab.path === secondaryPath)}
              >
                <button
                  type="button"
                  class="min-h-6 max-w-48 truncate"
                  aria-pressed={tab.path === activePath ||
                    (splitEnabled && tab.path === secondaryPath)}
                  onclick={() => {
                    selectNode(tab.path);
                    activePath = tab.path;
                    focusPane("primary");
                  }}
                >
                  {tab.path}
                  {#if tab.dirty}*{/if}
                </button>
                {#if splitEnabled && tab.path !== activePath}
                  <button
                    type="button"
                    class="inline-flex size-6 items-center justify-center text-xs text-muted-foreground hover:text-foreground"
                    onclick={() => openInSecondary(tab.path)}
                    aria-label={$messages.services.files.openInSplit}
                    title={$messages.services.files.openInSplit}
                  >
                    <Columns2 class="size-3.5" />
                  </button>
                {/if}
                <button
                  type="button"
                  class="inline-flex size-6 items-center justify-center text-xs text-muted-foreground hover:text-foreground"
                  aria-label={$messages.common.close}
                  title={$messages.common.close}
                  onclick={() => closeTab(tab.path)}
                  ><span aria-hidden="true">×</span></button
                >
              </div>
            {/each}
          </div>
        </CardHeader>

        {#if initialFileErrorPath}
          <Alert variant="destructive">
            <AlertDescription>{$messages.services.files.openFileFailed} ({initialFileErrorPath})</AlertDescription>
            <Button type="button" variant="outline" size="sm" onclick={() => void openFile(initialFileErrorPath)}>
              {$messages.common.refresh}
            </Button>
          </Alert>
        {/if}

        {#if focusedTab && focusedTab.latestContent !== undefined}
          <Alert class="rounded-none">
            <AlertTitle>{$messages.apiError.latestRevision}</AlertTitle>
            <AlertDescription>{$messages.apiError.reviewLatestRevision}</AlertDescription>
            {#if focusedTab.latestContent === null}
              <p>{$messages.services.files.missingAtLatestRevision}</p>
            {:else}
              <pre class="max-h-48 overflow-auto whitespace-pre-wrap">{focusedTab.latestContent}</pre>
            {/if}
            <Button type="button" variant="outline" size="sm" onclick={() => acceptLatestWorkspaceBase(focusedPath)}>
              {$messages.apiError.useLatestRevision}
            </Button>
          </Alert>
        {/if}

        {#if activeTab || (splitEnabled && secondaryTab)}
          <div class="grid min-h-0 flex-1" class:md:grid-cols-2={splitEnabled}>
            <div
              class="flex min-h-0 min-w-0 flex-col overflow-hidden"
              class:md:border-r={splitEnabled}
              onfocusin={() => focusPane("primary")}
            >
              <div
                class="flex items-center justify-between border-b px-3 py-2 text-xs text-muted-foreground"
              >
                <span class="truncate">{activeTab?.path ?? ""}</span>
              </div>
              {#if activeTab}
                <div class="min-h-0 flex-1">
                  {#key `primary:${activePath}`}
                    {#if activeTab.unavailableReasonCode}
                      <div
                        class="flex h-full items-center justify-center px-6 py-8"
                      >
                        <div
                          class="max-w-md rounded-xl border border-dashed border-border/70 bg-muted/20 p-6 text-center"
                        >
                          <div
                            class="mx-auto mb-4 inline-flex size-10 items-center justify-center rounded-full bg-background text-muted-foreground"
                          >
                            <Lock class="size-5" />
                          </div>
                          <div class="text-sm font-medium">
                            {$messages.services.files.encryptedUnavailableTitle}
                          </div>
                          <div class="mt-2 text-sm text-muted-foreground">
                            {fileUnavailableReason(activeTab)}
                          </div>
                          <div class="mt-2 text-sm text-muted-foreground">
                            {fileUnavailableDescription(activeTab)}
                          </div>
                        </div>
                      </div>
                    {:else}
                      {#if CodeEditor}
                        <CodeEditor
                          path={activeTab.path}
                          value={activeTab.content}
                          relatedFiles={editorRelatedFiles}
                          readOnly={activeTab.readOnly}
                          onchange={({ value }) =>
                            updateTab(activeTab.path, value)}
                          onsave={() => saveTab(activeTab.path)}
                        />
                      {:else}
                        {@render editorLoading()}
                      {/if}
                    {/if}
                  {/key}
                </div>
              {:else}
                <div
                  class="flex min-h-0 flex-1 items-center justify-center text-sm text-muted-foreground"
                >
                  {$messages.services.files.openFileToEdit}
                </div>
              {/if}
            </div>

            {#if splitEnabled}
              <div
                class="flex min-h-0 min-w-0 flex-col overflow-hidden"
                onfocusin={() => focusPane("secondary")}
              >
                <div
                  class="flex items-center justify-between border-b px-3 py-2 text-xs text-muted-foreground"
                >
                  <span class="truncate">{secondaryTab?.path ?? ""}</span>
                </div>
                {#if secondaryTab}
                  <div class="min-h-0 flex-1">
                    {#key `secondary:${secondaryPath}`}
                      {#if secondaryTab.unavailableReasonCode}
                        <div
                          class="flex h-full items-center justify-center px-6 py-8"
                        >
                          <div
                            class="max-w-md rounded-xl border border-dashed border-border/70 bg-muted/20 p-6 text-center"
                          >
                            <div
                              class="mx-auto mb-4 inline-flex size-10 items-center justify-center rounded-full bg-background text-muted-foreground"
                            >
                              <Lock class="size-5" />
                            </div>
                            <div class="text-sm font-medium">
                              {$messages.services.files
                                .encryptedUnavailableTitle}
                            </div>
                            <div class="mt-2 text-sm text-muted-foreground">
                              {fileUnavailableReason(secondaryTab)}
                            </div>
                            <div class="mt-2 text-sm text-muted-foreground">
                              {fileUnavailableDescription(secondaryTab)}
                            </div>
                          </div>
                        </div>
                      {:else}
                        {#if CodeEditor}
                          <CodeEditor
                            path={secondaryTab.path}
                            value={secondaryTab.content}
                            relatedFiles={editorRelatedFiles}
                            readOnly={secondaryTab.readOnly}
                            onchange={({ value }) =>
                              updateTab(secondaryTab.path, value)}
                            onsave={() => saveTab(secondaryTab.path)}
                          />
                        {:else}
                          {@render editorLoading()}
                        {/if}
                      {/if}
                    {/key}
                  </div>
                {:else}
                  <div
                    class="flex min-h-0 flex-1 items-center justify-center text-sm text-muted-foreground"
                  >
                    {$messages.services.files.openFileToEditSplit}
                  </div>
                {/if}
              </div>
            {/if}
          </div>
        {:else if !initialFileErrorPath && !panelsUnavailable.fileTree}
          <div
            class="flex min-h-0 flex-1 items-center justify-center text-sm text-muted-foreground"
          >
            {$messages.services.files.openFileToEdit}
          </div>
        {/if}
      </Card>

      <section
        class="grid min-h-0 min-w-0 gap-4 xl:col-span-2 xl:grid-cols-[minmax(0,1.1fr)_minmax(0,0.9fr)] 2xl:col-span-1 2xl:grid-cols-1"
      >
        <Card class="xl:col-span-2 2xl:col-span-1">
          <CardHeader class="section-header">
            <div class="flex items-center justify-between gap-2">
              <CardTitle class="section-title" level="2">{$messages.services.operations.title}</CardTitle>
              {#if (workspace?.nodes.length ?? 0) > 1}
                <Badge variant="outline">{$messages.services.allNodes} ({workspace?.nodes.length})</Badge>
              {/if}
              <DropdownMenu>
                <DropdownMenuTrigger class={buttonVariants({ variant: "ghost", size: "icon-sm" })} aria-label={$messages.common.actions}>
                  <Wrench class="size-4" />
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuItem disabled={!canWriteWorkspace} onSelect={() => {
                    showServiceRename = !showServiceRename;
                    renameServiceFolder = folder;
                  }}>
                    <Pencil class="size-4" />{$messages.services.operations.renameFolder}
                  </DropdownMenuItem>
                  <DropdownMenuItem disabled={!canWriteWorkspace} variant="destructive" onSelect={() => (showServiceDeleteDialog = true)}>
                    <Trash2 class="size-4" />{$messages.services.operations.deleteService}
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            </div>
          </CardHeader>
          <CardContent class="space-y-4">
            <div class="grid gap-2">
              <div class="flex">
                <Button
                  type="button"
                  class="rounded-r-none border-r-0 flex-1 shrink min-w-0 justify-center"
                  onclick={() => {
                    if (hasDirtyTabs) deployDialogOpen = true;
                    else void deploy(false);
                  }}
                  disabled={saving || !!actionBusy || !workspace?.isDeclared}
                >
                  <Play class="mr-2 size-4 shrink-0" /><span class="truncate"
                    >{$messages.services.operations.deploy}</span
                  >
                </Button>
                <DropdownMenu>
                  <DropdownMenuTrigger
                    class={cn(
                      buttonVariants(),
                      "rounded-l-none border-l-0 gap-1 px-3 shrink-0",
                    )}
                    aria-label={`${deployRecreateLabel} — ${$messages.services.operations.recreate.label}`}
                    disabled={!!actionBusy || !workspace?.isDeclared}
                  >
                    <span class="max-w-32 truncate text-xs"
                      >{deployRecreateLabel}</span
                    >
                    <ChevronDown class="size-4 shrink-0" />
                  </DropdownMenuTrigger>
                  <DropdownMenuContent>
                    <DropdownMenuLabel
                      >{$messages.services.operations.recreate
                        .label}</DropdownMenuLabel
                    >
                    <DropdownMenuRadioGroup bind:value={deployRecreateMode}>
                      <DropdownMenuRadioItem value="auto">
                        {$messages.services.operations.recreate.auto}
                      </DropdownMenuRadioItem>
                      <DropdownMenuRadioItem value="no_recreate">
                        {$messages.services.operations.recreate.noRecreate}
                      </DropdownMenuRadioItem>
                      <DropdownMenuRadioItem value="force_recreate">
                        {$messages.services.operations.recreate.forceRecreate}
                      </DropdownMenuRadioItem>
                    </DropdownMenuRadioGroup>
                  </DropdownMenuContent>
                </DropdownMenu>
              </div>
              <div class="flex">
                <Button
                  type="button"
                  variant="outline"
                  class="rounded-r-none border-r-0 flex-1 shrink min-w-0 justify-center"
                  onclick={() => triggerAction("update", updateRecreateMode)}
                  disabled={!!actionBusy || !canUpdate || (updateNeedsRevision && !canWriteWorkspace)}
                >
                  <Upload class="mr-2 size-4 shrink-0" /><span class="truncate"
                    >{$messages.services.operations.update}</span
                  >
                </Button>
                <DropdownMenu>
                  <DropdownMenuTrigger
                    class={cn(
                      buttonVariants({ variant: "outline" }),
                      "rounded-l-none border-l-0 gap-1 px-3 shrink-0",
                    )}
                    aria-label={`${updateOptionsLabel} — ${$messages.services.operations.update}`}
                    disabled={!!actionBusy || !canUpdate}
                  >
                    <span class="max-w-40 truncate text-xs"
                      >{updateOptionsLabel}</span
                    >
                    <ChevronDown class="size-4 shrink-0" />
                  </DropdownMenuTrigger>
                  <DropdownMenuContent>
                    <DropdownMenuLabel
                      >{$messages.services.operations.recreate
                        .label}</DropdownMenuLabel
                    >
                    <DropdownMenuRadioGroup bind:value={updateRecreateMode}>
                      <DropdownMenuRadioItem value="auto">
                        {$messages.services.operations.recreate.auto}
                      </DropdownMenuRadioItem>
                      <DropdownMenuRadioItem value="no_recreate">
                        {$messages.services.operations.recreate.noRecreate}
                      </DropdownMenuRadioItem>
                      <DropdownMenuRadioItem value="force_recreate">
                        {$messages.services.operations.recreate.forceRecreate}
                      </DropdownMenuRadioItem>
                    </DropdownMenuRadioGroup>
                    <DropdownMenuSeparator />
                    <DropdownMenuLabel
                      >{$messages.services.operations.backupBeforeUpdate
                        .label}</DropdownMenuLabel
                    >
                    <DropdownMenuRadioGroup bind:value={updateBackupMode}>
                      <DropdownMenuRadioItem value="default">
                        {$messages.services.operations.backupBeforeUpdate
                          .default}
                      </DropdownMenuRadioItem>
                      <DropdownMenuRadioItem value="force_on" disabled={!backupCapability.enabled}>
                        {$messages.services.operations.backupBeforeUpdate
                          .forceOn}
                      </DropdownMenuRadioItem>
                      <DropdownMenuRadioItem value="force_off">
                        {$messages.services.operations.backupBeforeUpdate
                          .forceOff}
                      </DropdownMenuRadioItem>
                    </DropdownMenuRadioGroup>
                  </DropdownMenuContent>
                </DropdownMenu>
              </div>
              {#if workspace?.isDeclared && !canUpdate}
                <p class="text-xs text-muted-foreground">{$messages.services.instances.updateRequirement}</p>
              {/if}
              {#if canCheckImages}
                <div
                  class="rounded-lg border border-border/60 bg-muted/20 p-3 space-y-3"
                >
                  <div class="flex items-center justify-between gap-2">
                    <div class="text-xs font-medium">
                      {$messages.services.imageUpdates.title}
                    </div>
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      class="h-7 px-2 text-xs"
                      onclick={() => triggerAction("image_check")}
                      disabled={!!actionBusy || !workspace?.isDeclared}
                    >
                      <RefreshCcw class="mr-1.5 size-3.5" />{$messages.services
                        .imageUpdates.checkNow}
                    </Button>
                  </div>
                  {#if panelsUnavailable.imageUpdateChecks}
                    {@render panelUnavailable()}
                  {/if}
                  {#if !panelsUnavailable.imageUpdateChecks && imageUpdateChecks.length === 0}
                    <div class="text-xs text-muted-foreground">
                      {$messages.services.imageUpdates.noChecks}
                    </div>
                  {:else if imageUpdateChecks.length}
                    {#if canUpdate && hasDetectedUpdates}
                      <label class="flex items-center gap-2 text-xs cursor-pointer">
                        <input
                          type="checkbox"
                          bind:checked={applyAllDetectedImages}
                          class="size-3.5 accent-foreground"
                        />
                        {$messages.services.imageUpdates.applyAllDetected}
                      </label>
                    {/if}
                    <div class="space-y-1.5 max-h-48 overflow-y-auto">
                      {#each imageUpdateChecks as check (check.imageName)}
                        {@const detected = hasDetectedUpdate(check)}
                        <div class="flex items-center gap-2 text-xs text-muted-foreground py-0.5">
                          {#if canUpdate && detected && check.policyType !== "digest" && !applyAllDetectedImages}
                            <input
                              type="checkbox"
                              bind:checked={imageUpdateSelections[check.imageName]}
                              aria-label={$messages.services.imageUpdates.applyDetected + ": " + check.imageName}
                              class="size-3.5 accent-foreground"
                            />
                          {/if}
                          <span>
                            <span class="font-medium text-foreground">{check.imageName}</span>
                            {check.policyType} {check.currentTag}
                            {#if detected && check.policyType !== "digest"}
                              → {check.candidateTag}
                            {:else}
                              · {detected ? $messages.services.imageUpdates.updateAvailable
                                : check.checkStatus === "error" ? $messages.services.imageUpdates.checkFailed
                                : check.checkStatus === "ok" && !check.updateAvailable && !panelsUnavailable.imageUpdateChecks
                                  ? $messages.services.imageUpdates.noDetectedAvailable
                                  : $messages.common.unknown}
                            {/if}
                          </span>
                        </div>
                      {/each}
                    </div>
                  {/if}
                  {#if canUpdate}
                    <Collapsible>
                      <CollapsibleTrigger class="flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground">
                        {$messages.services.operations.setImageTag}
                        {#if setImageInput.trim()}<span class="truncate">{setImageInput}</span>{/if}
                        <ChevronDown class="size-3" />
                      </CollapsibleTrigger>
                      <CollapsibleContent class="pt-2">
                        <div class="grid gap-1.5">
                          <Input
                            type="text"
                            bind:value={setImageInput}
                            oninput={() => (showInvalidImageTag = false)}
                            aria-invalid={showInvalidImageTag}
                            aria-describedby={showInvalidImageTag ? "manual-image-tag-error" : undefined}
                            aria-label={$messages.services.imageUpdates
                              .imageTagPlaceholder}
                            placeholder={$messages.services.imageUpdates
                              .imageTagPlaceholder}
                            class="h-8 bg-background text-xs"
                          />
                          {#if showInvalidImageTag}
                            <p id="manual-image-tag-error" class="text-xs text-destructive" role="alert">
                              {$messages.services.imageUpdates.invalidImageTag}
                            </p>
                          {/if}
                        </div>
                      </CollapsibleContent>
                    </Collapsible>
                  {/if}
                </div>
              {/if}
              {#if workspace?.actions.restart.enabled}
                <Button
                  type="button"
                  variant="outline"
                  class="w-full"
                  onclick={() => triggerAction("restart")}
                  disabled={!!actionBusy || !workspace?.isDeclared}
                >
                  <RefreshCcw class="mr-2 size-4" />{$messages.services.operations
                    .restart}
                </Button>
              {/if}
              <Button
                type="button"
                variant="outline"
                class="w-full"
                onclick={() => triggerAction("stop")}
                disabled={!!actionBusy || !workspace?.isDeclared}
              >
                <Square class="mr-2 size-4" />{$messages.services.operations
                  .stop}
              </Button>
            </div>

            <Collapsible bind:open={advancedOperationsOpen}>
              <CollapsibleTrigger
                class="group flex w-full items-center gap-3 py-1 text-xs text-muted-foreground hover:text-foreground"
              >
                <div
                  class="h-px flex-1 bg-border/70 transition-colors group-hover:bg-border"
                ></div>
                <span
                  >{advancedOperationsOpen
                    ? $messages.services.collapse
                    : $messages.services.expand}</span
                >
                <div
                  class="h-px flex-1 bg-border/70 transition-colors group-hover:bg-border"
                ></div>
              </CollapsibleTrigger>
              <CollapsibleContent>
                <div class="grid gap-2 pt-3">
                  <DisabledReasonButton
                    reason={backupReason}
                    triggerClass="w-full"
                    type="button"
                    variant="outline"
                    class="w-full"
                    onclick={() => triggerAction("backup")}
                    disabled={!!actionBusy ||
                      !workspace?.isDeclared ||
                      !backupCapability.enabled}
                  >
                    <Wrench class="mr-2 size-4" />{$messages.services.operations
                      .backup}
                  </DisabledReasonButton>
                  <DisabledReasonButton
                    reason={dnsUpdateReason}
                    triggerClass="w-full"
                    type="button"
                    variant="outline"
                    class="w-full"
                    onclick={() => triggerAction("dns_update")}
                    disabled={!!actionBusy ||
                      !workspace?.isDeclared ||
                      !dnsUpdateCapability.enabled}
                  >
                    <Upload class="mr-2 size-4" />{$messages.services.operations
                      .dnsUpdate}
                  </DisabledReasonButton>
                  <DisabledReasonButton
                    reason={caddySyncReason}
                    triggerClass="w-full"
                    type="button"
                    variant="outline"
                    class="w-full"
                    onclick={() => triggerAction("caddy_sync")}
                    disabled={!!actionBusy ||
                      !workspace?.isDeclared ||
                      !(workspace?.nodes?.length ?? 0) ||
                      !caddySyncCapability.enabled}
                  >
                    <Copy class="mr-2 size-4" />{$messages.services.operations
                      .syncCaddy}
                  </DisabledReasonButton>
                  <DisabledReasonButton
                    reason={cloudflareTunnelSyncReason}
                    triggerClass="w-full"
                    type="button"
                    variant="outline"
                    class="w-full"
                    onclick={() => triggerAction("cloudflare_tunnel_sync")}
                    disabled={!!actionBusy ||
                      !workspace?.isDeclared ||
                      !cloudflareTunnelSyncCapability.enabled}
                  >
                    <Upload class="mr-2 size-4" />{$messages.services.operations
                      .syncCloudflareTunnel}
                  </DisabledReasonButton>
                  <div
                    class="space-y-3 rounded-lg border border-border/60 bg-muted/20 p-3"
                  >
                    <div class="text-sm font-medium">
                      {$messages.services.operations.migrate.title}
                    </div>
                    {#if workspace?.actions.migrateConfigOnly}
                      <p class="text-sm text-muted-foreground">{$messages.services.operations.migrate.configOnly}</p>
                    {/if}
                    <Select type="single" bind:value={migrateSourceNode as any}>
                      <SelectTrigger
                        aria-label={$messages.services.operations.migrate
                          .selectSource}
                      >
                        <span
                          >{migrateSourceNode ||
                            $messages.services.operations.migrate
                              .selectSource}</span
                        >
                      </SelectTrigger>
                      <SelectContent>
                        {#each migrateSourceNodes as nodeId}
                          <SelectItem value={nodeId}>{nodeId}</SelectItem>
                        {/each}
                      </SelectContent>
                    </Select>
                    <Input
                      bind:value={migrateTargetNode}
                      placeholder={$messages.services.operations.migrate
                        .targetNodeId}
                      aria-label={$messages.services.operations.migrate
                        .targetNodeId}
                    />
                    <DisabledReasonButton
                      reason={migrateReason}
                      triggerClass="w-full"
                      type="button"
                      variant="outline"
                      class="w-full"
                      onclick={triggerMigrate}
                      disabled={!!actionBusy ||
                        !workspace?.isDeclared ||
                        !migrateSourceNodes.includes(migrateSourceNode) ||
                        !migrateTargetNode.trim() ||
                        !migrateCapability.enabled}
                    >
                      <RefreshCcw class="mr-2 size-4" />{$messages.services
                        .operations.migrate.migrate}
                    </DisabledReasonButton>
                  </div>
                </div>
              </CollapsibleContent>
            </Collapsible>

            {#if showServiceRename}
              <div class="space-y-3 border-t pt-4">
                <Input
                  bind:value={renameServiceFolder}
                  placeholder={$messages.services.files
                    .newServiceFolderPlaceholder}
                  aria-label={$messages.services.operations.renameFolder}
                />
                <div class="flex justify-end">
                  <Button
                    type="button"
                    size="sm"
                    onclick={renameServiceRoot}
                    disabled={saving}>{$messages.common.apply}</Button
                  >
                </div>
              </div>
            {/if}

            {#if workspace && !workspace.hasMeta}
              <div class="empty-state px-3 py-4">
                {$messages.services.addMetaToDeclare}
              </div>
            {:else if workspace && !workspace.isDeclared}
              <div class="empty-state px-3 py-4">
                {$messages.services.fixMetaUntilAccepted}
              </div>
            {/if}
          </CardContent>
        </Card>

        {#if actionable.length}
          <Card>
            <CardHeader>
              <CardTitle class="section-title" level="2">{$messages.tasks.actionable}</CardTitle>
            </CardHeader>
            <CardContent class="space-y-3">
              {#each actionable as task (task.taskId)}
                <TaskCard {task} showService={false} showNode />
              {/each}
            </CardContent>
          </Card>
        {/if}

        <Card>
          <CardHeader class="section-header">
            <div class="section-heading">
              <CardTitle class="section-title" level="2">
                {#if workspace?.serviceName}
                  <a
                    class="hover:text-foreground/80 transition-colors"
                    href={`/tasks?serviceName=${encodeURIComponent(workspace.serviceName)}`}
                  >
                    {$messages.services.recentTasks}
                  </a>
                {:else}
                  {$messages.services.recentTasks}
                {/if}
              </CardTitle>
            </div>
          </CardHeader>
          <CardContent class="space-y-3">
            {#each recentTasks as task}
              <TaskCard {task} showService={false} showNode />
            {/each}
            {#if panelsUnavailable.tasks}
              {@render panelUnavailable()}
            {:else if !recentTasks.length}
              <div class="empty-state px-3 py-6">{$messages.tasks.noTasks}</div>
            {/if}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle class="section-title" level="2">
              {#if workspace?.serviceName}
                <a
                  class="hover:text-foreground/80 transition-colors"
                  href={`/backups?serviceName=${encodeURIComponent(workspace.serviceName)}`}
                >
                  {$messages.services.recentBackups}
                </a>
              {:else}
                {$messages.services.recentBackups}
              {/if}
            </CardTitle>
          </CardHeader>
          <CardContent class="space-y-3">
            {#each backups.slice(0, 6) as backup}
              <BackupCard {backup} />
            {/each}
            {#if panelsUnavailable.backups}
              {@render panelUnavailable()}
            {:else if !backups.length}
              <div class="empty-state px-3 py-6">
                {$messages.backups.noBackups}
              </div>
            {/if}
          </CardContent>
        </Card>
      </section>
    </div>

    {/if}

    <Dialog bind:open={deployDialogOpen}>
      <DialogContent class="sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>{$messages.services.files.unsavedChangesTitle}</DialogTitle>
          <DialogDescription>{$messages.services.operations.unsavedDeploy}</DialogDescription>
        </DialogHeader>
        <DialogFooter class="flex-wrap">
          <Button variant="outline" onclick={() => (deployDialogOpen = false)}>{$messages.common.cancel}</Button>
          <Button variant="outline" disabled={saving || !!actionBusy} onclick={() => deploy(false)}>
            {$messages.services.operations.deployAnyway}
          </Button>
          <Button disabled={!canSaveAll || !!actionBusy} onclick={() => deploy(true)}>
            {$messages.services.operations.saveAllDeploy}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>

    <Dialog bind:open={unsavedChangesDialogOpen}>
      <DialogOverlay />
      <DialogContent class="max-w-sm">
        <DialogHeader>
          <DialogTitle
            >{$messages.services.files.unsavedChangesTitle}</DialogTitle
          >
          <DialogDescription>{unsavedChangesDescription}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button type="button" variant="outline" onclick={cancelPendingExit}
            >{$messages.common.cancel}</Button
          >
          <Button
            type="button"
            variant="destructive"
            onclick={() => void discardPendingExit()}
            >{$messages.services.files.discardChanges}</Button
          >
        </DialogFooter>
      </DialogContent>
    </Dialog>

    <Dialog bind:open={showServiceDeleteDialog}>
      <DialogOverlay />
      <DialogContent class="max-w-sm">
        <DialogHeader>
          <DialogTitle
            >{$messages.services.operations.deleteService}</DialogTitle
          >
          <DialogDescription>
            {$messages.services.files.deleteServiceFolderConfirm.replace(
              "{name}",
              folder,
            )}
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            onclick={() => (showServiceDeleteDialog = false)}
            >{$messages.common.cancel}</Button
          >
          <Button
            type="button"
            variant="destructive"
            onclick={() => {
              showServiceDeleteDialog = false;
              void deleteServiceRoot();
            }}
            disabled={saving || !workspace?.folder}
            >{$messages.common.delete}</Button
          >
        </DialogFooter>
      </DialogContent>
    </Dialog>

    <Dialog bind:open={showDeleteDialog}>
      <DialogOverlay />
      <DialogContent class="max-w-sm">
        <DialogHeader>
          <DialogTitle
            >{(deleteTarget?.isDir
              ? $messages.services.deleteFolderDialogTitle
              : $messages.services.deleteFileDialogTitle).replace("{path}", deleteTarget?.path ?? "")}</DialogTitle
          >
          <DialogDescription>
            {deleteTarget?.isDir
              ? $messages.services.deleteFolderConfirm
              : $messages.services.deleteFileConfirm}
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            onclick={() => (showDeleteDialog = false)}
            >{$messages.common.cancel}</Button
          >
          <Button
            type="button"
            variant="destructive"
            onclick={() => {
              const target = deleteTarget;
              showDeleteDialog = false;
              if (target) void deleteNode(target.path);
            }}
            disabled={!deleteTarget || !canWriteWorkspace}>{$messages.common.delete}</Button
          >
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
</div>
