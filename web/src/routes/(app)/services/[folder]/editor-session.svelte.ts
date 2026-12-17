import type { EditorPosition } from "$lib/components/app/code-editor.svelte";
import type { WorkspaceFile } from "$lib/service-workspace";

export type EditorTab = WorkspaceFile & {
  savedContent: string;
  dirty: boolean;
  latestContent?: string | null;
};

function createTab(file: WorkspaceFile): EditorTab {
  return { ...file, savedContent: file.content, dirty: false };
}

export function createEditorSession() {
  const state = $state<{
    openTabs: EditorTab[];
    activePath: string;
    secondaryPath: string;
    splitRequested: boolean;
    focusedPane: "primary" | "secondary";
  }>({
    openTabs: [],
    activePath: "",
    secondaryPath: "",
    splitRequested: false,
    focusedPane: "primary",
  });
  const positions = new Map<string, EditorPosition>();

  function open(file: WorkspaceFile) {
    if (!state.openTabs.some((tab) => tab.path === file.path)) {
      state.openTabs.push(createTab(file));
    }
  }

  function remove(path: string) {
    positions.delete(path);
    state.openTabs = state.openTabs.filter((tab) => tab.path !== path);
    if (state.secondaryPath === path) {
      state.secondaryPath = "";
      state.focusedPane = "primary";
      state.splitRequested = false;
    }
    if (state.activePath === path) {
      state.activePath =
        state.openTabs.filter((tab) => tab.path !== state.secondaryPath).at(-1)
          ?.path ?? "";
      if (!state.activePath) {
        state.activePath = state.secondaryPath;
        state.secondaryPath = "";
        state.splitRequested = false;
        state.focusedPane = "primary";
      }
    }
  }

  function rename(source: string, destination: string) {
    const moved = (path: string) =>
      path === source || path.startsWith(`${source}/`)
        ? destination + path.slice(source.length)
        : path;
    for (const tab of state.openTabs) {
      const next = moved(tab.path);
      if (next === tab.path) continue;
      const position = positions.get(tab.path);
      if (position) {
        positions.delete(tab.path);
        positions.set(next, position);
      }
      tab.path = next;
    }
    state.activePath = moved(state.activePath);
    state.secondaryPath = moved(state.secondaryPath);
  }

  function update(path: string, content: string) {
    const tab = state.openTabs.find((tab) => tab.path === path);
    if (tab) {
      tab.content = content;
      tab.dirty = content !== tab.savedContent;
    }
  }

  function saved(files: Pick<WorkspaceFile, "path" | "content">[]) {
    const submitted = new Map(
      files.map(({ path, content }) => [path, content]),
    );
    for (const tab of state.openTabs) {
      const content = submitted.get(tab.path);
      if (content === undefined) continue;
      tab.savedContent = content;
      tab.dirty = tab.content !== content;
      tab.size = content.length;
    }
  }

  function reconcile(files: Map<string, WorkspaceFile | null | undefined>) {
    // Files can be edited or opened while the revision is being read.
    for (const { path, dirty } of state.openTabs) {
      const file = files.get(path);
      if (
        !files.has(path) ||
        (dirty &&
          file !== null &&
          (!file || file.readOnly || file.unavailableReasonCode))
      ) {
        throw new Error("Cannot reconcile the current drafts.");
      }
    }
    for (const tab of state.openTabs) {
      if (!tab.dirty && files.get(tab.path) === null) remove(tab.path);
    }
    state.openTabs = state.openTabs.map((tab) => {
      const latest = files.get(tab.path);
      if (!tab.dirty) {
        if (latest && latest.content !== tab.content)
          positions.delete(tab.path);
        return latest ? createTab(latest) : tab;
      }
      if (latest?.content === tab.content) return createTab(latest);
      return {
        ...tab,
        latestContent:
          latest?.content !== tab.savedContent
            ? (latest?.content ?? null)
            : undefined,
      };
    });
  }

  function acceptLatest(path: string) {
    const tab = state.openTabs.find((tab) => tab.path === path);
    if (!tab || tab.latestContent === undefined) return;
    tab.savedContent = tab.latestContent ?? "";
    tab.dirty = tab.content !== tab.latestContent;
    tab.latestContent = undefined;
  }

  return {
    state,
    positions,
    open,
    remove,
    rename,
    update,
    saved,
    reconcile,
    acceptLatest,
  };
}
