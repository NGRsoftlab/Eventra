<script setup lang="ts">
import { ref } from "vue";
import { X } from "lucide-vue-next";
import { useModalDialog } from "./useModalDialog";

export type PromptOptions = {
  title: string;
  label?: string;
  placeholder?: string;
  value?: string;
  confirmLabel?: string;
};

const open = ref(false);
const title = ref("");
const label = ref("");
const placeholder = ref("");
const confirmLabel = ref("ОК");
const value = ref("");
const field = ref<HTMLInputElement | null>(null);
const dialog = ref<HTMLElement | null>(null);
useModalDialog(dialog, () => settle(null));

let resolver: ((result: string | null) => void) | null = null;

// Resolves with the entered text, or null when the dialog is dismissed — the
// same contract as window.prompt, so call sites stay a single await.
function show(options: PromptOptions) {
  resolver?.(null);
  title.value = options.title;
  label.value = options.label || "";
  placeholder.value = options.placeholder || "";
  confirmLabel.value = options.confirmLabel || "ОК";
  value.value = options.value || "";
  open.value = true;
  return new Promise<string | null>((resolve) => {
    resolver = resolve;
  });
}

function settle(result: string | null) {
  open.value = false;
  const resolve = resolver;
  resolver = null;
  resolve?.(result);
}

defineExpose({ show });
</script>

<template>
  <Transition name="app-modal">
    <div v-if="open" class="modal-backdrop app-prompt-backdrop">
      <form
        ref="dialog"
        class="orchestration-config-dialog app-prompt-dialog"
        role="dialog"
        aria-modal="true"
        aria-labelledby="app-prompt-title"
        @submit.prevent="settle(value)"
      >
        <div class="preview-dialog-head">
          <h2 id="app-prompt-title">{{ title }}</h2>
          <button class="icon-button modal-close-button" type="button" aria-label="Закрыть" @click="settle(null)">
            <X :size="16" />
          </button>
        </div>

        <div class="app-prompt-body">
          <label>
            <span v-if="label">{{ label }}</span>
            <input ref="field" v-model="value" :placeholder="placeholder" spellcheck="false" autofocus />
          </label>
        </div>

        <div class="executor-deploy-dialog-actions">
          <button class="text-button" type="button" @click="settle(null)">Отмена</button>
          <button class="primary-button" type="submit">{{ confirmLabel }}</button>
        </div>
      </form>
    </div>
  </Transition>
</template>
