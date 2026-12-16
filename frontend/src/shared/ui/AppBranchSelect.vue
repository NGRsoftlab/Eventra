<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from "vue";
import { ChevronDown, GitBranch, RefreshCw } from "lucide-vue-next";
import { listGitlabBranches } from "../api/gitlab";

const props = withDefaults(
  defineProps<{
    modelValue: string;
    projectId: string;
    defaultBranch?: string;
    disabled?: boolean;
    ariaLabel?: string;
  }>(),
  {
    defaultBranch: "master",
    disabled: false,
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

const branches = ref<string[]>([]);
const loading = ref(false);
const failure = ref("");
const loadedFor = ref("");
const highlighted = ref(-1);
let requestSeq = 0;
let searchTimer: ReturnType<typeof setTimeout> | null = null;

const trimmedProjectId = computed(() => props.projectId.trim());
const query = computed(() => props.modelValue.trim());

const visibleBranches = computed(() => {
  const needle = query.value.toLowerCase();
  if (!needle) return branches.value;
  return branches.value.filter((branch) => branch.toLowerCase().includes(needle));
});

const exactMatch = computed(() => branches.value.some((branch) => branch === query.value));

function updateMenuPosition() {
  if (!root.value) return;
  const rect = root.value.getBoundingClientRect();
  const gap = 6;
  const viewportPadding = 8;
  const width = Math.min(Math.max(220, rect.width), window.innerWidth - viewportPadding * 2);
  const left = Math.min(Math.max(rect.left, viewportPadding), window.innerWidth - width - viewportPadding);
  const below = window.innerHeight - rect.bottom - gap - viewportPadding;
  const above = rect.top - gap - viewportPadding;
  const openUp = below < 200 && above > below;
  const maxHeight = Math.max(
    160,
    Math.min(300, Math.floor((openUp ? above : below) || 200), Math.floor(window.innerHeight * 0.44))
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

async function load(search = "") {
  const projectId = trimmedProjectId.value;
  if (!projectId) {
    branches.value = [];
    loadedFor.value = "";
    failure.value = "сначала укажите ID или путь проекта";
    return;
  }
  const seq = ++requestSeq;
  loading.value = true;
  failure.value = "";
  try {
    const response = await listGitlabBranches(projectId, search);
    if (seq !== requestSeq) return;
    branches.value = response.items || [];
    loadedFor.value = projectId;
  } catch (error) {
    if (seq !== requestSeq) return;
    branches.value = [];
    loadedFor.value = "";
    failure.value = error instanceof Error ? error.message : "не удалось получить ветки";
  } finally {
    if (seq === requestSeq) loading.value = false;
  }
}

function scheduleRemoteSearch() {
  if (searchTimer) clearTimeout(searchTimer);
  searchTimer = setTimeout(() => {
    if (!open.value) return;
    void load(query.value);
  }, 300);
}

async function show() {
  if (props.disabled) return;
  open.value = true;
  highlighted.value = -1;
  if (loadedFor.value !== trimmedProjectId.value) void load(query.value);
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
}

function choose(branch: string) {
  emit("update:modelValue", branch);
  close();
  field.value?.focus();
}

function onInput(event: Event) {
  emit("update:modelValue", (event.target as HTMLInputElement).value);
  highlighted.value = -1;
  if (!open.value) void show();
  scheduleRemoteSearch();
}

function move(step: number) {
  const total = visibleBranches.value.length;
  if (!total) return;
  const next = highlighted.value + step;
  highlighted.value = next < 0 ? total - 1 : next % total;
}

function onKeydown(event: KeyboardEvent) {
  if (props.disabled) return;
  if (event.key === "Escape") {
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
    const branch = visibleBranches.value[highlighted.value];
    if (branch) choose(branch);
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
  () => props.projectId,
  () => {
    branches.value = [];
    loadedFor.value = "";
    failure.value = "";
    if (open.value) void load(query.value);
  }
);

watch(
  () => props.disabled,
  (disabled) => {
    if (disabled) close();
  }
);

onBeforeUnmount(() => {
  document.removeEventListener("pointerdown", handleDocumentPointerDown);
  unbindPositionListeners();
  if (searchTimer) clearTimeout(searchTimer);
});
</script>

<template>
  <div ref="root" class="app-select app-branch-select" :class="{ open, disabled }">
    <div class="app-branch-field">
      <GitBranch class="app-branch-icon" :size="14" />
      <input
        ref="field"
        :value="modelValue"
        :disabled="disabled"
        :aria-label="ariaLabel || 'Ветка-источник'"
        :placeholder="`пусто — берётся ${defaultBranch}`"
        autocomplete="off"
        spellcheck="false"
        role="combobox"
        :aria-expanded="open"
        @input="onInput"
        @focus="show"
        @keydown="onKeydown"
      />
      <button
        class="app-branch-toggle"
        type="button"
        tabindex="-1"
        :disabled="disabled"
        aria-label="Показать ветки"
        @click="toggle"
      >
        <RefreshCw v-if="loading" class="app-branch-spinner" :size="14" />
        <ChevronDown v-else class="app-select-chevron" :size="16" />
      </button>
    </div>
    <Teleport to="body">
      <Transition name="app-menu">
        <div
          v-if="open"
          ref="menu"
          class="app-select-menu app-branch-menu"
          :class="menuDirection"
          :style="menuStyle"
          @pointerdown.stop
        >
          <button class="app-select-option app-branch-default" type="button" @click="choose('')">
            по умолчанию — {{ defaultBranch }}
          </button>
          <p v-if="loading" class="app-branch-note">загружаем ветки…</p>
          <p v-else-if="failure" class="app-branch-note danger">{{ failure }}</p>
          <p v-else-if="!visibleBranches.length" class="app-branch-note">
            {{ query ? "ничего не нашлось" : "в проекте нет веток" }}
          </p>
          <button
            v-for="(branch, index) in visibleBranches"
            :key="branch"
            class="app-select-option"
            :class="{ active: branch === modelValue, highlighted: index === highlighted }"
            type="button"
            @click="choose(branch)"
          >
            {{ branch }}
          </button>
          <p v-if="query && !exactMatch && !loading" class="app-branch-note">Enter оставит «{{ query }}» как есть</p>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>
