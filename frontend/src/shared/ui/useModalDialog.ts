import { onBeforeUnmount, watch, type Ref } from "vue";

const FOCUSABLE = [
  "button:not([disabled])",
  "a[href]",
  "input:not([disabled])",
  "select:not([disabled])",
  "textarea:not([disabled])",
  "[contenteditable='true']",
  "[tabindex]:not([tabindex='-1'])",
].join(", ");

type Entry = { root: () => HTMLElement | null; close: () => void };

const stack: Entry[] = [];

function focusables(root: HTMLElement) {
  return [...root.querySelectorAll<HTMLElement>(FOCUSABLE)].filter((item) => item.getClientRects().length > 0);
}

function handleKeydown(event: KeyboardEvent) {
  const entry = stack[stack.length - 1];
  const root = entry?.root();
  if (!entry || !root || event.defaultPrevented) return;
  if (event.key === "Escape") {
    event.preventDefault();
    entry.close();
    return;
  }
  if (event.key !== "Tab") return;
  const items = focusables(root);
  const active = document.activeElement;
  if (items.length === 0) {
    event.preventDefault();
    root.focus();
    return;
  }
  const first = items[0];
  const last = items[items.length - 1];
  const outside = !(active instanceof Node) || !root.contains(active);
  if (event.shiftKey && (outside || active === first || active === root)) {
    event.preventDefault();
    last.focus();
  } else if (!event.shiftKey && (outside || active === last)) {
    event.preventDefault();
    first.focus();
  }
}

export function useModalDialog(dialog: Ref<HTMLElement | null>, close: () => void) {
  let returnTo: HTMLElement | null = null;
  const entry: Entry = { root: () => dialog.value, close };

  function activate(root: HTMLElement) {
    returnTo = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    if (!root.hasAttribute("tabindex")) root.tabIndex = -1;
    if (stack.length === 0) document.addEventListener("keydown", handleKeydown);
    stack.push(entry);
    (root.querySelector<HTMLElement>("[autofocus]") || focusables(root)[0] || root).focus();
  }

  function release() {
    const index = stack.indexOf(entry);
    if (index < 0) return;
    stack.splice(index, 1);
    if (stack.length === 0) document.removeEventListener("keydown", handleKeydown);
    const target = returnTo;
    returnTo = null;
    if (target?.isConnected) target.focus();
  }

  watch(
    dialog,
    (root) => {
      if (root && !stack.includes(entry)) activate(root);
      else if (!root) release();
    },
    { flush: "post", immediate: true }
  );

  onBeforeUnmount(release);
}
