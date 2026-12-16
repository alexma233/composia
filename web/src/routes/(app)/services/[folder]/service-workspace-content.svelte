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
  import { onDestroy, onMount, tick, untrack } from "svelte";
  import { MediaQuery } from "svelte/reactivity";
  import type { EditorPosition } from "$lib/components/app/code-editor.svelte";
  import {
    ArrowLeft,
    ArrowUpRight,
    Boxes,
    ChevronDown,
    ChevronRight,
    ChevronsUpDown,
    CircleStop,
    ClipboardList,
    CloudDownload,
    Columns2,
    DatabaseBackup,
    FilePlus,
    FileText,
    FolderOpen,
    FolderPlus,
    Lock,
    PanelLeft,
    Play,
    RefreshCcw,
    RotateCw,
    Save,
    Server,
    SlidersHorizontal,
    Wrench,
    X,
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
  import ServiceActivity from "$lib/components/app/service-activity.svelte";
  import CopyButton from "$lib/components/app/copy-button.svelte";
  import {
    Alert,
    AlertDescription,
    AlertTitle,
  } from "$lib/components/ui/alert";
  import { Badge } from "$lib/components/ui/badge";
  import { Button, buttonVariants } from "$lib/components/ui/button";
  import { Separator } from "$lib/components/ui/separator";
  import * as Dialog from "$lib/components/ui/dialog";
  import { Input } from "$lib/components/ui/input";
  import * as Menu from "$lib/components/ui/dropdown-menu";
  import * as Popover from "$lib/components/ui/popover";
  import { Skeleton } from "$lib/components/ui/skeleton";
  import * as Select from "$lib/components/ui/select";
  import { toast } from "svelte-sonner";
  import {
    isTaskRecent,
    repoSyncStatusLabel,
    runtimeStatusLabel,
    formatTimestamp,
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
  const mobile = new MediaQuery("(max-width: 1023px)");
  let compact = $derived(mobile.current);
  let keyboardHeight = $state<number>();
  let workbench: HTMLDivElement;

  onMount(() => {
    const viewport = window.visualViewport;
    if (!viewport) return;
    // Some mobile browsers shrink only the visual viewport for the keyboard.
    const measure = () => {
      const editing =
        workbench?.contains(document.activeElement) &&
        document.activeElement?.matches(".cm-content");
      keyboardHeight =
        compact && editing && viewport.scale === 1 && viewport.height < window.innerHeight - 1
          ? Math.floor(viewport.height)
          : undefined;
    };
    viewport.addEventListener("resize", measure);
    document.addEventListener("focusin", measure);
    return () => {
      viewport.removeEventListener("resize", measure);
      document.removeEventListener("focusin", measure);
    };
  });
  let sidebar = $state(true);
  let services = $derived($messages.services);
  let common = $derived($messages.common);
  let op = $derived(services.operations);
  let selectedNode = $state("");
  let panelTitles = $derived({
    files: services.files.title,
    create: common.newFile,
    mkdir: common.newFolder,
    services: services.selectService,
    instances: services.instances.title,
    node: selectedNode,
    repo: services.versionInfo,
    activity: services.activity,
    deploy: op.deploy,
    restart: op.restart,
    update: op.update,
    stop: op.stop,
    backup: op.backup,
    more: services.moreActions,
    renameService: op.renameFolder,
    deleteService: op.deleteService,
  });
  type Panel = keyof typeof panelTitles;
  let panel = $state<Panel | null>(null);
  let dock = $derived(!compact && (panel === "instances" || panel === "activity"));
  let modal = $derived(panel !== null && !dock);
  let newPath = $state("");
  let creating = $state<"create" | "mkdir" | null>(null);
  let branch = $state("");
  let primaryPane = $state<HTMLDivElement>();
  let secondaryPane = $state<HTMLDivElement>();
  let panelHeading = $state<HTMLHeadingElement | null>(null);
  const editorPositions = new Map<string, EditorPosition>();
  let selectionRequest = 0;
  let openTabs = $state<EditorTab[]>([]);
  let activePath = $state("");
  let secondaryPath = $state("");
  let splitRequested = $state(false);
  let splitEnabled = $derived(splitRequested && !compact);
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
  let deletingPath = $state("");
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
  let unsavedChangesDialogOpen = $state(false);
  let pendingExit = $state<PendingExit | null>(null);
  let allowingNavigation = false;
  let renameServiceFolder = $state("");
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
  let deployRecreateMode = $state<ComposeRecreateMode>("auto");
  let deployTargetChanged = $state(false);
  let updateRecreateMode = $state<ComposeRecreateMode>("auto");
  let updateBackupMode = $state<"default" | "force_on" | "force_off">(
    "default",
  );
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
  let primaryTabs = $derived(
    splitEnabled ? openTabs.filter((tab) => tab.path !== secondaryPath) : openTabs,
  );
  let missingTabs = $derived(
    compact ? openTabs.filter((tab) => {
      const node = findNode(fileTree, tab.path);
      return !node || node.isDir;
    }) : [],
  );
  let editorRelatedFiles = $derived(
    Object.fromEntries(openTabs.map((tab) => [tab.path, tab.content])),
  );
  let canWriteWorkspace = $derived(
    Boolean(
      workspace && headRevision && !saving && !workspaceRevisionStale && !reconcileCommittedFiles,
    ),
  );
  let canDeploy = $derived(canWriteWorkspace && workspace?.isDeclared && !actionBusy);
  let dirtyTabs = $derived(openTabs.filter((tab) => tab.dirty));
  let hasDirtyTabs = $derived(dirtyTabs.length > 0);
  let canSaveAll = $derived(
    canWriteWorkspace &&
      hasDirtyTabs &&
      dirtyTabs.every((tab) => !tab.readOnly && tab.latestContent === undefined),
  );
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
  let instance = $derived(nodeContainers.find((entry) => entry.nodeId === selectedNode));
  let versionStatus = $derived.by(() => {
    if (panelsUnavailable.instances || !workspace?.nodes.length) return "unknown";
    const statuses = workspace.nodes.map((id) =>
      nodeContainers.find((entry) => entry.nodeId === id)?.version.status
    );
    if (statuses.includes("pending_deploy")) return "pending_deploy";
    if (statuses.includes("not_deployed")) return "not_deployed";
    return statuses.every((state) => state === "up_to_date") ? "up_to_date" : "unknown";
  });
  let syncActions = $derived([
    {
      action: "dns_update",
      label: op.dnsUpdate,
      reason: dnsUpdateReason,
      enabled: dnsUpdateCapability.enabled,
    },
    {
      action: "caddy_sync",
      label: op.syncCaddy,
      reason: caddySyncReason,
      enabled: caddySyncCapability.enabled && workspace?.nodes.length,
    },
    {
      action: "cloudflare_tunnel_sync",
      label: op.syncCloudflareTunnel,
      reason: cloudflareTunnelSyncReason,
      enabled: cloudflareTunnelSyncCapability.enabled,
    },
  ] as const);
  let serviceOptions = $derived(
    (data.services ?? []).map((service) => ({
      value: service.folder,
      label: service.displayName,
      secondary: service.folder,
    })),
  );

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
    if (panel === "node" && instance && instanceLoadState[instance.nodeId] === "idle") {
      void loadInstanceContainers(instance.nodeId);
    }
  });

  function cancelSelection() {
    ++selectionRequest;
  }

  async function showTab(path: string, right = false) {
    const request = ++selectionRequest;
    if (panel === "files") panel = null;
    if (right && !compact && path !== activePath) {
      secondaryPath = path;
      splitRequested = true;
    }
    const inRight = splitEnabled && secondaryPath === path;
    if (!inRight) {
      activePath = path;
      if (secondaryPath === path) secondaryPath = "";
    }
    focusedPane = inRight ? "secondary" : "primary";
    await tick();
    if (active && selectionRequest === request && !compact) {
      const pane = inRight ? secondaryPane : primaryPane;
      pane?.querySelector<HTMLElement>(".cm-content")?.focus({ preventScroll: true });
    }
  }

  async function openFile(path: string, right = false) {
    const request = ++selectionRequest;
    try {
      const normalized = normalizeServiceRelativePath(path);
      if (!openTabs.some((tab) => tab.path === normalized)) {
        const base = headRevision;
        const before = await loadRepoHead().catch(() => null);
        const file = await readWorkspaceFile(normalized);
        const after = before && (await loadRepoHead().catch(() => null));
        if (!active || base !== headRevision) return;
        if (!openTabs.some((tab) => tab.path === normalized)) {
          if (
            base &&
            (before?.headRevision !== base || !sameCleanRepoRevision(before, after)) &&
            !reconcileCommittedFiles
          ) {
            markWorkspaceRevisionStale();
          }
          openTabs = [...openTabs, createTab(file)];
        }
      }
      if (initialFileErrorPath === normalized) initialFileErrorPath = "";
      if (request !== selectionRequest) return;
      void showTab(normalized, right);
      errorMessage = "";
    } catch (error) {
      if (active && request === selectionRequest) {
        errorMessage =
          error instanceof LocalizedActionError
            ? error.message
            : $messages.services.files.openFileFailed;
      }
    }
  }

  function removeTab(path: string) {
    editorPositions.delete(path);
    openTabs = openTabs.filter((tab) => tab.path !== path);
    if (secondaryPath === path) {
      secondaryPath = "";
      focusedPane = "primary";
      splitRequested = false;
    }
    if (activePath === path) {
      activePath = openTabs.filter((tab) => tab.path !== secondaryPath).at(-1)?.path ?? "";
      if (!activePath) {
        activePath = secondaryPath;
        secondaryPath = "";
        splitRequested = false;
        focusedPane = "primary";
      }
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
    if (!canDeploy || !workspace) return;
    const { serviceName, nodes } = workspace;
    panel = null;
    const baseRevision = saveAll ? await saveTabs(dirtyTabs) : headRevision;
    if (!active || !baseRevision || (saveAll && hasDirtyTabs)) return;
    await triggerAction("deploy", deployRecreateMode, {
      baseRevision,
      deployTarget: { serviceName, nodes },
    });
  }

  function collapseSplit() {
    if (!activePath || (compact && focusedPane === "secondary" && secondaryPath)) {
      activePath = secondaryPath;
    }
    if (compact || activePath === secondaryPath) secondaryPath = "";
    splitRequested = false;
    focusedPane = "primary";
  }

  function toggleSplitEditor() {
    cancelSelection();
    if (splitRequested) return collapseSplit();
    splitRequested = true;
    if (!secondaryPath) sidebar = true;
  }

  async function createPath(kind: "create" | "mkdir") {
    if (!canWriteWorkspace || !newPath.trim()) return;
    saving = true;
    workspaceWriteError = "";
    try {
      const path = normalizeWorkspaceWritePath(newPath);
      const response =
        kind === "create"
          ? await saveWorkspaceFiles(folder, {
              files: [{ path, content: "" }],
              baseRevision: headRevision,
              createOnly: true,
            })
          : await createWorkspaceDirectory(folder, { path, baseRevision: headRevision });
      const result = await workspaceWriteResult(response);
      if (!active || !result) return;
      applyFsMutation(result.write);
      if (kind === "create") {
        if (!openTabs.some((tab) => tab.path === path)) {
          openTabs = [...openTabs, createTab({ path, content: "", size: 0 })];
        }
        void showTab(path);
      }
      creating = null;
      if (panel === kind) panel = null;
      newPath = "";
      toast.success(
        (kind === "create" ? services.fileCreated : services.folderCreated).replace("{path}", path),
      );
    } catch (error) {
      if (active)
        workspaceWriteError =
          error instanceof RangeError
            ? $messages.apiError.editInvalid
            : $messages.apiError.editRetry;
    } finally {
      if (active) saving = false;
    }
  }

  async function renameNode(source: string, renamePath: string) {
    if (!canWriteWorkspace || !source || !renamePath.trim()) return false;

    saving = true;
    workspaceWriteError = "";

    try {
      const destination = normalizeWorkspaceWritePath(renamePath);
      const response = await moveWorkspacePath(folder, {
        sourcePath: source,
        destinationPath: destination,
        baseRevision: headRevision,
      });
      const result = await workspaceWriteResult(response);
      if (!active || !result) return false;
      applyFsMutation(result.write);
      openTabs = openTabs.map((tab) => {
        if (tab.path === source || tab.path.startsWith(`${source}/`)) {
          const nextPath = destination + tab.path.slice(source.length);
          const position = editorPositions.get(tab.path);
          if (position) {
            editorPositions.delete(tab.path);
            editorPositions.set(nextPath, position);
          }
          return { ...tab, path: nextPath };
        }
        return tab;
      });
      if (activePath === source || activePath.startsWith(`${source}/`)) {
        activePath = destination + activePath.slice(source.length);
      }
      if (secondaryPath === source || secondaryPath.startsWith(`${source}/`)) {
        secondaryPath = destination + secondaryPath.slice(source.length);
      }
      toast.success($messages.services.pathRenamed.replace("{path}", destination));
      return true;
    } catch (error) {
      if (active)
        workspaceWriteError =
          error instanceof RangeError
            ? $messages.apiError.editInvalid
            : $messages.apiError.editRetry;
      return false;
    } finally {
      if (active) saving = false;
    }
  }

  function isDeleting(path: string) {
    return path === deletingPath || path.startsWith(deletingPath + "/");
  }

  async function deleteNode(deletedPath: string) {
    if (!canWriteWorkspace) return false;

    deletingPath = deletedPath;
    saving = true;
    workspaceWriteError = "";

    try {
      const response = await deleteWorkspacePath(folder, {
        path: deletedPath,
        baseRevision: headRevision,
      });
      const result = await workspaceWriteResult(response);
      if (!active || !result) return false;
      applyFsMutation(result.write);
      for (const tab of openTabs) {
        if (isDeleting(tab.path)) removeTab(tab.path);
      }
      toast.success($messages.services.pathDeleted.replace("{path}", deletedPath));
      return true;
    } catch (error) {
      if (active)
        workspaceWriteError =
          error instanceof RangeError
            ? $messages.apiError.editInvalid
            : $messages.apiError.editRetry;
      return false;
    } finally {
      if (active) {
        deletingPath = "";
        saving = false;
      }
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
    branch = head.branch;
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
      if (!tab.dirty) {
        if (latest && latest.content !== tab.content) editorPositions.delete(tab.path);
        return latest ? createTab(latest) : tab;
      }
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
    if (action !== "image_check" && (!panel || panel === action || panel === "more")) openPanel("activity");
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
    deployment?: { baseRevision: string; deployTarget: { serviceName: string; nodes: string[] } },
  ) {
    if (!workspace?.isDeclared || actionBusy) return;
    if (action === "update" && !canUpdate) return;
    if (action === "image_check" && !canCheckImages) return;
    if (action === "restart" && !workspace.actions.restart.enabled) return;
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
        ...deployment,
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
        changedDeployTarget?: ServiceWorkspaceSummaryData["workspace"];
      };
      if (!active) return;
      if (payload.changedDeployTarget) {
        workspace = payload.changedDeployTarget;
        if (!panel || panel === "deploy") {
          openPanel("deploy");
          deployTargetChanged = true;
        } else {
          toast.info(op.deployTargetChanged);
        }
        return;
      }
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

  function openPanel(next: Panel) {
    cancelSelection();
    errorMessage = "";
    if (next === "create" || next === "mkdir") newPath = "";
    if (next === "renameService") renameServiceFolder = folder;
    if (next === "deploy") deployTargetChanged = false;
    // Keep focus off the first copy tooltip when replacing an open dialog.
    if (modal) panelHeading?.focus({ preventScroll: true });
    panel = next;
  }

  async function selectService(folder: string) {
    panel = null;
    if (!folder || folder === data.folder) {
      return;
    }
    await goto(`/services/${encodeURIComponent(folder)}`);
  }

  function closePanel() {
    if (panel === "files") cancelSelection();
    panel = null;
  }

  function panelKey(event: KeyboardEvent) {
    if (
      event.key === "Escape" &&
      dock &&
      !event.defaultPrevented &&
      !document.querySelector('[role="menu"], [data-slot="popover-content"]')
    )
      closePanel();
  }

  const fileNames = $derived(dirtyTabs.map((tab) => tab.path));
  const activityTasks = $derived([
    ...actionable,
    ...recentTasks.filter((task) => !actionable.some((item) => item.taskId === task.taskId)),
  ]);

  async function showFiles() {
    if (compact) {
      openPanel("files");
    } else {
      sidebar = true;
      await tick();
      document
        .querySelector<HTMLInputElement>(".page-shell-workbench [data-slot=input-group-control]")
        ?.focus();
    }
  }

  $effect(() => {
    if (!compact && panel === "files") closePanel();
    if (compact && creating) creating = null;
    if (compact && splitRequested) collapseSplit();
  });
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
  <title>{workspace?.displayName ?? $messages.services.title} - {$messages.app.name}</title>
</svelte:head>

<svelte:window onkeydown={panelKey} />

{#snippet notices()}
  {#if syncError}
    <Alert variant="destructive">
      <AlertTitle>{$messages.error.syncFailed}</AlertTitle>
    </Alert>
  {/if}

  {#if lastImageRepoWrite}
    <Alert>
      <AlertDescription>
        {$messages.services.imageUpdates.repoCommitted.replace(
          "{revision}",
          lastImageRepoWrite.commitId,
        )}
        · {repoSyncStatusLabel(
          lastImageRepoWrite.pushError ? "push_failed" : lastImageRepoWrite.syncStatus,
          $messages,
        )}
      </AlertDescription>
    </Alert>
  {/if}

  {#if workspaceWriteError}
    <Alert variant="destructive">
      <AlertTitle>{$messages.error.workspaceError}</AlertTitle>
      <AlertDescription>{workspaceWriteError}</AlertDescription>
      {#if workspaceRevisionStale}
        <Button
          type="button"
          variant="outline"
          size="sm"
          onclick={loadLatestWorkspaceRevision}
          disabled={saving}
        >
          {$messages.apiError.loadLatestRevision}
        </Button>
      {/if}
    </Alert>
  {/if}
  {#if workspaceRefreshFailed}
    <Alert>
      <AlertDescription>
        {reconcileCommittedFiles
          ? $messages.services.files.committedFilesRefreshFailed
          : $messages.services.files.committedRefreshFailed}
      </AlertDescription>
      <Button
        type="button"
        variant="outline"
        size="sm"
        onclick={reconcileCommittedFiles ? loadLatestWorkspaceRevision : refreshWorkspaceFiles}
        disabled={saving}
      >
        {$messages.common.refresh}
      </Button>
    </Alert>
  {/if}

  {#if summaryUnavailable || !headRevision}
    <Alert variant="destructive">
      <AlertDescription>
        {summaryUnavailable ? $messages.services.refreshFailed : $messages.error.loadFailed}
      </AlertDescription>
      <Button
        type="button"
        size="sm"
        variant="outline"
        onclick={refreshWorkspaceReads}
        disabled={saving}
      >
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
{/snippet}

{#snippet pair(label: string, value: string)}
  <div class="flex min-h-8 items-center justify-between gap-4 text-sm">
    <span class="min-w-0 text-muted-foreground">{label}</span>
    <span class="min-w-0 break-all text-right">{value}</span>
  </div>
{/snippet}

{#snippet recreate(value: ComposeRecreateMode, set: (v: ComposeRecreateMode) => void)}
  <div class="flex min-h-12 items-center justify-between gap-2">
    <span class="min-w-0 text-muted-foreground">{op.recreate.label}</span>
    <Select.Root
      type="single"
      {value}
      onValueChange={(value) => {
        if (value === "auto" || value === "force_recreate" || value === "no_recreate") set(value);
      }}
    >
      <Select.Trigger
        aria-label={op.recreate.label}
        class="w-40 min-w-0 max-w-[62%] max-lg:min-h-10"
      >
        <span class="truncate">{recreateModeLabel(value)}</span>
      </Select.Trigger>
      <Select.Content>
        <Select.Item value="auto">{op.recreate.auto}</Select.Item>
        <Select.Item value="no_recreate">{op.recreate.noRecreate}</Select.Item>
        <Select.Item value="force_recreate">{op.recreate.forceRecreate}</Select.Item>
      </Select.Content>
    </Select.Root>
  </div>
{/snippet}

{#snippet idLine(label: string, value: string)}
  <div class="flex min-w-0 items-center gap-2 py-1 [&_button]:size-10">
    <div class="grid min-w-0 flex-1 gap-1">
      <span class="text-xs text-muted-foreground">{label}</span>
      <code class="select-all break-all font-mono text-[11px]">{value || common.na}</code>
    </div>
    {#if value}<CopyButton text={value} />{/if}
  </div>
{/snippet}

{#snippet createForm(kind: "create" | "mkdir")}
  <form
    class="grid gap-3"
    onsubmit={(e) => {
      e.preventDefault();
      void createPath(kind);
    }}
  >
    <Input
      aria-label={panelTitles[kind]}
      class="max-lg:h-11"
      disabled={saving}
      bind:value={newPath}
      placeholder={kind === "create"
        ? services.files.newFilePathPlaceholder
        : services.files.newFolderPathPlaceholder}
    />
    <div class="flex items-center justify-between gap-3">
      <span class="text-xs text-muted-foreground">
        {kind === "create" ? common.parentsAutoCreated : common.trackedWithGitkeep}
      </span>
      <Button
        type="submit"
        class="max-lg:min-h-11"
        disabled={!canWriteWorkspace || !newPath.trim()}
      >
        {common.create}
      </Button>
    </div>
  </form>
{/snippet}

{#snippet add(kind: "create" | "mkdir")}
  {#if compact}
    <Button
      variant="ghost"
      size="icon"
      class="size-11"
      aria-label={panelTitles[kind]}
      disabled={!canWriteWorkspace}
      onclick={() => openPanel(kind)}
    >
      {#if kind === "create"}<FilePlus />{:else}<FolderPlus />{/if}
    </Button>
  {:else}
    <Popover.Root
      open={creating === kind}
      onOpenChange={(open) => {
        if (open) newPath = "";
        creating = open ? kind : null;
        cancelSelection();
      }}
    >
      <Popover.Trigger
        class={buttonVariants({ variant: "ghost", size: "icon" })}
        disabled={!canWriteWorkspace}
        aria-label={panelTitles[kind]}
      >
        {#if kind === "create"}<FilePlus />{:else}<FolderPlus />{/if}
      </Popover.Trigger>
      <Popover.Content align="end" class="w-72 p-3" sideOffset={6} collisionPadding={12}>
        <div class="text-sm font-medium">{panelTitles[kind]}</div>
        {@render notices()}
        {@render createForm(kind)}
      </Popover.Content>
    </Popover.Root>
  {/if}
{/snippet}

{#snippet filesPanel()}
  {#if panelsUnavailable.fileTree}{@render panelUnavailable()}{/if}
  {#if missingTabs.length}
    <div class="max-h-36 overflow-auto px-2 pt-2">
      {#each missingTabs as tab (tab.path)}
        <Button variant="ghost" class="h-11 w-full justify-start" onclick={() => showTab(tab.path)}>
          <FileText /><span class="truncate">{tab.path}</span>{tab.dirty ? " *" : ""}
        </Button>
      {/each}
    </div>
  {/if}
  <ServiceFileTree
    nodes={fileTree}
    {activePath}
    secondaryPath={splitEnabled ? secondaryPath : ""}
    {focusedPath}
    iconTheme={fileTreeIconTheme}
    {compact}
    {saving}
    writable={canWriteWorkspace}
    dirtyPaths={fileNames}
    onOpenFile={openFile}
    onInteraction={cancelSelection}
    onRename={renameNode}
    onDelete={deleteNode}
  />
{/snippet}

{#snippet nodesList()}
  {#if panelsUnavailable.instances}{@render panelUnavailable()}{/if}
  <div class="divide-y">
    {#each nodeContainers as node (node.nodeId)}
      <Button
        variant="ghost"
        class="h-auto min-h-12 w-full justify-start gap-2 rounded-none px-0 font-normal"
        onclick={() => {
          selectedNode = node.nodeId;
          openPanel("node");
        }}
      >
        <Server class="text-muted-foreground" />
        <span class="truncate font-medium">{node.nodeId}</span>
        {#if node.version.status !== "up_to_date"}
          <Badge variant="warning">{serviceVersionLabel(node.version.status, $messages)}</Badge>
        {/if}
        {#if panel === "repo"}
          <code class="ms-auto text-xs text-muted-foreground">
            {node.version.appliedRevision.slice(0, 8) || common.na}
          </code>
        {:else}
          <span class="ms-auto shrink-0 text-muted-foreground">
            {runtimeStatusLabel(node.runtimeStatus, $messages)}
          </span>
        {/if}
        <ChevronRight class="shrink-0 text-muted-foreground" />
      </Button>
    {:else}
      {#if !panelsUnavailable.instances}<p class="py-4 text-muted-foreground">
          {services.instances.notDeployed}
        </p>{/if}
    {/each}
  </div>
{/snippet}

{#snippet syncDetails()}
  {@render pair(services.syncStatus, repoSyncStatusLabel(syncStatus, $messages))}
  {@render pair(
    services.lastPull,
    lastSuccessfulPullAt
      ? formatTimestamp(lastSuccessfulPullAt)
      : headRevision
        ? common.never
        : common.na,
  )}
{/snippet}

{#snippet nodeDetail(node: ServiceInstanceDetail)}
  <div class="flex flex-wrap items-center gap-2 pb-3">
    <span>{runtimeStatusLabel(node.runtimeStatus, $messages)}</span>
    <Badge variant={node.version.status === "up_to_date" ? "secondary" : "warning"}>
      {serviceVersionLabel(node.version.status, $messages)}
    </Badge>
  </div>
  <Separator />
  <div class="grid min-w-0 gap-2 lg:grid-cols-2 lg:gap-8">
    <div class="min-w-0">
      {#if instanceLoadState[node.nodeId] === "error"}
        <p class="pt-2 text-muted-foreground">
          {instanceLoadError[node.nodeId] || common.unavailable}
        </p>
        <Button
          variant="outline"
          size="sm"
          onclick={() => loadInstanceContainers(node.nodeId, true)}
        >
          <RefreshCcw />{common.refresh}
        </Button>
      {:else if instanceLoadState[node.nodeId] !== "loaded"}
        <p role="status" class="py-2">{common.loadingWithDots}</p>
      {:else}
        {#each node.containers as container}
          <Button
            variant="ghost"
            class="h-11 w-full justify-between px-0"
            href={"/nodes/" +
              encodeURIComponent(node.nodeId) +
              "/docker/containers/" +
              encodeURIComponent(container.containerId)}
          >
            <span class="min-w-0 truncate text-left">
              {container.name}
              <span class="block truncate text-xs font-normal text-muted-foreground">
                {container.composeProject}/{container.composeService} · {container.image}
              </span>
            </span>
            <span class="text-xs">
              {runtimeStatusLabel(container.state, $messages)}
            </span><ArrowUpRight class="text-muted-foreground" />
          </Button>
        {:else}
          <p class="py-2 text-muted-foreground">{services.noContainersOnNode}</p>
        {/each}
      {/if}
      {@render idLine(services.instances.appliedRevision, node.version.appliedRevision)}
      {@render idLine($messages.tasks.taskDetails.repoRevision, headRevision)}
      {@render idLine(services.instances.appliedFingerprint, node.version.appliedFingerprint)}
      {@render idLine(services.instances.desiredFingerprint, node.version.desiredFingerprint)}
    </div>
    <div class="min-w-0 pt-2">
      <p class="pb-2 font-medium">{services.instances.consistency.title}</p>
      {#each ["files", "compose"] as stage}
        {@const result = stage === "files" ? node.consistency.files : node.consistency.compose}
        <div class="flex min-h-8 items-center justify-between gap-2">
          <span class="text-muted-foreground">
            {stage === "files"
              ? services.instances.consistency.files
              : services.instances.consistency.compose}
          </span>
          <Badge
            variant={result.status === "drifted" || result.status === "error"
              ? "warning"
              : "secondary"}
          >
            {services.instances.consistency[result.status]}
          </Badge>
        </div>
      {/each}
      {#if node.consistency.checkedAt}
        {@render pair(
          services.instances.consistency.checkedAt,
          formatTimestamp(node.consistency.checkedAt),
        )}
        {@render idLine($messages.tasks.taskDetails.repoRevision, node.consistency.repoRevision)}
        {#if node.consistency.taskId}
          <a
            class="block break-all underline"
            href={"/tasks/" + encodeURIComponent(node.consistency.taskId)}
          >
            {$messages.tasks.taskDetails.title}: {node.consistency.taskId}
          </a>
        {/if}
      {/if}
      <Separator class="my-2" />
      {@render syncDetails()}
      {@render pair(
        services.instances.availableActions,
        (
          [
            "restart",
            "backup",
            "imageCheck",
            "update",
            "restore",
            "migrate",
            "dnsUpdate",
            "caddySync",
            "cloudflareTunnelSync",
          ] as const
        )
          .filter((key) => node.actions[key].enabled)
          .map((key) => $messages.tasks.types[key])
          .join(" · ") || common.na,
      )}
    </div>
  </div>
{/snippet}

{#snippet controls()}
  {#each (["instances", "activity"] as const) as name}
    <Button
      variant={panel === name ? "secondary" : "ghost"}
      aria-expanded={panel === name}
      class={compact
        ? "h-auto min-h-13 min-w-0 flex-1 flex-col gap-1 whitespace-normal px-1 text-xs text-muted-foreground"
        : "gap-2"}
      onclick={() => (panel === name ? closePanel() : openPanel(name))}
    >
      {#if name === "instances"}<Boxes class="size-4 max-lg:size-5" />{:else}<ClipboardList
          class="size-4 max-lg:size-5"
        />{/if}
      {panelTitles[name]}
      {#if name === "activity" && actionable.length && !compact}<Badge
          class="px-1.5"
          variant="secondary"
        >
          {actionable.length}
        </Badge>{/if}
    </Button>
  {/each}
  <Menu.Root>
    <Menu.Trigger
      class={buttonVariants({
        variant: compact ? "ghost" : "default",
        class: compact
          ? "min-h-13 min-w-0 flex-1 flex-col gap-1 px-1 text-xs text-primary"
          : "gap-2",
      })}
    >
      <Wrench class="size-4 max-lg:size-5" />{op.title}{#if !compact}<ChevronDown
          class="size-3.5"
        />{/if}
    </Menu.Trigger>
    <Menu.Content
      side={compact ? "top" : "bottom"}
      align="end"
      collisionPadding={10}
      class="w-60 max-w-[94vw]"
      sideOffset={8}
    >
      <Menu.Item
        class="min-h-9 max-lg:min-h-11"
        disabled={saving || !!actionBusy || !workspace?.isDeclared}
        onSelect={() => openPanel("deploy")}
      >
        <Play />{op.deploy}
      </Menu.Item>
      {#if workspace?.isDeclared}
        <Menu.Item
          class="min-h-9 max-lg:min-h-11"
          disabled={!!actionBusy}
          onSelect={() => openPanel("update")}
        >
          <CloudDownload />{op.update}
        </Menu.Item>
      {/if}
      {#if workspace?.actions.restart.enabled}
        <Menu.Item
          class="min-h-9 max-lg:min-h-11"
          disabled={!!actionBusy || !workspace.isDeclared}
          onSelect={() => openPanel("restart")}
        >
          <RotateCw />{op.restart}
        </Menu.Item>
      {/if}
      <Menu.Item
        class="min-h-9 max-lg:min-h-11"
        disabled={!!actionBusy || !workspace?.isDeclared}
        onSelect={() => openPanel("backup")}
      >
        <DatabaseBackup />{op.backup}
      </Menu.Item>
      <Menu.Item class="min-h-9 max-lg:min-h-11" onSelect={() => openPanel("more")}>
        <SlidersHorizontal />{services.moreActions}
      </Menu.Item>
      <Menu.Separator />
      <Menu.Item
        variant="destructive"
        class="min-h-9 max-lg:min-h-11"
        disabled={!!actionBusy || !workspace?.isDeclared}
        onSelect={() => openPanel("stop")}
      >
        <CircleStop />{op.stop}
      </Menu.Item>
    </Menu.Content>
  </Menu.Root>
{/snippet}

{#snippet targets()}
  {@render pair(services.service, workspace?.serviceName || workspace?.displayName || folder)}
  {@render pair(services.targets, workspaceNodesLabel || common.na)}
{/snippet}

{#snippet updateForm()}
  {@render targets()}
  {#if canCheckImages}
    <Separator class="my-3" />
    <div class="grid min-w-0 gap-2">
      <div class="flex items-center justify-between gap-2">
        <span class="font-medium">{services.imageUpdates.title}</span>
        <Button
          variant="outline"
          size="sm"
          class="max-lg:min-h-10"
          onclick={() => triggerAction("image_check")}
          disabled={!!actionBusy || !workspace?.isDeclared}
        >
          <RefreshCcw />{services.imageUpdates.checkNow}
        </Button>
      </div>
      {#if panelsUnavailable.imageUpdateChecks}
        {@render panelUnavailable()}
      {/if}
      {#if !panelsUnavailable.imageUpdateChecks && imageUpdateChecks.length === 0}
        <div class="text-xs text-muted-foreground">
          {services.imageUpdates.noChecks}
        </div>
      {:else if imageUpdateChecks.length}
        {#if canUpdate && hasDetectedUpdates}
          <label class="flex items-center gap-2 text-xs cursor-pointer">
            <input
              type="checkbox"
              bind:checked={applyAllDetectedImages}
              class="size-3.5 accent-foreground"
            />
            {services.imageUpdates.applyAllDetected}
          </label>
        {/if}
        <div class="space-y-1.5 break-all">
          {#each imageUpdateChecks as check (check.imageName)}
            {@const detected = hasDetectedUpdate(check)}
            <div class="flex items-center gap-2 text-xs text-muted-foreground py-0.5">
              {#if canUpdate && detected && check.policyType !== "digest" && !applyAllDetectedImages}
                <input
                  type="checkbox"
                  bind:checked={imageUpdateSelections[check.imageName]}
                  aria-label={services.imageUpdates.applyDetected + ": " + check.imageName}
                  class="size-3.5 accent-foreground"
                />
              {/if}
              <span>
                <span class="font-medium text-foreground">{check.imageName}</span>
                {check.policyType}
                {check.currentTag}
                {#if detected && check.policyType !== "digest"}
                  → {check.candidateTag}
                {:else}
                  · {detected
                    ? services.imageUpdates.updateAvailable
                    : check.checkStatus === "error"
                      ? services.imageUpdates.checkFailed
                      : check.checkStatus === "ok" &&
                          !check.updateAvailable &&
                          !panelsUnavailable.imageUpdateChecks
                        ? services.imageUpdates.noDetectedAvailable
                        : $messages.common.unknown}
                {/if}
              </span>
            </div>
          {/each}
        </div>
      {/if}
      {#if canUpdate}
        <label class="mt-1 grid gap-1.5 text-muted-foreground">
          {op.setImageTag}
          <Input
            type="text"
            bind:value={setImageInput}
            oninput={() => (showInvalidImageTag = false)}
            aria-invalid={showInvalidImageTag}
            aria-describedby={showInvalidImageTag ? "manual-image-tag-error" : undefined}
            aria-label={$messages.services.imageUpdates.imageTagPlaceholder}
            placeholder={$messages.services.imageUpdates.imageTagPlaceholder}
            class="max-lg:h-11"
          />
        </label>
        {#if showInvalidImageTag}
          <p id="manual-image-tag-error" class="text-xs text-destructive" role="alert">
            {$messages.services.imageUpdates.invalidImageTag}
          </p>
        {/if}
      {/if}
    </div>
  {/if}
  <Separator class="my-3" />
  {@render recreate(updateRecreateMode, (v) => (updateRecreateMode = v))}
  <div class="flex min-h-12 items-center justify-between gap-2">
    <span class="text-muted-foreground">{op.backupBeforeUpdate.label}</span>
    <Select.Root
      type="single"
      value={updateBackupMode}
      onValueChange={(v) => {
        if (v === "default" || v === "force_on" || v === "force_off") updateBackupMode = v;
      }}
    >
      <Select.Trigger
        aria-label={op.backupBeforeUpdate.label}
        class="w-40 min-w-0 max-w-[62%] max-lg:min-h-10"
      >
        <span class="truncate">
          {updateBackupMode === "default"
            ? op.backupBeforeUpdate.default
            : updateBackupMode === "force_on"
              ? op.backupBeforeUpdate.forceOn
              : op.backupBeforeUpdate.forceOff}
        </span>
      </Select.Trigger>
      <Select.Content>
        <Select.Item value="default">{op.backupBeforeUpdate.default}</Select.Item>
        <Select.Item value="force_on" disabled={!backupCapability.enabled}>
          {op.backupBeforeUpdate.forceOn}
        </Select.Item>
        <Select.Item value="force_off">{op.backupBeforeUpdate.forceOff}</Select.Item>
      </Select.Content>
    </Select.Root>
  </div>
  {#if !canUpdate}<p class="mt-2 text-xs text-muted-foreground">
      {services.instances.updateRequirement}
    </p>{/if}
  <div class="mt-3 flex flex-wrap justify-end gap-2">
    {@render cancel()}
    <Button
      class="max-lg:min-h-11"
      disabled={!!actionBusy || !canUpdate || (updateNeedsRevision && !canWriteWorkspace)}
      onclick={() => triggerAction("update", updateRecreateMode)}
    >
      {op.update}
    </Button>
  </div>
{/snippet}

{#snippet moreActions()}
  <div class="grid min-w-0 gap-5 lg:grid-cols-2 lg:gap-8">
    <div class="grid min-w-0 content-start gap-3">
      <p class="font-medium">{op.migrate.title}</p>
      {#if workspace?.actions.migrateConfigOnly}<p class="text-xs text-muted-foreground">
          {op.migrate.configOnly}
        </p>{/if}
      <label class="grid gap-1.5">
        <span class="text-muted-foreground">{$messages.backups.sourceNode}</span>
        <Select.Root type="single" bind:value={migrateSourceNode}>
          <Select.Trigger aria-label={op.migrate.selectSource} class="w-full max-lg:min-h-10">
            <span class="truncate">{migrateSourceNode || op.migrate.selectSource}</span>
          </Select.Trigger>
          <Select.Content>
            {#each migrateSourceNodes as nodeId}<Select.Item value={nodeId}>
                {nodeId}
              </Select.Item>{/each}
          </Select.Content>
        </Select.Root>
      </label>
      <label class="grid gap-1.5">
        <span class="text-muted-foreground">{op.migrate.targetNodeId}</span>
        <Input
          class="max-lg:h-11"
          bind:value={migrateTargetNode}
          placeholder={op.migrate.targetNodeId}
        />
      </label>
      <DisabledReasonButton
        reason={migrateReason}
        onclick={triggerMigrate}
        class="justify-self-end max-lg:min-h-10"
        disabled={!!actionBusy ||
          !workspace?.isDeclared ||
          !migrateSourceNodes.includes(migrateSourceNode) ||
          !migrateTargetNode.trim() ||
          !migrateCapability.enabled}
      >
        {op.migrate.migrate}
      </DisabledReasonButton>
    </div>
    <div class="min-w-0 space-y-2 border-t pt-4 lg:border-t-0 lg:pt-0">
      <p class="font-medium">{op.title}</p>
      {@render pair(services.targets, workspaceNodesLabel || common.na)}
      {#each syncActions as item}
        <DisabledReasonButton
          variant="outline"
          reason={item.reason}
          class="h-auto min-h-10 w-full justify-start whitespace-normal text-start"
          onclick={() => triggerAction(item.action)}
          disabled={!!actionBusy || !workspace?.isDeclared || !item.enabled}
        >
          <RefreshCcw />{item.label}
        </DisabledReasonButton>
      {/each}
    </div>
  </div>
  <Separator class="my-4" />
  <div class="flex flex-wrap items-center justify-between gap-2">
    <span class="break-all font-medium">{folder}</span>
    <div class="flex flex-wrap gap-2">
      <Button
        variant="outline"
        size="sm"
        disabled={!canWriteWorkspace || hasDirtyTabs}
        class="max-lg:min-h-10"
        onclick={() => openPanel("renameService")}
      >
        {op.renameFolder}
      </Button>
      <Button
        variant="ghost"
        class="text-destructive max-lg:min-h-10"
        disabled={!canWriteWorkspace || hasDirtyTabs}
        size="sm"
        onclick={() => openPanel("deleteService")}
      >
        {op.deleteService}
      </Button>
    </div>
  </div>
  {#if hasDirtyTabs}<p class="mt-2 text-muted-foreground">
      {services.files.unsavedChangesTitle}
    </p>{/if}
{/snippet}

{#snippet cancel()}
  <Button
    class="max-lg:min-h-11"
    variant="outline"
    disabled={saving || !!actionBusy}
    onclick={closePanel}
  >
    {common.cancel}
  </Button>
{/snippet}

{#snippet details(screen: Panel)}
  {#if screen === "instances"}
    {@render nodesList()}
  {:else if screen === "activity"}
    <ServiceActivity
      serviceName={workspace?.serviceName ?? ""}
      tasks={activityTasks}
      backups={backups.slice(0, 6)}
      tasksUnavailable={panelsUnavailable.tasks}
      backupsUnavailable={panelsUnavailable.backups}
    />
  {:else if screen === "services"}
    {#await import("$lib/components/ui/command")}
      <Skeleton class="h-16" />
    {:then Command}
      <Command.Root>
        <Command.Input placeholder={$messages.services.searchServicePlaceholder} />
        <Command.List>
          <Command.Empty>
            {data.services ? $messages.services.noServicesFound : $messages.error.loadFailed}
          </Command.Empty>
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
                  {#if service.secondary !== service.label}
                    <div class="truncate text-xs text-muted-foreground">{service.secondary}</div>
                  {/if}
                </div>
              </Command.Item>
            {/each}
          </Command.Group>
        </Command.List>
      </Command.Root>
    {:catch}
      {@render panelUnavailable()}
    {/await}
  {:else if screen === "create" || screen === "mkdir"}
    {@render createForm(screen)}
  {:else if screen === "node"}
    {#if instance}
      {@render nodeDetail(instance)}
    {:else}
      {@render panelUnavailable()}
    {/if}
  {:else if screen === "repo"}
    {@render idLine($messages.tasks.taskDetails.repoRevision, headRevision)}
    {@render pair($messages.settings.repoSync.branch, branch || common.na)}
    {@render syncDetails()}
    <Separator class="mt-3" />
    <div class="pt-3 text-xs font-medium text-muted-foreground">
      {services.instances.appliedRevision}
    </div>
    {@render nodesList()}
  {:else if screen === "more"}
    {@render moreActions()}
  {:else if screen === "update"}
    {@render updateForm()}
  {:else if screen === "renameService" || screen === "deleteService"}
    {#if screen === "renameService"}
      <Input
        bind:value={renameServiceFolder}
        aria-label={op.renameFolder}
        placeholder={services.files.newServiceFolderPlaceholder}
      />
    {:else}
      <p class="break-all">{services.files.deleteServiceFolderConfirm.replace("{name}", folder)}</p>
    {/if}
    <div class="mt-4 flex justify-end gap-2">
      {@render cancel()}
      {#if screen === "renameService"}
        <Button
          onclick={renameServiceRoot}
          disabled={!canWriteWorkspace || hasDirtyTabs || !renameServiceFolder.trim()}
        >
          {common.apply}
        </Button>
      {:else}
        <Button
          variant="destructive"
          onclick={deleteServiceRoot}
          disabled={!canWriteWorkspace || hasDirtyTabs}
        >
          {common.delete}
        </Button>
      {/if}
    </div>
  {:else if screen === "deploy"}
    {#if deployTargetChanged}
      <Alert>
        <AlertDescription>{op.deployTargetChanged}</AlertDescription>
      </Alert>
    {/if}
    {@render targets()}
    <div class="flex min-h-10 items-center justify-between gap-2 [&_button]:size-9">
      <span class="text-muted-foreground">{$messages.tasks.taskDetails.repoRevision}</span>
      <code class="ms-auto text-xs">{headRevision.slice(0, 8) || common.na}</code>
      {#if headRevision}<CopyButton text={headRevision} />{/if}
    </div>
    <Separator class="my-2" />
    {@render recreate(deployRecreateMode, (v) => (deployRecreateMode = v))}
    {#if hasDirtyTabs}
      <Alert class="mt-2">
        <AlertTitle>{services.files.unsavedChangesTitle}</AlertTitle>
        <AlertDescription>
          {op.unsavedDeploy}<code class="mt-1 block break-all text-foreground">
            {fileNames.join(", ")}
          </code>
        </AlertDescription>
      </Alert>
    {/if}
    <div class="mt-3 flex flex-col-reverse gap-2 lg:flex-row lg:flex-wrap lg:justify-end">
      {@render cancel()}
      <Button
        variant={hasDirtyTabs ? "outline" : "default"}
        class="max-lg:min-h-11"
        onclick={() => deploy(false)}
        disabled={!canDeploy}
      >
        {hasDirtyTabs ? op.deployAnyway : op.deploy}
      </Button>
      {#if hasDirtyTabs}
        <Button
          class="max-lg:min-h-11"
          disabled={!canSaveAll || !canDeploy}
          onclick={() => deploy(true)}
        >
          {op.saveAllDeploy}
        </Button>
      {/if}
    </div>
  {:else if screen === "restart" || screen === "stop" || screen === "backup"}
    {@render targets()}
    {#if screen === "restart" || screen === "stop"}
      <p class="mt-2 text-sm text-muted-foreground">
        {screen === "stop" ? services.stopNote : services.restartNote}
      </p>
    {:else if backupReason}
      <p class="mt-2 text-sm text-muted-foreground">{backupReason}</p>
    {/if}
    <div class="mt-4 flex flex-wrap justify-end gap-2">
      {@render cancel()}
      <Button
        class="max-lg:min-h-11"
        variant={screen === "stop" ? "destructive" : "default"}
        disabled={!!actionBusy ||
          !workspace?.isDeclared ||
          (screen === "restart" && !workspace.actions.restart.enabled) ||
          (screen === "backup" && !backupCapability.enabled)}
        onclick={() => triggerAction(screen)}
      >
        {panelTitles[screen]}
      </Button>
    </div>
  {/if}
{/snippet}

{#snippet editorPane(file: EditorTab | null, right: boolean)}
  <div
    class="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden"
    onfocusin={() => {
      cancelSelection();
      focusedPane = right ? "secondary" : "primary";
    }}
  >
    <div
      class="flex h-12 shrink-0 items-center gap-2 border-b px-2 max-lg:h-14"
      class:bg-muted={splitEnabled &&
        (right ? focusedPane === "secondary" : focusedPane === "primary")}
    >
      {#if compact}
        <Button variant="ghost" class="h-11 min-w-0 shrink gap-2 px-1" onclick={showFiles}>
          <FolderOpen />
          <span class="truncate">{file?.path ?? services.files.title}</span>
          {#if file?.dirty}*{/if}
          <ChevronDown />
        </Button>
        {#if file}
          <Button
            size="icon"
            variant="ghost"
            aria-label={common.close + " " + file.path}
            onclick={() => closeTab(file.path)}
          >
            <X />
          </Button>
        {/if}
      {:else}
        <div
          class="flex min-w-0 gap-1 overflow-x-auto"
          role="group"
          aria-label={services.files.editor}
        >
          {#each right ? (file ? [file] : []) : primaryTabs as tab (tab.path)}
            <div
              class="flex shrink-0 items-center gap-0.5 rounded-lg"
              class:bg-background={splitEnabled && file === tab}
              class:bg-muted={!splitEnabled && file === tab}
            >
              <Button
                size="sm"
                variant="ghost"
                title={tab.path}
                class="max-w-48 gap-1.5 px-2"
                aria-pressed={file?.path === tab.path}
                onclick={() => showTab(tab.path)}
              >
                <FileText class="text-muted-foreground" /><span class="truncate">
                  {tab.path}
                </span>{#if tab.dirty}*{/if}
              </Button>
              {#if splitEnabled && !right && tab.path !== activePath}
                <Button
                  variant="ghost"
                  size="icon-xs"
                  title={services.files.openInSplit}
                  aria-label={services.files.openInSplit}
                  onclick={() => showTab(tab.path, true)}
                >
                  <Columns2 />
                </Button>
              {/if}
              <Button
                variant="ghost"
                size="icon-xs"
                title={common.close}
                aria-label={common.close + " " + tab.path}
                onclick={() => closeTab(tab.path)}
              >
                <X />
              </Button>
            </div>
          {/each}
        </div>
      {/if}
      <div class="grow"></div>
      {#if file}
        <Button
          size="sm"
          variant={file.dirty ? "default" : "outline"}
          class="max-lg:h-10"
          disabled={!canWriteWorkspace ||
            !file.dirty ||
            file.readOnly ||
            file.latestContent !== undefined}
          onclick={() => saveTab(file.path)}
        >
          <Save /><span class="max-[380px]:sr-only">{common.save}</span>
        </Button>
      {/if}
    </div>
    {#if file?.latestContent !== undefined}
      <Alert class="max-h-[50%] overflow-auto rounded-none">
        <AlertTitle>{$messages.apiError.latestRevision}</AlertTitle>
        <AlertDescription>{$messages.apiError.reviewLatestRevision}</AlertDescription>
        {#if file.latestContent === null}<p>{services.files.missingAtLatestRevision}</p>
        {:else}<pre
            class="max-h-48 overflow-auto whitespace-pre-wrap">{file.latestContent}</pre>{/if}
        <Button variant="outline" size="sm" onclick={() => acceptLatestWorkspaceBase(file.path)}>
          {$messages.apiError.useLatestRevision}
        </Button>
      </Alert>
    {/if}
    {#if file?.unavailableReasonCode}
      <div class="min-h-0 overflow-auto p-6 text-center">
        <Lock class="mx-auto mb-4 size-5" />
        <p class="font-medium">{services.files.encryptedUnavailableTitle}</p>
        <p class="mt-2 text-muted-foreground">{fileUnavailableReason(file)}</p>
        <p class="mt-2 text-muted-foreground">{fileUnavailableDescription(file)}</p>
      </div>
    {:else if file}
      <div
        class="min-h-0 flex-1 max-lg:[&_.cm-editor]:text-base! [&_.cm-scroller]:overscroll-contain [&_.cm-editor]:rounded-none [&_[role=region]]:rounded-none"
      >
        {#key file.path}
          {#if CodeEditor}
            <CodeEditor
              path={file.path}
              value={file.content}
              relatedFiles={editorRelatedFiles}
              readOnly={file.readOnly || isDeleting(file.path)}
              {editorPositions}
              onchange={({ value }) => updateTab(file.path, value)}
              onsave={() => saveTab(file.path)}
            />
          {:else}
            {@render editorLoading()}
          {/if}
        {/key}
      </div>
    {:else if !initialFileErrorPath && !panelsUnavailable.fileTree}
      <Button
        variant="ghost"
        class="m-auto min-h-12 max-w-full whitespace-normal text-muted-foreground"
        onclick={showFiles}
      >
        <FolderOpen />{right ? services.files.openFileToEditSplit : services.files.openFileToEdit}
      </Button>
    {/if}
  </div>
{/snippet}

<div
  bind:this={workbench}
  class="page-shell-workbench flex min-h-0 flex-col bg-background text-sm"
  style:height={keyboardHeight ? keyboardHeight + "px" : undefined}
  data-keyboard={keyboardHeight ? true : undefined}
  aria-busy={!!actionBusy || saving}
>
  <div
    class="flex min-h-13 shrink-0 flex-wrap items-center gap-x-1 border-b px-3 lg:min-h-14 lg:flex-nowrap xl:gap-x-2 xl:px-5"
    class:hidden={!!keyboardHeight}
  >
    <h1 class="min-w-0 max-w-full truncate">
      <Button
        variant="ghost"
        class="max-w-full gap-1 px-1 text-base font-semibold max-lg:min-h-11"
        onclick={() => openPanel("services")}
      >
        <span class="truncate">{workspace?.displayName || folder}</span><ChevronsUpDown
          class="text-muted-foreground"
        />
      </Button>
    </h1>
    {#if workspace}
      <span class="shrink-0 text-muted-foreground max-[380px]:text-xs">
        {workspace.isDeclared
          ? runtimeStatusLabel(workspace.runtimeStatus, $messages)
          : workspace.hasMeta
            ? services.metaDraft
            : services.noMeta}
      </span>
      <Button
        variant="ghost"
        class="px-1 max-lg:h-11"
        onclick={() => openPanel("repo")}
        title={services.versionInfo}
      >
        <Badge variant={versionStatus === "pending_deploy" ? "warning" : "secondary"} class="max-[380px]:px-1">
          {versionStatus === "unknown"
            ? services.versionInfo
            : serviceVersionLabel(versionStatus, $messages)}<ChevronDown />
        </Badge>
      </Button>
      {#if !compact}
        {@const splitLabel = splitEnabled ? services.files.singleView : services.files.splitView}
        <div class="ms-auto flex shrink-0 items-center gap-1 xl:gap-2">
          <Button variant="ghost" title={splitLabel} onclick={toggleSplitEditor}>
            <Columns2 /><span class="max-xl:sr-only">{splitLabel}</span>
          </Button>
          <Separator orientation="vertical" class="mx-1 data-[orientation=vertical]:h-5" />
          {@render controls()}
        </div>
      {/if}
    {/if}
  </div>
  <div class="max-h-[35%] shrink-0 space-y-1 overflow-auto empty:hidden">
    {#if !modal && !creating}{@render notices()}{/if}
    {#if initialFileErrorPath}
      <Alert variant="destructive">
        <AlertDescription>
          {services.files.openFileFailed} ({initialFileErrorPath})
        </AlertDescription>
        <Button variant="outline" size="sm" onclick={() => openFile(initialFileErrorPath)}>
          {common.refresh}
        </Button>
      </Alert>
    {/if}
    {#if workspace && !workspace.isDeclared}
      <p class="border-b px-4 py-1 text-xs text-muted-foreground">
        {workspace.hasMeta ? services.fixMetaUntilAccepted : services.addMetaToDeclare}
      </p>
    {/if}
  </div>
  {#if workspace}
    <div class="flex min-h-0 flex-1">
      {#if !compact}
        <aside
          class={"flex shrink-0 flex-col overflow-hidden border-e " + (sidebar ? "w-68" : "w-12")}
        >
          <div class="flex h-12 shrink-0 items-center justify-between gap-2 border-b px-2">
            <Button
              variant="ghost"
              size="icon"
              aria-label={services.files.title}
              aria-expanded={sidebar}
              onclick={() => (sidebar = !sidebar)}
            >
              <PanelLeft />
            </Button>
            {#if sidebar}
              <span class="grow font-medium">{services.files.title}</span>
              <div class="flex gap-0.5">{@render add("create")}{@render add("mkdir")}</div>
            {/if}
          </div>
          {#if sidebar}{@render filesPanel()}{/if}
        </aside>
      {/if}
      <div class="flex min-h-0 min-w-0 flex-1 flex-col">
        <div
          class={"grid min-h-0 flex-1 grid-rows-[minmax(0,1fr)] divide-x " +
            (splitEnabled ? "grid-cols-2" : "grid-cols-1")}
        >
          <div bind:this={primaryPane} class="flex min-h-0 min-w-0 flex-col">
            {@render editorPane(activeTab, false)}
          </div>
          {#if splitEnabled}
            <div bind:this={secondaryPane} class="flex min-h-0 min-w-0 flex-col">
              {@render editorPane(secondaryTab, true)}
            </div>
          {/if}
        </div>
        {#if dock && panel}
          <section class="flex max-h-[62%] shrink-0 flex-col border-t bg-card">
            <div class="flex min-h-11 items-center justify-between gap-3 border-b px-4">
              <h2 class="font-medium">{panelTitles[panel]}</h2>
              <Button variant="ghost" size="icon-sm" aria-label={common.close} onclick={closePanel}>
                <X />
              </Button>
            </div>
            <div class="overflow-auto overscroll-contain px-5 pb-1">{@render details(panel)}</div>
          </section>
        {/if}
      </div>
    </div>
    {#if compact && !keyboardHeight}
      <div
        class="flex shrink-0 items-center border-t px-2 pt-1 pb-[max(4px,env(safe-area-inset-bottom))]"
      >
        {@render controls()}
      </div>
    {/if}
  {/if}
</div>

<Dialog.Root
  open={modal}
  onOpenChange={(open) => {
    if (!open) closePanel();
  }}
>
  {#if panel && modal}
    <Dialog.Content
      class={"flex max-h-[88dvh] flex-col gap-0 overflow-hidden p-0 max-lg:[&>button]:size-10 " +
        (panel === "files" ? "min-h-[min(24rem,75dvh)] " : "") +
        (panel === "more" || panel === "node" ? "lg:max-w-3xl" : "lg:max-w-lg")}
      onOpenAutoFocus={(e) => {
        if (compact || panel === "repo" || panel === "node" || panel === "deploy") {
          e.preventDefault();
          panelHeading?.focus({ preventScroll: true });
        }
      }}
    >
      <Dialog.Header class="min-h-14 shrink-0 justify-center border-b px-4 pe-14">
        <Dialog.Title
          bind:ref={panelHeading}
          tabindex={-1}
          class="flex min-w-0 items-center gap-2 text-left outline-none"
        >
          {#if compact && (panel === "create" || panel === "mkdir")}
            <Button
              variant="ghost"
              size="icon"
              aria-label={common.back}
              onclick={() => openPanel("files")}
            >
              <ArrowLeft />
            </Button>
          {/if}
          <span class="truncate">{panelTitles[panel]}</span>
          {#if panel === "files"}
            <span class="grow"></span>
            {@render add("create")}{@render add("mkdir")}
          {/if}
        </Dialog.Title>
        <Dialog.Description class="sr-only">{folder}</Dialog.Description>
      </Dialog.Header>
      {#if panel === "files"}
        <div class="max-h-40 overflow-auto">{@render notices()}</div>
        {@render filesPanel()}
      {:else}
        <div class="min-h-0 space-y-2 overflow-auto overscroll-contain px-4 py-3">
          {@render notices()}
          {@render details(panel)}
        </div>
      {/if}
    </Dialog.Content>
  {/if}
</Dialog.Root>

<Dialog.Root bind:open={unsavedChangesDialogOpen}>
  <Dialog.Content>
    <Dialog.Header>
      <Dialog.Title>{services.files.unsavedChangesTitle}</Dialog.Title>
      <Dialog.Description>{unsavedChangesDescription}</Dialog.Description>
    </Dialog.Header>
    <Dialog.Footer>
      <Button variant="outline" onclick={cancelPendingExit}>{common.cancel}</Button>
      <Button variant="destructive" onclick={discardPendingExit}>
        {services.files.discardChanges}
      </Button>
    </Dialog.Footer>
  </Dialog.Content>
</Dialog.Root>
