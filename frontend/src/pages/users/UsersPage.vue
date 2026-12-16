<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { KeyRound, Megaphone, ShieldCheck, Trash2, UserPlus, X } from "lucide-vue-next";
import { useAppStore } from "../../app/state/store";
import AppAvatar from "../../shared/ui/AppAvatar.vue";
import AppSelect from "../../shared/ui/AppSelect.vue";
import AppTagPicker, { type AppTagOption } from "../../shared/ui/AppTagPicker.vue";
import AppTablePanel from "../../shared/ui/AppTablePanel.vue";
import AppTooltip from "../../shared/ui/AppTooltip.vue";
import { useModalDialog } from "../../shared/ui/useModalDialog";
import { useContextRefresh } from "../../shared/ui/useContextRefresh";
import type { AuthUser, UserRole, UserSource } from "../../shared/api/types";

const {
  users,
  currentUser,
  createUserForm,
  userPasswordDrafts,
  guarded,
  refreshUsers,
  addUser,
  setPasswordForUser,
  canDeleteUser,
  canToggleUserActive,
  canEditUserRoles,
  canSetUserPassword,
  broadcastToOnline,
  isUserOnline,
  updateUserRoles,
  toggleUserActive,
  requestDeleteUser,
  shortDate,
} = useAppStore();

useContextRefresh(() => guarded(refreshUsers));

const roleOptions: AppTagOption[] = [
  { value: "operator", label: "operator" },
  { value: "admin", label: "admin" },
  { value: "postman", label: "postman" },
  { value: "script", label: "script" },
  { value: "ssh", label: "ssh" },
  { value: "gitlab", label: "gitlab" },
];

const sourceOptions: { value: UserSource; label: string; hint: string }[] = [
  { value: "local", label: "Локальный", hint: "Пароль хранится в платформе" },
  { value: "ldap", label: "Из AD", hint: "Пароль проверяет каталог, вводить его не нужно" },
];

const createUserModalOpen = ref(false);
const passwordModalOpen = ref(false);
const passwordTarget = ref<AuthUser | null>(null);
const passwordDraft = ref("");
const rolesModalOpen = ref(false);
const rolesTarget = ref<AuthUser | null>(null);
const rolesDraft = ref<UserRole[]>([]);
const broadcastModalOpen = ref(false);
const broadcastDraft = ref("");
const createUserDialog = ref<HTMLElement | null>(null);
const passwordDialog = ref<HTMLElement | null>(null);
const rolesDialog = ref<HTMLElement | null>(null);
const broadcastDialog = ref<HTMLElement | null>(null);
useModalDialog(createUserDialog, closeCreateUserModal);
useModalDialog(passwordDialog, closePasswordModal);
useModalDialog(rolesDialog, closeRolesModal);
useModalDialog(broadcastDialog, closeBroadcastModal);
const othersOnline = computed(
  () => users.value.filter((user) => user.id !== currentUser.value?.id && isUserOnline(user)).length
);

const userSearch = ref("");
const userRoleFilter = ref("all");
const roleFilterOptions: AppTagOption[] = [{ value: "all", label: "Все роли" }, ...roleOptions];
const visibleUsers = computed(() => {
  const needle = userSearch.value.trim().toLowerCase();
  return users.value.filter((user) => {
    if (userRoleFilter.value !== "all" && !user.roles.includes(userRoleFilter.value as UserRole)) return false;
    if (!needle) return true;
    return user.username.toLowerCase().includes(needle);
  });
});

function openCreateUserModal() {
  createUserModalOpen.value = true;
}

function closeCreateUserModal() {
  createUserModalOpen.value = false;
  createUserForm.username = "";
  createUserForm.password = "";
  createUserForm.roles = ["operator"];
  createUserForm.active = true;
  createUserForm.source = "local";
}

function isDomainUser(user: AuthUser) {
  return user.source === "ldap";
}

function passwordBlockReason(user: AuthUser) {
  if (isDomainUser(user)) return "Паролем доменной учётной записи управляет каталог";
  if (user.is_system) return "Пароль системного администратора меняет только он сам";
  if (user.id === currentUser.value?.id) return "Свой пароль меняется в профиле, там нужен текущий";
  return "Пароль администратора может сменить только системный администратор";
}

async function submitCreateUser() {
  await addUser();
  createUserModalOpen.value = false;
}

function openRolesModal(user: AuthUser) {
  rolesTarget.value = user;
  rolesDraft.value = [...user.roles];
  rolesModalOpen.value = true;
}

function closeRolesModal() {
  rolesTarget.value = null;
  rolesDraft.value = [];
  rolesModalOpen.value = false;
}

async function submitUserRoles() {
  if (!rolesTarget.value || rolesDraft.value.length === 0) return;
  await updateUserRoles(rolesTarget.value, rolesDraft.value);
  closeRolesModal();
}

function openPasswordModal(user: AuthUser) {
  passwordTarget.value = user;
  passwordDraft.value = "";
  passwordModalOpen.value = true;
}

function closePasswordModal() {
  passwordTarget.value = null;
  passwordDraft.value = "";
  passwordModalOpen.value = false;
}

async function submitUserPassword() {
  if (!passwordTarget.value) return;
  userPasswordDrafts[passwordTarget.value.id] = passwordDraft.value;
  await setPasswordForUser(passwordTarget.value);
  closePasswordModal();
}

function openBroadcastModal() {
  broadcastDraft.value = "";
  broadcastModalOpen.value = true;
}

function closeBroadcastModal() {
  broadcastDraft.value = "";
  broadcastModalOpen.value = false;
}

async function submitBroadcast() {
  if (!broadcastDraft.value.trim()) return;
  await broadcastToOnline(broadcastDraft.value);
  closeBroadcastModal();
}

onMounted(() => {
  void guarded(refreshUsers);
});
</script>

<template>
  <section class="view-grid users-grid page-fill fill-stack">
    <AppTablePanel
      class="wide users-table-panel fill-panel"
      :items="visibleUsers"
      :colspan="6"
      unit="пользователей"
      :reset-key="`${userRoleFilter}|${userSearch}`"
    >
      <template #title>
        <strong>Пользователи</strong>
        <span class="list-count">{{ users.length }}</span>
      </template>
      <template #filters>
        <input
          v-model="userSearch"
          class="filter-input filter-search"
          type="search"
          placeholder="Поиск пользователей"
          aria-label="Поиск пользователей"
        />
        <AppSelect
          v-model="userRoleFilter"
          class="filter-input"
          :options="roleFilterOptions"
          aria-label="Фильтр по роли"
        />
      </template>
      <template #actions>
        <button class="text-button compact-action" type="button" @click="openBroadcastModal">
          <Megaphone :size="16" />
          Отправить уведомление
        </button>
        <button class="primary-button compact-action" type="button" @click="openCreateUserModal">
          <UserPlus :size="16" />
          Создать
        </button>
      </template>
      <template #head>
        <th>Пользователь</th>
        <th>Роли</th>
        <th>Статус</th>
        <th>Создан</th>
        <th>Обновлен</th>
        <th class="load-actions-heading">Действия</th>
      </template>
      <template #default="{ rows }">
        <tr v-for="item in rows" :key="item.id">
          <td data-label="Пользователь">
            <div class="user-name-cell">
              <AppTooltip :text="isUserOnline(item) ? 'В сети' : 'Не в сети'">
                <span class="presence-dot" :class="{ online: isUserOnline(item) }"></span>
              </AppTooltip>
              <AppAvatar :user-id="item.id" :username="item.username" :updated-at="item.avatar_updated_at" :size="24" />
              <strong>{{ item.username }}</strong>
              <span v-if="isDomainUser(item)" class="source-group-tag">AD</span>
            </div>
            <small>ID {{ item.id }}</small>
          </td>
          <td data-label="Роли">
            <div class="template-source-list">
              <span v-for="role in item.roles" :key="role" class="source-group-tag">{{ role }}</span>
              <span v-if="item.is_system" class="inline-hint" title="Системный администратор">system</span>
            </div>
          </td>
          <td data-label="Статус">
            <label
              v-if="canToggleUserActive(item)"
              class="toggle-row user-active-toggle"
              :title="item.active ? 'Выключить пользователя' : 'Включить пользователя'"
            >
              <input type="checkbox" :checked="item.active" @change="guarded(() => toggleUserActive(item))" />
              <span class="toggle-switch"></span>
              <span class="inline-status" :class="item.active ? 'succeeded' : 'offline'">
                {{ item.active ? "активен" : "выключен" }}
              </span>
            </label>
            <span v-else class="inline-status" :class="item.active ? 'succeeded' : 'offline'">{{
              item.active ? "активен" : "выключен"
            }}</span>
          </td>
          <td data-label="Создан">{{ shortDate(item.created_at) || "-" }}</td>
          <td data-label="Обновлен">{{ shortDate(item.updated_at) || "-" }}</td>
          <td class="row-actions load-row-actions" data-label="">
            <div class="load-action-buttons">
              <AppTooltip v-if="canEditUserRoles(item)" text="Изменить роли">
                <button class="icon-button" type="button" aria-label="Изменить роли" @click="openRolesModal(item)">
                  <ShieldCheck :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip v-if="canSetUserPassword(item)" text="Сменить пароль">
                <button class="icon-button" type="button" aria-label="Сменить пароль" @click="openPasswordModal(item)">
                  <KeyRound :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip v-else :text="passwordBlockReason(item)">
                <button class="icon-button" type="button" disabled>
                  <KeyRound :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip v-if="canDeleteUser(item)" text="Удалить">
                <button
                  class="icon-button"
                  type="button"
                  aria-label="Удалить пользователя"
                  @click="requestDeleteUser(item)"
                >
                  <Trash2 :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip
                v-else
                :text="item.is_system ? 'Системного администратора нельзя удалить' : 'Недостаточно прав'"
              >
                <button class="icon-button" type="button" disabled>
                  <Trash2 :size="16" />
                </button>
              </AppTooltip>
            </div>
          </td>
        </tr>
      </template>
      <template #empty>Пользователей пока нет</template>
    </AppTablePanel>

    <Transition name="app-modal">
      <div v-if="createUserModalOpen" class="modal-backdrop">
        <form
          ref="createUserDialog"
          class="orchestration-config-dialog auth-user-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="create-user-title"
          @submit.prevent="guarded(submitCreateUser)"
        >
          <div class="preview-dialog-head">
            <h2 id="create-user-title">Новый пользователь</h2>
            <button
              class="icon-button modal-close-button"
              type="button"
              aria-label="Закрыть"
              @click="closeCreateUserModal"
            >
              <X :size="16" />
            </button>
          </div>
          <div class="orchestration-config-form">
            <label>
              <span>Источник</span>
              <select v-model="createUserForm.source">
                <option v-for="option in sourceOptions" :key="option.value" :value="option.value">
                  {{ option.label }}
                </option>
              </select>
              <small class="auth-roles-hint">
                {{ sourceOptions.find((option) => option.value === createUserForm.source)?.hint }}
              </small>
            </label>
            <label>
              <span>Логин</span>
              <input v-model="createUserForm.username" autocomplete="off" />
              <small v-if="createUserForm.source === 'ldap'" class="auth-roles-hint">
                Совпадает с атрибутом из настроек LDAP.
              </small>
            </label>
            <label v-if="createUserForm.source === 'local'">
              <span>Пароль</span>
              <input v-model="createUserForm.password" autocomplete="new-password" type="password" />
            </label>
            <div class="form-field">
              <span>Роли</span>
              <AppTagPicker
                v-model="createUserForm.roles"
                :options="roleOptions"
                add-label="Добавить роль"
                remove-label="Убрать роль"
                placeholder="Роли не выбраны"
                aria-label="Роли"
              />
            </div>
            <label class="toggle-row auth-active-toggle">
              <span>Активен</span>
              <input v-model="createUserForm.active" type="checkbox" />
              <span class="toggle-switch"></span>
            </label>
          </div>
          <div class="executor-deploy-dialog-actions">
            <button class="text-button" type="button" @click="closeCreateUserModal">Отмена</button>
            <button class="primary-button" type="submit">
              <UserPlus :size="16" />
              Создать
            </button>
          </div>
        </form>
      </div>
    </Transition>

    <Transition name="app-modal">
      <div v-if="passwordModalOpen" class="modal-backdrop">
        <form
          ref="passwordDialog"
          class="orchestration-config-dialog auth-password-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="user-password-title"
          @submit.prevent="guarded(submitUserPassword)"
        >
          <div class="preview-dialog-head">
            <h2 id="user-password-title">Сменить пароль</h2>
            <button
              class="icon-button modal-close-button"
              type="button"
              aria-label="Закрыть"
              @click="closePasswordModal"
            >
              <X :size="16" />
            </button>
          </div>
          <div class="orchestration-config-form">
            <label>
              <span>Пользователь</span>
              <input :value="passwordTarget?.username || ''" disabled />
            </label>
            <label>
              <span>Новый пароль</span>
              <input v-model="passwordDraft" autocomplete="new-password" type="password" />
            </label>
          </div>
          <div class="executor-deploy-dialog-actions">
            <button class="text-button" type="button" @click="closePasswordModal">Отмена</button>
            <button class="primary-button" type="submit" :disabled="!passwordDraft">
              <KeyRound :size="16" />
              Сохранить
            </button>
          </div>
        </form>
      </div>
    </Transition>

    <Transition name="app-modal">
      <div v-if="rolesModalOpen" class="modal-backdrop">
        <form
          ref="rolesDialog"
          class="orchestration-config-dialog auth-password-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="user-roles-title"
          @submit.prevent="guarded(submitUserRoles)"
        >
          <div class="preview-dialog-head">
            <h2 id="user-roles-title">Изменить роли</h2>
            <button class="icon-button modal-close-button" type="button" aria-label="Закрыть" @click="closeRolesModal">
              <X :size="16" />
            </button>
          </div>
          <div class="orchestration-config-form">
            <label>
              <span>Пользователь</span>
              <input :value="rolesTarget?.username || ''" disabled />
            </label>
            <div class="form-field">
              <span>Роли</span>
              <AppTagPicker
                v-model="rolesDraft"
                :options="roleOptions"
                add-label="Добавить роль"
                remove-label="Убрать роль"
                placeholder="Роли не выбраны"
                aria-label="Роли"
              />
            </div>
            <p class="auth-roles-hint">Права суммируются.</p>
          </div>
          <div class="executor-deploy-dialog-actions">
            <button class="text-button" type="button" @click="closeRolesModal">Отмена</button>
            <button class="primary-button" type="submit" :disabled="rolesDraft.length === 0">
              <ShieldCheck :size="16" />
              Сохранить
            </button>
          </div>
        </form>
      </div>
    </Transition>

    <Transition name="app-modal">
      <div v-if="broadcastModalOpen" class="modal-backdrop">
        <form
          ref="broadcastDialog"
          class="orchestration-config-dialog auth-password-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="broadcast-title"
          @submit.prevent="guarded(submitBroadcast)"
        >
          <div class="preview-dialog-head">
            <h2 id="broadcast-title">Отправить уведомление</h2>
            <button
              class="icon-button modal-close-button"
              type="button"
              aria-label="Закрыть"
              @click="closeBroadcastModal"
            >
              <X :size="16" />
            </button>
          </div>
          <div class="orchestration-config-form">
            <label>
              <span>Сообщение</span>
              <textarea
                v-model="broadcastDraft"
                rows="5"
                maxlength="2000"
                placeholder="Например: через 10 минут обновляю стенд, сохраните несохранённые изменения"
              ></textarea>
            </label>
            <p class="auth-roles-hint">
              Получат все, кто сейчас в сети, кроме вас (сейчас таких {{ othersOnline }}). Уведомление висит, пока его
              не закроют, и нигде не хранится: кто не в сети, его не увидит.
            </p>
          </div>
          <div class="executor-deploy-dialog-actions">
            <button class="text-button" type="button" @click="closeBroadcastModal">Отмена</button>
            <button class="primary-button" type="submit" :disabled="!broadcastDraft.trim()">
              <Megaphone :size="16" />
              Отправить
            </button>
          </div>
        </form>
      </div>
    </Transition>
  </section>
</template>
