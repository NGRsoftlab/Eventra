// Saved requests and variables. The database is the only copy — there is no
// browser-side fallback, so a failed write is a real failure and is reported as
// one rather than quietly landing in localStorage.

import { ApiError } from "../../shared/api/http";
import {
  fetchHttpProfile,
  saveHttpProfileRequests,
  saveHttpProfileVariables,
  type HttpProfileRequestItem,
  type HttpProfileVariableItem,
} from "../../shared/api/http-profile";
import { cloneDraft, storableRequest, type SavedRequest } from "./request";
import type { Variable } from "./variables";

export type ProfileNotice = {
  message: string;
  kind: "success" | "error";
};

export type LoadedProfile = {
  requests: SavedRequest[];
  variables: Variable[];
  notice: ProfileNotice | null;
};

// Long enough that typing a name or dragging through a collection produces one
// write instead of a dozen, short enough that a user who edits and immediately
// closes the tab is covered by the flush on unmount.
const SYNC_DEBOUNCE_MS = 1200;

// An expired session is the one failure not worth reporting here: the app
// announces it and moves to the login screen on its own.
function isExpiredSession(err: unknown) {
  return err instanceof ApiError && err.status === 401;
}

// 503 is the backend saying it has no database or no encryption key, and 403
// that this role has no HTTP client at all. Neither is a transient error the
// user can retry past, so the page shows a standing notice instead.
export function isStorageUnavailable(err: unknown) {
  return err instanceof ApiError && (err.status === 403 || err.status === 503);
}

function toSavedRequests(items: HttpProfileRequestItem[]): SavedRequest[] {
  const result: SavedRequest[] = [];
  for (const item of items) {
    const payload = item.payload as Partial<SavedRequest> | null;
    if (!payload || typeof payload !== "object") continue;
    result.push({
      ...(payload as SavedRequest),
      ...cloneDraft(payload as SavedRequest),
      id: item.client_id,
      name: item.name || (payload.name ?? ""),
    });
  }
  return result;
}

function toRequestItems(requests: SavedRequest[]): HttpProfileRequestItem[] {
  return requests.map((item) => ({
    client_id: item.id,
    name: item.name,
    payload: storableRequest(item),
  }));
}

function toVariableItems(variables: Variable[]): HttpProfileVariableItem[] {
  return variables
    .filter((variable) => variable.name.trim())
    .map((variable) => ({
      name: variable.name.trim(),
      value: variable.value,
      enabled: variable.enabled,
    }));
}

export async function loadProfile(): Promise<LoadedProfile> {
  const profile = await fetchHttpProfile();
  return {
    requests: toSavedRequests(profile.requests),
    variables: profile.variables.map((item) => ({
      enabled: item.enabled,
      name: item.name,
      value: item.value,
    })),
    notice: profile.undecryptable
      ? {
          message: `Не удалось расшифровать записей: ${profile.undecryptable}. Вероятно, сменился ключ шифрования.`,
          kind: "error",
        }
      : null,
  };
}

type SyncOptions = {
  // Fired only after the server has accepted the write, so the toast the page
  // shows means "it is in the database", not "it was sent".
  onSaved: (message: string) => void;
  onError: (message: string) => void;
};

export function createProfileSync(options: SyncOptions) {
  let requestTimer: ReturnType<typeof setTimeout> | null = null;
  let variableTimer: ReturnType<typeof setTimeout> | null = null;
  let pendingRequests: SavedRequest[] | null = null;
  let pendingVariables: Variable[] | null = null;
  // The label of the action that queued the pending write. Edits made inside
  // one debounce window collapse into a single request, so the newest label is
  // the only one that can honestly be announced.
  //
  // An empty label means "save without announcing it": a variable captured by a
  // post-response rule is written on every send, and a toast per send would be
  // noise on top of the action report the page already shows.
  let requestLabel = "";
  let variableLabel = "";
  // Serialises the writes. Two overlapping replace-alls could otherwise land
  // out of order and leave the older collection stored.
  let chain: Promise<unknown> = Promise.resolve();

  function report(err: unknown) {
    if (isExpiredSession(err)) return;
    const message = err instanceof Error ? err.message : "не удалось сохранить";
    options.onError(`Не сохранено: ${message}`);
  }

  function flushRequests() {
    if (!pendingRequests) return;
    const items = toRequestItems(pendingRequests);
    const label = requestLabel;
    pendingRequests = null;
    requestLabel = "";
    chain = chain.then(() =>
      saveHttpProfileRequests(items)
        .then(() => {
          if (label) options.onSaved(label);
        })
        .catch(report)
    );
  }

  function flushVariables() {
    if (!pendingVariables) return;
    const items = toVariableItems(pendingVariables);
    const label = variableLabel;
    pendingVariables = null;
    variableLabel = "";
    chain = chain.then(() =>
      saveHttpProfileVariables(items)
        .then(() => {
          if (label) options.onSaved(label);
        })
        .catch(report)
    );
  }

  return {
    // A silent push never clears a label already waiting to be announced: the
    // deliberate action the user took still deserves its toast even if an
    // automatic save lands on top of it before the debounce expires.
    pushRequests(requests: SavedRequest[], label = "") {
      pendingRequests = requests.map((item) => ({ ...item }));
      if (label) requestLabel = label;
      if (requestTimer) clearTimeout(requestTimer);
      requestTimer = setTimeout(flushRequests, SYNC_DEBOUNCE_MS);
    },
    pushVariables(variables: Variable[], label = "") {
      pendingVariables = variables.map((item) => ({ ...item }));
      if (label) variableLabel = label;
      if (variableTimer) clearTimeout(variableTimer);
      variableTimer = setTimeout(flushVariables, SYNC_DEBOUNCE_MS);
    },
    // Called when the page goes away. The requests are already in flight by the
    // time the component is gone, which is enough: fetch outlives the component.
    flush() {
      if (requestTimer) clearTimeout(requestTimer);
      if (variableTimer) clearTimeout(variableTimer);
      requestTimer = null;
      variableTimer = null;
      flushRequests();
      flushVariables();
      return chain.then(() => undefined);
    },
  };
}
