<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, watch } from "vue";
import { useAppStore } from "../../app/state/store";
import AppTablePanel from "../../shared/ui/AppTablePanel.vue";
import AppTooltip from "../../shared/ui/AppTooltip.vue";
import { setContextMenuActions, writeClipboard } from "../../shared/ui/context-menu";
import { useContextRefresh } from "../../shared/ui/useContextRefresh";
import type { AuditEvent } from "../../shared/api/types";

const {
  auditEvents,
  auditFilter,
  auditSummary,
  auditHasMore,
  auditLoadingMore,
  guarded,
  refreshAuditEvents,
  loadMoreAuditEvents,
  shortDate,
  showToast,
} = useAppStore();

useContextRefresh(() => guarded(refreshAuditEvents));

const lastEventAt = computed(() => {
  if (auditEvents.value.length === 0) return "";
  return auditEvents.value[0].created_at;
});

let searchTimer: ReturnType<typeof setTimeout> | undefined;
watch(auditFilter, () => {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(() => void guarded(refreshAuditEvents), 300);
});
onBeforeUnmount(() => clearTimeout(searchTimer));

function metric(value: number | undefined) {
  return (value ?? 0).toLocaleString("ru-RU");
}

function detailsText(value?: Record<string, unknown>) {
  if (!value || Object.keys(value).length === 0) return "-";
  return JSON.stringify(value);
}

function detailsTooltip(value?: Record<string, unknown>) {
  if (!value || Object.keys(value).length === 0) return "";
  return JSON.stringify(value, null, 2);
}

async function copyAuditValue(value: string, message: string) {
  if (await writeClipboard(value)) showToast(message, "success", 2000);
  else showToast("Не удалось скопировать в буфер обмена", "error");
}

function openAuditContextMenu(event: MouseEvent, item: AuditEvent) {
  const entity = item.entity_name || item.entity_id || item.entity_type;
  setContextMenuActions(event, [
    {
      label: "Фильтровать по пользователю",
      disabled: !item.actor_username,
      run: () => {
        auditFilter.value = item.actor_username || "";
      },
    },
    {
      label: "Фильтровать по действию",
      run: () => {
        auditFilter.value = item.action;
      },
    },
    {
      label: "Фильтровать по сущности",
      run: () => {
        auditFilter.value = entity;
      },
    },
    {
      label: "Копировать событие JSON",
      run: () => copyAuditValue(JSON.stringify(item, null, 2), "Событие аудита скопировано"),
    },
  ]);
}

onMounted(() => {
  void guarded(refreshAuditEvents);
});
</script>

<template>
  <section class="view-grid overview-grid audit-grid page-fill">
    <div class="metric-panel">
      <span>Всего</span>
      <strong>{{ metric(auditSummary?.total) }}</strong>
      <small v-if="lastEventAt">последнее: {{ shortDate(lastEventAt) }}</small>
    </div>
    <div class="metric-panel">
      <span>За 24ч</span>
      <strong>{{ metric(auditSummary?.last_24h) }}</strong>
    </div>
    <div class="metric-panel" :class="{ 'metric-warning': (auditSummary?.failed ?? 0) > 0 }">
      <span>Ошибки</span>
      <strong>{{ metric(auditSummary?.failed) }}</strong>
      <small>события *.failed</small>
    </div>
    <div class="metric-panel">
      <span>Уникальных авторов</span>
      <strong>{{ metric(auditSummary?.actors) }}</strong>
    </div>

    <AppTablePanel
      class="wide audit-table-panel"
      :items="auditEvents"
      :total="auditSummary?.total"
      :colspan="6"
      :reset-key="auditFilter"
      unit="событий"
    >
      <template #title>
        <strong>Аудит</strong>
        <span class="list-count">{{ auditEvents.length }}</span>
      </template>
      <template #filters>
        <input
          v-model="auditFilter"
          class="filter-input filter-search"
          type="search"
          placeholder="Поиск по аудиту"
          aria-label="Поиск событий аудита"
        />
      </template>
      <template #head>
        <th>Время</th>
        <th>Пользователь</th>
        <th>Действие</th>
        <th>Сущность</th>
        <th>Адрес</th>
        <th>Детали</th>
      </template>
      <template #default="{ rows }">
        <tr v-for="item in rows" :key="item.id" tabindex="0" @contextmenu="openAuditContextMenu($event, item)">
          <td data-label="Время">
            <strong>{{ shortDate(item.created_at) || "-" }}</strong>
            <small>{{ item.created_at }}</small>
          </td>
          <td data-label="Пользователь">
            <strong>{{ item.actor_username || "-" }}</strong>
            <small v-if="item.actor_user_id">ID {{ item.actor_user_id }}</small>
          </td>
          <td data-label="Действие">
            <span class="inline-status">{{ item.action }}</span>
          </td>
          <td data-label="Сущность">
            <strong>{{ item.entity_name || item.entity_id || "-" }}</strong>
            <small
              >{{ item.entity_type }}<template v-if="item.entity_id"> / {{ item.entity_id }}</template></small
            >
          </td>
          <td data-label="Адрес">
            <strong>{{ item.remote_addr || "-" }}</strong>
            <small>{{ item.user_agent || "" }}</small>
          </td>
          <td class="audit-details-cell" data-label="Детали">
            <AppTooltip :text="detailsTooltip(item.details)" placement="bottom">
              <span class="audit-details-text">{{ detailsText(item.details) }}</span>
            </AppTooltip>
          </td>
        </tr>
      </template>
      <template #empty>
        {{ auditFilter.trim() ? "Не найдено" : "Событий аудита пока нет" }}
      </template>
      <template #footer-actions>
        <button
          v-if="auditHasMore"
          class="text-button compact-action"
          type="button"
          :disabled="auditLoadingMore"
          @click="guarded(loadMoreAuditEvents)"
        >
          {{ auditLoadingMore ? "Загрузка…" : "Загрузить ещё" }}
        </button>
      </template>
    </AppTablePanel>
  </section>
</template>
