// The six Manager-backed task attention preferences in /assistant (#16111, #16433).
import { t } from "../../i18n";
import { api, ApiError, onCredentialChange } from "../api";
import { ConfigurationError } from "../configuration/contract";
import { MANAGER_HEADER, sameManager, shownManager } from "../manager-choice";
import { patchAssistant, refreshTodos } from "../store";
import type { TodoReadMetadata } from "../todo-board-wire";
import type {
  TodosV2AttentionPrefs,
  TodosV2AutoSeen,
  TodosV2CanWaitSLAHours,
  TodosV2DigestWindowMinutes,
  TodosV2PendingReviewSLAHours,
} from "../types";

export type AssistantAttentionSettings = {
  manager?: string;
} & TodosV2AttentionPrefs & TodoReadMetadata;

export const TODOS_V2_AUTO_SEEN_OPTIONS: readonly TodosV2AutoSeen[] = ["off", "subtasks", "all_autonomous"];
export const TODOS_V2_PENDING_REVIEW_SLA_OPTIONS: readonly TodosV2PendingReviewSLAHours[] = [0, 12, 24, 48];
export const TODOS_V2_CAN_WAIT_SLA_OPTIONS: readonly TodosV2CanWaitSLAHours[] = [0, 24, 48, 72];
export const TODOS_V2_DIGEST_WINDOW_OPTIONS: readonly TodosV2DigestWindowMinutes[] = [0, 30, 60, 120];

const QUIET_HOURS_RE = /^([01]\d|2[0-3]):([0-5]\d)-([01]\d|2[0-3]):([0-5]\d)$/;

/** Validate strict 24-hour quiet-hours range ("HH:MM-HH:MM" with distinct start and end) or empty string (off). */
export function isValidTodosV2QuietHours(raw: string): boolean {
  return raw === "" || parseTodosV2QuietHours(raw) !== null;
}

/** Parse a non-empty valid quiet-hours string into its start and end HH:MM values; returns null when off/invalid. */
export function parseTodosV2QuietHours(raw: string): { start: string; end: string } | null {
  const m = QUIET_HOURS_RE.exec(raw);
  if (!m) return null;
  const start = `${m[1]}:${m[2]}`;
  const end = `${m[3]}:${m[4]}`;
  return start === end ? null : { start, end };
}

export type ResolvedTodosV2AttentionPrefs = Required<TodosV2AttentionPrefs>;

export const DEFAULT_TODOS_V2_ATTENTION_PREFS: ResolvedTodosV2AttentionPrefs = {
  todos_v2_auto_seen: "all_autonomous",
  todos_v2_pending_review_sla_hours: 24,
  todos_v2_can_wait_sla_hours: 48,
  todos_v2_fold_children: true,
  todos_v2_quiet_hours: "",
  todos_v2_digest_window_minutes: 0,
};

export function resolveTodosV2AttentionPrefs(raw?: TodosV2AttentionPrefs | null): ResolvedTodosV2AttentionPrefs {
  const autoSeen = raw?.todos_v2_auto_seen && (TODOS_V2_AUTO_SEEN_OPTIONS as readonly string[]).includes(raw.todos_v2_auto_seen)
    ? raw.todos_v2_auto_seen
    : DEFAULT_TODOS_V2_ATTENTION_PREFS.todos_v2_auto_seen;
  const pendingReview = raw?.todos_v2_pending_review_sla_hours !== undefined
    && (TODOS_V2_PENDING_REVIEW_SLA_OPTIONS as readonly number[]).includes(raw.todos_v2_pending_review_sla_hours)
    ? raw.todos_v2_pending_review_sla_hours
    : DEFAULT_TODOS_V2_ATTENTION_PREFS.todos_v2_pending_review_sla_hours;
  const canWait = raw?.todos_v2_can_wait_sla_hours !== undefined
    && (TODOS_V2_CAN_WAIT_SLA_OPTIONS as readonly number[]).includes(raw.todos_v2_can_wait_sla_hours)
    ? raw.todos_v2_can_wait_sla_hours
    : DEFAULT_TODOS_V2_ATTENTION_PREFS.todos_v2_can_wait_sla_hours;
  const foldChildren = typeof raw?.todos_v2_fold_children === "boolean"
    ? raw.todos_v2_fold_children
    : DEFAULT_TODOS_V2_ATTENTION_PREFS.todos_v2_fold_children;
  const quietHours = typeof raw?.todos_v2_quiet_hours === "string" && isValidTodosV2QuietHours(raw.todos_v2_quiet_hours.trim())
    ? raw.todos_v2_quiet_hours.trim()
    : DEFAULT_TODOS_V2_ATTENTION_PREFS.todos_v2_quiet_hours;
  const digestWindow = raw?.todos_v2_digest_window_minutes !== undefined
    && (TODOS_V2_DIGEST_WINDOW_OPTIONS as readonly number[]).includes(raw.todos_v2_digest_window_minutes)
    ? raw.todos_v2_digest_window_minutes
    : DEFAULT_TODOS_V2_ATTENTION_PREFS.todos_v2_digest_window_minutes;
  return {
    todos_v2_auto_seen: autoSeen,
    todos_v2_pending_review_sla_hours: pendingReview,
    todos_v2_can_wait_sla_hours: canWait,
    todos_v2_fold_children: foldChildren,
    todos_v2_quiet_hours: quietHours,
    todos_v2_digest_window_minutes: digestWindow,
  };
}

export interface TodosV2ManagerSnapshot {
  prefs: ResolvedTodosV2AttentionPrefs;
  revision?: string;
}

const stateByManager = new Map<string, TodosV2ManagerSnapshot>();
const listeners = new Set<() => void>();
const notify = () => listeners.forEach((l) => l());

onCredentialChange(() => {
  stateByManager.clear();
  notify();
});

function sameSnapshot(a: TodosV2ManagerSnapshot, b: TodosV2ManagerSnapshot): boolean {
  return a.revision === b.revision
    && a.prefs.todos_v2_auto_seen === b.prefs.todos_v2_auto_seen
    && a.prefs.todos_v2_pending_review_sla_hours === b.prefs.todos_v2_pending_review_sla_hours
    && a.prefs.todos_v2_can_wait_sla_hours === b.prefs.todos_v2_can_wait_sla_hours
    && a.prefs.todos_v2_fold_children === b.prefs.todos_v2_fold_children
    && a.prefs.todos_v2_quiet_hours === b.prefs.todos_v2_quiet_hours
    && a.prefs.todos_v2_digest_window_minutes === b.prefs.todos_v2_digest_window_minutes;
}

/** Caches the Manager's six task attention preferences and settings revision. */
export function recordTodosV2State(manager: string, state: AssistantAttentionSettings, mergePrev = false): TodosV2ManagerSnapshot {
  const prev = stateByManager.get(manager);
  const next: TodosV2ManagerSnapshot = {
    ...(state.settings_revision && { revision: state.settings_revision }),
    prefs: resolveTodosV2AttentionPrefs(mergePrev && prev ? { ...prev.prefs, ...state } : state),
  };
  if (prev && sameSnapshot(prev, next)) return prev;
  stateByManager.set(manager, next);
  notify();
  return next;
}

export function getTodosV2State(manager: string): TodosV2ManagerSnapshot | null {
  return stateByManager.get(manager) ?? null;
}

export function subscribeTodosV2State(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export function resetTodosV2StateForTest() {
  stateByManager.clear();
  notify();
}

/** Read the named Manager's attention settings. The raw response also carries the legacy Labs flag. */
export async function readTaskAttentionSettings(manager: string, options: { signal?: AbortSignal; dedupe?: boolean } = {}) {
  const settings = await api<AssistantAttentionSettings>("/assistant", {
    ...options,
    headers: { [MANAGER_HEADER]: manager },
  });
  if (settings.manager !== manager) throw new ConfigurationError("configuration_unavailable");
  const { prefs } = recordTodosV2State(manager, settings);
  return { settings, prefs };
}

function patchShownAttention(manager: string, state: AssistantAttentionSettings, prefs: ResolvedTodosV2AttentionPrefs) {
  if (!sameManager(manager, shownManager())) return;
  const { settings_revision, todo_contract } = state;
  patchAssistant({ ...prefs, ...(settings_revision && { settings_revision, todo_contract }) });
  void refreshTodos({ invalidate: true });
}

/** Saves only the supplied attention fields. The Labs flag's compare-and-set applies to that flag alone. */
export async function saveTodosV2AttentionPrefs(
  manager: string,
  patch: TodosV2AttentionPrefs,
): Promise<ResolvedTodosV2AttentionPrefs> {
  const quietHours = patch.todos_v2_quiet_hours?.trim();
  if (quietHours !== undefined && !isValidTodosV2QuietHours(quietHours)) {
    throw new ConfigurationError("configuration_invalid", t("settings-labs.todos_v2_quiet_hours_invalid"));
  }
  let state: AssistantAttentionSettings;
  try {
    state = await api<AssistantAttentionSettings>("/assistant", {
      method: "PUT",
      headers: { [MANAGER_HEADER]: manager },
      json: quietHours === undefined ? patch : { ...patch, todos_v2_quiet_hours: quietHours },
    });
  } catch (error) {
    if (error instanceof ApiError && error.status === 409) {
      const current = await readTaskAttentionSettings(manager, { dedupe: false }).catch(() => null);
      if (current) patchShownAttention(manager, current.settings, current.prefs);
    }
    throw error;
  }
  if (state.manager && state.manager !== manager) {
    throw new ConfigurationError("configuration_unavailable");
  }
  const { prefs } = recordTodosV2State(manager, state, true);
  patchShownAttention(manager, state, prefs);
  return prefs;
}
