<script setup lang="ts" generic="T">
import { computed, ref, watch } from "vue";
import { ChevronLeft, ChevronRight } from "lucide-vue-next";
import AppSelect, { type AppSelectValue } from "./AppSelect.vue";
import AppTableToolbar from "./AppTableToolbar.vue";
import { useAutoPageSize } from "./useAutoPageSize";

const props = withDefaults(
  defineProps<{
    items: T[];
    colspan: number;
    total?: number;
    rows?: number;
    resetKey?: string | number | boolean;
    tableClass?: string;
    unit?: string;
    hidePager?: boolean;
  }>(),
  {
    unit: "записей",
  }
);

const page = ref(1);
const pageSizeChoice = ref<number | "auto">(props.rows ?? "auto");
const panel = ref<HTMLElement | null>(null);
const scroll = ref<HTMLElement | null>(null);
const { pageSize: autoPageSize } = useAutoPageSize({ panel, scroll });
const pageSize = computed(() => (pageSizeChoice.value === "auto" ? autoPageSize.value : pageSizeChoice.value));
const pageSizeOptions = computed(() => [
  { value: "auto", label: "Авто" },
  ...[...new Set([8, 12, 16, 24, 32, 50, ...(props.rows ? [props.rows] : [])])]
    .sort((left, right) => left - right)
    .map((size) => ({ value: String(size), label: String(size) })),
]);

const pageCount = computed(() => Math.max(1, Math.ceil(props.items.length / pageSize.value)));
const currentPage = computed(() => Math.min(Math.max(1, page.value), pageCount.value));
const pageItems = computed(() => {
  const count = pageCount.value;
  const current = currentPage.value;
  const pages = new Set<number>([1, count]);
  for (let value = current - 1; value <= current + 1; value++) {
    if (value >= 1 && value <= count) pages.add(value);
  }
  if (current <= 3) {
    for (let value = 2; value <= Math.min(4, count); value++) pages.add(value);
  }
  if (current >= count - 2) {
    for (let value = Math.max(1, count - 3); value < count; value++) pages.add(value);
  }
  const sorted = [...pages].sort((left, right) => left - right);
  const items: Array<number | string> = [];
  sorted.forEach((value, index) => {
    const previous = sorted[index - 1];
    if (previous && value - previous > 1) items.push(`gap-${previous}`);
    items.push(value);
  });
  return items;
});
const pageRows = computed(() => {
  const start = (currentPage.value - 1) * pageSize.value;
  return props.items.slice(start, start + pageSize.value);
});
const rangeFrom = computed(() => (props.items.length === 0 ? 0 : (currentPage.value - 1) * pageSize.value + 1));
const rangeTo = computed(() => Math.min(props.items.length, currentPage.value * pageSize.value));
const summary = computed(() => {
  if (props.items.length === 0) return `0 ${props.unit}`;
  const total = props.total !== undefined && props.total !== props.items.length ? ` (из ${props.total})` : "";
  return `${rangeFrom.value}–${rangeTo.value} из ${props.items.length} ${props.unit}${total}`;
});

watch(
  () => props.rows,
  (rows) => {
    pageSizeChoice.value = rows ?? "auto";
  }
);

watch(pageSize, (next, previous) => {
  const first = (Math.max(1, page.value) - 1) * previous;
  page.value = Math.floor(first / Math.max(1, next)) + 1;
});

watch(pageCount, (count) => {
  if (page.value > count) page.value = count;
});

watch(
  () => props.resetKey,
  () => {
    page.value = 1;
  }
);

function changePageSize(value: AppSelectValue) {
  pageSizeChoice.value = value === "auto" ? "auto" : Number(value);
}

function goToPage(value: number) {
  page.value = value;
}

function previousPage() {
  if (currentPage.value > 1) page.value = currentPage.value - 1;
}

function nextPage() {
  if (currentPage.value < pageCount.value) page.value = currentPage.value + 1;
}

defineExpose({ pageSize, currentPage, pageCount });
</script>

<template>
  <div class="table-stack">
    <AppTableToolbar v-if="$slots.title || $slots.filters || $slots.actions">
      <template #title>
        <slot name="title" />
      </template>
      <template #filters>
        <slot name="filters" />
      </template>
      <template #actions>
        <slot name="actions" />
      </template>
    </AppTableToolbar>
    <slot name="toolbar" />
    <div ref="panel" class="table-panel data-table-panel">
      <div ref="scroll" class="data-table-scroll">
        <table :class="tableClass">
          <thead>
            <tr>
              <slot name="head" />
            </tr>
          </thead>
          <tbody>
            <slot :rows="pageRows" :page-size="pageSize" />
            <tr v-if="items.length === 0" class="data-table-empty-row">
              <td :colspan="colspan">
                <div class="empty-state">
                  <slot name="empty">Ничего не найдено</slot>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-if="!hidePager" class="list-footer table-pager">
        <div class="table-pager-settings">
          <div class="table-page-size">
            <span>Строк</span>
            <AppSelect
              class="table-page-size-select"
              :model-value="String(pageSizeChoice)"
              :options="pageSizeOptions"
              aria-label="Строк на странице"
              @update:model-value="changePageSize"
            />
          </div>
          <span class="table-pager-summary">
            <slot name="summary">{{ summary }}</slot>
          </span>
          <slot name="footer-actions" />
        </div>
        <nav class="table-pagination" aria-label="Страницы">
          <button
            class="table-page-arrow"
            type="button"
            aria-label="Предыдущая страница"
            :disabled="currentPage === 1"
            @click="previousPage"
          >
            <ChevronLeft :size="16" />
          </button>
          <template v-for="item in pageItems" :key="item">
            <span v-if="typeof item === 'string'" class="table-page-gap" aria-hidden="true">…</span>
            <button
              v-else
              class="table-page-number"
              :class="{ active: item === currentPage }"
              type="button"
              :aria-label="`Страница ${item}`"
              :aria-current="item === currentPage ? 'page' : undefined"
              @click="goToPage(item)"
            >
              {{ item }}
            </button>
          </template>
          <button
            class="table-page-arrow"
            type="button"
            aria-label="Следующая страница"
            :disabled="currentPage === pageCount"
            @click="nextPage"
          >
            <ChevronRight :size="16" />
          </button>
        </nav>
      </div>
    </div>
  </div>
</template>
