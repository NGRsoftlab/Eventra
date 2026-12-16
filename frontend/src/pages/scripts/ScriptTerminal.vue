<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, shallowRef } from "vue";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";
import { scriptRunAttachURL } from "../../shared/api/scripts";
import { setTerminalContextMenuActions } from "../../shared/ui/context-menu";
import { useAppStore } from "../../app/state/store";

const props = defineProps<{ runId: string }>();
const { showToast } = useAppStore();
const emit = defineEmits<{
  (event: "ended", status: string): void;
  (event: "status", status: "connecting" | "open" | "closed"): void;
}>();

const container = ref<HTMLDivElement | null>(null);
const terminal = shallowRef<Terminal | null>(null);
const fitAddon = shallowRef<FitAddon | null>(null);
const socket = shallowRef<WebSocket | null>(null);
const status = ref<"connecting" | "open" | "closed">("connecting");
const notice = ref("");
let observer: ResizeObserver | null = null;
let lastSize = { cols: 0, rows: 0 };

function setStatus(next: "connecting" | "open" | "closed") {
  status.value = next;
  emit("status", next);
}

function resize() {
  try {
    fitAddon.value?.fit();
  } catch {
    return;
  }
  const term = terminal.value;
  const ws = socket.value;
  if (!term || !ws || ws.readyState !== WebSocket.OPEN) return;
  if (term.cols === lastSize.cols && term.rows === lastSize.rows) return;
  lastSize = { cols: term.cols, rows: term.rows };
  ws.send(JSON.stringify({ type: "resize", cols: term.cols, rows: term.rows }));
}

function control(raw: string) {
  let event: { type?: string; message?: string };
  try {
    event = JSON.parse(raw);
  } catch {
    return;
  }
  if (event.type === "notice") {
    notice.value = event.message || "";
  }
  if (event.type === "exit") {
    setStatus("closed");
    emit("ended", event.message || "finished");
  }
}

function connect() {
  const term = terminal.value;
  if (!term) return;
  setStatus("connecting");
  const ws = new WebSocket(scriptRunAttachURL(props.runId));
  ws.binaryType = "arraybuffer";
  socket.value = ws;
  ws.onopen = () => {
    setStatus("open");
    lastSize = { cols: 0, rows: 0 };
    resize();
    term.focus();
  };
  ws.onmessage = (event) => {
    if (typeof event.data === "string") control(event.data);
    else term.write(new Uint8Array(event.data));
  };
  ws.onclose = () => setStatus("closed");
  ws.onerror = () => setStatus("closed");
}

function openContextMenu(event: MouseEvent) {
  const term = terminal.value;
  if (term) setTerminalContextMenuActions(event, term, status.value === "open", showToast);
}

onMounted(() => {
  const term = new Terminal({
    convertEol: false,
    cursorBlink: true,
    fontFamily: '"Cascadia Mono", "Consolas", monospace',
    fontSize: 13,
    scrollback: 5000,
    theme: {
      background: "#0d1117",
      foreground: "#e6edf3",
      cursor: "#58a6ff",
      selectionBackground: "#264f78",
    },
  });
  const addon = new FitAddon();
  term.loadAddon(addon);
  terminal.value = term;
  fitAddon.value = addon;
  if (container.value) {
    term.open(container.value);
    observer = new ResizeObserver(resize);
    observer.observe(container.value);
  }
  term.onData((data) => {
    const ws = socket.value;
    if (ws?.readyState === WebSocket.OPEN) ws.send(new TextEncoder().encode(data));
  });
  resize();
  connect();
});

onBeforeUnmount(() => {
  observer?.disconnect();
  socket.value?.close();
  terminal.value?.dispose();
});
</script>

<template>
  <div class="terminal-pane script-terminal-pane">
    <div v-if="notice" class="terminal-notice">{{ notice }}</div>
    <div v-if="status === 'connecting'" class="terminal-overlay">Подключаемся…</div>
    <div class="terminal-body">
      <div ref="container" class="terminal-surface" @contextmenu="openContextMenu"></div>
    </div>
  </div>
</template>
