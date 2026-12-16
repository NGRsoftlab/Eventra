import { onBeforeUnmount, ref, watch, type Ref } from "vue";
import { ApiError } from "../../shared/api/http";
import { getSshMonitor, type SshMonitor } from "../../shared/api/ssh";

const POLL_INTERVAL_MS = 2000;
const RETRY_INTERVAL_MS = 10000;
const CPU_HISTORY = 40;

export function useSshMonitor(sessionId: Ref<string | null>, enabled: Ref<boolean>) {
  const monitor = ref<SshMonitor | null>(null);
  const failure = ref("");
  const cpuHistory = ref<number[]>([]);

  let timer: number | null = null;
  let generation = 0;

  function clear() {
    if (timer !== null) window.clearTimeout(timer);
    timer = null;
  }

  function schedule(delay: number, current: number) {
    clear();
    timer = window.setTimeout(() => void tick(current), delay);
  }

  async function tick(current: number) {
    const id = sessionId.value;
    if (current !== generation || !id || !enabled.value) return;
    if (document.hidden) {
      schedule(POLL_INTERVAL_MS, current);
      return;
    }
    try {
      const sample = await getSshMonitor(id);
      if (current !== generation) return;
      monitor.value = sample;
      failure.value = "";
      if (sample.cpu_percent !== null) {
        cpuHistory.value = [...cpuHistory.value, sample.cpu_percent].slice(-CPU_HISTORY);
      }
      schedule(POLL_INTERVAL_MS, current);
    } catch (err) {
      if (current !== generation) return;
      if (err instanceof ApiError && (err.code === "ssh_session_closed" || err.status === 404)) {
        failure.value = "сессия закрыта";
        return;
      }
      failure.value = err instanceof Error ? err.message : "мониторинг недоступен";
      schedule(RETRY_INTERVAL_MS, current);
    }
  }

  function restart() {
    generation += 1;
    clear();
    if (!sessionId.value || !enabled.value) return;
    void tick(generation);
  }

  watch(sessionId, () => {
    monitor.value = null;
    failure.value = "";
    cpuHistory.value = [];
  });
  watch([sessionId, enabled], restart, { immediate: true });

  function handleVisibility() {
    if (!document.hidden && enabled.value) restart();
  }
  document.addEventListener("visibilitychange", handleVisibility);

  onBeforeUnmount(() => {
    generation += 1;
    clear();
    document.removeEventListener("visibilitychange", handleVisibility);
  });

  return { monitor, failure, cpuHistory };
}
