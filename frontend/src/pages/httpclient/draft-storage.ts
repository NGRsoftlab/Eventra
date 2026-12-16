// Unsent working state — the open tabs and whatever is typed into them.
//
// Unlike a saved request, nobody asked for this to be stored, so it is written
// on a timer and never announces itself. What it does report is a state the
// page can show continuously: with no local copy left, "not saved" is something
// the user has to be able to see rather than catch in a five-second toast.

import { ApiError } from "../../shared/api/http";
import { deleteHttpDraftSlot, fetchHttpDrafts, saveHttpDrafts, type HttpDraftSlot } from "../../shared/api/http-drafts";

// Long enough that typing never triggers a write, short enough that a browser
// crash costs at most half a minute of edits.
const DRAFT_SYNC_MS = 30_000;

// A parked response is a convenience, not the record — that is what the history
// is for. Past this size it is dropped rather than pushed through the timer
// every half minute.
export const MAX_PARKED_RESULT_BYTES = 256 * 1024;

export type DraftSyncState = "idle" | "pending" | "saved" | "error";

export type DraftWorkspace = {
  drafts: Array<{ id: string; method: string; url: string }>;
  activeDraftID: string;
  activeSavedID: string | null;
};

export type LoadedDrafts = {
  workspace: DraftWorkspace | null;
  slots: Map<string, unknown>;
  undecryptable: number;
};

export async function loadDrafts(): Promise<LoadedDrafts> {
  const response = await fetchHttpDrafts();
  const slots = new Map<string, unknown>();
  for (const slot of response.slots) {
    slots.set(slot.slot_key, slot.payload);
  }
  return {
    workspace: (response.workspace as DraftWorkspace) ?? null,
    slots,
    undecryptable: response.undecryptable ?? 0,
  };
}

// A parked response is worth keeping only if it is text and small. Binary
// bodies never reach the database at all, and a large one belongs in the
// history rather than in a slot rewritten every thirty seconds.
export function parkableResult(result: unknown): unknown {
  if (!result) return null;
  const envelope = result as { response?: { body?: string; body_encoding?: string } };
  const body = envelope.response?.body;
  if (!body) return result;
  if (envelope.response?.body_encoding === "base64") {
    return { ...envelope, response: { ...envelope.response, body: "" } };
  }
  if (body.length > MAX_PARKED_RESULT_BYTES) {
    return { ...envelope, response: { ...envelope.response, body: "" } };
  }
  return result;
}

type SyncOptions = {
  onState: (state: DraftSyncState, message?: string) => void;
};

export function createDraftSync(remote: boolean, options: SyncOptions) {
  let timer: ReturnType<typeof setInterval> | null = null;
  let collect: (() => { workspace: DraftWorkspace; slots: HttpDraftSlot[] }) | null = null;
  let dirty = false;
  let inFlight = false;

  async function push() {
    if (!remote || !dirty || !collect || inFlight) return;
    const snapshot = collect();
    dirty = false;
    inFlight = true;
    try {
      await saveHttpDrafts(snapshot);
      options.onState("saved");
    } catch (err) {
      // Put the flag back so the next tick retries: the state indicator says
      // "not saved" in the meantime, and nothing else holds this data now.
      dirty = true;
      if (err instanceof ApiError && err.status === 401) {
        options.onState("idle");
      } else {
        options.onState("error", err instanceof Error ? err.message : "не удалось сохранить");
      }
    } finally {
      inFlight = false;
    }
  }

  return {
    // The page hands over a function rather than data, so the timer always
    // serialises the current state instead of whatever was current when the
    // last edit happened.
    // Restoring a parked tab writes to the draft refs, which trips the page's
    // own watchers and would otherwise leave the indicator claiming unsaved
    // changes the moment the page loads. Starting clean is what makes the
    // indicator mean "you have edits that are not stored".
    start(source: () => { workspace: DraftWorkspace; slots: HttpDraftSlot[] }) {
      collect = source;
      dirty = false;
      options.onState("idle");
      if (!remote || timer) return;
      timer = setInterval(() => void push(), DRAFT_SYNC_MS);
    },
    touch() {
      if (!remote) return;
      dirty = true;
      options.onState("pending");
    },
    async flush() {
      if (timer) {
        clearInterval(timer);
        timer = null;
      }
      await push();
    },
    async forget(slotKey: string) {
      if (!remote) return;
      await deleteHttpDraftSlot(slotKey).catch(() => undefined);
    },
  };
}
