<script setup lang="ts">
export type NavBadgeTone = "accent" | "warn" | "danger";

export type NavBadgeState = {
  text: string;
  tone: NavBadgeTone;
  title?: string;
};

defineProps<{ badge?: NavBadgeState | null }>();
</script>

<template>
  <span v-if="badge" class="nav-badge" :class="`nav-badge-${badge.tone}`" :title="badge.title">{{ badge.text }}</span>
</template>
