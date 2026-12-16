<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref } from "vue";
import { Smile } from "lucide-vue-next";
import { Picker } from "emoji-picker-element";
import type { EmojiClickEvent } from "emoji-picker-element/shared";
import ru from "emoji-picker-element/i18n/ru_RU";
import dataSource from "emoji-picker-element-data/ru/cldr/data.json?url";

const props = withDefaults(
  defineProps<{
    ariaLabel?: string;
    disabled?: boolean;
  }>(),
  {
    ariaLabel: "Смайлики",
  }
);

const emit = defineEmits<{
  select: [emoji: string];
}>();

const PANEL_WIDTH = 352;
const PANEL_HEIGHT = 400;

const open = ref(false);
const root = ref<HTMLElement | null>(null);
const panel = ref<HTMLElement | null>(null);
const panelStyle = ref<Record<string, string>>({});

let picker: Picker | null = null;

function ensurePicker() {
  if (!picker) {
    picker = new Picker({ locale: "ru", dataSource, i18n: ru });
    picker.addEventListener("emoji-click", choose);
  }
  return picker;
}

// Панель телепортируется в body и позиционируется руками: композер прижат к низу
// экрана, поэтому по умолчанию она раскрывается вверх от кнопки.
function updatePosition() {
  if (!root.value) return;
  const rect = root.value.getBoundingClientRect();
  const gap = 8;
  const margin = 8;
  const width = Math.min(PANEL_WIDTH, window.innerWidth - margin * 2);
  const left = Math.min(Math.max(rect.right - width, margin), window.innerWidth - width - margin);
  const above = rect.top - gap - margin;
  const below = window.innerHeight - rect.bottom - gap - margin;
  const openUp = above >= below;
  const height = Math.min(PANEL_HEIGHT, Math.max(openUp ? above : below, 200));

  panelStyle.value = openUp
    ? {
        left: `${left}px`,
        bottom: `${window.innerHeight - rect.top + gap}px`,
        width: `${width}px`,
        height: `${height}px`,
      }
    : {
        left: `${left}px`,
        top: `${rect.bottom + gap}px`,
        width: `${width}px`,
        height: `${height}px`,
      };
}

function bindPositionListeners() {
  window.addEventListener("resize", updatePosition);
  window.addEventListener("scroll", updatePosition, true);
}

function unbindPositionListeners() {
  window.removeEventListener("resize", updatePosition);
  window.removeEventListener("scroll", updatePosition, true);
}

function close() {
  open.value = false;
  unbindPositionListeners();
}

async function show() {
  if (props.disabled) return;
  open.value = true;
  await nextTick();
  updatePosition();
  panel.value?.appendChild(ensurePicker());
  bindPositionListeners();
}

function toggle() {
  if (open.value) close();
  else void show();
}

// Панель не закрывается после выбора: подряд обычно ставят несколько смайликов.
function choose(event: EmojiClickEvent) {
  const emoji = event.detail.unicode;
  if (emoji) emit("select", emoji);
}

function handleDocumentPointerDown(event: PointerEvent) {
  const target = event.target as Node;
  if (root.value?.contains(target) || panel.value?.contains(target)) return;
  close();
}

function handleKeydown(event: KeyboardEvent) {
  if (event.key === "Escape") close();
}

document.addEventListener("pointerdown", handleDocumentPointerDown);
document.addEventListener("keydown", handleKeydown);

onBeforeUnmount(() => {
  document.removeEventListener("pointerdown", handleDocumentPointerDown);
  document.removeEventListener("keydown", handleKeydown);
  unbindPositionListeners();
  picker?.removeEventListener("emoji-click", choose);
});
</script>

<template>
  <span ref="root" class="app-emoji-picker">
    <button
      class="app-emoji-trigger"
      type="button"
      :aria-label="props.ariaLabel"
      :title="props.ariaLabel"
      :aria-expanded="open"
      :disabled="props.disabled"
      @click.stop="toggle"
    >
      <Smile :size="18" />
    </button>
    <Teleport to="body">
      <Transition name="app-menu">
        <div v-if="open" ref="panel" class="app-emoji-panel" :style="panelStyle" @pointerdown.stop></div>
      </Transition>
    </Teleport>
  </span>
</template>
