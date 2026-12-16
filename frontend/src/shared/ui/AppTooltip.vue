<script setup lang="ts">
import { computed, nextTick, onMounted, onUpdated, ref, useId } from "vue";
import type { CSSProperties } from "vue";

const props = defineProps<{
  text?: string | number | null;
  placement?: "top" | "bottom" | "right";
}>();

const root = ref<HTMLElement | null>(null);
const tooltip = ref<HTMLElement | null>(null);
const visible = ref(false);
const measured = ref(false);
const position = ref({ left: 0, top: 0 });
const resolvedPlacement = ref<"top" | "bottom" | "right">("top");

const tooltipStyle = computed<CSSProperties>(() => ({
  left: `${position.value.left}px`,
  top: `${position.value.top}px`,
  visibility: measured.value ? "visible" : "hidden",
}));

function clamp(value: number, min: number, max: number) {
  return Math.min(Math.max(value, min), max);
}

function placeTooltip() {
  if (!props.text || !root.value || typeof window === "undefined") return;
  const rect = root.value.getBoundingClientRect();
  const tooltipRect = tooltip.value?.getBoundingClientRect();
  const width = tooltipRect?.width || 220;
  const height = tooltipRect?.height || 40;
  const margin = 8;
  const gap = 8;

  if (props.placement === "right") {
    const preferredLeft = rect.right + 10;
    const maxLeft = Math.max(margin, window.innerWidth - width - margin);
    const minCenterY = margin + height / 2;
    const maxCenterY = Math.max(minCenterY, window.innerHeight - margin - height / 2);
    resolvedPlacement.value = "right";
    position.value = {
      left: clamp(preferredLeft, margin, maxLeft),
      top: clamp(rect.top + rect.height / 2, minCenterY, maxCenterY),
    };
    measured.value = true;
    return;
  }

  let placement = props.placement || "top";
  const hasTopSpace = rect.top - height - gap >= margin;
  const hasBottomSpace = rect.bottom + height + gap <= window.innerHeight - margin;
  if (placement === "top" && !hasTopSpace && hasBottomSpace) placement = "bottom";
  if (placement === "bottom" && !hasBottomSpace && hasTopSpace) placement = "top";

  const maxLeft = Math.max(margin, window.innerWidth - width - margin);
  resolvedPlacement.value = placement;
  position.value = {
    left: clamp(rect.left + rect.width / 2 - width / 2, margin, maxLeft),
    top: placement === "bottom" ? rect.bottom + gap : rect.top - gap,
  };
  measured.value = true;
}

async function show() {
  if (!props.text || !root.value || typeof window === "undefined") return;
  resolvedPlacement.value = props.placement || "top";
  measured.value = false;
  position.value = { left: 0, top: 0 };
  visible.value = true;
  await nextTick();
  placeTooltip();
}

function hide() {
  visible.value = false;
  measured.value = false;
}

const hintId = useId();
const hasControl = ref(true);
const hasText = ref(true);

function nameIconControl() {
  const control = root.value?.firstElementChild;
  if (!(control instanceof HTMLElement) || !control.matches("button, a[href], [role='button']")) return;
  const label = props.text ? String(props.text) : "";
  if (control.dataset.tooltipName !== undefined || !control.hasAttribute("aria-label")) {
    if (control.textContent?.trim() || !label) return;
    control.setAttribute("aria-label", label);
    control.dataset.tooltipName = "";
  }
}

function inspectSlot() {
  const element = root.value;
  if (!element) return;
  hasControl.value = Boolean(
    element.closest("button, a[href], [role='button']") ||
    element.querySelector("button, a[href], input, select, textarea, [tabindex], [role='button']")
  );
  hasText.value = Boolean(element.firstElementChild?.textContent?.trim() || element.firstChild?.textContent?.trim());
  nameIconControl();
}

const ownFocus = computed(() => Boolean(props.text) && !hasControl.value);

onMounted(inspectSlot);
onUpdated(inspectSlot);
</script>

<template>
  <span
    ref="root"
    class="app-tooltip"
    :data-context-label="text || undefined"
    :tabindex="ownFocus ? 0 : undefined"
    :role="ownFocus && !hasText ? 'img' : undefined"
    :aria-label="ownFocus && !hasText ? String(text) : undefined"
    :aria-describedby="ownFocus && hasText ? hintId : undefined"
    @mouseenter="show"
    @mouseleave="hide"
    @focusin="show"
    @focusout="hide"
    @keydown.esc.stop="hide"
  >
    <slot />
    <span v-if="ownFocus && hasText" :id="hintId" class="visually-hidden">{{ text }}</span>
    <Teleport to="body">
      <Transition name="app-tooltip">
        <span
          v-if="visible && text"
          ref="tooltip"
          class="app-tooltip-content"
          :class="resolvedPlacement"
          :style="tooltipStyle"
          role="tooltip"
        >
          {{ text }}
        </span>
      </Transition>
    </Teleport>
  </span>
</template>
