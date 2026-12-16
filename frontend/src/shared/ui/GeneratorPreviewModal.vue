<script setup lang="ts">
import { computed, ref } from "vue";
import { RefreshCcw, X } from "lucide-vue-next";
import type { GeneratorPreviewResponse } from "../api/types";
import AppTooltip from "./AppTooltip.vue";
import { useModalDialog } from "./useModalDialog";

const props = defineProps<{
  preview: GeneratorPreviewResponse | null;
  stats: {
    sizes: number[];
    total: number;
    max: number;
    average: number;
    oversized: number;
    limit: number;
    limitConfigured: boolean;
    limitEnforced: boolean;
  };
}>();

const emit = defineEmits<{
  close: [];
  refresh: [];
}>();

const dialog = ref<HTMLElement | null>(null);
useModalDialog(dialog, close);

const compatibleOnly = ref(false);
const visibleItems = computed(() => {
  const items = props.preview?.items || [];
  return items
    .map((item, index) => ({ item, index }))
    .filter(
      ({ index }) => !compatibleOnly.value || props.stats.limit <= 0 || props.stats.sizes[index] <= props.stats.limit
    );
});

function close() {
  emit("close");
}

function refresh() {
  emit("refresh");
}

function formatBytes(bytes: number) {
  if (bytes < 1024) return `${bytes} B`;
  return `${(bytes / 1024).toFixed(2)} KiB`;
}

function isUDPRisk(bytes: number) {
  return props.stats.limit > 0 && bytes > props.stats.limit;
}

function limitLabel() {
  if (props.stats.limitEnforced) return `настроенного UDP-лимита ${props.stats.limit} B`;
  if (props.stats.limitConfigured) return `ориентира ${props.stats.limit} B и уйдут с IP-фрагментацией`;
  return `безопасного размера UDP ${props.stats.limit} B`;
}

function previewSizeTitle(bytes: number) {
  if (props.stats.limit <= 0) return "Размер payload";
  if (bytes > props.stats.limit) {
    if (props.stats.limitEnforced) return `Больше настроенного UDP-лимита ${props.stats.limit} B`;
    if (props.stats.limitConfigured) return `Больше ориентира ${props.stats.limit} B, уйдёт целиком с IP-фрагментацией`;
    return `Больше безопасного размера UDP ${props.stats.limit} B`;
  }
  if (props.stats.limitEnforced) return `Укладывается в UDP-лимит ${props.stats.limit} B`;
  if (props.stats.limitConfigured) return `Укладывается в ориентир ${props.stats.limit} B`;
  return `Укладывается в безопасный размер UDP ${props.stats.limit} B`;
}
</script>

<template>
  <Transition name="app-modal" appear>
    <div class="modal-backdrop">
      <section
        ref="dialog"
        class="preview-dialog"
        role="dialog"
        aria-modal="true"
        aria-labelledby="generator-preview-title"
      >
        <header class="preview-dialog-head">
          <h2 id="generator-preview-title">Превью</h2>
          <div v-if="preview" class="preview-dialog-stats">
            <span>{{ preview.items.length }} сэмплов</span>
            <span>средн. {{ formatBytes(stats.average) }}</span>
            <span>макс. {{ formatBytes(stats.max) }}</span>
          </div>
          <div class="preview-dialog-actions">
            <AppTooltip text="Обновить превью">
              <button class="text-button compact-action" type="button" @click="refresh">
                <RefreshCcw :size="15" /> Обновить
              </button>
            </AppTooltip>
            <button class="icon-button modal-close-button" type="button" aria-label="Закрыть превью" @click="close">
              <X :size="17" />
            </button>
          </div>
        </header>

        <div v-if="preview && stats.oversized > 0" class="preview-warning">
          <span>{{ stats.oversized }} сообщений превышают {{ limitLabel() }}.</span>
          <label class="preview-compatible-filter">
            <input v-model="compatibleOnly" type="checkbox" />
            Скрыть превышающие
          </label>
        </div>

        <div v-if="!preview" class="empty-state">Превью еще не построено</div>
        <div v-else class="preview-dialog-body">
          <article v-for="entry in visibleItems" :key="entry.index" class="preview-dialog-item">
            <div class="preview-meta">
              <span>{{ `сэмпл ${entry.index + 1}` }}</span>
              <AppTooltip :text="previewSizeTitle(stats.sizes[entry.index] || 0)">
                <strong :class="{ risky: isUDPRisk(stats.sizes[entry.index] || 0) }">
                  {{ formatBytes(stats.sizes[entry.index] || 0) }}
                </strong>
              </AppTooltip>
            </div>
            <pre>{{ entry.item.payload }}</pre>
          </article>
        </div>
      </section>
    </div>
  </Transition>
</template>
