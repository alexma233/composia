<script lang="ts">
  import { onMount, onDestroy } from "svelte";

  import { defaultKeymap, indentWithTab } from "@codemirror/commands";
  import { LanguageDescription } from "@codemirror/language";
  import { lintGutter, linter } from "@codemirror/lint";
  import { githubDark } from "@fsegurai/codemirror-theme-github-dark";
  import { githubLight } from "@fsegurai/codemirror-theme-github-light";
  import { EditorState, Compartment, type Extension } from "@codemirror/state";
  import {
    EditorView,
    keymap,
    lineNumbers,
  } from "@codemirror/view";
  import { basicSetup } from "codemirror";

  import { envLanguage } from "$lib/codemirror/env-language";
  import { envLinter, isEnvFilePath } from "$lib/codemirror/env-lint";
  import { observeThemeChange } from "$lib/theme-observer";
  import { getMessages } from "$lib/i18n";

  const messages = getMessages();
  export interface EditorPosition {
    selection: EditorState["selection"];
    scroll: ReturnType<EditorView["scrollSnapshot"]>;
  }

  interface Props {
    value?: string;
    path?: string;
    relatedFiles?: Record<string, string>;
    readOnly?: boolean;
    editorPositions?: Map<string, EditorPosition>;
    onchange?: (event: { value: string }) => void;
    onsave?: () => void;
  }

  let {
    value = $bindable(""),
    path = "",
    relatedFiles = {},
    readOnly = false,
    editorPositions,
    onchange,
    onsave,
  }: Props = $props();

  const editorLabel = $derived(
    path ? `${$messages.common.codeEditor}: ${path}` : $messages.common.codeEditor,
  );
  let host: HTMLDivElement;
  let editorView: EditorView | null = null;
  let disconnectThemeObserver: (() => void) | null = null;
  let languageLoadRequest = 0;

  const languageCompartment = new Compartment();
  const editableCompartment = new Compartment();
  const lintCompartment = new Compartment();
  const themeCompartment = new Compartment();
  const accessibilityCompartment = new Compartment();

  function editorBorderRadius(): string {
    return (
      getComputedStyle(document.documentElement).getPropertyValue(
        "--radius-xl",
      ) || "0.75rem"
    );
  }

  const editorChromeTheme = EditorView.theme({
    "&": {
      height: "100%",
      borderRadius: editorBorderRadius(),
      overflow: "hidden",
      color: "var(--code-foreground)",
      backgroundColor: "var(--code-background)",
      fontFamily: "var(--code-font-family)",
      fontSize: "var(--code-font-size)",
    },
    "&.cm-focused": {
      outline: "none",
    },
    ".cm-scroller": {
      overflow: "auto",
    },
    ".cm-content": {
      minHeight: "100%",
      lineHeight: "var(--code-line-height)",
    },
    ".cm-cursor, .cm-dropCursor": {
      borderLeftColor: "var(--code-cursor)",
    },
    "@media (max-width: 639px)": {
      ".cm-lineNumbers .cm-gutterElement": {
        minWidth: "16px",
        padding: "0 2px",
      },
    },
  });

  // CodeMirror may resolve duplicate @codemirror/view versions in the lockfile,
  // which makes otherwise-compatible key bindings fail TypeScript checks.
  const editorKeymap = [
    indentWithTab,
    ...defaultKeymap,
    {
      key: "Mod-s",
      run: () => {
        onsave?.();
        return true;
      },
    },
  ] as unknown as Parameters<typeof keymap.of>[0];

  function editability(locked: boolean) {
    return [EditorState.readOnly.of(locked), EditorView.editable.of(!locked)];
  }

  onMount(() => {
    const root = document.documentElement;
    const file = path;
    const position = editorPositions?.get(file);
    const remember = (view: EditorView) => editorPositions?.set(file, {
      selection: view.state.selection,
      scroll: view.scrollSnapshot(),
    });

    editorView = new EditorView({
      scrollTo: position?.scroll,
      state: EditorState.create({
        doc: value,
        selection: position?.selection,
        extensions: [
          basicSetup,
          lineNumbers(),
          EditorView.lineWrapping,
          EditorView.contentAttributes.of({ tabindex: "0" }),
          themeCompartment.of(resolveTheme(root)),
          editorChromeTheme,
          keymap.of(editorKeymap),
          languageCompartment.of([]),
          lintCompartment.of(lintExtension(path)),
          editableCompartment.of(editability(readOnly)),
          accessibilityCompartment.of(
            EditorView.contentAttributes.of({ "aria-label": editorLabel }),
          ),
          EditorView.updateListener.of((update) => {
            if (update.selectionSet || update.docChanged) remember(update.view);
            if (update.docChanged) {
              onchange?.({ value: update.state.doc.toString() });
            }
          }),
        ],
      }),
      parent: host,
    });

    const view = editorView;
    const rememberScroll = () => remember(view);
    if (editorPositions) view.scrollDOM.addEventListener("scroll", rememberScroll);
    void syncLanguage(path);

    disconnectThemeObserver = observeThemeChange(() => syncTheme(root));

    return () => {
      view.scrollDOM.removeEventListener("scroll", rememberScroll);
      disconnectThemeObserver?.();
      disconnectThemeObserver = null;
    };
  });

  onDestroy(() => {
    languageLoadRequest += 1;
    disconnectThemeObserver?.();
    disconnectThemeObserver = null;
    editorView?.destroy();
    editorView = null;
  });

  $effect(() => {
    if (editorView) {
      const currentValue = editorView.state.doc.toString();
      if (currentValue !== value) {
        editorView.dispatch({
          changes: { from: 0, to: currentValue.length, insert: value },
        });
      }
    }
  });

  $effect(() => {
    if (editorView) {
      void syncLanguage(path);
      editorView.dispatch({
        effects: [
          lintCompartment.reconfigure(lintExtension(path)),
          editableCompartment.reconfigure(editability(readOnly)),
        ],
      });
    }
  });

  $effect(() => {
    if (editorView) {
      editorView.dispatch({
        effects: accessibilityCompartment.reconfigure(
          EditorView.contentAttributes.of({ "aria-label": editorLabel }),
        ),
      });
    }
  });

  function resolveTheme(root: HTMLElement) {
    return root.classList.contains("dark") ? githubDark : githubLight;
  }

  function syncTheme(root: HTMLElement) {
    if (!editorView) {
      return;
    }

    editorView.dispatch({
      effects: themeCompartment.reconfigure(resolveTheme(root)),
    });
  }

  function syncLanguage(filePath: string) {
    if (!editorView) {
      return;
    }

    const requestId = ++languageLoadRequest;

    if (isEnvFilePath(filePath)) {
      applyLanguageExtension(requestId, envLanguage.extension);
      return;
    }

    void loadLanguageExtension(filePath)
      .then((support) => {
        applyLanguageExtension(requestId, support);
      })
      .catch((error) => {
        if (import.meta.env.DEV) {
          console.error(
            `Failed to load CodeMirror language support for ${filePath}.`,
            error,
          );
        }
        applyLanguageExtension(requestId, []);
      });
  }

  function applyLanguageExtension(requestId: number, extension: Extension) {
    if (!editorView || requestId !== languageLoadRequest) {
      return;
    }

    editorView.dispatch({
      effects: languageCompartment.reconfigure(extension),
    });
  }

  async function loadLanguageExtension(filePath: string): Promise<Extension> {
    const fileName = filePath.split("/").pop() ?? filePath;
    if (!fileName) {
      return [];
    }

    if (/\.ya?ml$/i.test(fileName)) {
      return (await import("@codemirror/lang-yaml")).yaml().extension;
    }
    if (/\.jsonc?$/i.test(fileName)) {
      return (await import("@codemirror/lang-json")).json().extension;
    }

    const { languages } = await import("@codemirror/language-data");
    const languageDescriptions =
      languages as unknown as readonly LanguageDescription[];
    const description = LanguageDescription.matchFilename(
      languageDescriptions,
      fileName,
    );
    return description ? (await description.load()).extension : [];
  }

  function lintExtension(filePath: string) {
    const fileName = filePath.split("/").pop() ?? filePath;
    const diagnostics = $messages.editorDiagnostics;
    if (/^(docker-)?compose(?:\.[^.]+)?\.ya?ml$/i.test(fileName)) {
      const files = relatedFiles;
      return [
        lintGutter(),
        linter(async (view) => {
          const { composeLinter } = await import("$lib/codemirror/compose-lint");
          return composeLinter(filePath, files, diagnostics)(view);
        }),
      ];
    }

    if (isEnvFilePath(filePath)) {
      return [lintGutter(), linter(envLinter(diagnostics))];
    }

    if (fileName === "composia-meta.yaml") {
      return [
        lintGutter(),
        linter(async (view) => {
          const { composiaMetaLinter } = await import("$lib/codemirror/meta-lint");
          return composiaMetaLinter(diagnostics)(view);
        }),
      ];
    }

    return [];
  }
</script>

<div
  bind:this={host}
  class="h-full min-h-0 overflow-hidden rounded-xl"
  role="region"
  aria-label={editorLabel}
></div>
