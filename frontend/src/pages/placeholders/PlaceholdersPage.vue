<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { ArrowLeft, CircleHelp, Eye, Pencil, Plus, Save, Trash2 } from "lucide-vue-next";
import AppTooltip from "../../shared/ui/AppTooltip.vue";
import { useAppStore } from "../../app/state/store";
import {
  createPlaceholderRule,
  deletePlaceholderRule,
  previewPlaceholderRule,
  savePlaceholderRule,
} from "../../shared/api/client";
import type { PlaceholderRecord } from "../../shared/api/types";
import AppSelect from "../../shared/ui/AppSelect.vue";
import CodeEditor from "../../shared/ui/CodeEditor.vue";
import AppTablePanel from "../../shared/ui/AppTablePanel.vue";
import { useContextRefresh } from "../../shared/ui/useContextRefresh";

const {
  placeholders,
  selectedPlaceholderCategory,
  placeholderCategories,
  visiblePlaceholders,
  refreshAll,
  guarded,
  requestConfirm,
  showToast,
} = useAppStore();

useContextRefresh(() => guarded(refreshAll));

const pageMode = ref<"browse" | "edit" | "help">("browse");
const helpReturnMode = ref<"browse" | "edit">("browse");
const placeholderSearch = ref("");
const placeholderTypeFilter = ref<"all" | "system" | "user">("all");
const saving = ref(false);
const editorError = ref("");
const previewError = ref("");
const previewValue = ref("");
const previewLoading = ref(false);
const editorMode = ref<"create" | "edit">("create");
const editingID = ref<number | null>(null);
const editorName = ref("");
const editorCategory = ref("Custom");
const editorDescription = ref("");
const editorDraft = ref(defaultRuleDraft());

const filteredPlaceholders = computed(() => {
  const needle = placeholderSearch.value.trim().toLowerCase();
  return visiblePlaceholders.value.filter((item) => {
    if (placeholderTypeFilter.value === "system" && !item.local) return false;
    if (placeholderTypeFilter.value === "user" && item.local) return false;
    if (!needle) return true;
    return [item.name, item.token, item.category, item.description, item.example]
      .map((value) => value?.toLowerCase?.() || "")
      .some((value) => value.includes(needle));
  });
});

const placeholderCategoryOptions = computed(() =>
  placeholderCategories.value.map((category) => ({
    value: category,
    label: category === "all" ? "Все" : category,
  }))
);

const placeholderTypeOptions = computed(() => [
  { value: "all", label: "Все типы" },
  { value: "system", label: "Системные" },
  { value: "user", label: "Пользовательские" },
]);

const editorTitle = computed(() => (editorMode.value === "edit" ? "Редактирование плейсхолдера" : "Новый плейсхолдер"));
const submitLabel = computed(() => (editorMode.value === "edit" ? "Сохранить" : "Создать"));

function defaultRuleDraft() {
  return '{\n  "type": "template",\n  "value": "AUTOTEST_{rand.alnum:8}&FA&F"\n}';
}

function resetEditor() {
  editingID.value = null;
  editorName.value = "";
  editorCategory.value = "Custom";
  editorDescription.value = "";
  editorDraft.value = defaultRuleDraft();
  editorError.value = "";
  previewError.value = "";
  previewValue.value = "";
}

function openCreateEditor() {
  editorMode.value = "create";
  resetEditor();
  pageMode.value = "edit";
}

function openEditEditor(item: PlaceholderRecord) {
  if (item.local || !item.id) return;
  editorMode.value = "edit";
  editingID.value = item.id;
  editorName.value = item.name;
  editorCategory.value = item.category || "Custom";
  editorDescription.value = item.description || "";
  editorDraft.value = JSON.stringify(item.rule || {}, null, 2);
  previewValue.value = item.example || "";
  editorError.value = "";
  previewError.value = "";
  pageMode.value = "edit";
}

function backToList() {
  pageMode.value = "browse";
  editorError.value = "";
  previewError.value = "";
}

function openHelpPage() {
  helpReturnMode.value = pageMode.value === "edit" ? "edit" : "browse";
  pageMode.value = "help";
}

function backFromHelp() {
  pageMode.value = helpReturnMode.value;
}

function parseRuleDraft() {
  const parsed = JSON.parse(editorDraft.value);
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
    throw new Error("rule должен быть JSON-объектом");
  }
  return parsed as Record<string, unknown>;
}

watch(
  editorDraft,
  (value) => {
    if (!value.trim()) {
      editorError.value = "";
      return;
    }
    try {
      parseRuleDraft();
      editorError.value = "";
    } catch (err) {
      editorError.value = err instanceof Error ? err.message : String(err);
    }
  },
  { immediate: true }
);

async function persistRule() {
  editorError.value = "";
  const name = editorName.value.trim();
  if (!name) {
    editorError.value = "Поле «Имя» обязательно";
    return;
  }
  let rule: Record<string, unknown>;
  try {
    rule = parseRuleDraft();
  } catch (err) {
    editorError.value = err instanceof Error ? err.message : String(err);
    return;
  }
  saving.value = true;
  try {
    const payload = {
      name,
      category: editorCategory.value.trim() || "Custom",
      description: editorDescription.value.trim(),
      rule,
    };
    if (editorMode.value === "edit" && editingID.value) {
      await savePlaceholderRule(editingID.value, payload);
    } else {
      await createPlaceholderRule(payload);
    }
    await refreshAll();
    backToList();
  } catch (err) {
    editorError.value = err instanceof Error ? err.message : String(err);
  } finally {
    saving.value = false;
  }
}

async function previewRule() {
  previewError.value = "";
  const name = editorName.value.trim();
  if (!name) {
    previewError.value = "Поле «Имя» обязательно";
    return;
  }
  let rule: Record<string, unknown>;
  try {
    rule = parseRuleDraft();
  } catch (err) {
    previewError.value = err instanceof Error ? err.message : String(err);
    return;
  }
  previewLoading.value = true;
  try {
    const payload = {
      name,
      category: editorCategory.value.trim() || "Custom",
      description: editorDescription.value.trim(),
      rule,
    };
    const response = await previewPlaceholderRule(payload);
    previewValue.value = response.example;
  } catch (err) {
    previewError.value = err instanceof Error ? err.message : String(err);
  } finally {
    previewLoading.value = false;
  }
}

function removeRule(item: PlaceholderRecord) {
  if (item.local || !item.id) return;
  const id = item.id;
  requestConfirm({
    title: "Удалить плейсхолдер",
    message: `Удалить плейсхолдер "${item.name}" из БД?`,
    confirmLabel: "Удалить",
    danger: true,
    action: async () => {
      await deletePlaceholderRule(id);
      await refreshAll();
      showToast(`Плейсхолдер "${item.name}" удален`, "success");
    },
  });
}
</script>

<template>
  <section class="placeholder-page" :class="{ 'page-fill fill-stack': pageMode === 'browse' }">
    <div v-if="pageMode === 'browse'" class="placeholder-browse-layout fill-layout">
      <AppTablePanel
        class="placeholder-catalog-panel fill-panel"
        table-class="placeholder-table"
        :items="filteredPlaceholders"
        :total="placeholders.length"
        :colspan="6"
        :reset-key="`${selectedPlaceholderCategory}|${placeholderTypeFilter}|${placeholderSearch}`"
        unit="плейсхолдеров"
      >
        <template #title>
          <strong>Плейсхолдеры</strong>
          <span class="list-count">{{ filteredPlaceholders.length }} / {{ placeholders.length }}</span>
        </template>
        <template #filters>
          <input
            v-model="placeholderSearch"
            class="filter-input filter-search"
            type="search"
            placeholder="Поиск плейсхолдеров"
          />
          <AppSelect
            v-model="selectedPlaceholderCategory"
            class="filter-input"
            :options="placeholderCategoryOptions"
            aria-label="Фильтр категории"
          />
          <AppSelect
            v-model="placeholderTypeFilter"
            class="filter-input"
            :options="placeholderTypeOptions"
            aria-label="Фильтр типа"
          />
        </template>
        <template #actions>
          <button class="primary-button compact-action" type="button" @click="openCreateEditor">
            <Plus :size="14" /> Новый плейсхолдер
          </button>
        </template>
        <template #head>
          <th>Token</th>
          <th>Тип</th>
          <th>Категория</th>
          <th>Пример</th>
          <th>Описание</th>
          <th class="load-actions-heading">Действия</th>
        </template>
        <template #default="{ rows }">
          <tr v-for="item in rows" :key="item.local ? item.name : `${item.id}-${item.name}`">
            <td class="mono placeholder-token" data-label="Token">{{ item.token }}</td>
            <td data-label="Тип">
              <span class="inline-label">{{ item.local ? "системный" : "пользовательский" }}</span>
            </td>
            <td data-label="Категория">
              <span class="inline-label">{{ item.category }}</span>
            </td>
            <td class="mono placeholder-example" data-label="Пример">{{ item.example }}</td>
            <td class="placeholder-description" data-label="Описание">{{ item.description }}</td>
            <td class="row-actions load-row-actions" data-label="">
              <div class="load-action-buttons">
                <AppTooltip :text="item.local ? 'Системный плейсхолдер нельзя редактировать' : 'Редактировать'">
                  <button class="icon-button" type="button" :disabled="item.local" @click="openEditEditor(item)">
                    <Pencil :size="16" />
                  </button>
                </AppTooltip>
                <AppTooltip :text="item.local ? 'Системный плейсхолдер нельзя удалить' : 'Удалить'">
                  <button class="icon-button" type="button" :disabled="item.local" @click="removeRule(item)">
                    <Trash2 :size="16" />
                  </button>
                </AppTooltip>
              </div>
            </td>
          </tr>
        </template>
        <template #empty>Плейсхолдеров пока нет</template>
      </AppTablePanel>
    </div>

    <div v-else-if="pageMode === 'edit'" class="placeholder-edit-layout">
      <form class="editor-panel placeholder-editor-panel" @submit.prevent="persistRule">
        <div class="placeholder-edit-control-row">
          <button class="text-button" type="button" :disabled="saving" @click="backToList">
            <ArrowLeft :size="15" /> Назад
          </button>
          <div class="panel-actions placeholder-edit-actions">
            <button class="text-button" type="button" :disabled="saving || previewLoading" @click="previewRule">
              <Eye :size="15" /> {{ previewLoading ? "Генерация..." : "Превью" }}
            </button>
            <button class="text-button" type="button" @click="openHelpPage"><CircleHelp :size="15" /> Справка</button>
            <button class="primary-button" type="submit" :disabled="saving">
              <Save :size="15" /> {{ submitLabel }}
            </button>
          </div>
        </div>

        <div class="placeholder-editor-heading">
          <h2>{{ editorTitle }}</h2>
          <span>Одно правило на один плейсхолдер, хранится в БД</span>
        </div>

        <div class="inline-editor-grid">
          <label>
            Имя
            <input v-model="editorName" type="text" class="filter-input" placeholder="autotest_string" />
          </label>
          <label>
            Категория
            <input v-model="editorCategory" type="text" class="filter-input" placeholder="Custom" />
          </label>
          <label class="inline-editor-full">
            Описание
            <input
              v-model="editorDescription"
              type="text"
              class="filter-input"
              placeholder="Пользовательское правило плейсхолдера"
            />
          </label>
        </div>

        <label class="placeholder-rule-editor">
          Правило
          <CodeEditor
            v-model="editorDraft"
            language="json"
            min-height="420px"
            placeholder='{&#10;  "type": "template",&#10;  "value": "AUTOTEST_{rand.alnum:8}&amp;FA&amp;F"&#10;}'
          />
        </label>

        <div>
          <p class="source-overrides-caption">Результат превью</p>
          <pre class="source-overrides-preview">{{
            previewValue || "Нажмите «Превью», чтобы увидеть пример значения."
          }}</pre>
        </div>
        <div v-if="previewError" class="field-error">{{ previewError }}</div>
        <div v-if="editorError" class="field-error">{{ editorError }}</div>
      </form>
    </div>

    <div v-else class="placeholder-help-layout">
      <div class="table-panel placeholder-help-page">
        <div class="placeholder-edit-control-row">
          <button class="text-button" type="button" @click="backFromHelp"><ArrowLeft :size="15" /> Назад</button>
        </div>
        <div class="placeholder-editor-heading">
          <h2>Справка по правилам</h2>
          <span>Как писать пользовательские правила генерации</span>
        </div>
        <div class="placeholder-help-body">
          <p class="source-overrides-caption">Поддерживаемые типы: `choice`, `template`.</p>

          <p class="source-overrides-caption"><strong>1. choice</strong> — случайный выбор из списка значений.</p>
          <pre class="source-overrides-preview">
{
  "type": "choice",
  "values": ["low", "medium", "high"]
}</pre
          >

          <p class="source-overrides-caption"><strong>2. template</strong> — строковый шаблон с токенами.</p>
          <pre class="source-overrides-preview">
{
  "type": "template",
  "value": "AUTOTEST_{rand.alnum:8}&FA&F"
}</pre
          >

          <p class="source-overrides-caption">Токены для `template`:</p>
          <pre class="source-overrides-preview">
rand.alnum:N        // буквы+цифры, длина N
rand.hex:N          // hex-строка, длина N
rand.num:N          // только цифры, длина N
rand.alpha:N        // только буквы, длина N
rand.upper_alnum:N  // A-Z и 0-9, длина N
rand.lower_alnum:N  // a-z и 0-9, длина N
rand.int:min:max    // случайное целое в диапазоне [min, max]
ref:placeholder     // взять значение другого плейсхолдера (системного или пользовательского)
uuid                // UUID
uuid_nodash         // UUID без дефисов
timestamp           // текущее время UTC (RFC3339Nano)
timestamp_ms        // текущее время UTC, округление до миллисекунд
unix_s              // Unix time (секунды)
unix_ms             // Unix time (миллисекунды)</pre
          >

          <p class="source-overrides-caption">
            Требования к имени плейсхолдера: только `A-Z`, `a-z`, `0-9`, `_`, `.`, `-`, `+`.
          </p>
          <p class="source-overrides-caption">
            Правило — JSON-объект. Ошибки видны под редактором, перед сохранением проверьте «Превью».
          </p>
        </div>
      </div>
    </div>
  </section>
</template>
