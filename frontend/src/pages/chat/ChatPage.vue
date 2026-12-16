<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import {
  Check,
  CheckCheck,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Download,
  FileText,
  Image as ImageIcon,
  MessageCircle,
  Paperclip,
  Send,
  Trash2,
  X,
} from "lucide-vue-next";
import { useAppStore } from "../../app/state/store";
import AppAvatar from "../../shared/ui/AppAvatar.vue";
import AppTooltip from "../../shared/ui/AppTooltip.vue";
import AppEmojiPicker from "../../shared/ui/AppEmojiPicker.vue";
import { useModalDialog } from "../../shared/ui/useModalDialog";
import { useContextRefresh } from "../../shared/ui/useContextRefresh";
import { messageParts } from "../../shared/lib/linkify";
import { chatAttachmentURL, type ChatAttachment, type ChatMessage } from "../../shared/api/chat";

const {
  currentUser,
  chatMessages,
  chatActivePartnerId,
  chatActivePartner,
  chatLoadingMessages,
  chatLoadingOlder,
  chatHistoryStart,
  chatHistoryPaged,
  chatDraft,
  chatPendingAttachments,
  chatUploading,
  chatUploadProgress,
  chatRoster,
  enterChat,
  leaveChat,
  openConversation,
  sendChat,
  attachChatFiles,
  detachChatAttachment,
  loadOlderChatMessages,
  confirmClearConversation,
  shortDate,
  formatBytes,
} = useAppStore();

const messagesEl = ref<HTMLElement | null>(null);
const inputEl = ref<HTMLTextAreaElement | null>(null);
const fileInput = ref<HTMLInputElement | null>(null);
const filter = ref("");
const dropping = ref(false);
const viewerIndex = ref<number | null>(null);
const viewerDialog = ref<HTMLElement | null>(null);
useModalDialog(viewerDialog, closeViewer);

// На узком экране список и переписка не помещаются рядом, поэтому работают как
// в мессенджере: сначала список, по выбору — переписка с кнопкой «назад».
const COMPACT_QUERY = "(max-width: 900px)";
const compact = ref(typeof window === "undefined" ? false : window.matchMedia(COMPACT_QUERY).matches);
let compactQuery: MediaQueryList | null = null;

const showRoster = computed(() => !compact.value || chatActivePartnerId.value === null);
const showThread = computed(() => !compact.value || chatActivePartnerId.value !== null);

function onCompactChange(event: MediaQueryListEvent) {
  compact.value = event.matches;
}

// The composer grows with the draft instead of scrolling inside itself: a
// textarea with its own scrollbar hides the beginning of what you just typed.
function autoGrow() {
  const el = inputEl.value;
  if (!el) return;
  el.style.height = "auto";
  el.style.height = `${el.scrollHeight}px`;
}

const filteredRoster = computed(() => {
  const query = filter.value.trim().toLowerCase();
  if (!query) return chatRoster.value;
  return chatRoster.value.filter((item) => item.username.toLowerCase().includes(query));
});

const myId = computed(() => currentUser.value?.id ?? -1);

function receiptTooltip(message: ChatMessage) {
  if (!message.read) return "Отправлено, ещё не прочитано";
  const stamp = shortDate(message.read_at);
  return stamp ? `Прочитано ${stamp}` : "Прочитано";
}

// Картинки открываются прямо в переписке, без новой вкладки: так из диалога не
// пропадает контекст, а снимки листаются стрелками по всей истории.
const viewerImages = computed(() =>
  chatMessages.value.flatMap((message) => message.attachments.filter((file) => file.kind === "image"))
);
const viewerImage = computed(() =>
  viewerIndex.value === null ? null : (viewerImages.value[viewerIndex.value] ?? null)
);
const viewerPosition = computed(() => (viewerIndex.value === null ? 0 : viewerIndex.value + 1));

function openViewer(file: ChatAttachment) {
  const index = viewerImages.value.findIndex((item) => item.id === file.id);
  if (index < 0) return;
  viewerIndex.value = index;
}

function closeViewer() {
  viewerIndex.value = null;
}

function stepViewer(delta: number) {
  const total = viewerImages.value.length;
  if (viewerIndex.value === null || total < 2) return;
  viewerIndex.value = (viewerIndex.value + delta + total) % total;
}

function onViewerKeydown(event: KeyboardEvent) {
  if (event.defaultPrevented) return;
  if (event.key === "ArrowLeft") stepViewer(-1);
  if (event.key === "ArrowRight") stepViewer(1);
}

function atBottomNow(): boolean {
  const el = messagesEl.value;
  if (!el) return true;
  return el.scrollHeight - el.scrollTop - el.clientHeight <= BOTTOM_SLACK;
}

function scrollToBottom() {
  void nextTick(() => {
    const el = messagesEl.value;
    if (!el) return;
    el.scrollTop = el.scrollHeight;
    atBottom.value = true;
    messagesBelow.value = 0;
  });
}

// Кнопка «вниз»: пока читатель листает историю, новые сообщения копятся внизу и
// счётчик на кнопке показывает, сколько их прилетело.
function scrollToLatest() {
  const el = messagesEl.value;
  if (!el) return;
  jumping = true;
  atBottom.value = true;
  messagesBelow.value = 0;
  el.scrollTo({ top: el.scrollHeight, behavior: "smooth" });
  if (jumpTimer !== null) window.clearTimeout(jumpTimer);
  jumpTimer = window.setTimeout(() => {
    jumping = false;
    atBottom.value = atBottomNow();
  }, 600);
}

const HISTORY_PREFETCH = 120;
const BOTTOM_SLACK = 48;

const atBottom = ref(true);
const messagesBelow = ref(0);
let jumping = false;
let jumpTimer: number | null = null;

let firstMessageId: number | null = null;
let lastMessageId: number | null = null;

function rememberMessageEdges() {
  const items = chatMessages.value;
  firstMessageId = items[0]?.id ?? null;
  lastMessageId = items[items.length - 1]?.id ?? null;
}

// История догружается сверху и растёт вверх, поэтому кадр приходится удерживать
// руками: иначе список уезжает на высоту добавленной страницы и уже прочитанное
// приходится листать заново. Новое сообщение снизу подкручивает переписку только
// если читатель и так стоял в конце.
watch(
  () => chatMessages.value.length,
  (next, previous) => {
    const items = chatMessages.value;
    const nextFirst = items[0]?.id ?? null;
    const nextLast = items[items.length - 1]?.id ?? null;
    const previousFirst = firstMessageId;
    const previousLast = lastMessageId;
    firstMessageId = nextFirst;
    lastMessageId = nextLast;
    if (next <= previous) return;
    const el = messagesEl.value;
    if (!el) return;
    const height = el.scrollHeight;
    const top = el.scrollTop;
    if (previousFirst !== null && nextFirst !== previousFirst && nextLast === previousLast) {
      void nextTick(() => {
        el.scrollTop = top + (el.scrollHeight - height);
      });
      atBottom.value = false;
      return;
    }
    const appended = previous > 0 && items[previous - 1]?.id === previousLast;
    if (!appended) {
      messagesBelow.value = 0;
      atBottom.value = atBottomNow();
      return;
    }
    if (height - top - el.clientHeight <= BOTTOM_SLACK) {
      scrollToBottom();
      return;
    }
    messagesBelow.value += next - previous;
    atBottom.value = false;
  },
  { flush: "pre" }
);

async function selectPartner(partnerId: number) {
  if (chatActivePartnerId.value === partnerId) return;
  await openConversation(partnerId);
  rememberMessageEdges();
  scrollToBottom();
}

async function submit() {
  const hadContent = chatDraft.value.trim().length > 0 || chatPendingAttachments.value.length > 0;
  await sendChat();
  void nextTick(autoGrow);
  if (hadContent) scrollToBottom();
}

function pickFiles() {
  fileInput.value?.click();
}

function onFilesPicked(event: Event) {
  const input = event.target as HTMLInputElement;
  void attachFiles(Array.from(input.files ?? []));
  input.value = "";
}

function attachFiles(files: File[]) {
  if (files.length === 0) return;
  void attachChatFiles(files).then(() => nextTick(autoGrow));
}

function onDrop(event: DragEvent) {
  dropping.value = false;
  attachFiles(Array.from(event.dataTransfer?.files ?? []));
}

// Ctrl+V со скриншотом в буфере прикрепляет картинку: так удобнее всего
// поделиться тем, что видно на экране.
function onPaste(event: ClipboardEvent) {
  const files = Array.from(event.clipboardData?.files ?? []);
  if (files.length === 0) return;
  event.preventDefault();
  attachFiles(files);
}

// Смайлик встаёт в позицию курсора, а не в конец: иначе им нельзя дополнить
// уже набранную фразу.
function insertEmoji(emoji: string) {
  const el = inputEl.value;
  if (!el) {
    chatDraft.value += emoji;
    return;
  }
  const start = el.selectionStart ?? chatDraft.value.length;
  const end = el.selectionEnd ?? start;
  chatDraft.value = chatDraft.value.slice(0, start) + emoji + chatDraft.value.slice(end);
  void nextTick(() => {
    const caret = start + emoji.length;
    el.focus();
    el.setSelectionRange(caret, caret);
    autoGrow();
  });
}

function onKeydown(event: KeyboardEvent) {
  if (event.key === "Enter" && !event.shiftKey) {
    event.preventDefault();
    void submit();
  }
}

function closeThread() {
  leaveChat();
}

function clearThread() {
  const partnerId = chatActivePartnerId.value;
  if (partnerId === null) return;
  confirmClearConversation(partnerId);
}

function onMessagesScroll(event: Event) {
  const el = event.target as HTMLElement;
  const bottom = el.scrollHeight - el.scrollTop - el.clientHeight <= BOTTOM_SLACK;
  if (bottom) jumping = false;
  if (!jumping) {
    atBottom.value = bottom;
    if (bottom) messagesBelow.value = 0;
  }
  if (el.scrollTop > HISTORY_PREFETCH) return;
  void loadOlderChatMessages();
}

async function refreshPage() {
  const partnerId = chatActivePartnerId.value;
  await enterChat();
  if (partnerId !== null) await openConversation(partnerId);
}

useContextRefresh(refreshPage);

// Просмотрщик слушает клавиатуру только пока открыт, а при смене собеседника
// или удалении картинки из истории закрывается сам.
watch(viewerIndex, (value, previous) => {
  if (value !== null && previous === null) window.addEventListener("keydown", onViewerKeydown);
  if (value === null && previous !== null) window.removeEventListener("keydown", onViewerKeydown);
});

watch(viewerImages, (images) => {
  if (viewerIndex.value !== null && viewerIndex.value >= images.length) closeViewer();
});

watch(chatActivePartnerId, () => closeViewer());

onMounted(() => {
  void enterChat();
  rememberMessageEdges();
  autoGrow();
  compactQuery = window.matchMedia(COMPACT_QUERY);
  compact.value = compactQuery.matches;
  compactQuery.addEventListener("change", onCompactChange);
});

onBeforeUnmount(() => {
  leaveChat();
  if (jumpTimer !== null) window.clearTimeout(jumpTimer);
  window.removeEventListener("keydown", onViewerKeydown);
  compactQuery?.removeEventListener("change", onCompactChange);
  compactQuery = null;
});
</script>

<template>
  <div class="chat-layout" :class="{ 'chat-compact': compact }">
    <aside v-if="showRoster" class="chat-sidebar">
      <div class="chat-search">
        <input v-model="filter" type="text" placeholder="Поиск собеседника" />
      </div>
      <div class="chat-roster">
        <button
          v-for="person in filteredRoster"
          :key="person.id"
          class="chat-roster-item"
          :class="{ active: person.id === chatActivePartnerId }"
          type="button"
          @click="selectPartner(person.id)"
        >
          <AppAvatar
            :user-id="person.id"
            :username="person.username"
            :updated-at="person.avatarUpdatedAt"
            :online="person.online"
            show-presence
          />
          <span class="chat-roster-body">
            <span class="chat-roster-name">{{ person.username }}</span>
            <span class="chat-roster-preview">{{ person.lastBody || "Нет сообщений" }}</span>
          </span>
          <span v-if="person.unread > 0" class="chat-unread-badge">{{ person.unread }}</span>
        </button>
        <p v-if="filteredRoster.length === 0" class="chat-empty-roster">Никого не найдено</p>
      </div>
    </aside>

    <section v-if="showThread" class="chat-thread">
      <template v-if="chatActivePartnerId !== null">
        <header class="chat-thread-head">
          <button
            v-if="compact"
            class="chat-thread-back"
            type="button"
            aria-label="К списку собеседников"
            @click="closeThread"
          >
            <ChevronLeft :size="18" />
          </button>
          <AppAvatar
            v-if="chatActivePartner"
            :user-id="chatActivePartner.id"
            :username="chatActivePartner.username"
            :updated-at="chatActivePartner.avatar_updated_at"
            :online="chatActivePartner.online"
            :size="32"
            show-presence
          />
          <div class="chat-thread-title">
            <strong>{{ chatActivePartner?.username || "Пользователь" }}</strong>
            <span class="chat-thread-status">{{ chatActivePartner?.online ? "в сети" : "не в сети" }}</span>
          </div>
          <button
            class="chat-thread-clear"
            type="button"
            title="Очистить переписку"
            aria-label="Очистить переписку"
            :disabled="chatMessages.length === 0"
            @click="clearThread"
          >
            <Trash2 :size="16" />
          </button>
        </header>

        <div class="chat-messages-wrap">
          <div
            ref="messagesEl"
            class="chat-messages"
            :class="{ 'chat-dropping': dropping }"
            @scroll="onMessagesScroll"
            @dragover.prevent="dropping = true"
            @dragleave="dropping = false"
            @drop.prevent="onDrop"
          >
            <p v-if="chatLoadingMessages" class="chat-hint">Загрузка…</p>
            <p v-else-if="chatMessages.length === 0" class="chat-hint">Сообщений нет.</p>
            <p v-else-if="chatLoadingOlder" class="chat-history-hint">Загрузка истории…</p>
            <p v-else-if="chatHistoryStart && chatHistoryPaged" class="chat-history-hint">Начало переписки</p>
            <div
              v-for="message in chatMessages"
              :key="message.id"
              class="chat-bubble"
              :class="{ own: message.sender_id === myId }"
            >
              <div v-if="message.attachments?.length" class="chat-bubble-files">
                <template v-for="file in message.attachments" :key="file.id">
                  <button
                    v-if="file.kind === 'image'"
                    class="chat-image"
                    type="button"
                    :title="`Открыть ${file.name}`"
                    :aria-label="`Открыть ${file.name}`"
                    @click="openViewer(file)"
                  >
                    <img
                      v-if="file.has_preview"
                      :src="chatAttachmentURL(file.id, true)"
                      :alt="file.name"
                      :width="file.preview_width || undefined"
                      :height="file.preview_height || undefined"
                      loading="lazy"
                    />
                    <span v-else class="chat-image-fallback">
                      <ImageIcon :size="18" />
                      {{ file.name }}
                    </span>
                  </button>
                  <a v-else class="chat-file" :href="chatAttachmentURL(file.id)" :download="file.name">
                    <FileText :size="16" />
                    <span class="chat-file-name">{{ file.name }}</span>
                    <span class="chat-file-size">{{ formatBytes(file.size) }}</span>
                    <Download :size="14" />
                  </a>
                </template>
              </div>
              <span v-if="message.body" class="chat-bubble-body">
                <template v-for="(part, index) in messageParts(message.body)" :key="index">
                  <a
                    v-if="part.kind === 'link'"
                    class="chat-link"
                    :href="part.href"
                    target="_blank"
                    rel="noopener noreferrer"
                    >{{ part.text }}</a
                  >
                  <template v-else>{{ part.text }}</template>
                </template>
              </span>
              <span class="chat-bubble-time">
                {{ shortDate(message.created_at) }}
                <AppTooltip v-if="message.sender_id === myId" :text="receiptTooltip(message)">
                  <span class="chat-bubble-receipt" :class="{ read: message.read }">
                    <CheckCheck v-if="message.read" :size="13" />
                    <Check v-else :size="13" />
                  </span>
                </AppTooltip>
              </span>
            </div>
          </div>

          <button
            v-if="!atBottom && chatMessages.length > 0"
            class="chat-jump"
            type="button"
            :title="messagesBelow > 0 ? 'К новым сообщениям' : 'К последним сообщениям'"
            :aria-label="messagesBelow > 0 ? 'К новым сообщениям' : 'К последним сообщениям'"
            @click="scrollToLatest"
          >
            <ChevronDown :size="16" />
            <span v-if="messagesBelow > 0" class="chat-jump-count">{{
              messagesBelow > 99 ? "99+" : messagesBelow
            }}</span>
          </button>
        </div>

        <form class="chat-composer" @submit.prevent="submit">
          <div v-if="chatPendingAttachments.length > 0 || chatUploading" class="chat-pending">
            <div v-for="file in chatPendingAttachments" :key="file.id" class="chat-pending-item">
              <img v-if="file.kind === 'image' && file.has_preview" :src="chatAttachmentURL(file.id, true)" alt="" />
              <FileText v-else :size="14" />
              <span class="chat-pending-name" :title="file.name">{{ file.name }}</span>
              <span class="chat-pending-size">{{ formatBytes(file.size) }}</span>
              <button
                type="button"
                class="chat-pending-remove"
                :title="`Убрать ${file.name}`"
                :aria-label="`Убрать ${file.name}`"
                @click="detachChatAttachment(file.id)"
              >
                <X :size="12" />
              </button>
            </div>
            <span v-if="chatUploading" class="chat-pending-progress">
              <Paperclip :size="12" />
              Загрузка… {{ chatUploadProgress }}%
            </span>
          </div>
          <div class="chat-input-wrap">
            <textarea
              ref="inputEl"
              v-model="chatDraft"
              rows="1"
              class="chat-input"
              placeholder="Сообщение…"
              @keydown="onKeydown"
              @input="autoGrow"
              @paste="onPaste"
            ></textarea>
            <button
              class="chat-attach"
              type="button"
              :disabled="chatUploading"
              title="Прикрепить файл"
              aria-label="Прикрепить файл"
              @click="pickFiles"
            >
              <Paperclip :size="16" />
            </button>
            <AppEmojiPicker @select="insertEmoji" />
            <button
              class="chat-send"
              type="submit"
              :disabled="chatUploading || (!chatDraft.trim() && chatPendingAttachments.length === 0)"
              aria-label="Отправить"
            >
              <Send :size="16" />
            </button>
            <input
              ref="fileInput"
              class="chat-file-input"
              type="file"
              multiple
              aria-label="Прикрепить файлы"
              @change="onFilesPicked"
            />
          </div>
        </form>
      </template>

      <div v-else class="chat-placeholder">
        <MessageCircle :size="42" />
        <p>Выберите собеседника слева.</p>
      </div>
    </section>

    <Teleport to="body">
      <div
        v-if="viewerImage"
        ref="viewerDialog"
        class="chat-viewer"
        role="dialog"
        aria-modal="true"
        :aria-label="viewerImage.name"
        @click.self="closeViewer"
      >
        <header class="chat-viewer-bar">
          <span class="chat-viewer-name" :title="viewerImage.name">{{ viewerImage.name }}</span>
          <span class="chat-viewer-size">{{ formatBytes(viewerImage.size) }}</span>
          <a
            class="chat-viewer-button"
            :href="chatAttachmentURL(viewerImage.id)"
            :download="viewerImage.name"
            title="Скачать"
            aria-label="Скачать"
          >
            <Download :size="16" />
          </a>
          <button class="chat-viewer-button" type="button" title="Закрыть" aria-label="Закрыть" @click="closeViewer">
            <X :size="18" />
          </button>
        </header>

        <button
          v-if="viewerImages.length > 1"
          class="chat-viewer-step chat-viewer-prev"
          type="button"
          title="Предыдущая картинка"
          aria-label="Предыдущая картинка"
          @click.stop="stepViewer(-1)"
        >
          <ChevronLeft :size="22" />
        </button>

        <img class="chat-viewer-image" :src="chatAttachmentURL(viewerImage.id)" :alt="viewerImage.name" @click.stop />

        <button
          v-if="viewerImages.length > 1"
          class="chat-viewer-step chat-viewer-next"
          type="button"
          title="Следующая картинка"
          aria-label="Следующая картинка"
          @click.stop="stepViewer(1)"
        >
          <ChevronRight :size="22" />
        </button>

        <span v-if="viewerImages.length > 1" class="chat-viewer-counter">
          {{ viewerPosition }} / {{ viewerImages.length }}
        </span>
      </div>
    </Teleport>
  </div>
</template>
