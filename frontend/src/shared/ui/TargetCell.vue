<script setup lang="ts">
import { computed } from "vue";
import AppTooltip from "./AppTooltip.vue";

const props = defineProps<{
  target?: string;
  details?: string[];
}>();

const targets = computed(() => {
  const seen = new Set<string>();
  const values = [...(props.details || []), props.target || ""].map((item) => item.trim()).filter(Boolean);
  return values.filter((item) => {
    if (seen.has(item)) return false;
    seen.add(item);
    return true;
  });
});

const primaryTarget = computed(() => {
  if (targets.value.length > 0) return targets.value[0];
  return props.target || "-";
});

const hasManyTargets = computed(() => targets.value.length > 1);
const targetLabel = computed(() => targets.value.join(", ") || props.target || "");
const targetTooltip = computed(() => targets.value.join("\n"));
</script>

<template>
  <AppTooltip :text="hasManyTargets ? targetTooltip : ''" placement="bottom">
    <span class="target-cell" :class="{ multiple: hasManyTargets }" :aria-label="targetLabel">
      <span class="target-cell-primary mono">{{ primaryTarget }}</span>
      <span v-if="hasManyTargets" class="target-count-badge">+{{ targets.length - 1 }}</span>
    </span>
  </AppTooltip>
</template>
