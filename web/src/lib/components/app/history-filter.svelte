<script lang="ts">
  import { ChevronsUpDown } from "@lucide/svelte";
  import { tick } from "svelte";
  import { Button, buttonVariants } from "$lib/components/ui/button";
  import * as Command from "$lib/components/ui/command";
  import * as Popover from "$lib/components/ui/popover";
  import { getMessages } from "$lib/i18n";

  interface Props {
    label: string;
    all: string;
    placeholder: string;
    empty: string;
    width?: string;
    options: {
      value: string;
      label: string;
      secondary?: string;
      search?: string;
      keywords?: string[];
    }[];
    include: readonly string[];
    exclude: readonly string[];
    mode: "include" | "exclude";
  }

  let {
    label,
    all,
    placeholder,
    empty,
    width = "w-[min(92vw,22rem)]",
    options,
    include = $bindable(),
    exclude = $bindable(),
    mode = $bindable(),
  }: Props = $props();

  const choices = ["include", "exclude"] as const;
  const messages = getMessages();
  const labels = $derived($messages.tasks.filters);
  let open = $state(false);
  let trigger = $state<HTMLButtonElement | null>(null);
  const selected = $derived(mode === "include" ? include : exclude);
  const summary = $derived.by(() => {
    if (!include.length && !exclude.length) return all;
    if (include.length + exclude.length === 1) {
      const value = include[0] ?? exclude[0];
      const name =
        options.find((option) => option.value === value)?.label ?? value;
      return `${include.length ? labels.include : labels.exclude} ${name}`;
    }
    return [
      include.length && `${include.length} ${labels.includeSelectedCount}`,
      exclude.length && `${exclude.length} ${labels.excludeSelectedCount}`,
    ]
      .filter(Boolean)
      .join(" / ");
  });

  function toggle(value: string) {
    const adding = !selected.includes(value);
    include = include.filter((entry) => entry !== value);
    exclude = exclude.filter((entry) => entry !== value);
    if (!adding) return;
    if (mode === "include") include = [...include, value];
    else exclude = [...exclude, value];
  }

  async function clear() {
    if (mode === "include") include = [];
    else exclude = [];
    open = false;
    await tick();
    trigger?.focus();
  }
</script>

<div class="space-y-2">
  <div class="text-sm text-muted-foreground">{label}</div>
  <Popover.Root bind:open>
    <Popover.Trigger
      bind:ref={trigger}
      class={buttonVariants({
        variant: "outline",
        class: "w-full justify-between font-normal",
      })}
    >
      <span class="truncate">{summary}</span>
      <ChevronsUpDown class="size-4 shrink-0 opacity-50" />
    </Popover.Trigger>
    <Popover.Content class="{width} p-0" align="start">
      <div class="flex border-b p-1 gap-1">
        {#each choices as choice}
          <Button
            type="button"
            size="sm"
            variant={mode === choice ? "default" : "ghost"}
            onclick={() => (mode = choice)}
          >
            {labels[choice]}
          </Button>
        {/each}
      </div>
      <Command.Root>
        <Command.Input {placeholder} />
        <Command.List>
          <Command.Empty>{empty}</Command.Empty>
          <Command.Group>
            <Command.Item
              aria-checked={!selected.length}
              value="__all__"
              onSelect={clear}
            >
              <span>
                {mode === "include"
                  ? labels.clearIncluded
                  : labels.clearExcluded}
              </span>
            </Command.Item>
            {#each options as option (option.value)}
              <Command.Item
                aria-checked={selected.includes(option.value)}
                value={option.search ?? option.value}
                keywords={option.keywords}
                onSelect={() => toggle(option.value)}
              >
                {#if option.secondary !== undefined}
                  <div class="min-w-0">
                    <div class="truncate">{option.label}</div>
                    {#if option.secondary}
                      <div class="truncate text-xs text-muted-foreground">
                        {option.secondary}
                      </div>
                    {/if}
                  </div>
                {:else}
                  <span class:truncate={!option.keywords}>{option.label}</span>
                {/if}
              </Command.Item>
            {/each}
          </Command.Group>
        </Command.List>
      </Command.Root>
    </Popover.Content>
  </Popover.Root>
</div>
