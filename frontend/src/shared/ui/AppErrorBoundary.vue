<script setup lang="ts">
import { onErrorCaptured, ref, watch } from "vue";
import { AlertTriangle, RefreshCw, RotateCcw } from "lucide-vue-next";

const props = defineProps<{ resetKey?: string | number; label?: string }>();

const failure = ref<string>("");
const details = ref<string>("");

onErrorCaptured((error, _instance, info) => {
  failure.value = error instanceof Error ? error.message : String(error);
  details.value = info;
  console.error(`[epsgen] ошибка отрисовки: ${props.label || "раздел"} (${info})`, error);
  return false;
});

watch(
  () => props.resetKey,
  () => {
    failure.value = "";
    details.value = "";
  }
);

function retry() {
  failure.value = "";
  details.value = "";
}

function reload() {
  window.location.reload();
}
</script>

<template>
  <div v-if="failure" class="table-panel error-boundary-panel">
    <div class="panel-title auth-panel-title">
      <AlertTriangle :size="18" />
      Ура! Вы нашли баг :)
    </div>
    <div class="error-boundary-body">
      <p class="auth-backend-message">
        Раздел{{ label ? ` «${label}»` : "" }} не отрисовался, остальные работают. Покажите разработчику текст ниже —
        починят быстрее.
      </p>
      <div class="error-boundary-cause">
        <p class="auth-backend-detail">{{ failure }}</p>
        <p v-if="details" class="auth-backend-detail">{{ details }}</p>
      </div>
      <div class="error-boundary-actions">
        <button class="primary-button compact-action" type="button" @click="retry">
          <RotateCcw :size="16" />
          Открыть заново
        </button>
        <button class="text-button compact-action" type="button" @click="reload">
          <RefreshCw :size="16" />
          Перезагрузить страницу
        </button>
      </div>
    </div>
  </div>
  <slot v-else />
</template>
