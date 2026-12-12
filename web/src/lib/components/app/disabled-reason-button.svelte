<script lang="ts">
  import type { ButtonProps } from "$lib/components/ui/button";
  import { Button } from "$lib/components/ui/button";
  import * as Popover from "$lib/components/ui/popover";
  import { cn } from "$lib/utils";

  interface Props extends ButtonProps {
    reason?: string;
    triggerClass?: string;
  }

  let {
    reason = "",
    triggerClass = "",
    class: className,
    onclick,
    children,
    ...restProps
  }: Props = $props();

  const reasonId = $props.id();
</script>

{#if reason}
  <Popover.Root>
    <Popover.Trigger>
      {#snippet child({ props })}
        <Button
          {...restProps}
          {...props}
          type="button"
          href={undefined}
          disabled={false}
          aria-disabled="true"
          aria-describedby={reasonId}
          class={cn("cursor-not-allowed opacity-50", triggerClass, className)}
        >
          {@render children?.()}
        </Button>
      {/snippet}
    </Popover.Trigger>
    <Popover.Content
      aria-label={reason}
      onOpenAutoFocus={(event) => event.preventDefault()}
    >
      <p>{reason}</p>
    </Popover.Content>
  </Popover.Root>
  <span id={reasonId} class="sr-only">{reason}</span>
{:else}
  <Button {...restProps} class={cn(triggerClass, className)} {onclick}>
    {@render children?.()}
  </Button>
{/if}
