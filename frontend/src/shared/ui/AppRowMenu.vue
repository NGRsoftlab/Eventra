<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref } from "vue";
import { MoreHorizontal } from "lucide-vue-next";

export type RowMenuItem = {
  value: string;
  label: string;
  disabled?: boolean;
  danger?: boolean;
};

const props = withDefaults(
  defineProps<{
    items: RowMenuItem[];
    ariaLabel?: string;
    icon?: unknown;
  }>(),
  {
    ariaLabel: "Действия",
    icon: () => MoreHorizontal,
  }
);

const emit = defineEmits<{
  select: [value: string];
}>();

const open = ref(false);
const root = ref<HTMLElement | null>(null);
const menu = ref<HTMLElement | null>(null);
const menuStyle = ref<Record<string, string>>({});

type RowMenuElement = HTMLElement & {
  appRowMenuItems?: () => RowMenuItem[];
  appRowMenuSelect?: (value: string) => void;
};

// Таблица лежит в панели с overflow: hidden, поэтому меню телепортируется в body
// и позиционируется вручную — иначе у нижних строк оно обрезается.
function updateMenuPosition() {
  if (!root.value) return;
  const rect = root.value.getBoundingClientRect();
  const gap = 6;
  const viewportPadding = 8;
  const width = Math.min(220, window.innerWidth - viewportPadding * 2);
  const left = Math.min(Math.max(rect.right - width, viewportPadding), window.innerWidth - width - viewportPadding);
  const below = window.innerHeight - rect.bottom - gap - viewportPadding;
  const above = rect.top - gap - viewportPadding;
  const openUp = below < 160 && above > below;

  menuStyle.value = openUp
    ? { left: `${left}px`, bottom: `${window.innerHeight - rect.top + gap}px`, width: `${width}px` }
    : { left: `${left}px`, top: `${rect.bottom + gap}px`, width: `${width}px` };
}

function bindPositionListeners() {
  window.addEventListener("resize", updateMenuPosition);
  window.addEventListener("scroll", updateMenuPosition, true);
}

function unbindPositionListeners() {
  window.removeEventListener("resize", updateMenuPosition);
  window.removeEventListener("scroll", updateMenuPosition, true);
}

function close() {
  open.value = false;
  unbindPositionListeners();
}

async function show() {
  open.value = true;
  await nextTick();
  updateMenuPosition();
  bindPositionListeners();
}

function toggle() {
  if (open.value) close();
  else void show();
}

function focusTrigger() {
  if (menu.value?.contains(document.activeElement)) root.value?.querySelector<HTMLElement>("button")?.focus();
}

function choose(item: RowMenuItem) {
  if (item.disabled) return;
  focusTrigger();
  close();
  emit("select", item.value);
}

function handleDocumentPointerDown(event: PointerEvent) {
  const target = event.target as Node;
  if (root.value?.contains(target) || menu.value?.contains(target)) return;
  close();
}

function handleKeydown(event: KeyboardEvent) {
  if (event.key !== "Escape" || !open.value) return;
  event.preventDefault();
  event.stopPropagation();
  focusTrigger();
  close();
}

document.addEventListener("pointerdown", handleDocumentPointerDown);
document.addEventListener("keydown", handleKeydown, true);

onMounted(() => {
  const element = root.value as RowMenuElement | null;
  if (!element) return;
  element.appRowMenuItems = () => props.items;
  element.appRowMenuSelect = (value) => {
    const item = props.items.find((entry) => entry.value === value);
    if (item) choose(item);
  };
});

onBeforeUnmount(() => {
  const element = root.value as RowMenuElement | null;
  if (element) {
    delete element.appRowMenuItems;
    delete element.appRowMenuSelect;
  }
  document.removeEventListener("pointerdown", handleDocumentPointerDown);
  document.removeEventListener("keydown", handleKeydown, true);
  unbindPositionListeners();
});
</script>

<template>
  <span ref="root" class="app-row-menu">
    <button class="icon-button" type="button" :aria-label="props.ariaLabel" :aria-expanded="open" @click.stop="toggle">
      <component :is="props.icon" :size="16" />
    </button>
    <Teleport to="body">
      <Transition name="app-menu">
        <div v-if="open" ref="menu" class="app-select-menu app-row-menu-list" :style="menuStyle" @pointerdown.stop>
          <button
            v-for="item in props.items"
            :key="item.value"
            class="app-select-option"
            :class="{ danger: item.danger }"
            type="button"
            :disabled="item.disabled"
            @click.stop="choose(item)"
          >
            {{ item.label }}
          </button>
        </div>
      </Transition>
    </Teleport>
  </span>
</template>
