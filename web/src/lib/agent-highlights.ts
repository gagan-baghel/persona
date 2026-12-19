// Client helpers for GET /api/v1/agents/highlights (#18803, #18807).
// Loaded lazily with HighlightsList so cold first-screen bundles add 0 bytes.
import { t } from "../i18n";
import { api, ApiError, onCredentialChange } from "./api";
import { sessionTitle } from "./format";
import { MANAGER_HEADER } from "./manager-choice";
import { stateName } from "./state-labels";
import type { Session } from "./types";
import { spaceLabel } from "./space-name";

export type HighlightsMode = "rules" | "ai" | (string & {});
export type HighlightsGroupKind = "needs_you" | "focused" | "recent_quiet" | (string & {});
export type HighlightsReasonCode =
  | "needs_you"
  | "pinned"
  | "unread"
  | "just_finished"
  | "new_progress"
  | "recent_msg"
  | "recent_open"
  | "working"
  | "direction"
  | "todo"
  | (string & {});

export interface HighlightsItem {
  machine_id: string;
  session_id: string;
  score: number;
  reason_code: HighlightsReasonCode;
  reason_arg: string;
  pinned: boolean;
  last_opened_at?: string;
  summary?: Session;
}

export interface HighlightsGroup {
  id: string;
  kind: HighlightsGroupKind;
  title: string;
  default_folded: boolean;
  items: HighlightsItem[];
}

export interface AgentsHighlights {
  mode: HighlightsMode;
  fallback_reason: string;
  generated_at: string;
  groups: HighlightsGroup[];
}

export class HighlightsUnsupportedError extends Error {
  constructor() {
    super("Agents Highlights endpoint is unavailable on this hub");
    this.name = "HighlightsUnsupportedError";
  }
}

export const FOCUSED_PREVIEW_LIMIT = 10;

const cache = new Map<string, AgentsHighlights>();
const cacheKey = (manager: string | null) => manager ?? "__default__";

onCredentialChange(() => {
  cache.clear();
});

export function cachedAgentsHighlights(manager: string | null): AgentsHighlights | null {
  return cache.get(cacheKey(manager)) ?? null;
}

export function resetHighlightsCacheForTest(): void {
  cache.clear();
}

export function isHighlightsPayload(value: unknown): value is AgentsHighlights {
  if (!value || typeof value !== "object") return false;
  const v = value as Record<string, unknown>;
  return typeof v.mode === "string"
    && typeof v.generated_at === "string"
    && Array.isArray(v.groups);
}

export async function fetchAgentsHighlights(manager: string | null, signal?: AbortSignal): Promise<AgentsHighlights> {
  try {
    const data = await api<AgentsHighlights>("/agents/highlights", {
      headers: manager ? { [MANAGER_HEADER]: manager } : undefined,
      signal,
    });
    if (!isHighlightsPayload(data)) {
      throw new Error("Invalid Agents Highlights payload");
    }
    cache.set(cacheKey(manager), data);
    return data;
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) {
      throw new HighlightsUnsupportedError();
    }
    throw err;
  }
}

export function itemKey(item: Pick<HighlightsItem, "machine_id" | "session_id">): string {
  return `${item.machine_id}/${item.session_id}`;
}

export function resolveHighlightSession(
  item: HighlightsItem,
  liveByMachine: Readonly<Record<string, readonly Session[]>>,
  summaries: readonly Session[],
): Session {
  const fromMachine = liveByMachine[item.machine_id]?.find((s) => s.session_id === item.session_id);
  const fromSummary = fromMachine ? undefined : summaries.find((s) => s.machine_id === item.machine_id && s.session_id === item.session_id);
  const live = fromMachine ?? fromSummary;
  if (live) {
    return !live.view && item.summary?.view ? { ...live, view: item.summary.view } : live;
  }
  if (item.summary) return item.summary;
  return {
    machine_id: item.machine_id,
    session_id: item.session_id,
    started_by_persona: false,
    assistant: false,
    title: item.session_id,
    cwd: "",
    status: "idle",
    state: "idle",
    updated_at: item.last_opened_at ?? "",
    pending_interactions: 0,
  };
}

export function formatHighlightAge(iso: string | undefined, nowMs: number): string {
  if (!iso) return "";
  const ts = Date.parse(iso);
  if (!Number.isFinite(ts)) return "";
  const elapsedSec = Math.max(0, Math.floor((nowMs - ts) / 1000));
  if (elapsedSec < 60) return t("agents-highlights.age_just_now");
  const minutes = Math.floor(elapsedSec / 60);
  if (minutes < 60) return t("agents-highlights.age_minutes", { count: minutes });
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return t("agents-highlights.age_hours", { count: hours });
  const days = Math.floor(hours / 24);
  return t("agents-highlights.age_days", { count: days });
}

export function formatHighlightReason(item: HighlightsItem, nowMs: number): string {
  const arg = item.reason_arg?.trim() ?? "";
  switch (item.reason_code) {
    case "needs_you":
      return stateName("needs_you");
    case "pinned":
      return t("agents-highlights.reason_pinned");
    case "unread":
      return t("agents-highlights.reason_unread");
    case "just_finished":
      return stateName("just_finished");
    case "new_progress":
      return t("agents-highlights.reason_new_progress");
    case "recent_msg":
      return t("agents-highlights.reason_recent_msg");
    case "recent_open": {
      const age = formatHighlightAge(item.last_opened_at, nowMs);
      return age ? t("agents-highlights.reason_recent_open_ago", { age }) : t("agents-highlights.reason_recent_open");
    }
    case "working":
      return stateName("working");
    case "direction":
      return arg ? t("agents-highlights.reason_direction_named", { name: arg }) : t("agents-highlights.reason_direction");
    case "todo":
      return arg ? t("agents-highlights.reason_todo_named", { name: arg }) : t("agents-highlights.reason_todo");
    default:
      return arg;
  }
}

export function formatHighlightGroupTitle(group: HighlightsGroup): string {
  const explicit = group.title?.trim();
  if (explicit) return explicit;
  switch (group.kind) {
    case "needs_you":
      return stateName("needs_you");
    case "focused":
      return t("agents-highlights.tier_focused");
    case "recent_quiet":
      return t("agents-highlights.tier_recent_quiet");
    default:
      return group.id;
  }
}

/** Keeps displayed group/item order frozen while the pointer or keyboard focus is inside the Agents list,
 *  updating each item's metadata in place so rows never jump under the cursor. */
export function lockHighlightGroupsOrder(
  displayed: readonly HighlightsGroup[],
  incoming: readonly HighlightsGroup[],
): HighlightsGroup[] {
  if (!displayed.length) return [...incoming];
  const latestByKey = new Map<string, HighlightsItem>();
  for (const g of incoming) {
    for (const it of g.items) {
      latestByKey.set(itemKey(it), it);
    }
  }
  return displayed.map((g) => ({
    ...g,
    items: g.items.map((it) => latestByKey.get(itemKey(it)) ?? it),
  }));
}

export function filterHighlightGroups(
  groups: readonly HighlightsGroup[],
  query: string,
  liveByMachine: Readonly<Record<string, readonly Session[]>>,
  summaries: readonly Session[],
): HighlightsGroup[] {
  const terms = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  if (!terms.length) return [...groups];
  const out: HighlightsGroup[] = [];
  for (const g of groups) {
    const items = g.items.filter((it) => {
      const s = resolveHighlightSession(it, liveByMachine, summaries);
      const hay = [
        sessionTitle(s),
        s.title,
        s.cwd,
        s.branch,
        spaceLabel(s),
        s.repo_root,
        s.todo?.title,
        it.reason_arg,
      ].filter(Boolean).join(" ").toLowerCase();
      return terms.every((term) => hay.includes(term));
    });
    if (items.length > 0) out.push({ ...g, items });
  }
  return out;
}
