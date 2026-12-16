export type AppContextAction = {
  label: string;
  run: () => void | Promise<void>;
  disabled?: boolean;
  danger?: boolean;
  hint?: string;
};

const eventActions = new WeakMap<MouseEvent, AppContextAction[]>();
const refreshActions = new Map<symbol, () => void | Promise<void>>();

export function setContextMenuActions(event: MouseEvent, actions: AppContextAction[]) {
  eventActions.set(event, actions);
}

export function contextMenuActions(event: MouseEvent) {
  return eventActions.get(event) || [];
}

export function registerContextRefresh(refresh: () => void | Promise<void>) {
  const key = Symbol("context-refresh");
  refreshActions.set(key, refresh);
  return () => refreshActions.delete(key);
}

export function contextRefreshAction() {
  const actions = Array.from(refreshActions.values());
  return actions[actions.length - 1];
}

export async function writeClipboard(value: string) {
  try {
    await navigator.clipboard.writeText(value);
    return true;
  } catch {
    return false;
  }
}

export async function readClipboard() {
  try {
    return await navigator.clipboard.readText();
  } catch {
    return null;
  }
}

type ContextTerminal = {
  getSelection: () => string;
  paste: (value: string) => void;
  selectAll: () => void;
};

type ContextNotice = (message: string, kind: "success" | "error", durationMs?: number) => void;

export function setTerminalContextMenuActions(
  event: MouseEvent,
  terminal: ContextTerminal,
  writable: boolean,
  notify: ContextNotice
) {
  const selection = terminal.getSelection();
  setContextMenuActions(event, [
    {
      label: "Копировать",
      disabled: !selection,
      run: async () => {
        if (await writeClipboard(selection)) notify("Текст скопирован", "success", 2000);
        else notify("Не удалось скопировать в буфер обмена", "error");
      },
    },
    {
      label: "Вставить",
      disabled: !writable,
      run: async () => {
        const value = await readClipboard();
        if (value === null) {
          notify("Браузер не разрешил чтение буфера обмена", "error");
          return;
        }
        terminal.paste(value);
      },
    },
    {
      label: "Выделить всё",
      run: () => terminal.selectAll(),
    },
  ]);
}
