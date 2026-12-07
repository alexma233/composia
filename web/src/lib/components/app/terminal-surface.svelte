<script lang="ts">
  import { onMount } from "svelte";

  import { getMessages } from "$lib/i18n";

  const messages = getMessages();

  type DataHandler = (data: string) => void;
  type ResizeHandler = (rows: number, cols: number) => void;

  interface Props {
    active?: boolean;
    content?: string;
    emptyText?: string;
    fixedCols: number;
    heightClass?: string;
    interactive?: boolean;
    onData?: DataHandler;
    onResize?: ResizeHandler;
  }

  let {
    active = false,
    content = "",
    emptyText = "",
    fixedCols,
    heightClass = "h-[360px]",
    interactive = false,
    onData,
    onResize,
  }: Props = $props();

  let host = $state<HTMLDivElement | null>(null);

  const TERMINAL_RESET = "\x1bc\x1b[3J\x1b[H\x1b[2J";

  let terminal: import("@wterm/dom").WTerm | null = null;
  let renderedText = "";

  function normalizeTerminalText(value: string): string {
    return value.replace(/\r?\n/g, "\r\n");
  }

  function currentText(): string {
    return normalizeTerminalText(content || emptyText);
  }

  function syncTerminal(force = false) {
    if (!terminal) {
      return;
    }

    const nextText = currentText();
    if (!force && nextText === renderedText) {
      return;
    }

    const canAppend =
      !force &&
      content !== "" &&
      renderedText !== "" &&
      nextText.startsWith(renderedText);
    if (canAppend) {
      terminal.write(nextText.slice(renderedText.length));
    } else {
      terminal.write(TERMINAL_RESET);
      if (nextText) {
        terminal.write(nextText);
      }
    }

    renderedText = nextText;
  }

  function copySelection(event: ClipboardEvent) {
    const selection = document.getSelection();
    if (
      event.defaultPrevented ||
      !event.clipboardData ||
      selection?.rangeCount !== 1 ||
      selection.isCollapsed
    ) {
      return;
    }

    const range = selection.getRangeAt(0);
    if (!host?.contains(range.commonAncestorContainer)) {
      return;
    }

    if (
      event.target instanceof Element &&
      !host.contains(event.target) &&
      (event.target.closest("input, textarea") ||
        (event.target instanceof HTMLElement && event.target.isContentEditable))
    )
      return;

    // WTerm trims complete rows, but a drag can end inside the last row's padding.
    const end = range.endContainer;
    const row = (end instanceof Element ? end : end.parentElement)?.closest(
      ".term-row",
    );
    if (!row) return;
    const remainder = document.createRange();
    remainder.selectNodeContents(row);
    remainder.setStart(end, range.endOffset);
    if (/[^ ]/.test(remainder.toString())) return;

    const text = terminal?.getSelectionText();
    if (text?.endsWith(" ")) {
      event.clipboardData.setData("text/plain", text.replace(/ +$/, ""));
      event.preventDefault();
    }
  }

  function visibleRows(element: HTMLElement) {
    const style = getComputedStyle(element);
    const rowHeight =
      parseFloat(style.getPropertyValue("--term-row-height")) ||
      parseFloat(style.lineHeight);
    const padding =
      parseFloat(style.paddingTop) + parseFloat(style.paddingBottom);
    return Math.max(
      1,
      Math.floor((element.clientHeight - padding) / rowHeight),
    );
  }

  function resizeTerminal() {
    if (!terminal) {
      return;
    }

    const rows = visibleRows(terminal.element);
    const colsChanged = terminal.cols !== fixedCols;
    if (colsChanged || terminal.rows !== rows) {
      terminal.resize(fixedCols, rows);
    }
    if (colsChanged && !interactive) {
      syncTerminal(true);
    }
  }

  onMount(() => {
    let disposed = false;
    let observer: ResizeObserver | undefined;

    async function setup() {
      const [{ WTerm }] = await Promise.all([
        import("@wterm/dom"),
        import("./terminal.css"),
      ]);
      if (disposed || !host) {
        return;
      }

      terminal = new WTerm(host, {
        rows: visibleRows(host),
        cols: fixedCols,
        autoResize: false,
        cursorBlink: interactive,
        onData: interactive ? (data) => onData?.(data) : () => {},
        onResize: (cols, rows) => onResize?.(rows, cols),
      });

      await terminal.init();
      if (disposed) {
        return;
      }

      if (!interactive) {
        host.querySelector("textarea")!.disabled = true;
        host.querySelector<HTMLElement>(".term-grid")!.tabIndex = 0;
      }
      onResize?.(terminal.rows, terminal.cols);
      resizeTerminal();
      observer = new ResizeObserver(resizeTerminal);
      observer.observe(host);
      syncTerminal(true);
    }

    void setup();

    return () => {
      disposed = true;
      observer?.disconnect();
      terminal?.destroy();
      terminal = null;
      renderedText = "";
    };
  });

  $effect(() => {
    content;
    emptyText;
    syncTerminal();
  });

  $effect(() => {
    fixedCols;
    resizeTerminal();
  });

  $effect(() => {
    if (active && interactive) {
      terminal?.focus();
    }
  });
</script>

<svelte:document oncopy={copySelection} />

<div
  class={`terminal-surface ${heightClass}`}
  style:--terminal-cols={fixedCols}
>
  <div
    bind:this={host}
    class="wterm h-full"
    aria-label={$messages.common.terminal}
  ></div>
</div>
