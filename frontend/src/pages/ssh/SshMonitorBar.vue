<script setup lang="ts">
import { computed } from "vue";
import { ArrowDown, ArrowUp, Clock, Cpu, HardDrive, MemoryStick, Server, User } from "lucide-vue-next";
import AppTooltip from "../../shared/ui/AppTooltip.vue";
import type { SshMonitor } from "../../shared/api/ssh";

const props = defineProps<{ monitor: SshMonitor | null; failure: string; cpuHistory: number[] }>();
const emit = defineEmits<{ (event: "open-path", path: string): void }>();

const SPARK_WIDTH = 48;
const SPARK_HEIGHT = 16;

function formatBytes(bytes: number) {
  if (bytes < 1024) return `${Math.round(bytes)} Б`;
  const units = ["КБ", "МБ", "ГБ", "ТБ"];
  let value = bytes / 1024;
  let index = 0;
  while (value >= 1024 && index < units.length - 1) {
    value /= 1024;
    index += 1;
  }
  return `${value.toLocaleString("ru-RU", { maximumFractionDigits: value < 10 ? 2 : 1 })} ${units[index]}`;
}

function formatRate(value: number | null) {
  if (value === null) return "…";
  return `${formatBytes(value)}/с`;
}

function formatUptime(seconds: number) {
  const days = Math.floor(seconds / 86400);
  if (days > 0) return `${days} дн`;
  const hours = Math.floor(seconds / 3600);
  if (hours > 0) return `${hours} ч`;
  return `${Math.max(1, Math.floor(seconds / 60))} мин`;
}

const sparkline = computed(() => {
  const points = props.cpuHistory;
  if (points.length < 2) return "";
  const step = SPARK_WIDTH / (points.length - 1);
  return points
    .map((value, index) => `${(index * step).toFixed(1)},${(SPARK_HEIGHT - (value / 100) * SPARK_HEIGHT).toFixed(1)}`)
    .join(" ");
});

const cpuTooltip = computed(() => {
  const load = props.monitor?.load ?? [];
  return load.length === 3 ? `Load average: ${load.map((value) => value.toFixed(2)).join(" / ")}` : "Загрузка CPU";
});

const memoryTooltip = computed(() => {
  const monitor = props.monitor;
  if (!monitor) return "";
  const swap =
    monitor.swap_total > 0 ? `\nSwap: ${formatBytes(monitor.swap_used)} / ${formatBytes(monitor.swap_total)}` : "";
  return `Память занята без учёта кеша${swap}`;
});

function diskTooltip(disk: SshMonitor["disks"][number]) {
  return `${disk.mount}: ${formatBytes(disk.used)} из ${formatBytes(disk.total)}. Клик — открыть в файлах`;
}

function diskLevel(percent: number) {
  if (percent >= 90) return "danger";
  if (percent >= 75) return "warning";
  return "";
}
</script>

<template>
  <div class="ssh-monitor-bar" role="status" aria-label="Мониторинг удалённого хоста">
    <span v-if="failure && !monitor" class="ssh-monitor-item muted">Мониторинг недоступен: {{ failure }}</span>
    <span v-else-if="!monitor" class="ssh-monitor-item muted">Собираем метрики…</span>
    <template v-else>
      <span class="ssh-monitor-item">
        <Server :size="13" />
        {{ monitor.hostname || "—" }}
      </span>
      <template v-if="monitor.supported">
        <AppTooltip :text="cpuTooltip">
          <span class="ssh-monitor-item">
            <Cpu :size="13" />
            <span class="ssh-monitor-value">{{
              monitor.cpu_percent === null ? "…" : `${Math.round(monitor.cpu_percent)}%`
            }}</span>
            <svg class="ssh-monitor-spark" :width="SPARK_WIDTH" :height="SPARK_HEIGHT" aria-hidden="true">
              <polyline v-if="sparkline" :points="sparkline" />
            </svg>
          </span>
        </AppTooltip>
        <AppTooltip :text="memoryTooltip">
          <span class="ssh-monitor-item">
            <MemoryStick :size="13" />
            {{ formatBytes(monitor.memory_used) }} / {{ formatBytes(monitor.memory_total) }}
          </span>
        </AppTooltip>
        <AppTooltip text="Отдача, все интерфейсы кроме loopback и контейнерных">
          <span class="ssh-monitor-item">
            <ArrowUp :size="13" />
            {{ formatRate(monitor.tx_bytes_per_second) }}
          </span>
        </AppTooltip>
        <AppTooltip text="Приём, все интерфейсы кроме loopback и контейнерных">
          <span class="ssh-monitor-item">
            <ArrowDown :size="13" />
            {{ formatRate(monitor.rx_bytes_per_second) }}
          </span>
        </AppTooltip>
        <AppTooltip text="Аптайм">
          <span class="ssh-monitor-item">
            <Clock :size="13" />
            {{ formatUptime(monitor.uptime_seconds) }}
          </span>
        </AppTooltip>
      </template>
      <AppTooltip text="Пользователь сессии и число его входов на хосте">
        <span class="ssh-monitor-item">
          <User :size="13" />
          {{ monitor.username }}<template v-if="monitor.logins > 0"> (x{{ monitor.logins }})</template>
        </span>
      </AppTooltip>
      <template v-if="monitor.supported">
        <span v-if="monitor.disks.length" class="ssh-monitor-item ssh-monitor-disk-icon">
          <HardDrive :size="13" />
        </span>
        <AppTooltip v-for="disk in monitor.disks" :key="disk.mount" :text="diskTooltip(disk)">
          <button
            class="ssh-monitor-item ssh-monitor-disk"
            :class="diskLevel(disk.percent)"
            type="button"
            @click="emit('open-path', disk.mount)"
          >
            {{ disk.mount }}: {{ Math.round(disk.percent) }}%
          </button>
        </AppTooltip>
      </template>
      <span v-else class="ssh-monitor-item muted">метрики доступны только на Linux</span>
    </template>
  </div>
</template>
