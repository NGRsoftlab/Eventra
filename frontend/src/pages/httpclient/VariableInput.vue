<script setup lang="ts">
// A plain text input that offers the known variables as soon as "{{" is typed.
// The list is positioned with fixed coordinates like AppSelect, because the
// rows it is used in live inside scrollable containers that would clip it.
import { computed, onBeforeUnmount, nextTick, ref } from "vue";
import { placeholderTail } from "./variables";

const props = defineProps<{
  modelValue: string;
  variables: string[];
  placeholder?: string;
  ariaLabel?: string;
}>();

const emit = defineEmits<{
  "update:modelValue": [value: string];
  change: [];
  paste: [event: ClipboardEvent];
}>();

const field = ref<HTMLInputElement | null>(null);
const open = ref(false);
const prefix = ref("");
const openerIndex = ref(-1);
const activeIndex = ref(0);
const menuStyle = ref<Record<string, string>>({});

const matches = computed(() => {
  if (!open.value) return [];
  const needle = prefix.value.toLowerCase();
  return props.variables.filter((name) => name.toLowerCase().startsWith(needle)).slice(0, 8);
});

const visible = computed(() => open.value && matches.value.length > 0);

function updatePosition() {
  const input = field.value;
  if (!input) return;
  const rect = input.getBoundingClientRect();
  const gap = 4;
  const padding = 8;
  const width = Math.min(Math.max(180, rect.width), window.innerWidth - padding * 2);
  const left = Math.min(Math.max(rect.left, padding), window.innerWidth - width - padding);
  const below = window.innerHeight - rect.bottom - gap - padding;
  const openUp = below < 160 && rect.top > below;
  menuStyle.value = openUp
    ? { left: `${left}px`, bottom: `${window.innerHeight - rect.top + gap}px`, width: `${width}px` }
    : { left: `${left}px`, top: `${rect.bottom + gap}px`, width: `${width}px` };
}

// The opener is the last "{{" before the caret with no brace between it and
// the caret, so "{{to|" suggests while "{{token}} |" does not.
function detect() {
  const input = field.value;
  if (!input) return close();
  const caret = input.selectionStart ?? 0;
  const before = input.value.slice(0, caret);
  const index = before.lastIndexOf("{{");
  if (index < 0) return close();
  const between = before.slice(index + 2);
  if (/[{}]/.test(between)) return close();

  openerIndex.value = index;
  prefix.value = between;
  activeIndex.value = 0;
  if (!open.value) {
    open.value = true;
    bindListeners();
  }
  updatePosition();
}

function close() {
  if (!open.value) return;
  open.value = false;
  openerIndex.value = -1;
  prefix.value = "";
  unbindListeners();
}

function bindListeners() {
  window.addEventListener("resize", updatePosition);
  window.addEventListener("scroll", updatePosition, true);
}

function unbindListeners() {
  window.removeEventListener("resize", updatePosition);
  window.removeEventListener("scroll", updatePosition, true);
}

function onInput(event: Event) {
  emit("update:modelValue", (event.target as HTMLInputElement).value);
  detect();
}

function apply(name: string) {
  const input = field.value;
  if (!input || openerIndex.value < 0) return;
  const caret = input.selectionStart ?? input.value.length;
  // Whatever is left of the placeholder after the caret is replaced too.
  const end = caret + placeholderTail(input.value, caret);
  const next = `${input.value.slice(0, openerIndex.value)}{{${name}}}${input.value.slice(end)}`;
  const position = openerIndex.value + name.length + 4;
  close();
  emit("update:modelValue", next);
  emit("change");
  void nextTick(() => {
    input.focus();
    input.setSelectionRange(position, position);
  });
}

function onKeydown(event: KeyboardEvent) {
  if (!visible.value) return;
  const total = matches.value.length;
  if (event.key === "ArrowDown") {
    activeIndex.value = (activeIndex.value + 1) % total;
    event.preventDefault();
  } else if (event.key === "ArrowUp") {
    activeIndex.value = (activeIndex.value - 1 + total) % total;
    event.preventDefault();
  } else if (event.key === "Enter" || event.key === "Tab") {
    // Also keeps Enter from submitting the surrounding form.
    apply(matches.value[activeIndex.value]);
    event.preventDefault();
  } else if (event.key === "Escape") {
    close();
    event.preventDefault();
  }
}

onBeforeUnmount(unbindListeners);
</script>

<template>
  <div class="variable-input">
    <input
      ref="field"
      :value="modelValue"
      :placeholder="placeholder"
      :aria-label="ariaLabel"
      spellcheck="false"
      @input="onInput"
      @keydown="onKeydown"
      @click="detect"
      @blur="close"
      @change="emit('change')"
      @paste="emit('paste', $event)"
    />
    <Transition name="app-menu">
      <div v-if="visible" class="variable-suggest" :style="menuStyle">
        <button
          v-for="(name, index) in matches"
          :key="name"
          class="variable-suggest-option"
          :class="{ active: index === activeIndex }"
          type="button"
          @mousedown.prevent="apply(name)"
        >
          {{ name }}
        </button>
      </div>
    </Transition>
  </div>
</template>
