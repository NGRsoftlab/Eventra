<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref } from "vue";
import { Plus, X } from "lucide-vue-next";
import AppTooltip from "./AppTooltip.vue";

export type AppTagOption = {
  value: string;
  label: string;
};

const props = withDefaults(
  defineProps<{
    modelValue: string[];
    options: AppTagOption[];
    disabled?: boolean;
    placeholder?: string;
    addLabel?: string;
    removeLabel?: string;
    ariaLabel?: string;
  }>(),
  {
    disabled: false,
    placeholder: "Ничего не выбрано",
    addLabel: "Добавить",
    removeLabel: "Убрать",
  }
);

const emit = defineEmits<{ "update:modelValue": [value: string[]] }>();

const open = ref(false);
const root = ref<HTMLElement | null>(null);
const menu = ref<HTMLElement | null>(null);
const menuStyle = ref<Record<string, string>>({});

const selected = computed(() => props.options.filter((option) => props.modelValue.includes(option.value)));
const available = computed(() => props.options.filter((option) => !props.modelValue.includes(option.value)));

function updateMenuPosition() {
  if (!root.value) return;
  const rect = root.value.getBoundingClientRect();
  const gap = 6;
  const padding = 8;
  const width = Math.min(Math.max(160, rect.width), window.innerWidth - padding * 2);
  const left = Math.min(Math.max(rect.left, padding), window.innerWidth - width - padding);
  menuStyle.value = {
    left: `${left}px`,
    top: `${rect.bottom + gap}px`,
    width: `${width}px`,
    maxHeight: `${Math.max(140, Math.min(280, window.innerHeight - rect.bottom - gap - padding))}px`,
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

async function toggleMenu() {
  if (props.disabled) return;
  if (open.value) {
    close();
    return;
  }
  open.value = true;
  await nextTick();
  updateMenuPosition();
  bindPositionListeners();
}

function add(value: string) {
  if (props.disabled || props.modelValue.includes(value)) return;
  emit("update:modelValue", [...props.modelValue, value]);
  if (available.value.length <= 1) close();
}

function remove(value: string) {
  if (props.disabled) return;
  emit(
    "update:modelValue",
    props.modelValue.filter((item) => item !== value)
  );
}

function handleDocumentPointerDown(event: PointerEvent) {
  const target = event.target as Node;
  if (root.value?.contains(target) || menu.value?.contains(target)) return;
  close();
}

document.addEventListener("pointerdown", handleDocumentPointerDown);

onBeforeUnmount(() => {
  document.removeEventListener("pointerdown", handleDocumentPointerDown);
  unbindPositionListeners();
});
</script>

<template>
  <div ref="root" class="tag-input tag-picker" :class="{ disabled }">
    <span v-for="option in selected" :key="option.value" class="source-group-tag">
      {{ option.label }}
      <AppTooltip :text="removeLabel">
        <button type="button" :disabled="disabled" @click="remove(option.value)">
          <X :size="13" />
        </button>
      </AppTooltip>
    </span>
    <span v-if="selected.length === 0" class="tag-picker-placeholder">{{ placeholder }}</span>
    <button
      v-if="available.length > 0"
      class="tag-picker-add"
      type="button"
      :aria-label="ariaLabel || addLabel"
      :aria-expanded="open"
      :disabled="disabled"
      @click="toggleMenu"
    >
      <Plus :size="13" />
      {{ addLabel }}
    </button>
    <Teleport to="body">
      <Transition name="app-menu">
        <div v-if="open" ref="menu" class="app-select-menu" :style="menuStyle" @pointerdown.stop>
          <button
            v-for="option in available"
            :key="option.value"
            class="app-select-option"
            type="button"
            @click="add(option.value)"
          >
            {{ option.label }}
          </button>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>
