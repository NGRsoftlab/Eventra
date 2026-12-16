<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref } from "vue";
import { contextRefreshAction } from "./context-menu";

export type ContextMenuItem = {
  value: string;
  label: string;
  hint?: string;
  disabled?: boolean;
  danger?: boolean;
  divider?: boolean;
};

const emit = defineEmits<{ select: [value: string]; close: [] }>();

const open = ref(false);
const items = ref<ContextMenuItem[]>([]);
const menu = ref<HTMLElement | null>(null);
const menuStyle = ref<Record<string, string>>({});
const refreshValue = "__context_refresh__";
let refreshAction: (() => void | Promise<void>) | undefined;

async function show(event: MouseEvent, next: ContextMenuItem[], includeRefresh = true) {
  event.preventDefault();
  refreshAction = includeRefresh ? contextRefreshAction() : undefined;
  items.value = [...next];
  if (refreshAction && !items.value.some((item) => item.label === "Обновить")) {
    if (items.value.length && !items.value[items.value.length - 1].divider) {
      items.value.push({ value: "", label: "", divider: true });
    }
    items.value.push({ value: refreshValue, label: "Обновить" });
  }
  open.value = true;
  menuStyle.value = { left: `${event.clientX}px`, top: `${event.clientY}px`, visibility: "hidden" };
  await nextTick();
  const element = menu.value;
  if (!element) return;
  const padding = 8;
  const rect = element.getBoundingClientRect();
  const left = Math.max(padding, Math.min(event.clientX, window.innerWidth - rect.width - padding));
  const top =
    event.clientY + rect.height + padding > window.innerHeight
      ? Math.max(padding, event.clientY - rect.height)
      : event.clientY;
  menuStyle.value = { left: `${left}px`, top: `${top}px` };
  element.querySelector<HTMLButtonElement>("button:not(:disabled)")?.focus();
}

function close() {
  if (!open.value) return;
  open.value = false;
  emit("close");
}

function choose(item: ContextMenuItem) {
  if (item.disabled || item.divider) return;
  close();
  if (item.value === refreshValue) {
    void refreshAction?.();
    return;
  }
  emit("select", item.value);
}

function handleKeydown(event: KeyboardEvent) {
  if (!open.value || !menu.value) return;
  if (event.key === "Escape") {
    event.preventDefault();
    close();
    return;
  }
  if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
  event.preventDefault();
  const buttons = Array.from(menu.value.querySelectorAll<HTMLButtonElement>("button:not(:disabled)"));
  const index = buttons.indexOf(document.activeElement as HTMLButtonElement);
  const nextIndex =
    event.key === "ArrowDown" ? (index + 1) % buttons.length : (index - 1 + buttons.length) % buttons.length;
  buttons[nextIndex]?.focus();
}

function handlePointerDown(event: PointerEvent) {
  if (open.value && !menu.value?.contains(event.target as Node)) close();
}

document.addEventListener("pointerdown", handlePointerDown, true);
document.addEventListener("keydown", handleKeydown);
window.addEventListener("resize", close);
window.addEventListener("blur", close);
window.addEventListener("scroll", close, true);

onBeforeUnmount(() => {
  document.removeEventListener("pointerdown", handlePointerDown, true);
  document.removeEventListener("keydown", handleKeydown);
  window.removeEventListener("resize", close);
  window.removeEventListener("blur", close);
  window.removeEventListener("scroll", close, true);
});

defineExpose({ show, close });
</script>

<template>
  <Teleport to="body">
    <Transition name="app-menu">
      <div
        v-if="open"
        ref="menu"
        class="app-select-menu app-row-menu-list app-context-menu"
        role="menu"
        :style="menuStyle"
        @contextmenu.prevent
      >
        <template v-for="(item, index) in items" :key="item.divider ? `divider-${index}` : item.value">
          <div v-if="item.divider" class="app-context-menu-divider" role="separator"></div>
          <button
            v-else
            class="app-select-option app-context-menu-option"
            :class="{ danger: item.danger }"
            type="button"
            role="menuitem"
            :disabled="item.disabled"
            @click.stop="choose(item)"
          >
            <span>{{ item.label }}</span>
            <kbd v-if="item.hint">{{ item.hint }}</kbd>
          </button>
        </template>
      </div>
    </Transition>
  </Teleport>
</template>
