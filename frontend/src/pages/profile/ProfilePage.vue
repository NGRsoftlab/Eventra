<script setup lang="ts">
import { computed, ref } from "vue";
import { ImagePlus, KeyRound, Trash2 } from "lucide-vue-next";
import { useAppStore } from "../../app/state/store";
import AppAvatar from "../../shared/ui/AppAvatar.vue";
import AccessTokens from "./AccessTokens.vue";
import { useContextRefresh } from "../../shared/ui/useContextRefresh";

const {
  currentUser,
  isSystemAdmin,
  passwordForm,
  changePassword,
  saveOwnAvatar,
  removeOwnAvatar,
  guarded,
  shortDate,
  checkAuth,
} = useAppStore();

useContextRefresh(() => guarded(checkAuth));

const fileInput = ref<HTMLInputElement | null>(null);
const uploading = ref(false);

const roles = computed(() => currentUser.value?.roles || []);
const hasAvatar = computed(() => Boolean(currentUser.value?.avatar_updated_at));

function pickFile() {
  fileInput.value?.click();
}

async function onFileSelected(event: Event) {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = "";
  if (!file) return;
  uploading.value = true;
  try {
    await guarded(() => saveOwnAvatar(file));
  } finally {
    uploading.value = false;
  }
}

async function submitPassword() {
  await changePassword();
}
</script>

<template>
  <section class="view-grid profile-grid">
    <div class="table-panel wide">
      <div class="panel-title">
        <strong>Профиль</strong>
      </div>
      <div class="profile-body">
        <div class="profile-identity">
          <AppAvatar
            :user-id="currentUser?.id || 0"
            :username="currentUser?.username"
            :updated-at="currentUser?.avatar_updated_at"
            :size="96"
          />
          <div class="profile-identity-text">
            <strong class="profile-username">{{ currentUser?.username || "—" }}</strong>
            <div class="profile-roles template-source-list">
              <span v-for="role in roles" :key="role" class="source-group-tag">{{ role }}</span>
              <span v-if="isSystemAdmin" class="inline-hint">системный администратор</span>
            </div>
            <div class="profile-meta">
              <span v-if="currentUser?.created_at">
                <span class="inline-label">Создан</span> {{ shortDate(currentUser.created_at) }}
              </span>
              <span v-if="currentUser?.updated_at">
                <span class="inline-label">Изменен</span> {{ shortDate(currentUser.updated_at) }}
              </span>
            </div>
          </div>
        </div>

        <div class="profile-avatar-actions">
          <input ref="fileInput" class="hidden-file-input" type="file" accept="image/*" @change="onFileSelected" />
          <button class="primary-button compact-action" type="button" :disabled="uploading" @click="pickFile">
            <ImagePlus :size="16" />
            {{ hasAvatar ? "Заменить аватар" : "Загрузить аватар" }}
          </button>
          <button
            v-if="hasAvatar"
            class="text-button compact-action"
            type="button"
            :disabled="uploading"
            @click="guarded(removeOwnAvatar)"
          >
            <Trash2 :size="16" />
            Удалить
          </button>
          <small class="settings-note"> PNG, JPEG или GIF до 5 МБ. Обрежется по центру до 400×400. </small>
        </div>
      </div>
    </div>

    <div v-if="currentUser?.source === 'ldap'" class="table-panel wide">
      <div class="panel-title">
        <strong>Смена пароля</strong>
      </div>
      <div class="profile-password-form">
        <p class="inline-hint">Учётка доменная — пароль меняется в каталоге.</p>
      </div>
    </div>

    <form v-else class="table-panel wide" @submit.prevent="guarded(submitPassword)">
      <div class="panel-title">
        <strong>Смена пароля</strong>
      </div>
      <div class="profile-password-form">
        <label>
          <span>Текущий пароль</span>
          <input v-model="passwordForm.current_password" autocomplete="current-password" type="password" />
        </label>
        <label>
          <span>Новый пароль</span>
          <input v-model="passwordForm.new_password" autocomplete="new-password" type="password" />
        </label>
        <div class="form-actions">
          <button class="primary-button compact-action" type="submit">
            <KeyRound :size="16" />
            Сохранить
          </button>
        </div>
      </div>
    </form>

    <AccessTokens v-if="currentUser?.id" />
  </section>
</template>
