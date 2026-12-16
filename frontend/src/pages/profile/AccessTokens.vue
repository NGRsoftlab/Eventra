<script setup lang="ts">
import { computed, onMounted, reactive, ref } from "vue";
import { Copy, KeyRound, Plus, Trash2 } from "lucide-vue-next";
import { useAppStore } from "../../app/state/store";
import { apiBase } from "../../shared/api/http";
import { createAccessToken, listAccessTokens, revokeAccessToken, type AccessToken } from "../../shared/api/tokens";

const { guarded, requestConfirm, showToast, shortDate } = useAppStore();

const lifetimes = [
  { days: 30, label: "30 дней" },
  { days: 90, label: "90 дней" },
  { days: 365, label: "1 год" },
  { days: 0, label: "Бессрочно" },
];

const tokens = ref<AccessToken[]>([]);
const limit = ref(0);
const loaded = ref(false);
const creating = ref(false);
const form = reactive({ name: "", days: 90 });
const issued = ref<{ name: string; token: string } | null>(null);

const endpoint = computed(() => new URL(`${apiBase}/api/mcp`, window.location.href).toString());
const atLimit = computed(() => limit.value > 0 && tokens.value.length >= limit.value);
const clientConfig = computed(() =>
  JSON.stringify(
    {
      mcpServers: {
        epsgen: {
          type: "http",
          url: endpoint.value,
          headers: { Authorization: `Bearer ${issued.value?.token || "<токен>"}` },
        },
      },
    },
    null,
    2
  )
);

async function load() {
  const response = await listAccessTokens();
  tokens.value = response.items;
  limit.value = response.limit;
  loaded.value = true;
}

onMounted(() => guarded(load));

async function create() {
  const name = form.name.trim();
  if (!name) {
    showToast("Укажите название токена", "error");
    return;
  }
  creating.value = true;
  try {
    await guarded(async () => {
      const response = await createAccessToken(name, form.days);
      issued.value = { name: response.item.name, token: response.token };
      form.name = "";
      await load();
    });
  } finally {
    creating.value = false;
  }
}

function revoke(item: AccessToken) {
  requestConfirm({
    title: "Отозвать токен",
    message: `Клиенты с токеном «${item.name}» сразу потеряют доступ.`,
    confirmLabel: "Отозвать",
    danger: true,
    action: async () => {
      await revokeAccessToken(item.id);
      if (issued.value && item.hint && issued.value.token.startsWith(item.hint)) {
        issued.value = null;
      }
      await load();
    },
  });
}

async function copy(value: string, what: string) {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(value);
    } else {
      const field = document.createElement("textarea");
      field.value = value;
      field.style.position = "fixed";
      field.style.opacity = "0";
      document.body.appendChild(field);
      field.select();
      document.execCommand("copy");
      field.remove();
    }
    showToast(`${what} скопирован`, "success");
  } catch {
    showToast("Браузер не дал доступ к буферу обмена", "error");
  }
}

function expiry(item: AccessToken) {
  if (!item.expires_at) return "бессрочно";
  const label = shortDate(item.expires_at);
  return new Date(item.expires_at).getTime() <= Date.now() ? `истёк ${label}` : `до ${label}`;
}
</script>

<template>
  <div class="table-panel wide">
    <div class="panel-title">
      <strong>Токены доступа</strong>
    </div>
    <div class="profile-tokens">
      <p class="settings-note">
        Токен подключает MCP-клиент (Claude, Cursor и другие ИИ-ассистенты) к шаблонам, задачам нагрузки и отправке
        событий от вашего имени и с вашими ролями. Адрес сервера:
        <span class="mono">{{ endpoint }}</span>
      </p>

      <form class="profile-token-form" @submit.prevent="create">
        <label>
          <span>Название</span>
          <input v-model="form.name" maxlength="100" placeholder="Например, Claude на ноутбуке" />
        </label>
        <label>
          <span>Срок действия</span>
          <select v-model.number="form.days">
            <option v-for="item in lifetimes" :key="item.days" :value="item.days">{{ item.label }}</option>
          </select>
        </label>
        <div class="form-actions">
          <button class="primary-button compact-action" type="submit" :disabled="creating || atLimit">
            <Plus :size="16" />
            Создать токен
          </button>
        </div>
      </form>
      <small v-if="atLimit" class="settings-note">Достигнут предел в {{ limit }} токенов, отзовите ненужные.</small>

      <div v-if="issued" class="profile-token-issued">
        <div class="profile-token-issued-head">
          <KeyRound :size="16" />
          <strong>Токен «{{ issued.name }}» создан</strong>
          <span class="inline-hint">Он показан один раз: скопируйте его сейчас.</span>
        </div>
        <div class="profile-token-secret">
          <code class="mono">{{ issued.token }}</code>
          <button class="text-button compact-action" type="button" @click="copy(issued.token, 'Токен')">
            <Copy :size="16" />
            Копировать
          </button>
        </div>
        <span class="settings-note">Пример настройки MCP-клиента:</span>
        <div class="profile-token-secret">
          <pre class="mono">{{ clientConfig }}</pre>
          <button class="text-button compact-action" type="button" @click="copy(clientConfig, 'Конфиг')">
            <Copy :size="16" />
            Копировать
          </button>
        </div>
        <div class="form-actions">
          <button class="text-button compact-action" type="button" @click="issued = null">Скрыть</button>
        </div>
      </div>

      <div v-if="tokens.length" class="settings-table-scroll">
        <table>
          <thead>
            <tr>
              <th>Название</th>
              <th>Токен</th>
              <th>Создан</th>
              <th>Использован</th>
              <th>Действует</th>
              <th></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="item in tokens" :key="item.id">
              <td data-label="Название">
                <strong>{{ item.name }}</strong>
              </td>
              <td data-label="Токен">
                <span class="mono">{{ item.hint }}…</span>
              </td>
              <td data-label="Создан">{{ shortDate(item.created_at) }}</td>
              <td data-label="Использован">{{ item.last_used_at ? shortDate(item.last_used_at) : "ни разу" }}</td>
              <td data-label="Действует">{{ expiry(item) }}</td>
              <td class="profile-token-actions">
                <button class="danger-button compact-action" type="button" @click="revoke(item)">
                  <Trash2 :size="16" />
                  Отозвать
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-else-if="loaded" class="inline-hint">Токенов пока нет.</p>
    </div>
  </div>
</template>
