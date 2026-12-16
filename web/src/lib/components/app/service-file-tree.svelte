<script lang="ts">
  import { tick } from "svelte";
  import { SvelteSet } from "svelte/reactivity";
  import {
    Check,
    ChevronDown,
    ChevronRight,
    Columns2,
    Ellipsis,
    FileText,
    Folder,
    Lock,
    Pencil,
    Search,
    Trash2,
    X,
  } from "@lucide/svelte";
  import { Button, buttonVariants } from "$lib/components/ui/button";
  import * as Menu from "$lib/components/ui/dropdown-menu";
  import * as Group from "$lib/components/ui/input-group";
  import { Input } from "$lib/components/ui/input";
  import {
    isEncryptedFilePath,
    type ServiceFileNode,
  } from "$lib/service-workspace";
  import { getMessages } from "$lib/i18n";

  interface Props {
    nodes: ServiceFileNode[];
    activePath: string;
    secondaryPath: string;
    focusedPath: string;
    iconTheme: "light" | "dark";
    compact: boolean;
    writable: boolean;
    saving: boolean;
    dirtyPaths: string[];
    onOpenFile: (path: string, right?: boolean) => void;
    onInteraction: () => void;
    onRename: (path: string, destination: string) => Promise<boolean>;
    onDelete: (path: string) => Promise<boolean>;
  }
  let {
    nodes,
    activePath,
    secondaryPath,
    focusedPath,
    iconTheme,
    compact,
    writable,
    saving,
    dirtyPaths,
    onOpenFile,
    onInteraction,
    onRename,
    onDelete,
  }: Props = $props();
  const messages = getMessages();
  let c = $derived($messages.common),
    s = $derived($messages.services);
  let query = $state("");
  let filter = $derived(query.trim().toLowerCase());
  const collapsed = new SvelteSet<string>();
  const collapsedMatches = new SvelteSet<string>();
  const hidden = $derived(filter ? collapsedMatches : collapsed);
  let action = $state<"rename" | "delete" | null>(null);
  let target = $state("");
  let destination = $state("");
  let field = $state<HTMLInputElement | null>(null);
  let confirmation = $state<HTMLDivElement>();

  function matches(n: ServiceFileNode): boolean {
    return n.path.toLowerCase().includes(filter) || n.children.some(matches);
  }

  function toggle(path: string) {
    onInteraction();
    if (hidden.has(path)) hidden.delete(path);
    else hidden.add(path);
  }

  async function start(kind: "rename" | "delete", path: string) {
    target = destination = path;
    action = kind;
    await tick();
    if (kind === "rename") field?.select();
    else confirmation?.focus();
  }

  async function apply() {
    const path = target;
    const committed =
      action === "rename"
        ? await onRename(path, destination)
        : await onDelete(path);
    if (committed && target === path) action = null;
  }

  function materialIconUrl(iconName: string) {
    return `/material-icons/${encodeURIComponent(iconName)}.svg`;
  }

  function nodeIconName(node: ServiceFileNode, expanded = false) {
    if (iconTheme === "light") {
      return expanded
        ? (node.expandedLightIconName ??
            node.lightIconName ??
            node.expandedIconName ??
            node.iconName ??
            null)
        : (node.lightIconName ?? node.iconName ?? null);
    }

    return expanded
      ? (node.expandedIconName ?? node.iconName ?? null)
      : (node.iconName ?? null);
  }
</script>

{#snippet rows(items: ServiceFileNode[], depth = 0)}
  {#each items.filter(matches) as node (node.path)}
    {@const expanded = node.isDir && !hidden.has(node.path)}
    {@const icon = nodeIconName(node, expanded)}
    {@const isRight = secondaryPath === node.path}
    <div
      class="flex items-center rounded-md hover:bg-muted"
      class:bg-muted={focusedPath === node.path}
    >
      <Button
        variant="ghost"
        class="h-11 min-w-0 flex-1 justify-start gap-1.5 pe-1 font-normal aria-expanded:bg-transparent lg:h-9"
        style={`padding-left: ${depth * 12 + (node.isDir ? 4 : 24)}px`}
        title={node.path}
        aria-expanded={node.isDir ? expanded : undefined}
        aria-current={focusedPath === node.path ? "true" : undefined}
        onclick={() => (node.isDir ? toggle(node.path) : onOpenFile(node.path))}
      >
        {#if node.isDir}
          {#if expanded}<ChevronDown
              class="size-3.5 text-muted-foreground"
            />{:else}<ChevronRight
              class="size-3.5 text-muted-foreground"
            />{/if}
        {/if}
        {#if icon}
          <img
            class="size-4 shrink-0"
            src={materialIconUrl(icon)}
            alt=""
            decoding="async"
          />
        {:else if node.isDir}<Folder />{:else}<FileText />{/if}
        <span class="truncate">{node.name}</span>
        {#if !node.isDir && dirtyPaths.includes(node.path)}
          <span aria-hidden="true">*</span>
          <span class="sr-only">{s.files.unsavedChangesTitle}</span>
        {/if}
        {#if !node.isDir && isEncryptedFilePath(node.path)}
          <Lock class="size-3" /><span class="sr-only">
            {s.files.encryptedFile}
          </span>
        {/if}
        {#if isRight}<Columns2 class="ms-auto size-3.5 text-primary" />{/if}
      </Button>

      <Menu.Root
        onOpenChange={(open) => {
          if (open) {
            onInteraction();
            action = null;
          }
        }}
      >
        <Menu.Trigger
          class={buttonVariants({
            variant: "ghost",
            size: "icon-sm",
            class: "text-muted-foreground max-lg:size-11",
          })}
          aria-label={s.fileActions.replace("{path}", node.path)}
          disabled={saving}
        >
          <Ellipsis />
        </Menu.Trigger>
        <Menu.Content
          align="end"
          collisionPadding={10}
          class="w-52"
          onCloseAutoFocus={(e) => {
            if (action) e.preventDefault();
          }}
        >
          <Menu.Label class="break-all">{node.path}</Menu.Label>
          <Menu.Separator />
          {#if !compact && !node.isDir && !isRight && node.path !== activePath}
            <Menu.Item
              class="min-h-9"
              onSelect={() => onOpenFile(node.path, true)}
            >
              <Columns2 />{s.files.openInSplit}
            </Menu.Item>
          {/if}
          <Menu.Item
            disabled={!writable}
            class="min-h-9 max-lg:min-h-11"
            onSelect={() => start("rename", node.path)}
          >
            <Pencil />{c.rename}
          </Menu.Item>
          <Menu.Item
            disabled={!writable}
            class="min-h-9 max-lg:min-h-11"
            variant="destructive"
            onSelect={() => start("delete", node.path)}
          >
            <Trash2 />{c.delete}
          </Menu.Item>
        </Menu.Content>
      </Menu.Root>
    </div>
    {#if node.path === target && action === "rename"}
      <form
        class="flex items-center gap-1 p-1"
        onsubmit={(e) => {
          e.preventDefault();
          void apply();
        }}
      >
        <Input
          bind:ref={field}
          bind:value={destination}
          aria-label={c.rename}
          disabled={saving}
          class="min-w-0 max-lg:h-11"
        />
        <Button
          type="submit"
          size="icon"
          aria-label={c.apply}
          disabled={!writable || !destination.trim() || destination === target}
        >
          <Check />
        </Button>
        <Button
          size="icon"
          variant="ghost"
          aria-label={c.cancel}
          disabled={saving}
          onclick={() => (action = null)}
        >
          <X />
        </Button>
      </form>
    {:else if node.path === target && action === "delete"}
      <div
        bind:this={confirmation}
        tabindex="-1"
        class="my-1 grid gap-2 border-s-2 border-destructive py-1 ps-3"
      >
        <h3 class="break-all font-medium">
          {(node.isDir
            ? s.deleteFolderDialogTitle
            : s.deleteFileDialogTitle
          ).replace("{path}", node.path)}
        </h3>
        <p class="text-xs text-muted-foreground">
          {node.isDir ? s.deleteFolderConfirm : s.deleteFileConfirm}
        </p>
        {#if dirtyPaths.some((path) => path === target || path.startsWith(target + "/"))}
          <p class="text-sm text-destructive">{s.deleteDraft}</p>
        {/if}
        <div class="flex gap-2">
          <Button
            size="sm"
            variant="destructive"
            class="max-lg:min-h-10"
            disabled={!writable}
            onclick={apply}
          >
            {c.delete}
          </Button>
          <Button
            size="sm"
            variant="outline"
            class="max-lg:min-h-10"
            disabled={saving}
            onclick={() => (action = null)}
          >
            {c.cancel}
          </Button>
        </div>
      </div>
    {/if}
    {#if expanded}{@render rows(node.children, depth + 1)}{/if}
  {/each}
{/snippet}

<div class="shrink-0 p-2">
  <Group.Root class="max-lg:h-11">
    <Group.Input
      aria-label={s.searchFiles}
      placeholder={s.searchFiles}
      bind:value={query}
      oninput={() => {
        action = null;
        collapsedMatches.clear();
        onInteraction();
      }}
    />
    <Group.Addon><Search /></Group.Addon>
    {#if query}
      <Group.Addon align="inline-end">
        <Group.Button
          aria-label={c.reset}
          onclick={() => {
            query = "";
            action = null;
          }}
        >
          <X />
        </Group.Button>
      </Group.Addon>
    {/if}
  </Group.Root>
</div>
<div class="min-h-0 overflow-auto overscroll-contain px-2 pb-2">
  {#if filter && !nodes.some(matches)}
    <p class="p-3 text-muted-foreground">{s.noMatch}</p>
  {:else}
    {@render rows(nodes)}
  {/if}
</div>
