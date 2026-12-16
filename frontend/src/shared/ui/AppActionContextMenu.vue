<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from "vue";
import AppContextMenu, { type ContextMenuItem } from "./AppContextMenu.vue";
import type { RowMenuItem } from "./AppRowMenu.vue";
import { contextMenuActions, contextRefreshAction, readClipboard, writeClipboard } from "./context-menu";
import { useAppStore } from "../../app/state/store";

type ContextAction = {
  item: ContextMenuItem;
  run: () => void | Promise<void>;
};

type RowMenuElement = HTMLElement & {
  appRowMenuItems?: () => RowMenuItem[];
  appRowMenuSelect?: (value: string) => void;
};

const menu = ref<InstanceType<typeof AppContextMenu> | null>(null);
const actions = new Map<string, ContextAction>();
const { showToast } = useAppStore();
const keyboardContextEvents = new WeakSet<MouseEvent>();
let returnFocus: HTMLElement | null = null;

const scopeSelector = [
  "[data-context-menu-scope]",
  ".brand",
  ".nav-group-head",
  "tbody > tr",
  ".chat-roster-item",
  ".chat-bubble",
  ".http-side-item",
  ".http-kv-row",
  ".docs-result",
  ".docs-nav-item",
  ".docs-pager-link",
  ".docs-toc-item",
  ".metric-panel",
  ".tpl-body-panel",
  ".tpl-render-panel",
  ".tpl-placeholder-panel",
  ".table-panel",
  ".editor-panel",
  ".chat-thread",
  ".chat-sidebar",
  ".ssh-workspace-head",
  ".ssh-session-tab",
  ".ssh-files-panel",
  ".ssh-file-browser",
  ".ssh-file-row",
  "section",
].join(",");

function contextScope(element: Element) {
  return element.closest<HTMLElement>(scopeSelector);
}

function isVisible(element: HTMLElement) {
  const style = window.getComputedStyle(element);
  return style.display !== "none" && style.visibility !== "hidden" && element.getClientRects().length > 0;
}

function normalizeText(value: string | null | undefined) {
  return (value || "").replace(/\s+/g, " ").trim();
}

function buttonLabel(button: HTMLButtonElement) {
  const explicit = button.getAttribute("data-context-menu-label");
  const accessible = button.getAttribute("aria-label") || button.getAttribute("title");
  const tooltip = button.closest<HTMLElement>(".app-tooltip")?.dataset.contextLabel;
  const text = normalizeText(button.textContent);
  return normalizeText(explicit || accessible || tooltip || text);
}

function isDanger(label: string, element?: HTMLElement) {
  if (element?.matches(".danger, .danger-button, [data-context-menu-danger]")) return true;
  return /удал|очист|останов|отключ|сброс/i.test(label);
}

function addAction(next: ContextAction[], action: ContextAction) {
  const duplicate = next.some((entry) => entry.item.label === action.item.label);
  if (!duplicate) next.push(action);
}

function restoreFocus() {
  returnFocus?.focus();
  returnFocus = null;
}

async function copyText(value: string, success: string) {
  if (await writeClipboard(value)) showToast(success, "success", 2000);
  else showToast("Не удалось скопировать в буфер обмена", "error");
}

function buttonActions(scope: HTMLElement) {
  const next: ContextAction[] = [];
  const buttons = Array.from(scope.querySelectorAll<HTMLButtonElement>("button"));

  if (scope.matches("button")) buttons.unshift(scope as HTMLButtonElement);

  for (const button of buttons) {
    if (
      button.disabled ||
      !isVisible(button) ||
      button.closest(".table-pager, .app-context-menu, .app-row-menu-list")
    ) {
      continue;
    }
    if (contextScope(button) !== scope) continue;
    if (button.closest(".app-row-menu")) continue;
    const label = buttonLabel(button);
    if (!label || label.length > 80) continue;
    addAction(next, {
      item: { value: "", label, danger: isDanger(label, button) },
      run: () => button.click(),
    });
  }

  for (const rowMenu of scope.querySelectorAll<RowMenuElement>(".app-row-menu")) {
    if (contextScope(rowMenu) !== scope) continue;
    for (const item of rowMenu.appRowMenuItems?.() || []) {
      addAction(next, {
        item: { value: "", label: item.label, disabled: item.disabled, danger: item.danger },
        run: () => rowMenu.appRowMenuSelect?.(item.value),
      });
    }
  }

  return next;
}

function linkActions(link: HTMLAnchorElement) {
  const href = link.href;
  return [
    {
      item: { value: "", label: "Открыть" },
      run: () => link.click(),
    },
    {
      item: { value: "", label: "Открыть в новой вкладке" },
      run: () => window.open(href, "_blank", "noopener,noreferrer"),
    },
    {
      item: { value: "", label: "Копировать ссылку" },
      run: () => copyText(href, "Ссылка скопирована"),
    },
  ] satisfies ContextAction[];
}

function copyLabel(scope: HTMLElement) {
  if (scope.matches("tbody > tr")) return "Копировать строку";
  if (scope.matches(".chat-bubble")) return "Копировать сообщение";
  if (scope.matches(".http-side-item")) return "Копировать запись";
  return "Копировать текст";
}

function isTextField(element: Element): element is HTMLInputElement | HTMLTextAreaElement {
  if (element instanceof HTMLTextAreaElement) return true;
  if (!(element instanceof HTMLInputElement)) return false;
  return ["text", "search", "url", "email", "tel", "password", "number"].includes(element.type);
}

function inputSelection(element: HTMLInputElement | HTMLTextAreaElement) {
  try {
    const start = element.selectionStart;
    const end = element.selectionEnd;
    if (start !== null && end !== null) return { start, end, text: element.value.slice(start, end) };
  } catch {}
  return { start: 0, end: element.value.length, text: element.value };
}

function updateInput(element: HTMLInputElement | HTMLTextAreaElement, value: string, start: number, end: number) {
  element.focus();
  try {
    element.setRangeText(value, start, end, "end");
  } catch {
    element.value = value;
  }
  element.dispatchEvent(new Event("input", { bubbles: true, composed: true }));
}

async function copyInput(element: HTMLInputElement | HTMLTextAreaElement) {
  const selection = inputSelection(element);
  const password = element instanceof HTMLInputElement && element.type === "password";
  const value = selection.text || (password ? "" : element.value);
  if (!value) return;
  await copyText(value, "Текст скопирован");
}

async function cutInput(element: HTMLInputElement | HTMLTextAreaElement) {
  const selection = inputSelection(element);
  if (!selection.text || !(await writeClipboard(selection.text))) {
    if (selection.text) showToast("Не удалось скопировать в буфер обмена", "error");
    return;
  }
  updateInput(element, "", selection.start, selection.end);
  showToast("Текст вырезан", "success", 2000);
}

async function pasteInput(element: HTMLInputElement | HTMLTextAreaElement) {
  const value = await readClipboard();
  if (value === null) {
    showToast("Браузер не разрешил чтение буфера обмена", "error");
    return;
  }
  const selection = inputSelection(element);
  updateInput(element, value, selection.start, selection.end);
}

function selectInput(element: HTMLInputElement | HTMLTextAreaElement) {
  element.focus();
  element.select();
}

function clearInput(element: HTMLInputElement | HTMLTextAreaElement) {
  updateInput(element, "", 0, element.value.length);
}

function inputActions(element: HTMLInputElement | HTMLTextAreaElement) {
  const selection = inputSelection(element);
  const writable = !element.readOnly && !element.disabled;
  const password = element instanceof HTMLInputElement && element.type === "password";
  const next: ContextAction[] = [
    {
      item: {
        value: "",
        label: "Копировать",
        hint: "Ctrl+C",
        disabled: !selection.text && (password || !element.value),
      },
      run: () => copyInput(element),
    },
    {
      item: { value: "", label: "Вырезать", hint: "Ctrl+X", disabled: !writable || !selection.text },
      run: () => cutInput(element),
    },
    {
      item: { value: "", label: "Вставить", hint: "Ctrl+V", disabled: !writable },
      run: () => pasteInput(element),
    },
    { item: { value: "", label: "", divider: true }, run: () => {} },
    {
      item: { value: "", label: "Выделить всё", hint: "Ctrl+A", disabled: !element.value },
      run: () => selectInput(element),
    },
    {
      item: {
        value: "",
        label: element instanceof HTMLInputElement && element.type === "search" ? "Очистить поиск" : "Очистить поле",
        disabled: !writable || !element.value,
      },
      run: () => clearInput(element),
    },
  ];

  if (element instanceof HTMLInputElement && element.type === "url" && /^https?:\/\//i.test(element.value.trim())) {
    next.push(
      { item: { value: "", label: "", divider: true }, run: () => {} },
      {
        item: { value: "", label: "Открыть адрес в новой вкладке" },
        run: () => {
          window.open(element.value.trim(), "_blank", "noopener,noreferrer");
        },
      }
    );
  }

  return next;
}

function canCopyScope(scope: HTMLElement) {
  return scope.matches(
    "tbody > tr, .chat-bubble, .http-side-item, .docs-result, .metric-panel, [data-context-menu-copy]"
  );
}

function assignValues(next: ContextAction[]) {
  actions.clear();
  return next.map((action, index) => {
    const value = `context-action-${index}`;
    action.item.value = value;
    actions.set(value, action);
    return action.item;
  });
}

function onContextMenu(event: MouseEvent) {
  if (event.defaultPrevented) return;
  const target = event.target instanceof Element ? event.target : null;
  if (!target) return;
  event.preventDefault();
  const field = target.closest("input, textarea");
  if (field && isTextField(field)) {
    returnFocus = keyboardContextEvents.has(event) ? field : null;
    void menu.value?.show(event, assignValues(inputActions(field)), false);
    return;
  }
  const declaredActions: ContextAction[] = contextMenuActions(event).map((action) => ({
    item: {
      value: "",
      label: action.label,
      disabled: action.disabled,
      danger: action.danger,
      hint: action.hint,
    },
    run: action.run,
  }));
  if (target.closest(".xterm")) {
    if (declaredActions.length === 0) return;
    returnFocus = keyboardContextEvents.has(event) && target instanceof HTMLElement ? target : null;
    void menu.value?.show(event, assignValues(declaredActions), false);
    return;
  }
  const selection = window.getSelection();
  const selectedText = selection && !selection.isCollapsed ? normalizeText(selection.toString()) : "";
  if (selectedText) {
    returnFocus = keyboardContextEvents.has(event) && target instanceof HTMLElement ? target : null;
    void menu.value?.show(
      event,
      assignValues([
        {
          item: { value: "", label: "Копировать", hint: "Ctrl+C" },
          run: () => copyText(selectedText, "Текст скопирован"),
        },
      ]),
      false
    );
    return;
  }
  if (
    target.closest(
      "input, textarea, select, option, [contenteditable='true'], .cm-editor, .xterm, .app-context-menu, .app-row-menu-list"
    )
  ) {
    return;
  }
  const link = target.closest<HTMLAnchorElement>("a[href]");
  const scope = contextScope(target);
  const next = declaredActions;
  const inferred = link ? linkActions(link) : scope ? buttonActions(scope) : [];
  for (const action of inferred) addAction(next, action);

  const refresh = contextRefreshAction();
  if (refresh && !next.some((action) => action.item.label === "Обновить")) {
    if (next.length) next.push({ item: { value: "", label: "", divider: true }, run: () => {} });
    next.push({ item: { value: "", label: "Обновить" }, run: refresh });
  }

  if (scope && canCopyScope(scope)) {
    const value = normalizeText(scope.innerText);
    if (value) {
      if (next.length) next.push({ item: { value: "", label: "", divider: true }, run: () => {} });
      next.push({
        item: { value: "", label: copyLabel(scope) },
        run: () => copyText(value, "Текст скопирован"),
      });
    }
  }

  if (next.length === 0) return;
  returnFocus = keyboardContextEvents.has(event) && target instanceof HTMLElement ? target : null;
  void menu.value?.show(event, assignValues(next), false);
}

function onKeydown(event: KeyboardEvent) {
  if (!((event.shiftKey && event.key === "F10") || event.key === "ContextMenu")) return;
  const target = document.activeElement;
  if (!(target instanceof HTMLElement) || !target.closest(".app-shell, .auth-screen")) return;
  event.preventDefault();
  const rect = target.getBoundingClientRect();
  const contextEvent = new MouseEvent("contextmenu", {
    bubbles: true,
    cancelable: true,
    clientX: Math.min(rect.left + 12, window.innerWidth - 12),
    clientY: Math.min(rect.bottom, window.innerHeight - 12),
  });
  keyboardContextEvents.add(contextEvent);
  target.dispatchEvent(contextEvent);
}

function select(value: string) {
  void actions.get(value)?.run();
}

onMounted(() => {
  document.addEventListener("contextmenu", onContextMenu);
  document.addEventListener("keydown", onKeydown);
});
onBeforeUnmount(() => {
  restoreFocus();
  document.removeEventListener("contextmenu", onContextMenu);
  document.removeEventListener("keydown", onKeydown);
});
</script>

<template>
  <AppContextMenu ref="menu" @select="select" @close="restoreFocus" />
</template>
