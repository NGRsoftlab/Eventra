<script setup lang="ts">
import { ref } from "vue";
import { Eye, EyeOff } from "lucide-vue-next";
import AppTooltip from "./AppTooltip.vue";

withDefaults(
  defineProps<{
    modelValue: string;
    placeholder?: string;
    autocomplete?: string;
    disabled?: boolean;
    required?: boolean;
    ariaLabel?: string;
  }>(),
  {
    placeholder: "",
    autocomplete: "new-password",
    disabled: false,
    required: false,
    ariaLabel: "Пароль",
  }
);

defineEmits<{ "update:modelValue": [value: string] }>();

const revealed = ref(false);
</script>

<template>
  <span class="app-password">
    <input
      :value="modelValue"
      :type="revealed ? 'text' : 'password'"
      :placeholder="placeholder"
      :autocomplete="autocomplete"
      :disabled="disabled"
      :required="required"
      :aria-label="ariaLabel"
      @input="$emit('update:modelValue', ($event.target as HTMLInputElement).value)"
    />
    <AppTooltip :text="revealed ? 'Скрыть пароль' : 'Показать пароль'" placement="top">
      <button
        class="app-password-toggle"
        type="button"
        :disabled="disabled"
        :aria-label="revealed ? 'Скрыть пароль' : 'Показать пароль'"
        :aria-pressed="revealed"
        @click="revealed = !revealed"
      >
        <EyeOff v-if="revealed" :size="15" />
        <Eye v-else :size="15" />
      </button>
    </AppTooltip>
  </span>
</template>
