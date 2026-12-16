<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from "vue";
import { ChevronDown } from "lucide-vue-next";

export type AppSelectValue = string | number | null | undefined;
export type AppSelectOption = {
  value: AppSelectValue;
  label: string;
  disabled?: boolean;
};

const props = withDefaults(
  defineProps<{
    modelValue: AppSelectValue;
    options: AppSelectOption[];
    disabled?: boolean;
    placeholder?: string;
    ariaLabel?: string;
  }>(),
  {
    disabled: false,
    placeholder: "Выбрать",
  }
);

const emit = defineEmits<{
  "update:modelValue": [value: AppSelectValue];
  change: [value: AppSelectValue];
}>();

const open = ref(false);
const root = ref<HTMLElement | null>(null);
const menu = ref<HTMLElement | null>(null);
const menuStyle = ref<Record<string, string>>({});
const menuDirection = ref<"down" | "up">("down");

const selectedOption = computed(() => props.options.find((item) => item.value === props.modelValue));
const selectedLabel = computed(() => selectedOption.value?.label || props.placeholder);

function updateMenuPosition() {
  if (!root.value) return;
  const rect = root.value.getBoundingClientRect();
  const gap = 6;
  const viewportPadding = 8;
  const desiredWidth = Math.max(160, rect.width);
  const width = Math.min(desiredWidth, window.innerWidth - viewportPadding * 2);
  const left = Math.min(Math.max(rect.left, viewportPadding), window.innerWidth - width - viewportPadding);
  const below = window.innerHeight - rect.bottom - gap - viewportPadding;
  const above = rect.top - gap - viewportPadding;
  const openUp = below < 180 && above > below;
  const maxHeight = Math.max(
    140,
    Math.min(280, Math.floor((openUp ? above : below) || 180), Math.floor(window.innerHeight * 0.42))
  );

  menuDirection.value = openUp ? "up" : "down";
  menuStyle.value = openUp
    ? {
        left: `${left}px`,
        bottom: `${window.innerHeight - rect.top + gap}px`,
        width: `${width}px`,
        maxHeight: `${maxHeight}px`,
      }
    : {
        left: `${left}px`,
        top: `${rect.bottom + gap}px`,
        width: `${width}px`,
        maxHeight: `${maxHeight}px`,
      };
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
  if (props.disabled) return;
  open.value = true;
  await nextTick();
  updateMenuPosition();
  bindPositionListeners();
}

function toggle() {
  if (props.disabled) return;
  if (open.value) close();
  else void show();
}

function choose(option: AppSelectOption) {
  if (option.disabled) return;
  emit("update:modelValue", option.value);
  emit("change", option.value);
  close();
}

function handleDocumentPointerDown(event: PointerEvent) {
  const target = event.target as Node;
  if (root.value?.contains(target) || menu.value?.contains(target)) return;
  close();
}

function handleKeydown(event: KeyboardEvent) {
  if (props.disabled) return;
  if (event.key === "Escape") {
    if (open.value) event.preventDefault();
    close();
    return;
  }
  if (event.key === "Enter" || event.key === " ") {
    event.preventDefault();
    toggle();
  }
}

document.addEventListener("pointerdown", handleDocumentPointerDown);
watch(
  () => props.disabled,
  (disabled) => {
    if (disabled) close();
  }
);

onBeforeUnmount(() => {
  document.removeEventListener("pointerdown", handleDocumentPointerDown);
  unbindPositionListeners();
});
</script>

<template>
  <div ref="root" class="app-select" :class="{ open, disabled }">
    <button
      class="app-select-button"
      type="button"
      :aria-label="ariaLabel || placeholder"
      :aria-expanded="open"
      :disabled="disabled"
      @click="toggle"
      @keydown="handleKeydown"
    >
      <span>{{ selectedLabel }}</span>
      <ChevronDown class="app-select-chevron" :size="16" />
    </button>
    <Teleport to="body">
      <Transition name="app-menu">
        <div v-if="open" ref="menu" class="app-select-menu" :class="menuDirection" :style="menuStyle" @pointerdown.stop>
          <button
            v-for="option in options"
            :key="`${option.value}`"
            class="app-select-option"
            :class="{ active: option.value === modelValue }"
            type="button"
            :disabled="option.disabled"
            @click="choose(option)"
          >
            {{ option.label }}
          </button>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>
