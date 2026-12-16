<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { avatarURL } from "../api/profile";

const props = withDefaults(
  defineProps<{
    userId: number;
    username?: string | null;
    updatedAt?: string | null;
    size?: number;
    online?: boolean | null;
    showPresence?: boolean;
  }>(),
  { size: 36, showPresence: false }
);

// Картинка может исчезнуть между списком и запросом (аватарку удалили в другой
// вкладке) — тогда молча возвращаемся к инициалу вместо битого изображения.
const broken = ref(false);

const source = computed(() => (props.updatedAt ? avatarURL(props.userId, props.updatedAt) : ""));
const initial = computed(() => (props.username || "?").slice(0, 1).toUpperCase());
const style = computed(() => ({ width: `${props.size}px`, height: `${props.size}px` }));

watch(source, () => {
  broken.value = false;
});
</script>

<template>
  <span class="app-avatar" :style="style">
    <img v-if="source && !broken" :src="source" :alt="username || ''" @error="broken = true" />
    <span v-else class="app-avatar-initial">{{ initial }}</span>
    <span v-if="showPresence" class="presence-dot" :class="{ online: Boolean(online) }"></span>
  </span>
</template>
