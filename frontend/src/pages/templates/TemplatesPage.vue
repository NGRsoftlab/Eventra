<script setup lang="ts">
import { computed, onBeforeMount, ref } from "vue";
import { Copy, Eye, FileUp, Pencil, Plus, RefreshCcw, Trash2, X } from "lucide-vue-next";
import AppSelect from "../../shared/ui/AppSelect.vue";
import AppTooltip from "../../shared/ui/AppTooltip.vue";
import { useModalDialog } from "../../shared/ui/useModalDialog";
import { useAppStore } from "../../app/state/store";
import TemplateEditor from "./TemplateEditor.vue";
import AppTablePanel from "../../shared/ui/AppTablePanel.vue";
import { useContextRefresh } from "../../shared/ui/useContextRefresh";
import type { TemplateKind, TemplateSummaryRecord } from "../../shared/api/types";
import { saveTemplate } from "../../shared/api/templates";
import PcapImportDialog from "../traffic/PcapImportDialog.vue";
import { flowLabel, uniqueName, type PcapImportSelection } from "../traffic/pcap-import";

const props = withDefaults(defineProps<{ kind?: TemplateKind }>(), { kind: "event" });

const {
  kindTemplates,
  showTemplateKind,
  templateFilter,
  templateGroupFilter,
  templatePreview,
  templatePreviewBytes,
  visibleTemplates,
  selectedTemplateRecord,
  templateGroups,
  formatBytes,
  shortDate,
  templateMode,
  pickTemplate,
  openTemplateEditor,
  copyTemplate,
  renderTemplatePreview,
  confirmRemoveTemplate,
  guarded,
  refreshAll,
  templatesOfKind,
  showToast,
} = useAppStore();

onBeforeMount(() => showTemplateKind(props.kind));
useContextRefresh(() => guarded(refreshAll));

const isTraffic = computed(() => props.kind === "traffic");

const previewOpen = ref(false);
const previewDialog = ref<HTMLElement | null>(null);
useModalDialog(previewDialog, () => (previewOpen.value = false));
const templateGroupFilterOptions = computed(() =>
  templateGroups.value.map((group) => ({
    value: group,
    label: group === "all" ? "Все" : group,
  }))
);
const pcapOpen = ref(false);
const pcapSaving = ref(false);

async function importPCAP(selection: PcapImportSelection) {
  pcapSaving.value = true;
  const taken = new Set([...templatesOfKind("event"), ...templatesOfKind("traffic")].map((item) => item.name));
  const failed: string[] = [];
  let created = 0;
  try {
    for (const [index, flow] of selection.flows.entries()) {
      const name = uniqueName(`${selection.prefix} ${index + 1}`, taken);
      try {
        await saveTemplate({
          id: 0,
          name,
          group: selection.group,
          kind: "traffic",
          description: `${flowLabel(flow)}, из ${selection.fileName}`,
          body: flow.body,
        });
        created++;
      } catch (err) {
        failed.push(`${name}: ${err instanceof Error ? err.message : String(err)}`);
      }
    }
  } finally {
    pcapSaving.value = false;
    await refreshAll();
  }
  if (failed.length) {
    showToast(`Создано шаблонов: ${created}, не создано: ${failed.length}. ${failed[0]}`, "error");
    return;
  }
  pcapOpen.value = false;
  templateGroupFilter.value = selection.group;
  showToast(`Создано шаблонов: ${created} в группе "${selection.group}"`, "success");
}

async function previewTemplateRow(item: TemplateSummaryRecord) {
  await pickTemplate(item);
  await renderTemplatePreview();
  previewOpen.value = true;
}
</script>
<template>
  <TemplateEditor v-if="templateMode === 'edit'" />

  <section v-else class="template-page page-fill fill-stack">
    <div class="template-browse-layout fill-layout">
      <AppTablePanel
        class="template-catalog-panel fill-panel"
        :items="visibleTemplates"
        :total="kindTemplates.length"
        :colspan="5"
        :reset-key="`${templateFilter}|${templateGroupFilter}`"
        unit="шаблонов"
      >
        <template #title>
          <strong>{{ isTraffic ? "Шаблоны трафика" : "Шаблоны" }}</strong>
          <span class="list-count">{{ visibleTemplates.length }} / {{ kindTemplates.length }}</span>
        </template>
        <template #filters>
          <input
            v-model="templateFilter"
            class="filter-input filter-search"
            type="search"
            placeholder="Поиск шаблонов"
          />
          <AppSelect
            v-model="templateGroupFilter"
            class="filter-input"
            :options="templateGroupFilterOptions"
            aria-label="Фильтр групп"
          />
        </template>
        <template #actions>
          <AppTooltip v-if="isTraffic" text="Каждая сессия из записанного pcap или pcapng — отдельный шаблон">
            <button class="text-button" type="button" @click="pcapOpen = true"><FileUp :size="15" /> Из PCAP</button>
          </AppTooltip>
          <button class="primary-button compact-action" type="button" @click="guarded(() => openTemplateEditor())">
            <Plus :size="15" /> Новый шаблон
          </button>
        </template>
        <template #head>
          <th>Имя</th>
          <th>{{ isTraffic ? "Группа" : "Группа событий" }}</th>
          <th>Описание</th>
          <th>Обновлен</th>
          <th class="load-actions-heading">Действия</th>
        </template>
        <template #default="{ rows }">
          <tr v-for="item in rows" :key="item.id">
            <td class="template-name-cell" data-label="Имя">
              <strong>{{ item.name }}</strong>
            </td>
            <td data-label="Группа событий">
              <span class="inline-label">{{ item.group }}</span>
            </td>
            <td data-label="Описание">
              <span class="inline-list template-description-cell">{{ item.description || "-" }}</span>
            </td>
            <td data-label="Обновлен">{{ shortDate(item.updated_at) || "-" }}</td>
            <td class="row-actions load-row-actions" data-label="">
              <div class="load-action-buttons">
                <AppTooltip text="Превью">
                  <button class="icon-button" type="button" @click.stop="guarded(() => previewTemplateRow(item))">
                    <Eye :size="16" />
                  </button>
                </AppTooltip>
                <AppTooltip text="Редактировать">
                  <button class="icon-button" type="button" @click.stop="guarded(() => openTemplateEditor(item))">
                    <Pencil :size="16" />
                  </button>
                </AppTooltip>
                <AppTooltip text="Копировать">
                  <button class="icon-button" type="button" @click.stop="guarded(() => copyTemplate(item))">
                    <Copy :size="16" />
                  </button>
                </AppTooltip>
                <AppTooltip text="Удалить">
                  <button class="icon-button" type="button" @click.stop="confirmRemoveTemplate(item.id)">
                    <Trash2 :size="16" />
                  </button>
                </AppTooltip>
              </div>
            </td>
          </tr>
        </template>
        <template #empty>Шаблонов пока нет</template>
      </AppTablePanel>

      <Transition name="app-modal">
        <div v-if="previewOpen" class="modal-backdrop">
          <div
            ref="previewDialog"
            class="preview-dialog template-preview-dialog"
            role="dialog"
            aria-modal="true"
            aria-labelledby="template-preview-title"
          >
            <div class="preview-dialog-head">
              <h2 id="template-preview-title">{{ selectedTemplateRecord?.name || "Превью шаблона" }}</h2>
              <div class="preview-dialog-stats">
                <span v-if="selectedTemplateRecord">{{ selectedTemplateRecord.group }}</span>
                <span v-if="selectedTemplateRecord?.description">{{ selectedTemplateRecord.description }}</span>
                <span>{{ formatBytes(templatePreviewBytes) }}</span>
              </div>
              <div class="preview-dialog-actions">
                <AppTooltip text="Обновить превью">
                  <button class="text-button compact-action" type="button" @click="guarded(renderTemplatePreview)">
                    <RefreshCcw :size="15" /> Обновить
                  </button>
                </AppTooltip>
                <button
                  class="icon-button modal-close-button"
                  type="button"
                  aria-label="Закрыть"
                  @click="previewOpen = false"
                >
                  <X :size="18" />
                </button>
              </div>
            </div>
            <div class="preview-dialog-body">
              <div class="preview-dialog-item">
                <pre>{{ templatePreview || "Превью еще не построено." }}</pre>
              </div>
            </div>
          </div>
        </div>
      </Transition>

      <PcapImportDialog
        v-if="pcapOpen"
        mode="templates"
        :busy="pcapSaving"
        @close="pcapOpen = false"
        @import="(selection) => guarded(() => importPCAP(selection))"
      />
    </div>
  </section>
</template>
