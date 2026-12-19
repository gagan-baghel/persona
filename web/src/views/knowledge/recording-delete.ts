// Delayed-commit recording deletion for Knowledge list and recording detail (Core DELETE /api/v1/kb/recordings/{id}).
//
// Because the hub hard-deletes recordings (writing a tombstone to recordings/.deleted.json with no trash), Undo is
// implemented client-side by hiding the entry immediately, holding the DELETE for RECORDING_DELETE_UNDO_MS (10 s), and
// flushing every pending delete immediately with fetch keepalive on pagehide or visibilitychange (hidden). Each pending
// entry owns its own timer, auth/manager scope, and Undo toast so multiple deletes stay independent.
//
// Lives under views/knowledge/ (lazy chunk) so FIRST_SCREEN_BUDGET is untouched and Core never imports the recording module.
import { useEffect, useSyncExternalStore } from "react";
import { t } from "../../i18n";
import { api, enc, errorText } from "../../lib/api";
import type { KBDetail, KBEntry, MeetingRoom } from "../../lib/kb";
import { MANAGER_HEADER } from "../../lib/manager-choice";
import { dropToastsSaying, toast } from "../../ui/atoms";
import { currentKBScope, forgetRecording } from "./cache";

/** Undo window before DELETE /api/v1/kb/recordings/{id} is sent to the hub. */
export const RECORDING_DELETE_UNDO_MS = 10_000;

/** Matches the hub's feedStale / meeting-thread STALE_MS (12 hours): an incomplete recording with no upload for longer
 *  is no longer treated as actively recording, so an abandoned recording remains deletable. */
export const RECORDING_STALE_MS = 12 * 3600_000;

const INACTIVE_ROOM_STATES = new Set(["none", "ended", "deleted"]);

export interface RecordingDeleteAuth {
  token?: string;
  tokenOwner?: string;
  headers?: Record<string, string>;
  skipManagerSelection?: boolean;
}

export interface ScheduleRecordingDeleteInput {
  entry: KBEntry;
  scope?: string;
  auth?: RecordingDeleteAuth;
}

export interface CommittedRecordingDelete {
  scope: string;
  id: string;
  hadImported: boolean;
}

interface PendingRecordingDelete {
  key: string;
  scope: string;
  id: string;
  entry: KBEntry;
  auth?: RecordingDeleteAuth;
  toastText: string;
  timer: ReturnType<typeof setTimeout>;
}

const pending = new Map<string, PendingRecordingDelete>();
const inFlight = new Map<string, PendingRecordingDelete>();
const liveRunning = new Map<string, boolean>();
const stateListeners = new Set<() => void>();
const committedListeners = new Set<(event: CommittedRecordingDelete) => void>();

let version = 0;
let lifecycleBound = false;

function recKey(scope: string, id: string): string {
  return `${scope}|${id.toLowerCase()}`;
}

function emit(): void {
  version++;
  for (const listener of [...stateListeners]) listener();
}

function onPageHide(): void {
  flushPendingRecordingDeletes();
}

function onVisibilityChange(): void {
  if (typeof document !== "undefined" && document.visibilityState === "hidden") {
    flushPendingRecordingDeletes();
  }
}

function syncLifecycleListeners(): void {
  if (typeof window === "undefined" || typeof document === "undefined") return;
  if (pending.size > 0 && !lifecycleBound) {
    lifecycleBound = true;
    window.addEventListener("pagehide", onPageHide);
    document.addEventListener("visibilitychange", onVisibilityChange);
  } else if (pending.size === 0 && lifecycleBound) {
    lifecycleBound = false;
    window.removeEventListener("pagehide", onPageHide);
    document.removeEventListener("visibilitychange", onVisibilityChange);
  }
}

function readMetaRoomState(raw: unknown): string | undefined {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return undefined;
  const state = (raw as { state?: unknown }).state;
  return typeof state === "string" && state.trim() ? state.trim() : undefined;
}

function hasValidDate(raw: unknown): boolean {
  return typeof raw === "string" && Number.isFinite(Date.parse(raw));
}

/** Whether a recording entry or detail represents an all-day recording (stopped and managed on the phone/watch). */
export function isAllDayRecording(
  entry?: Pick<KBEntry, "recording_kind"> | null,
  meta?: Record<string, unknown> | null,
): boolean {
  if (entry?.recording_kind === "day") return true;
  return typeof meta?.kind === "string" && meta.kind.trim().toLowerCase() === "day";
}

/** Whether a recording detail is still actively recording or has an active meeting room/bot session. */
export function isRecordingInProgress(
  meta?: Record<string, unknown> | null,
  room?: Pick<MeetingRoom, "state"> | null,
  paused?: string,
  now = Date.now(),
): boolean {
  if (!meta) return false;
  // Recording module switched off on the hub: in-flight work is paused rather than actively recording.
  if (paused === "module_off") return false;
  if (typeof meta.trimmed_at === "string" && meta.trimmed_at.trim() !== "") return false;
  if (hasValidDate(meta.stopped_at)) return false;
  const roomState = (typeof room?.state === "string" && room.state.trim() ? room.state.trim() : undefined)
    ?? readMetaRoomState(meta.room);
  if (roomState && !INACTIVE_ROOM_STATES.has(roomState)) return true;
  if (meta.complete === true) return false;
  if (hasValidDate(meta.ended_at)) return false;
  const updated = typeof meta.updated === "string" ? Date.parse(meta.updated) : NaN;
  const started = typeof meta.started_at === "string" ? Date.parse(meta.started_at) : NaN;
  const ref = Number.isFinite(updated) ? updated : started;
  return !Number.isFinite(ref) || now - ref < RECORDING_STALE_MS;
}

/** Parses active recording IDs from `GET /api/v1/recordings?now=1` (with legacy fallback to `{ recordings }`). */
export function parseActiveRecordingIds(payload: unknown, now = Date.now()): Set<string> {
  const active = new Set<string>();
  if (!payload || typeof payload !== "object" || Array.isArray(payload)) return active;
  const body = payload as { now?: unknown; recordings?: unknown };
  if (Array.isArray(body.now)) {
    for (const row of body.now) {
      if (row && typeof row === "object" && typeof (row as { id?: unknown }).id === "string") {
        const id = (row as { id: string }).id.trim().toLowerCase();
        if (id) active.add(id);
      }
    }
    return active;
  }
  // Older hub that ignores `?now=1` and returns the reconciliation list instead.
  if (body.now === undefined && Array.isArray(body.recordings)) {
    for (const row of body.recordings) {
      if (!row || typeof row !== "object") continue;
      const item = row as { id?: unknown; complete?: unknown; trimmed_at?: unknown; kind?: unknown; started_at?: unknown };
      if (typeof item.id !== "string" || !item.id.trim()) continue;
      if (item.complete !== false || item.trimmed_at || item.kind === "day") continue;
      const started = typeof item.started_at === "string" ? Date.parse(item.started_at) : NaN;
      if (!Number.isFinite(started) || now - started < RECORDING_STALE_MS) {
        active.add(item.id.trim().toLowerCase());
      }
    }
  }
  return active;
}

/** Fetches the set of currently recording meeting IDs from the hub (`GET /api/v1/recordings?now=1`). */
export async function fetchActiveRecordingIds(signal?: AbortSignal): Promise<Set<string>> {
  try {
    const payload = await api<unknown>("/recordings", { query: { now: "1" }, signal });
    return parseActiveRecordingIds(payload);
  } catch {
    return new Set();
  }
}

/** Whether a recording is hidden locally (in its Undo window or awaiting DELETE confirmation). */
export function isRecordingHidden(id: string, scope = currentKBScope()): boolean {
  const key = recKey(scope, id);
  return pending.has(key) || inFlight.has(key);
}

/** Whether the recording module's live view currently reports this recording as running. */
export function isLiveRecordingRunning(id: string, scope = currentKBScope()): boolean {
  return liveRunning.get(recKey(scope, id)) === true;
}

/** Reports live running state from RecordingDetail so KBDetail updates without Core depending on the recording module. */
export function useLiveRecordingRunning(scope: string, id: string, running: boolean): void {
  useEffect(() => {
    const key = recKey(scope, id);
    if (liveRunning.get(key) !== running) {
      liveRunning.set(key, running);
      emit();
    }
    return () => {
      if (liveRunning.delete(key)) emit();
    };
  }, [scope, id, running]);
}

/** Whether a Knowledge list row may offer Delete (excludes all-day recordings, active meetings, and pending deletes). */
export function canDeleteRecordingEntry(
  entry: KBEntry,
  activeIds: ReadonlySet<string>,
  scope = currentKBScope(),
): boolean {
  if (entry.kind !== "recordings") return false;
  if (isAllDayRecording(entry)) return false;
  if (activeIds.has(entry.id.toLowerCase())) return false;
  if (isLiveRecordingRunning(entry.id, scope)) return false;
  return !isRecordingHidden(entry.id, scope);
}

/** Whether a recording detail page may offer Delete. */
export function canDeleteRecordingDetail(
  detail: KBDetail | undefined,
  entry: KBEntry,
  options?: { room?: Pick<MeetingRoom, "state"> | null; scope?: string; now?: number },
): boolean {
  if (!detail || detail.kind !== "recordings") return false;
  if (isAllDayRecording(entry, detail.meta)) return false;
  const scope = options?.scope ?? currentKBScope();
  if (isRecordingInProgress(detail.meta, options?.room, detail.paused, options?.now)) return false;
  if (isLiveRecordingRunning(detail.id, scope)) return false;
  return !isRecordingHidden(detail.id, scope);
}

/** Subscribes a React component to pending/in-flight/live recording delete state changes. */
export function useRecordingDeleteVersion(): number {
  return useSyncExternalStore(
    (listener) => {
      stateListeners.add(listener);
      return () => {
        stateListeners.delete(listener);
      };
    },
    () => version,
    () => version,
  );
}

/** Subscribes to committed (hub-confirmed) recording deletions for refreshing lists and linked project pages. */
export function subscribeRecordingDeleteCommitted(listener: (event: CommittedRecordingDelete) => void): () => void {
  committedListeners.add(listener);
  return () => {
    committedListeners.delete(listener);
  };
}

function dismissUndoToastIfUnique(toastText: string): void {
  for (const item of pending.values()) {
    if (item.toastText === toastText) return;
  }
  dropToastsSaying(toastText);
}

async function commitPendingDelete(key: string, keepalive: boolean): Promise<void> {
  const item = pending.get(key);
  if (!item) return;
  clearTimeout(item.timer);
  pending.delete(key);
  inFlight.set(key, item);
  syncLifecycleListeners();
  dismissUndoToastIfUnique(item.toastText);
  emit();

  try {
    await api<{ deleted?: boolean }>(`/kb/recordings/${enc(item.id)}`, {
      method: "DELETE",
      ...item.auth,
      ...(keepalive ? { keepalive: true } : {}),
    });
  } catch (err) {
    inFlight.delete(key);
    emit();
    toast(t("knowledge-kblist.delete_failed", { error: errorText(err) }), "error");
    return;
  }

  // Both {"deleted": true} and {"deleted": false} (already absent on the hub) count as success.
  forgetRecording(item.id, item.scope);
  const event: CommittedRecordingDelete = {
    scope: item.scope,
    id: item.id,
    hadImported: Boolean(item.entry.imported),
  };
  for (const listener of [...committedListeners]) listener(event);
  inFlight.delete(key);
  emit();
}

/** Hides the recording immediately, offers a 10-second Undo toast, and commits DELETE once the window expires. */
export function scheduleRecordingDelete({ entry, scope = currentKBScope(), auth }: ScheduleRecordingDeleteInput): boolean {
  const id = entry.id;
  const key = recKey(scope, id);
  if (pending.has(key) || inFlight.has(key)) return false;

  // Pin the manager scope captured at confirmation time so switching assistants during the Undo window cannot reroute DELETE.
  const headers = auth?.headers
    ? { ...auth.headers }
    : scope
      ? { [MANAGER_HEADER]: scope }
      : undefined;
  const pinnedAuth: RecordingDeleteAuth = {
    ...(auth ? { token: auth.token, tokenOwner: auth.tokenOwner } : {}),
    ...(headers ? { headers } : {}),
    skipManagerSelection: true,
  };

  const toastText = t("knowledge-kblist.deleted", { name: entry.name });
  const timer = setTimeout(() => {
    void commitPendingDelete(key, false);
  }, RECORDING_DELETE_UNDO_MS);

  pending.set(key, { key, scope, id, entry, auth: pinnedAuth, toastText, timer });
  syncLifecycleListeners();
  emit();

  toast(toastText, "ok", {
    label: t("knowledge-kblist.undo"),
    durationMs: RECORDING_DELETE_UNDO_MS,
    run: () => {
      undoRecordingDelete(key);
    },
  });
  return true;
}

/** Cancels a pending recording delete before it reaches the hub and restores the entry locally. */
export function undoRecordingDelete(key: string): boolean {
  const item = pending.get(key);
  if (!item) return false;
  clearTimeout(item.timer);
  pending.delete(key);
  syncLifecycleListeners();
  dismissUndoToastIfUnique(item.toastText);
  emit();
  toast(t("knowledge-kblist.restored", { name: item.entry.name }), "ok");
  return true;
}

/** Immediately sends every pending recording delete with fetch keepalive (called on pagehide / visibilitychange). */
export function flushPendingRecordingDeletes(): void {
  for (const key of [...pending.keys()]) {
    void commitPendingDelete(key, true);
  }
}

/** Tests only: clears every pending timer, state map and lifecycle listener. */
export function resetRecordingDeletesForTest(): void {
  for (const item of pending.values()) clearTimeout(item.timer);
  pending.clear();
  inFlight.clear();
  liveRunning.clear();
  syncLifecycleListeners();
  emit();
}
