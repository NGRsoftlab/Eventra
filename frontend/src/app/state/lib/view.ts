import type { UserRole } from "../../../shared/api/types";

export type ViewName =
  | "overview"
  | "load"
  | "correlation"
  | "traffic"
  | "traffic-templates"
  | "traffic-load"
  | "templates"
  | "placeholders"
  | "users"
  | "audit"
  | "executors"
  | "placement"
  | "scripts"
  | "http"
  | "ssh"
  | "gitlab"
  | "chat"
  | "settings"
  | "docs"
  | "profile";

export const VIEW_STORAGE_KEY = "epsgen-active-view";

export const VIEW_QUERY_KEY = "view";

export const viewNames: ViewName[] = [
  "overview",
  "load",
  "correlation",
  "traffic",
  "traffic-templates",
  "traffic-load",
  "templates",
  "placeholders",
  "users",
  "audit",
  "executors",
  "placement",
  "scripts",
  "http",
  "ssh",
  "gitlab",
  "chat",
  "settings",
  "docs",
  "profile",
];

export function isViewName(value: string | null): value is ViewName {
  return Boolean(value && viewNames.includes(value as ViewName));
}

const roleViews: Record<UserRole, ViewName[]> = {
  admin: [...viewNames],
  operator: viewNames.filter(
    (name) =>
      name !== "users" &&
      name !== "audit" &&
      name !== "executors" &&
      name !== "placement" &&
      name !== "scripts" &&
      name !== "http" &&
      name !== "ssh" &&
      name !== "gitlab" &&
      name !== "settings"
  ),
  postman: ["http", "chat"],
  script: ["scripts", "chat"],
  ssh: ["ssh", "chat"],
  gitlab: ["gitlab", "chat"],
};

// Mirrors AllowPath in internal/domain/auth/policy.go: a tab is shown when at
// least one of the user's roles can call the endpoints behind it. Platform
// settings are the exception — they belong to the configured system admin
// alone, exactly like the /api/settings guard on the backend.
export function viewsForRoles(roles: readonly string[] | null | undefined, systemAdmin = false): ViewName[] {
  const granted = new Set<ViewName>();
  for (const role of roles || []) {
    for (const view of roleViews[role as UserRole] || []) {
      granted.add(view);
    }
  }
  if (!systemAdmin) granted.delete("settings");
  granted.delete("profile");
  granted.delete("docs");
  if (granted.size === 0) return [];
  // Свой профиль есть у всех, кто вообще вошёл: страница живёт вне ролей и в
  // боковом меню не показывается — на неё ведёт кнопка в шапке.
  granted.add("profile");
  // Документация не зависит от ролей: её читают все, кто вообще вошёл.
  granted.add("docs");
  return viewNames.filter((name) => granted.has(name));
}

export function viewHref(view: ViewName) {
  try {
    const url = new URL(window.location.href);
    url.searchParams.set(VIEW_QUERY_KEY, view);
    url.hash = "";
    return `${url.pathname}${url.search}`;
  } catch {
    return `?${VIEW_QUERY_KEY}=${view}`;
  }
}

export function syncViewURL(view: ViewName) {
  try {
    const url = new URL(window.location.href);
    if (url.searchParams.get(VIEW_QUERY_KEY) === view) return;
    url.searchParams.set(VIEW_QUERY_KEY, view);
    window.history.replaceState(null, "", `${url.pathname}${url.search}${url.hash}`);
  } catch {}
}

export function initialView(): ViewName {
  try {
    const requested = new URLSearchParams(window.location.search).get(VIEW_QUERY_KEY);
    if (isViewName(requested)) return requested;
  } catch {}
  try {
    const stored = window.localStorage.getItem(VIEW_STORAGE_KEY);
    return isViewName(stored) ? stored : "overview";
  } catch {
    return "overview";
  }
}
