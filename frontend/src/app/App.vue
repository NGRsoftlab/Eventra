<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import {
  AlertTriangle,
  BookOpen,
  Cable,
  CheckCircle2,
  ChevronLeft,
  ChevronRight,
  ClipboardList,
  Cpu,
  Network,
  FileCode,
  FileText,
  Gauge,
  GitMerge,
  Info,
  ListChecks,
  Loader2,
  Menu,
  LogOut,
  MessageCircle,
  Monitor,
  Moon,
  Send,
  Server,
  SlidersHorizontal,
  Sun,
  Terminal,
  UserRound,
  Users,
  Workflow,
  X,
  Zap,
} from "lucide-vue-next";
import { createAppStore, provideAppStore, type ViewName } from "./state/store";
import { viewHref } from "./state/lib/view";
import AuditPage from "../pages/audit/AuditPage.vue";
import ExecutorsPage from "../pages/executors/ExecutorsPage.vue";
import PlacementPage from "../pages/placement/PlacementPage.vue";
import ChatPage from "../pages/chat/ChatPage.vue";
import CorrelationPage from "../pages/correlation/CorrelationPage.vue";
import TrafficPage from "../pages/traffic/TrafficPage.vue";
import TrafficTemplatesPage from "../pages/traffic/TrafficTemplatesPage.vue";
import TrafficLoadPage from "../pages/traffic/TrafficLoadPage.vue";
import GitlabPage from "../pages/gitlab/GitlabPage.vue";
import HttpClientPage from "../pages/httpclient/HttpClientPage.vue";
import LoadPage from "../pages/load/LoadPage.vue";
import OverviewPage from "../pages/overview/OverviewPage.vue";
import PlaceholdersPage from "../pages/placeholders/PlaceholdersPage.vue";
import ScriptsPage from "../pages/scripts/ScriptsPage.vue";
import SettingsPage from "../pages/settings/SettingsPage.vue";
import ProfilePage from "../pages/profile/ProfilePage.vue";
import SshPage from "../pages/ssh/SshPage.vue";
import TemplatesPage from "../pages/templates/TemplatesPage.vue";
import UsersPage from "../pages/users/UsersPage.vue";
import AppAvatar from "../shared/ui/AppAvatar.vue";
import AppActionContextMenu from "../shared/ui/AppActionContextMenu.vue";
import AppErrorBoundary from "../shared/ui/AppErrorBoundary.vue";
import AppLogo from "../shared/ui/AppLogo.vue";
import AppPasswordInput from "../shared/ui/AppPasswordInput.vue";
import AppTooltip from "../shared/ui/AppTooltip.vue";
import { useModalDialog } from "../shared/ui/useModalDialog";
import type { PlacementAlert } from "../shared/api/placement";
import NavBadge, { type NavBadgeState, type NavBadgeTone } from "./NavBadge.vue";

const DocsPage = defineAsyncComponent(() => import("../pages/docs/DocsPage.vue"));
const SnakeGame = defineAsyncComponent(() => import("../shared/ui/SnakeGame.vue"));

const store = createAppStore();
provideAppStore(store);

const {
  activeView,
  allowedViews,
  authChecked,
  authRequired,
  backendAvailable,
  backendError,
  currentUser,
  loginForm,
  error,
  toast,
  loading,
  confirmState,
  closeConfirm,
  closeToast,
  runConfirmed,
  submitLogin,
  submitLogout,
  retryBackendCheck,
  guarded,
  navigateToView,
  chatUnreadTotal,
  placementAlerts,
  updateStatus,
} = store;
const confirmDialog = ref<HTMLElement | null>(null);
useModalDialog(confirmDialog, closeConfirm);
type ThemeMode = "system" | "dark" | "light";
const themeMode = ref<ThemeMode>("system");
const systemTheme = ref<"dark" | "light">("dark");
const theme = computed(() => (themeMode.value === "system" ? systemTheme.value : themeMode.value));
const themeToggleTitle = computed(() => {
  if (themeMode.value === "system") return `Тема: системная (${theme.value})`;
  return themeMode.value === "dark" ? "Тема: темная" : "Тема: светлая";
});
let systemThemeQuery: MediaQueryList | null = null;
let compactNavigationQuery: MediaQueryList | null = null;
const THEME_STORAGE_KEY = "epsgen-theme-mode";

const views: Array<{ name: ViewName; label: string; title?: string; icon: unknown; page: unknown }> = [
  { name: "overview", label: "Обзор", icon: Gauge, page: OverviewPage },
  { name: "load", label: "Нагрузка", icon: Zap, page: LoadPage },
  { name: "correlation", label: "Корреляция", icon: Workflow, page: CorrelationPage },
  { name: "traffic", label: "Сценарии", title: "Сценарии трафика", icon: Cable, page: TrafficPage },
  { name: "traffic-templates", label: "Шаблоны", title: "Шаблоны трафика", icon: FileCode, page: TrafficTemplatesPage },
  { name: "traffic-load", label: "Нагрузка", title: "Нагрузка на интерфейс", icon: Gauge, page: TrafficLoadPage },
  { name: "scripts", label: "Скрипты", icon: Terminal, page: ScriptsPage },
  { name: "http", label: "Getman", icon: Send, page: HttpClientPage },
  { name: "ssh", label: "SSH", icon: Server, page: SshPage },
  { name: "gitlab", label: "GitLab", icon: GitMerge, page: GitlabPage },
  { name: "templates", label: "Шаблоны", icon: FileText, page: TemplatesPage },
  { name: "placeholders", label: "Плейсхолдеры", icon: ListChecks, page: PlaceholdersPage },
  { name: "users", label: "Пользователи", icon: Users, page: UsersPage },
  { name: "audit", label: "Аудит", icon: ClipboardList, page: AuditPage },
  { name: "executors", label: "Управляемые хосты", icon: Cpu, page: ExecutorsPage },
  { name: "placement", label: "Размещение", icon: Network, page: PlacementPage },
  { name: "chat", label: "Чат", icon: MessageCircle, page: ChatPage },
  { name: "settings", label: "Настройки", icon: SlidersHorizontal, page: SettingsPage },
  { name: "docs", label: "Документация", icon: BookOpen, page: DocsPage },
  { name: "profile", label: "Профиль", icon: UserRound, page: ProfilePage },
];

// Профиль в боковое меню не попадает: на него ведёт кнопка с аватаром в шапке.
const visibleViews = computed(() =>
  views.filter((view) => view.name !== "profile" && allowedViews.value.includes(view.name))
);

const NAV_GROUPS_STORAGE_KEY = "epsgen-nav-collapsed-groups";

const navGroups: Array<{ id: string; label: string; views: ViewName[] }> = [
  {
    id: "load-testing",
    label: "Отправка событий",
    views: ["overview", "load", "correlation", "templates", "placeholders"],
  },
  { id: "traffic", label: "Трафик", views: ["traffic", "traffic-templates", "traffic-load"] },
  { id: "tools", label: "Инструменты", views: ["http", "scripts", "ssh", "gitlab"] },
  { id: "social", label: "Общение", views: ["chat"] },
  { id: "admin", label: "Администрирование", views: ["users", "audit", "executors", "placement", "settings"] },
  { id: "help", label: "Справка", views: ["docs"] },
];

// A group is only as visible as its contents: a postman user sees Инструменты
// and nothing else, rather than three headers of which two are empty.
const visibleGroups = computed(() =>
  navGroups
    .map((group) => ({
      id: group.id,
      label: group.label,
      items: group.views
        .map((name) => views.find((view) => view.name === name))
        .filter((view): view is (typeof views)[number] => Boolean(view && allowedViews.value.includes(view.name))),
    }))
    .filter((group) => group.items.length > 0)
);

// Collapsed ids are stored rather than expanded ones, so a group added later
// shows up open instead of silently hidden by an old saved state.
const collapsedGroups = ref<string[]>([]);

function isGroupOpen(id: string) {
  return !collapsedGroups.value.includes(id);
}

function toggleGroup(id: string) {
  const index = collapsedGroups.value.indexOf(id);
  if (index === -1) collapsedGroups.value.push(id);
  else collapsedGroups.value.splice(index, 1);
}

// The page you are on must never be hidden inside a folded group — that would
// leave the sidebar with no indication of where you are.
function revealActiveGroup() {
  const group = visibleGroups.value.find((entry) => entry.items.some((item) => item.name === activeView.value));
  if (!group) return;
  const index = collapsedGroups.value.indexOf(group.id);
  if (index !== -1) collapsedGroups.value.splice(index, 1);
}
const currentView = computed(
  () =>
    views.find((view) => view.name === activeView.value && allowedViews.value.includes(view.name)) ||
    visibleViews.value[0] ||
    views[0]
);
const sidebarCollapsed = ref(false);
const snakeOpen = ref(false);
let brandClickCount = 0;
const compactNavigation = ref(false);
const mobileNavOpen = ref(false);

const MOBILE_BAR_LIMIT = 4;

const groupedViews = computed(() => visibleGroups.value.flatMap((group) => group.items));

const mobileBarViews = computed(() => {
  const items = groupedViews.value.slice(0, MOBILE_BAR_LIMIT);
  if (items.some((item) => item.name === activeView.value)) return items;
  const active = groupedViews.value.find((item) => item.name === activeView.value);
  if (!active) return items;
  return [...items.slice(0, MOBILE_BAR_LIMIT - 1), active];
});

const ALERT_REASONS: Record<PlacementAlert["reason"], string> = {
  offline: "нет связи",
  quarantined: "карантин",
};

const BADGE_WEIGHT: Record<NavBadgeTone, number> = { accent: 0, warn: 1, danger: 2 };

const placementBadge = computed<NavBadgeState | null>(() => {
  const summary = placementAlerts.value;
  if (!summary) return null;
  const lines = summary.alerts.map((item) => `${item.name}: ${ALERT_REASONS[item.reason] ?? item.reason}`);
  if (summary.usable === 0) {
    return {
      text: summary.alerts.length > 0 ? String(summary.alerts.length) : "!",
      tone: "danger",
      title: ["Нет генераторов, готовых принять нагрузку", ...lines].join("\n"),
    };
  }
  if (summary.alerts.length === 0) return null;
  return { text: String(summary.alerts.length), tone: "warn", title: lines.join("\n") };
});

const navBadges = computed<Partial<Record<ViewName, NavBadgeState>>>(() => {
  const badges: Partial<Record<ViewName, NavBadgeState>> = {};
  if (chatUnreadTotal.value > 0) badges.chat = { text: String(chatUnreadTotal.value), tone: "accent" };
  if (placementBadge.value) badges.placement = placementBadge.value;
  const update = updateStatus.value?.available;
  if (update) {
    badges.settings = { text: "1", tone: "accent", title: `Доступно обновление Eventra ${update.version}` };
  }
  return badges;
});

function strongestBadge(names: ViewName[]) {
  let strongest: NavBadgeState | null = null;
  for (const name of names) {
    const badge = navBadges.value[name];
    if (badge && (!strongest || BADGE_WEIGHT[badge.tone] > BADGE_WEIGHT[strongest.tone])) strongest = badge;
  }
  return strongest;
}

function groupBadge(items: Array<{ name: ViewName }>) {
  return strongestBadge(items.map((item) => item.name));
}

const hiddenBadge = computed(() => {
  const shown = new Set(mobileBarViews.value.map((item) => item.name));
  return strongestBadge(groupedViews.value.map((item) => item.name).filter((name) => !shown.has(name)));
});

function isPlainClick(event: MouseEvent) {
  return event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey;
}

function onBrandClick(event: MouseEvent) {
  if (!isPlainClick(event)) return;
  event.preventDefault();
  navigateToView("overview");
  brandClickCount += 1;
  if (brandClickCount < 10) return;
  brandClickCount = 0;
  snakeOpen.value = true;
}

function onNavClick(event: MouseEvent, view: ViewName) {
  if (!isPlainClick(event)) return;
  event.preventDefault();
  navigateToView(view);
}

function onSheetNavClick(event: MouseEvent, view: ViewName) {
  if (!isPlainClick(event)) return;
  event.preventDefault();
  mobileNavOpen.value = false;
  navigateToView(view);
}

function readSystemTheme() {
  if (typeof window === "undefined" || !window.matchMedia) return "dark";
  return window.matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark";
}

function isThemeMode(value: string | null): value is ThemeMode {
  return value === "system" || value === "dark" || value === "light";
}

function applyTheme() {
  const style = document.createElement("style");
  style.textContent = "*,*::before,*::after{transition:none !important}";
  document.head.append(style);
  document.documentElement.dataset.theme = theme.value;
  localStorage.setItem(THEME_STORAGE_KEY, themeMode.value);
  void document.body.offsetHeight;
  requestAnimationFrame(() => requestAnimationFrame(() => style.remove()));
}

function toggleTheme(event: MouseEvent) {
  const nextMode = themeMode.value === "system" ? "light" : themeMode.value === "light" ? "dark" : "system";
  const startViewTransition = (
    document as Document & {
      startViewTransition?: (update: () => Promise<void>) => unknown;
    }
  ).startViewTransition;
  if (!startViewTransition) {
    themeMode.value = nextMode;
    return;
  }
  const trigger = event.currentTarget instanceof HTMLElement ? event.currentTarget : null;
  const rect = trigger?.getBoundingClientRect();
  const x = rect ? rect.left + rect.width / 2 : window.innerWidth / 2;
  const y = rect ? rect.top + rect.height / 2 : window.innerHeight / 2;
  const radius = Math.hypot(Math.max(x, window.innerWidth - x), Math.max(y, window.innerHeight - y));
  const root = document.documentElement;
  root.style.setProperty("--theme-transition-x", `${x}px`);
  root.style.setProperty("--theme-transition-y", `${y}px`);
  root.style.setProperty("--theme-transition-radius", `${radius}px`);
  startViewTransition.call(document, async () => {
    themeMode.value = nextMode;
    await nextTick();
  });
}

function toggleSidebar() {
  sidebarCollapsed.value = !sidebarCollapsed.value;
}

const FOOTER_CLICKS_TO_EASTER_EGG = 10;
const FOOTER_CLICK_WINDOW_MS = 3000;
let footerClicks = 0;
let footerClickTimer: ReturnType<typeof setTimeout> | null = null;

function onFooterClick() {
  footerClicks += 1;
  if (footerClickTimer) clearTimeout(footerClickTimer);
  footerClickTimer = setTimeout(() => {
    footerClicks = 0;
    footerClickTimer = null;
  }, FOOTER_CLICK_WINDOW_MS);
  if (footerClicks >= FOOTER_CLICKS_TO_EASTER_EGG) {
    footerClicks = 0;
    if (footerClickTimer) {
      clearTimeout(footerClickTimer);
      footerClickTimer = null;
    }
    store.showToast("Ну хватит уже тыкать!", "success", 3000);
  }
}

function sidebarTooltip(label: string) {
  return sidebarCollapsed.value && !compactNavigation.value ? label : "";
}

onMounted(() => {
  systemTheme.value = readSystemTheme();
  systemThemeQuery = window.matchMedia?.("(prefers-color-scheme: light)") || null;
  compactNavigationQuery = window.matchMedia?.("(max-width: 900px)") || null;
  compactNavigation.value = compactNavigationQuery?.matches || false;
  systemThemeQuery?.addEventListener("change", handleSystemThemeChange);
  compactNavigationQuery?.addEventListener("change", handleCompactNavigationChange);
  const storedTheme = localStorage.getItem(THEME_STORAGE_KEY);
  themeMode.value = isThemeMode(storedTheme) ? storedTheme : "system";
  sidebarCollapsed.value = localStorage.getItem("epsgen-sidebar-collapsed") === "true";
  try {
    const stored = JSON.parse(localStorage.getItem(NAV_GROUPS_STORAGE_KEY) || "[]");
    if (Array.isArray(stored)) collapsedGroups.value = stored.filter((id) => typeof id === "string");
  } catch {
    // A corrupt preference just means every group starts open.
  }
  revealActiveGroup();
  applyTheme();
});

function handleSystemThemeChange() {
  systemTheme.value = readSystemTheme();
}

function handleCompactNavigationChange() {
  compactNavigation.value = compactNavigationQuery?.matches || false;
}

onBeforeUnmount(() => {
  systemThemeQuery?.removeEventListener("change", handleSystemThemeChange);
  compactNavigationQuery?.removeEventListener("change", handleCompactNavigationChange);
});

watch([themeMode, systemTheme], applyTheme);
watch(sidebarCollapsed, (collapsed) => {
  localStorage.setItem("epsgen-sidebar-collapsed", String(collapsed));
});
watch(
  collapsedGroups,
  (groups) => {
    localStorage.setItem(NAV_GROUPS_STORAGE_KEY, JSON.stringify(groups));
  },
  { deep: true }
);
// visibleGroups is empty until the session tells us the user's roles, which
// lands after mount — so the reveal has to run again when the groups appear,
// not only when the view changes.
watch([activeView, visibleGroups], revealActiveGroup);
watch(compactNavigation, (compact) => {
  if (!compact) mobileNavOpen.value = false;
});
</script>

<template>
  <div v-if="!authChecked || !backendAvailable || (authRequired && !currentUser)" class="auth-screen">
    <div v-if="!backendAvailable" class="table-panel auth-panel">
      <div class="panel-title auth-panel-title">
        <AlertTriangle :size="18" />
        Сервер недоступен
      </div>
      <div class="auth-form">
        <p class="auth-backend-message">Не удалось связаться с бэкендом. Проверяем подключение.</p>
        <p v-if="backendError" class="auth-backend-detail">Подробности: {{ backendError }}</p>
        <button class="primary-button compact-action" type="button" @click="retryBackendCheck">Повторить сейчас</button>
      </div>
    </div>
    <form v-else-if="authChecked" class="table-panel auth-panel" @submit.prevent="guarded(submitLogin)">
      <div class="auth-logo"><AppLogo /></div>
      <div class="auth-form">
        <label>
          <span>Пользователь</span>
          <input v-model="loginForm.username" autocomplete="username" />
        </label>
        <label>
          <span>Пароль</span>
          <AppPasswordInput v-model="loginForm.password" autocomplete="current-password" aria-label="Пароль" />
        </label>
        <button class="primary-button compact-action" type="submit">Войти</button>
      </div>
    </form>
    <div v-else class="table-panel auth-panel">
      <div class="panel-title auth-panel-title">
        <Loader2 :size="18" class="spinner" />
        Проверка сессии
      </div>
      <div class="auth-form">
        <p class="auth-backend-message">Связываемся с бэкендом и восстанавливаем сессию.</p>
      </div>
    </div>

    <div class="toast-region" role="status">
      <Transition name="app-toast">
        <div v-if="toast" class="toast-message" :class="toast.kind">
          <span class="toast-icon">
            <CheckCircle2 v-if="toast.kind === 'success'" :size="17" />
            <AlertTriangle v-else-if="toast.kind === 'error'" :size="17" />
            <Info v-else :size="17" />
          </span>
          <span>{{ toast.message }}</span>
          <button class="icon-button tiny-action" type="button" aria-label="Закрыть сообщение" @click="closeToast">
            <X :size="14" />
          </button>
        </div>
      </Transition>
    </div>
    <div v-if="loading" class="loading-bar"></div>
  </div>

  <div v-else class="app-shell" :class="{ 'sidebar-collapsed': sidebarCollapsed }">
    <aside v-if="!compactNavigation" class="sidebar">
      <div class="brand">
        <AppTooltip :text="sidebarTooltip('Eventra — обзор')" placement="right">
          <a class="brand-mark" :href="viewHref('overview')" aria-label="Eventra — обзор" @click="onBrandClick">
            <AppLogo />
          </a>
        </AppTooltip>
        <AppTooltip
          class="sidebar-collapse-control"
          :text="sidebarCollapsed ? 'Развернуть меню' : 'Свернуть меню'"
          placement="right"
        >
          <button
            class="sidebar-collapse-button"
            type="button"
            :aria-label="sidebarCollapsed ? 'Развернуть меню' : 'Свернуть меню'"
            :aria-expanded="!sidebarCollapsed"
            @click="toggleSidebar"
          >
            <ChevronLeft :size="13" />
          </button>
        </AppTooltip>
      </div>

      <!-- A rail this narrow has no room for group headings, so the collapsed
           sidebar stays the flat strip of icons it has always been. -->
      <nav v-if="sidebarCollapsed && !compactNavigation" class="nav-list">
        <AppTooltip
          v-for="view in visibleViews"
          :key="view.name"
          class="nav-tooltip"
          :text="sidebarTooltip(view.title || view.label)"
          placement="right"
        >
          <a
            class="nav-button"
            :class="{ active: activeView === view.name }"
            :href="viewHref(view.name)"
            @click="onNavClick($event, view.name)"
          >
            <component :is="view.icon" :size="18" />
            <span>{{ view.label }}</span>
            <NavBadge :badge="navBadges[view.name]" />
          </a>
        </AppTooltip>
      </nav>

      <nav v-else class="nav-list nav-list-grouped">
        <div v-for="group in visibleGroups" :key="group.id" class="nav-group">
          <button
            class="nav-group-head"
            type="button"
            :aria-expanded="isGroupOpen(group.id)"
            :aria-label="`${isGroupOpen(group.id) ? 'Свернуть' : 'Развернуть'} группу ${group.label}`"
            @click="toggleGroup(group.id)"
          >
            <ChevronRight class="nav-group-chevron" :class="{ open: isGroupOpen(group.id) }" :size="14" />
            <span>{{ group.label }}</span>
            <NavBadge v-if="!isGroupOpen(group.id)" :badge="groupBadge(group.items)" />
          </button>
          <div v-show="isGroupOpen(group.id)" class="nav-group-items">
            <a
              v-for="view in group.items"
              :key="view.name"
              class="nav-button"
              :class="{ active: activeView === view.name }"
              :href="viewHref(view.name)"
              @click="onNavClick($event, view.name)"
            >
              <component :is="view.icon" :size="18" />
              <span>{{ view.label }}</span>
              <NavBadge :badge="navBadges[view.name]" />
            </a>
          </div>
        </div>
      </nav>

      <footer class="sidebar-footer" @click="onFooterClick">Made by Igor Safronov · NGRSOFTLAB</footer>
    </aside>

    <nav v-else class="mobile-nav">
      <a
        v-for="view in mobileBarViews"
        :key="view.name"
        class="mobile-nav-button"
        :class="{ active: activeView === view.name }"
        :href="viewHref(view.name)"
        @click="onNavClick($event, view.name)"
      >
        <component :is="view.icon" :size="19" />
        <span>{{ view.label }}</span>
        <NavBadge :badge="navBadges[view.name]" />
      </a>
      <button
        class="mobile-nav-button"
        :class="{ active: mobileNavOpen }"
        type="button"
        aria-label="Все разделы"
        @click="mobileNavOpen = true"
      >
        <Menu :size="19" />
        <span>Ещё</span>
        <NavBadge :badge="hiddenBadge" />
      </button>
    </nav>

    <div v-if="mobileNavOpen && compactNavigation" class="mobile-nav-sheet" @click.self="mobileNavOpen = false">
      <div class="mobile-nav-panel">
        <div class="mobile-nav-head">
          <strong>Разделы</strong>
          <div class="mobile-nav-head-actions">
            <button class="icon-button" type="button" aria-label="Закрыть" @click="mobileNavOpen = false">
              <X :size="18" />
            </button>
          </div>
        </div>
        <div class="mobile-nav-body">
          <div v-for="group in visibleGroups" :key="group.id" class="mobile-nav-group">
            <span class="mobile-nav-group-label">{{ group.label }}</span>
            <div class="mobile-nav-group-items">
              <a
                v-for="view in group.items"
                :key="view.name"
                class="mobile-nav-item"
                :class="{ active: activeView === view.name }"
                :href="viewHref(view.name)"
                @click="onSheetNavClick($event, view.name)"
              >
                <component :is="view.icon" :size="18" />
                <span>{{ view.label }}</span>
                <NavBadge :badge="navBadges[view.name]" />
              </a>
            </div>
          </div>
        </div>
      </div>
    </div>

    <main class="workspace">
      <header class="topbar">
        <div>
          <h1>{{ currentView.title || currentView.label }}</h1>
        </div>
        <div v-if="currentUser && authRequired" class="topbar-actions auth-topbar-actions">
          <AppTooltip :text="themeToggleTitle">
            <button
              class="icon-button topbar-theme-button"
              type="button"
              :aria-label="themeToggleTitle"
              @click="toggleTheme"
            >
              <Monitor v-if="themeMode === 'system'" :size="18" />
              <Sun v-else-if="theme === 'dark'" :size="18" />
              <Moon v-else :size="18" />
            </button>
          </AppTooltip>
          <AppTooltip :text="currentUser.roles.join(', ')">
            <a
              class="topbar-profile-button"
              :class="{ active: activeView === 'profile' }"
              :href="viewHref('profile')"
              @click="onNavClick($event, 'profile')"
            >
              <AppAvatar
                :user-id="currentUser.id"
                :username="currentUser.username"
                :updated-at="currentUser.avatar_updated_at"
                :size="26"
              />
              <span class="topbar-profile-name">{{ currentUser.username }}</span>
            </a>
          </AppTooltip>
          <button class="text-button compact-action" type="button" @click="guarded(submitLogout)">
            <LogOut :size="16" />
            Выйти
          </button>
        </div>
      </header>

      <div class="toast-region" role="status">
        <Transition name="app-toast">
          <div v-if="toast" class="toast-message" :class="toast.kind">
            <span class="toast-icon">
              <CheckCircle2 v-if="toast.kind === 'success'" :size="17" />
              <AlertTriangle v-else-if="toast.kind === 'error'" :size="17" />
              <Info v-else :size="17" />
            </span>
            <span>{{ toast.message }}</span>
            <button class="icon-button tiny-action" type="button" aria-label="Закрыть сообщение" @click="closeToast">
              <X :size="14" />
            </button>
          </div>
        </Transition>
      </div>

      <AppErrorBoundary :reset-key="currentView.name" :label="currentView.title || currentView.label">
        <component :is="currentView.page" />
      </AppErrorBoundary>

      <Transition name="app-modal">
        <div v-if="confirmState.open" class="modal-backdrop">
          <div
            ref="confirmDialog"
            class="confirm-dialog"
            role="alertdialog"
            aria-modal="true"
            aria-labelledby="confirm-dialog-title"
            aria-describedby="confirm-dialog-message"
          >
            <div class="confirm-icon" :class="{ danger: confirmState.danger }">
              <AlertTriangle :size="22" />
            </div>
            <div class="confirm-content">
              <h2 id="confirm-dialog-title">{{ confirmState.title }}</h2>
              <p id="confirm-dialog-message">{{ confirmState.message }}</p>
              <div class="form-actions">
                <button class="text-button" type="button" @click="closeConfirm">Отмена</button>
                <button
                  class="primary-button"
                  :class="{ danger: confirmState.danger }"
                  type="button"
                  @click="runConfirmed"
                >
                  {{ confirmState.confirmLabel }}
                </button>
              </div>
            </div>
          </div>
        </div>
      </Transition>

      <div v-if="loading" class="loading-bar"></div>
    </main>
  </div>

  <SnakeGame v-if="snakeOpen" @close="snakeOpen = false" />
  <AppActionContextMenu />
</template>
