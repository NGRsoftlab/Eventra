<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, shallowRef, watch } from "vue";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";
import { isUnauthorized } from "../../shared/api/http";
import { listSshSessions, sshAttachURL, type SshSession } from "../../shared/api/ssh";
import { setTerminalContextMenuActions } from "../../shared/ui/context-menu";
import { useAppStore } from "../../app/state/store";

const props = defineProps<{ session: SshSession }>();
const { showToast } = useAppStore();
const emit = defineEmits<{
  (event: "status", status: ConnectionStatus): void;
  (event: "reconnect"): void;
}>();

export type ConnectionStatus = "connecting" | "open" | "reconnecting" | "closed";

const RETRY_DELAYS = [1000, 2000, 4000, 8000, 15000, 15000, 15000, 15000];

const container = ref<HTMLDivElement | null>(null);
const status = ref<ConnectionStatus>("connecting");
const notice = ref("");
const endReason = ref("");

const terminal = shallowRef<Terminal | null>(null);
const fitAddon = shallowRef<FitAddon | null>(null);
const socket = shallowRef<WebSocket | null>(null);

let resizeObserver: ResizeObserver | null = null;
let lastSize = { cols: 0, rows: 0 };
let retryAttempt = 0;
let retryTimer: number | undefined;
let disposed = false;

function setStatus(next: ConnectionStatus) {
  status.value = next;
  emit("status", next);
}

function sendResize() {
  const term = terminal.value;
  const ws = socket.value;
  if (!term || !ws || ws.readyState !== WebSocket.OPEN) return;
  if (term.cols === lastSize.cols && term.rows === lastSize.rows) return;
  lastSize = { cols: term.cols, rows: term.rows };
  ws.send(JSON.stringify({ type: "resize", cols: term.cols, rows: term.rows }));
}

function fit() {
  try {
    fitAddon.value?.fit();
  } catch {
    return;
  }
  sendResize();
}

function connect() {
  const term = terminal.value;
  if (!term) return;
  endReason.value = "";
  if (status.value !== "reconnecting") setStatus("connecting");
  const ws = new WebSocket(sshAttachURL(props.session.id));
  ws.binaryType = "arraybuffer";
  socket.value = ws;

  ws.onopen = () => {
    if (socket.value !== ws) return;
    retryAttempt = 0;
    setStatus("open");
    lastSize = { cols: 0, rows: 0 };
    sendResize();
    term.focus();
  };
  ws.onmessage = (event) => {
    if (socket.value !== ws) return;
    if (typeof event.data === "string") {
      handleControl(event.data);
      return;
    }
    term.write(new Uint8Array(event.data));
  };
  ws.onclose = () => {
    if (socket.value !== ws) return;
    socket.value = null;
    if (status.value !== "closed") connectionLost();
  };
}

function cancelRetry() {
  if (retryTimer === undefined) return;
  window.clearTimeout(retryTimer);
  retryTimer = undefined;
}

function connectionLost() {
  if (disposed) return;
  cancelRetry();
  if (retryAttempt >= RETRY_DELAYS.length) {
    setStatus("closed");
    return;
  }
  setStatus("reconnecting");
  retryTimer = window.setTimeout(() => {
    retryTimer = undefined;
    void retry();
  }, RETRY_DELAYS[retryAttempt++]);
}

async function retry() {
  const sessionID = props.session.id;
  let live: SshSession | undefined;
  try {
    const list = await listSshSessions();
    live = list.items.find((item) => item.id === sessionID);
  } catch (err) {
    if (disposed || sessionID !== props.session.id || status.value !== "reconnecting") return;
    if (isUnauthorized(err)) setStatus("closed");
    else connectionLost();
    return;
  }
  if (disposed || sessionID !== props.session.id || status.value !== "reconnecting" || socket.value) return;
  if (!live || live.closed) {
    endReason.value = live?.close_reason || "сессия закрыта на сервере";
    setStatus("closed");
    return;
  }
  terminal.value?.reset();
  notice.value = "";
  connect();
}

function retryNow() {
  if (status.value !== "reconnecting" || retryTimer === undefined) return;
  cancelRetry();
  void retry();
}

function handleControl(raw: string) {
  let event: { type?: string; message?: string };
  try {
    event = JSON.parse(raw);
  } catch {
    return;
  }
  if (event.type === "notice" && event.message) {
    notice.value = event.message;
    return;
  }
  if (event.type === "exit") {
    cancelRetry();
    endReason.value = event.message || "сессия завершена";
    setStatus("closed");
  }
}

function disconnect() {
  cancelRetry();
  const ws = socket.value;
  socket.value = null;
  if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) {
    ws.close();
  }
}

function restart() {
  disconnect();
  retryAttempt = 0;
  terminal.value?.reset();
  notice.value = "";
  setStatus("connecting");
  connect();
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
    allowProposedApi: true,
  });
  const addon = new FitAddon();
  term.loadAddon(addon);
  terminal.value = term;
  fitAddon.value = addon;

  if (container.value) {
    term.open(container.value);
    resizeObserver = new ResizeObserver(() => fit());
    resizeObserver.observe(container.value);
  }

  term.onData((data) => {
    if (status.value === "closed" || status.value === "reconnecting") {
      if (data === "\r") emit("reconnect");
      return;
    }
    const ws = socket.value;
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(new TextEncoder().encode(data));
    }
  });

  window.addEventListener("online", retryNow);
  fit();
  connect();
});

watch(
  () => props.session.id,
  () => restart()
);

onBeforeUnmount(() => {
  disposed = true;
  window.removeEventListener("online", retryNow);
  resizeObserver?.disconnect();
  resizeObserver = null;
  disconnect();
  terminal.value?.dispose();
  terminal.value = null;
});

function send(text: string) {
  const ws = socket.value;
  if (!ws || ws.readyState !== WebSocket.OPEN) return false;
  ws.send(new TextEncoder().encode(text));
  terminal.value?.focus();
  return true;
}

defineExpose({
  send,
  focus: () => terminal.value?.focus(),
  reconnect: restart,
});
</script>

<template>
  <div class="terminal-pane">
    <div v-if="notice" class="terminal-notice">{{ notice }}</div>
    <div v-if="status === 'connecting'" class="terminal-overlay">Подключаемся…</div>
    <div v-else-if="status === 'reconnecting'" class="terminal-overlay closed">
      Связь потеряна, переподключаемся… · Enter - сейчас
    </div>
    <div v-else-if="status === 'closed'" class="terminal-overlay closed">
      {{ endReason ? `Сессия завершена: ${endReason}` : "Соединение разорвано" }} · Enter - переподключиться
    </div>
    <div class="terminal-body">
      <div ref="container" class="terminal-surface" @contextmenu="openContextMenu"></div>
    </div>
  </div>
</template>
