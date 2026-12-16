<script setup lang="ts">
import { autocompletion, type CompletionSource } from "@codemirror/autocomplete";
import { EditorState, type Extension } from "@codemirror/state";
import { EditorView, placeholder as editorPlaceholder } from "@codemirror/view";
import { json } from "@codemirror/lang-json";
import { python } from "@codemirror/lang-python";
import { basicSetup } from "codemirror";
import { onBeforeUnmount, onMounted, ref, watch } from "vue";
import { editorHighlighting } from "./editor-highlight";

const props = withDefaults(
  defineProps<{
    modelValue: string;
    language?: string;
    minHeight?: string;
    maxHeight?: string;
    placeholder?: string;
    readOnly?: boolean;
    completionSource?: CompletionSource;
    extraExtensions?: Extension[];
  }>(),
  {
    language: "text",
    minHeight: "160px",
    maxHeight: "",
    placeholder: "",
    readOnly: false,
    completionSource: undefined,
    extraExtensions: undefined,
  }
);

const emit = defineEmits<{
  "update:modelValue": [value: string];
}>();

const host = ref<HTMLDivElement | null>(null);
let view: EditorView | null = null;

function extensions(): Extension[] {
  const items: Extension[] = [
    basicSetup,
    editorHighlighting,
    EditorView.lineWrapping,
    EditorView.updateListener.of((update) => {
      if (!update.docChanged) return;
      const value = update.state.doc.toString();
      if (value !== props.modelValue) {
        emit("update:modelValue", value);
      }
    }),
    EditorView.theme({
      "&": {
        minHeight: props.minHeight,
        maxHeight: props.maxHeight || null,
        fontSize: "12px",
        border: "1px solid var(--input-border)",
        borderRadius: "6px",
        backgroundColor: props.readOnly ? "var(--panel-soft)" : "var(--panel)",
        color: "var(--text)",
        overflow: "hidden",
      },
      ".cm-content": {
        minHeight: props.minHeight,
        padding: "10px",
        caretColor: "var(--editor-caret, #ffffff)",
        fontFamily: '"Cascadia Mono", "Consolas", monospace',
      },
      ".cm-cursor": {
        borderLeftColor: "var(--editor-caret, #ffffff)",
        borderLeftWidth: "2px",
      },
      ".cm-scroller": {
        fontFamily: '"Cascadia Mono", "Consolas", monospace',
        lineHeight: "1.45",
        maxHeight: props.maxHeight || null,
        overflow: props.maxHeight ? "auto" : null,
      },
      ".cm-gutters": {
        borderRight: "1px solid var(--border)",
        backgroundColor: "var(--panel-soft)",
        color: "var(--muted)",
      },
      ".cm-activeLine, .cm-activeLineGutter": {
        backgroundColor: "rgba(43, 123, 149, 0.12)",
      },
      ".cm-selectionBackground, &.cm-focused .cm-selectionBackground": {
        backgroundColor: "rgba(14, 165, 233, 0.62) !important",
      },
      ".cm-selectionLayer .cm-selectionBackground, &.cm-focused .cm-selectionLayer .cm-selectionBackground": {
        backgroundColor: "rgba(14, 165, 233, 0.72) !important",
      },
      ".cm-line ::selection, .cm-content ::selection": {
        backgroundColor: "rgba(14, 165, 233, 0.72) !important",
        color: "#ffffff",
      },
      ".cm-line span::selection": {
        backgroundColor: "rgba(14, 165, 233, 0.72) !important",
        color: "#ffffff",
      },
      ".cm-placeholder": {
        color: "var(--muted)",
      },
      ".cm-panels": {
        borderColor: "var(--border)",
        backgroundColor: "var(--panel-soft)",
        color: "var(--text)",
        fontFamily: "inherit",
      },
      ".cm-panels-bottom": {
        borderTop: "1px solid var(--border)",
      },
      ".cm-panel.cm-search": {
        display: "grid",
        gridTemplateColumns: "minmax(180px, 1fr) auto auto auto",
        alignItems: "center",
        gap: "8px",
        padding: "8px",
        fontSize: "12px",
      },
      ".cm-search input.cm-textfield": {
        width: "100%",
        minHeight: "30px",
        border: "1px solid var(--input-border)",
        borderRadius: "var(--control-radius)",
        backgroundColor: "var(--panel)",
        color: "var(--text)",
        padding: "0 8px",
        outline: "none",
      },
      ".cm-search input.cm-textfield:focus": {
        borderColor: "var(--accent-focus)",
        boxShadow: "0 0 0 2px rgba(43, 123, 149, 0.16)",
      },
      ".cm-search button.cm-button": {
        minHeight: "30px",
        border: "1px solid var(--input-border)",
        borderRadius: "var(--control-radius)",
        backgroundColor: "var(--panel)",
        color: "var(--text)",
        padding: "0 10px",
        font: "inherit",
        fontWeight: "700",
        textTransform: "none",
      },
      ".cm-search button.cm-button:hover": {
        borderColor: "var(--accent-border)",
        backgroundColor: "var(--accent-soft)",
      },
      ".cm-search label": {
        display: "inline-flex",
        flexDirection: "row",
        alignItems: "center",
        justifyContent: "flex-start",
        gap: "6px",
        minHeight: "30px",
        margin: "0",
        color: "var(--text-soft)",
        fontSize: "12px",
        fontWeight: "700",
        lineHeight: "1.2",
        whiteSpace: "nowrap",
      },
      ".cm-search input[type=checkbox]": {
        width: "14px",
        height: "14px",
        minHeight: "0",
        margin: "0",
        padding: "0",
      },
      ".cm-search .cm-button[name=close]": {
        minWidth: "30px",
        padding: "0",
      },
      "&.cm-focused": {
        outline: "none",
        borderColor: "var(--accent-focus)",
        boxShadow: "0 0 0 2px rgba(43, 123, 149, 0.16)",
      },
    }),
    EditorState.readOnly.of(props.readOnly),
    EditorView.editable.of(!props.readOnly),
  ];
  if (props.placeholder) {
    items.push(editorPlaceholder(props.placeholder));
  }
  if (props.completionSource) {
    // basicSetup already enables autocompletion; overriding the source list
    // replaces the language defaults with the caller's source.
    items.push(autocompletion({ override: [props.completionSource] }));
  }
  if (props.language === "json") {
    items.push(json());
  } else if (props.language === "python") {
    items.push(python());
  }
  // Расширения вызывающей стороны идут последними: они переопределяют темы и
  // декорации базовой сборки, а не наоборот.
  if (props.extraExtensions?.length) {
    items.push(...props.extraExtensions);
  }
  return items;
}

function mountEditor() {
  if (!host.value) return;
  view?.destroy();
  view = new EditorView({
    parent: host.value,
    state: EditorState.create({
      doc: props.modelValue || "",
      extensions: extensions(),
    }),
  });
}

function insertText(text: string) {
  if (!view || props.readOnly) return;
  const selection = view.state.selection.main;
  view.dispatch({
    changes: { from: selection.from, to: selection.to, insert: text },
    selection: { anchor: selection.from + text.length },
    scrollIntoView: true,
  });
  view.focus();
}

watch(
  () => props.modelValue,
  (value) => {
    if (!view) return;
    const current = view.state.doc.toString();
    if (value === current) return;
    view.dispatch({
      changes: { from: 0, to: current.length, insert: value || "" },
    });
  }
);

watch(
  () => [props.language, props.readOnly, props.minHeight, props.maxHeight, props.placeholder, props.completionSource],
  () => mountEditor()
);

onMounted(mountEditor);
onBeforeUnmount(() => view?.destroy());

defineExpose({ insertText });
</script>

<template>
  <div ref="host" class="code-editor"></div>
</template>
