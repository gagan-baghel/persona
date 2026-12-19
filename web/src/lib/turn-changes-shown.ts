// Settings › Agents › "Changed files after each reply" (the owner, 2026-12-03; #23287): whether a finished Agent exchange
// ends with the card of the files it changed (views/chat/TurnChanges.tsx). The switch is the hub's
// (GET/PUT /agents/turn-changes/settings, docs/protocol/protocol.md "Changed files after each reply"), so every browser
// and the iPhone follow it. Off by default and until the hub answers; off, the card is neither drawn nor counted.
// A hub from before the switch (404) keeps it off and offers nothing to turn on. The hub pushes nothing: while a chat or
// Settings shows it, it is read again on each hello, when the default manager is known or moves, and when the page
// comes back to the front.
//
// This browser's own choice from before (persona.turnChanges, #21988) is carried over once: turned on here, it is saved
// on the hub unless someone already chose there (only_if_unset), then forgotten. A hub that cannot keep it yet leaves
// it for the next hub that can.
import { useSyncExternalStore } from "react";
import { api, ApiError } from "./api";
import { onDefaultManager } from "./manager-choice";
import { appSocketReady, onHubEvent } from "./store";

const PATH = "/agents/turn-changes/settings";
const LEGACY_KEY = "persona.turnChanges";

interface Answer { shown?: boolean; configured?: boolean; can_write?: boolean }

export interface TurnChangesSetting {
  /** null until the hub answered: the card stays off until then. */
  shown: boolean | null;
  canWrite: boolean;
  /** The hub has no such switch (an older one): the card stays off and there is nothing to turn on. */
  unsupported: boolean;
  saving: boolean;
  /** Why the last read or save failed; unset once one succeeds. */
  error?: unknown;
}

let state: TurnChangesSetting = { shown: null, canWrite: false, unsupported: false, saving: false };
let loading: Promise<void> | null = null;
let again = false;
// Every read, write and push, numbered: an answer applies only while nothing newer came after its request.
let rev = 0;
// the change a failed save tried, for Retry
let failed: boolean | undefined;
// Nothing read since the last hello or default manager: read when something shows the switch, not before (a page that
// never draws a chat or Settings asks the hub nothing).
let stale = true;
const listeners = new Set<() => void>();

function set(next: TurnChangesSetting) {
  if (next.shown === state.shown && next.canWrite === state.canWrite && next.unsupported === state.unsupported &&
    next.saving === state.saving && next.error === state.error) return;
  state = next;
  listeners.forEach((l) => l());
}

function legacyOn(): boolean {
  try {
    return localStorage.getItem(LEGACY_KEY) === "1";
  } catch {
    return false;
  }
}

function forgetLegacy() {
  try {
    localStorage.removeItem(LEGACY_KEY);
  } catch { /* storage unavailable: the next read tries again, and only_if_unset keeps any choice made since */ }
}

export function getTurnChangesSetting(): TurnChangesSetting {
  return state;
}

/** Whether the card shows: only once the hub said it is on. */
export function turnChangesShown(): boolean {
  return state.shown === true;
}

/** Reads the switch again (on every hello, and when the default manager becomes known or moves). */
export function refreshTurnChangesSetting(): Promise<void> {
  if (loading) {
    again = true;
    return loading;
  }
  loading = (async () => {
    try {
      do {
        again = false;
        await readSwitch();
      } while (again);
    } finally {
      loading = null;
    }
  })();
  return loading;
}

async function readSwitch(): Promise<void> {
  const mine = ++rev;
  try {
    let r = await api<Answer>(PATH);
    if (mine !== rev) return;
    stale = false;
    if (r.configured === true) forgetLegacy();
    else if (legacyOn() && r.can_write === true) {
      r = await api<Answer>(PATH, { method: "PUT", json: { shown: true, only_if_unset: true } });
      forgetLegacy();
      if (mine !== rev) return;
    }
    set({ shown: r.shown === true, canWrite: r.can_write === true, unsupported: false, saving: state.saving });
  } catch (e) {
    if (mine !== rev) return;
    if (e instanceof ApiError && e.status === 404) {
      stale = false;
      set({ shown: false, canWrite: false, unsupported: true, saving: false });
    }
    // anything else: keep what we had (the next hello asks again), and say why
    else set({ ...state, error: e });
  }
}

/** Turns the card on or off on the hub: shown at once, put back with the error when the hub does not keep it. */
export async function setTurnChangesShown(on: boolean): Promise<void> {
  const before = state;
  const mine = ++rev;
  set({ ...state, shown: on, saving: true, error: undefined });
  try {
    const r = await api<Answer>(PATH, { method: "PUT", json: { shown: on } });
    if (mine !== rev) return;
    failed = undefined;
    forgetLegacy();
    set({ shown: r.shown === true, canWrite: r.can_write !== false, unsupported: false, saving: false });
  } catch (e) {
    if (mine !== rev) return;
    if (e instanceof ApiError && e.status === 404) {
      failed = undefined;
      set({ shown: false, canWrite: false, unsupported: true, saving: false });
      return;
    }
    failed = on;
    set({ ...before, saving: false, error: e });
  }
}

/** Retry beside a failure: the save that failed, else a read. */
export function retryTurnChangesSetting(): Promise<void> {
  return failed === undefined ? refreshTurnChangesSetting() : setTurnChangesShown(failed);
}

// a new connection, the default manager known or moved, or the page back in front: another device may have changed it
const changedUnderneath = () => {
  stale = true;
  if (listeners.size) void refreshTurnChangesSetting();
};
onHubEvent("hello", changedUnderneath);
onDefaultManager(changedUnderneath);
if (typeof document !== "undefined") {
  document.addEventListener("visibilitychange", () => { if (document.visibilityState === "visible") changedUnderneath(); });
}

const subscribe = (l: () => void) => {
  listeners.add(l);
  // first drawn after this connection's hello (a chat page loaded later): read it now; before it, the hello reads it
  if (stale && !loading && appSocketReady()) void refreshTurnChangesSetting();
  return () => {
    listeners.delete(l);
  };
};

/** Whether the card shows, for the chat: off until the hub answers. */
export function useTurnChangesShown(): boolean {
  return useSyncExternalStore(subscribe, turnChangesShown, () => false);
}

/** The switch as Settings shows it. */
export function useTurnChangesSetting(): TurnChangesSetting {
  return useSyncExternalStore(subscribe, getTurnChangesSetting, getTurnChangesSetting);
}

/** Only for tests: the hub's answer, without asking it. */
export function setTurnChangesSettingForTest(shown: boolean | null) {
  rev++;
  set({ shown, canWrite: shown !== null, unsupported: false, saving: false });
}

/** Only for tests: back to "not answered yet". */
export function resetTurnChangesSettingForTest() {
  state = { shown: null, canWrite: false, unsupported: false, saving: false };
  loading = null;
  again = false;
  rev = 0;
  failed = undefined;
  stale = true;
}
