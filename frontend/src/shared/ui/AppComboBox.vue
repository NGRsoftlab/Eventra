<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from "vue";
import { ChevronDown, Plus } from "lucide-vue-next";

const props = withDefaults(
  defineProps<{
    modelValue: string;
    options: string[];
    disabled?: boolean;
    placeholder?: string;
    ariaLabel?: string;
    allowCreate?: boolean;
    emptyLabel?: string;
  }>(),
  {
    disabled: false,
    placeholder: "",
    allowCreate: true,
    emptyLabel: "ничего не нашлось",
  }
);

const emit = defineEmits<{
  "update:modelValue": [value: string];
}>();

const open = ref(false);
const root = ref<HTMLElement | null>(null);
const menu = ref<HTMLElement | null>(null);
const field = ref<HTMLInputElement | null>(null);
const menuStyle = ref<Record<string, string>>({});
const menuDirection = ref<"down" | "up">("down");
const highlighted = ref(-1);

const query = computed(() => props.modelValue.trim());

const visibleOptions = computed(() => {
  const needle = query.value.toLowerCase();
  if (!needle) return props.options;
  return props.options.filter((option) => option.toLowerCase().includes(needle));
});

const exactMatch = computed(() => props.options.some((option) => option.toLowerCase() === query.value.toLowerCase()));

const canCreate = computed(() => props.allowCreate && query.value !== "" && !exactMatch.value);

function updateMenuPosition() {
  if (!root.value) return;
  const rect = root.value.getBoundingClientRect();
  const gap = 6;
  const viewportPadding = 8;
  const width = Math.min(Math.max(180, rect.width), window.innerWidth - viewportPadding * 2);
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

async function show() {
  if (props.disabled) return;
  open.value = true;
  highlighted.value = -1;
  await nextTick();
  updateMenuPosition();
  bindPositionListeners();
}

function close() {
  open.value = false;
  highlighted.value = -1;
  unbindPositionListeners();
}

function toggle() {
  if (open.value) close();
  else void show();
  field.value?.focus();
}

function choose(option: string) {
  emit("update:modelValue", option);
  close();
  field.value?.focus();
}

function onInput(event: Event) {
  emit("update:modelValue", (event.target as HTMLInputElement).value);
  highlighted.value = -1;
  if (!open.value) void show();
  else void nextTick(updateMenuPosition);
}

function move(step: number) {
  const total = visibleOptions.value.length;
  if (!total) return;
  const next = highlighted.value + step;
  highlighted.value = next < 0 ? total - 1 : next % total;
}

function onKeydown(event: KeyboardEvent) {
  if (props.disabled) return;
  if (event.key === "Escape") {
    if (open.value) event.preventDefault();
    close();
    return;
  }
  if (event.key === "ArrowDown" || event.key === "ArrowUp") {
    event.preventDefault();
    if (!open.value) {
      void show();
      return;
    }
    move(event.key === "ArrowDown" ? 1 : -1);
    return;
  }
  if (event.key === "Enter" && open.value) {
    event.preventDefault();
    const option = visibleOptions.value[highlighted.value];
    if (option) choose(option);
    else close();
  }
}

function handleDocumentPointerDown(event: PointerEvent) {
  const target = event.target as Node;
  if (root.value?.contains(target) || menu.value?.contains(target)) return;
  close();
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
  <div ref="root" class="app-select app-combo-select" :class="{ open, disabled }">
    <div class="app-combo-field">
      <input
        ref="field"
        :value="modelValue"
        :disabled="disabled"
        :aria-label="ariaLabel || placeholder"
        :placeholder="placeholder"
        autocomplete="off"
        spellcheck="false"
        role="combobox"
        :aria-expanded="open"
        @input="onInput"
        @focus="show"
        @keydown="onKeydown"
      />
      <button
        class="app-combo-toggle"
        type="button"
        tabindex="-1"
        :disabled="disabled"
        :aria-label="ariaLabel || placeholder"
        @click="toggle"
      >
        <ChevronDown class="app-select-chevron" :size="16" />
      </button>
    </div>
    <Teleport to="body">
      <Transition name="app-menu">
        <div
          v-if="open"
          ref="menu"
          class="app-select-menu app-combo-menu"
          :class="menuDirection"
          :style="menuStyle"
          @pointerdown.stop
        >
          <p v-if="canCreate" class="app-combo-note"><Plus :size="12" /> создастся новое значение «{{ query }}»</p>
          <p v-if="!visibleOptions.length" class="app-combo-note">{{ emptyLabel }}</p>
          <button
            v-for="(option, index) in visibleOptions"
            :key="option"
            class="app-select-option"
            :class="{ active: option === modelValue, highlighted: index === highlighted }"
            type="button"
            @click="choose(option)"
          >
            {{ option }}
          </button>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>
