// One acknowledged display choice for the paired hub's default manager. Inventory
// and to-do attribution stay unchanged. The old local key is migration input only.
import { useSyncExternalStore } from "react";
import { api, credentialOwner, onCredentialChange } from "./api";
import { BOTMUX_MODE_KEY, LEGACY_BOTMUX_HIDDEN_KEY } from "./botmux-mode";
import { setKeepSeenAcrossNavigation } from "./seen-rows";

const PATH = "/agents/display-settings";
/** `sort_by_activity` is the effective value (saved choice, else the hub's initial default, else off).
 * `show_filter` remains readable for older hubs but no longer locks the always-available Filter. */
/** `botmux_owner_union_id` is the BotMux Owner Union ID ("" for none), absent from a hub without it. */
/** `grouping` and `sort` are the Agents list's, one choice every client follows (#18750): "" while nobody chose one,
 *  absent from an older hub, where this browser keeps its own. */
export interface AgentsDisplay { show_botmux: boolean; configured: boolean; use_herdr_tab_name?: boolean; sort_by_activity?: boolean; show_filter?: boolean; keep_seen_unread?: boolean; botmux_owner_union_id?: string; grouping?: string; sort?: string; row_style?: string; hide_agent_introduced_unread?: boolean; hide_background_unread?: boolean; hide_routine_task_unread?: boolean; unread_quiet_origins?: string[]; unread_quiet_prefixes?: string[]; unread_settle_hours?: number }
export type DisplayChange = { show_botmux: boolean } | { use_herdr_tab_name: boolean } | { sort_by_activity: boolean } | { keep_seen_unread: boolean } | { botmux_owner_union_id: string } | { grouping: string } | { sort: AgentSort } | { row_style: AgentRowStyle } | { hide_agent_introduced_unread: boolean } | { hide_background_unread: boolean } | { hide_routine_task_unread: boolean } | { unread_quiet_origins: string[] } | { unread_quiet_prefixes: string[] } | { unread_settle_hours: number };
interface State { value: AgentsDisplay | null; saving: boolean; error?: unknown; change?: DisplayChange }
let state: State = { value: null, saving: false };
let revision = 0;
let reading: Promise<void> | undefined;
const ACTIVITY_REFRESH_INTERVAL = 60_000;
let lastReadAt = -Infinity;
const listeners = new Set<() => void>();
const snapshot = () => state;
const subscribe = (f: () => void) => { listeners.add(f); return () => { listeners.delete(f); }; };
const set = (next: State) => { state = next; setKeepSeenAcrossNavigation(next.value?.keep_seen_unread === true); listeners.forEach((f) => f()); };
function checked(value: AgentsDisplay): AgentsDisplay {
  if (typeof value.show_botmux !== "boolean" || typeof value.configured !== "boolean" ||
    (value.use_herdr_tab_name !== undefined && typeof value.use_herdr_tab_name !== "boolean") ||
    (value.sort_by_activity !== undefined && typeof value.sort_by_activity !== "boolean") ||
    (value.show_filter !== undefined && typeof value.show_filter !== "boolean") ||
    (value.keep_seen_unread !== undefined && typeof value.keep_seen_unread !== "boolean") ||
    (value.botmux_owner_union_id !== undefined && typeof value.botmux_owner_union_id !== "string") ||
    (value.grouping !== undefined && typeof value.grouping !== "string") ||
    (value.sort !== undefined && typeof value.sort !== "string") ||
    (value.row_style !== undefined && typeof value.row_style !== "string") ||
    (value.hide_background_unread !== undefined && typeof value.hide_background_unread !== "boolean") ||
    (value.hide_agent_introduced_unread !== undefined && typeof value.hide_agent_introduced_unread !== "boolean") ||
    (value.hide_routine_task_unread !== undefined && typeof value.hide_routine_task_unread !== "boolean") ||
    (value.unread_quiet_origins !== undefined && (!Array.isArray(value.unread_quiet_origins) || value.unread_quiet_origins.some((x) => typeof x !== "string"))) ||
    (value.unread_quiet_prefixes !== undefined && (!Array.isArray(value.unread_quiet_prefixes) || value.unread_quiet_prefixes.some((x) => typeof x !== "string"))) ||
    (value.unread_settle_hours !== undefined && typeof value.unread_settle_hours !== "number")) throw new Error("Invalid Agents display settings");
  return value;
}
function legacyHidden() {
  try {
    return localStorage.getItem(LEGACY_BOTMUX_HIDDEN_KEY) === "1" || localStorage.getItem(BOTMUX_MODE_KEY) === "hide";
  } catch {
    return false;
  }
}
function forgetLegacy() {
  try {
    localStorage.removeItem(LEGACY_BOTMUX_HIDDEN_KEY);
    if (localStorage.getItem(BOTMUX_MODE_KEY) === "hide") localStorage.removeItem(BOTMUX_MODE_KEY);
  } catch { /* a later read may retry */ }
}

/** Explicit calls read immediately; automatic session activity shares one read per minute. Stale reads cannot undo a save or a new credential. */
export function refreshAgentsDisplay(fromActivity = false): Promise<void> {
  credentialOwner();
  if (fromActivity && Date.now() - lastReadAt < ACTIVITY_REFRESH_INTERVAL) return Promise.resolve();
  if (state.saving) return Promise.resolve();
  if (reading) return reading;
  lastReadAt = Date.now();
  const mine = revision;
  const work = (async () => {
    try {
      let value = checked(await api<AgentsDisplay>(PATH));
      if (mine !== revision) return;
      if (!value.configured && legacyHidden()) {
        value = checked(await api<AgentsDisplay>(PATH, { method: "PUT", json: { show_botmux: false, only_if_unset: true } }));
      }
      if (mine !== revision) return;
      if (value.configured) forgetLegacy();
      set(state.change === undefined ? { value, saving: false } : { ...state, value });
    } catch (error) {
      if (mine === revision && state.change === undefined) set({ ...state, error });
    }
  })();
  reading = work;
  void work.finally(() => { if (reading === work) reading = undefined; });
  return work;
}

interface PendingSave { change: DisplayChange; waiters: Array<(ok: boolean) => void> }
const pendingSaves: PendingSave[] = [];
const QUIET_KEYS = new Set(["hide_agent_introduced_unread", "hide_background_unread", "hide_routine_task_unread", "unread_quiet_origins", "unread_quiet_prefixes", "unread_settle_hours"]);
let quietSavedHook: (() => void) | undefined;
/** Registers a cycle-safe callback invoked after saving any Unread quiet preference. */
export function onQuietSettingsSaved(fn: () => void) { quietSavedHook = fn; }

function displayChangeKey(change: DisplayChange): string {
  return Object.keys(change)[0] ?? "";
}

export async function saveAgentsDisplay(input: boolean | DisplayChange): Promise<boolean> {
  credentialOwner();
  const change = typeof input === "boolean" ? { show_botmux: input } : input;
  const key = displayChangeKey(change);
  if (state.saving) {
    // Server PUT /api/v1/agents/display-settings accepts strictly one setting per request (sent == 1):
    // queue distinct keys in order and coalesce only repeated updates to the same key.
    return new Promise<boolean>((resolve) => {
      const existing = pendingSaves.find((item) => displayChangeKey(item.change) === key);
      if (existing) {
        existing.waiters.forEach((w) => w(false));
        existing.change = change;
        existing.waiters = [resolve];
      } else {
        pendingSaves.push({ change, waiters: [resolve] });
      }
    });
  }
  const mine = ++revision;
  set({ value: state.value, saving: true, change });
  let ok = false;
  try {
    const value = checked(await api<AgentsDisplay>(PATH, { method: "PUT", json: change }));
    if (mine !== revision) return false;
    if (value.configured) forgetLegacy();
    set({ value, saving: false });
    ok = true;
    if (QUIET_KEYS.has(key)) quietSavedHook?.();
  } catch (error) {
    if (mine === revision) set({ ...state, saving: false, error });
  }
  if (pendingSaves.length > 0 && mine === revision) {
    const queued = pendingSaves.shift()!;
    const qok = await saveAgentsDisplay(queued.change);
    queued.waiters.forEach((w) => w(qok));
  }
  return ok;
}

export function resetAgentsDisplay() {
  revision++;
  while (pendingSaves.length > 0) pendingSaves.shift()!.waiters.forEach((w) => w(false));
  localSort = undefined;
  localRowStyle = undefined;
  reading = undefined;
  lastReadAt = -Infinity;
  set({ value: null, saving: false });
}
onCredentialChange(resetAgentsDisplay);
export function useAgentsDisplay() {
  return useSyncExternalStore(subscribe, snapshot, snapshot);
}

export function retryAgentsDisplay(): Promise<void> {
  return state.change === undefined ? refreshAgentsDisplay() : saveAgentsDisplay(state.change).then(() => {});
}

// A session-list refresh also refreshes display settings. Rows subscribe to
// the choice they use so a fresh answer or error with the same choice does not
// redraw them.
const botmuxHidden = () => state.value?.show_botmux !== true;
const herdrTabName = () => state.value?.use_herdr_tab_name === true;
const displayEditable = () => state.value !== null && !state.saving;

export function useBotmuxHidden(): boolean {
  // An unavailable preference might hide these sessions. Keep the last acknowledged choice.
  return useSyncExternalStore(subscribe, botmuxHidden, botmuxHidden);
}

/** Whether the display choice is loaded and not being saved. */
export function useAgentsDisplayEditable(): boolean {
  return useSyncExternalStore(subscribe, displayEditable, displayEditable);
}

export function useHerdrTabName(): boolean {
  return useSyncExternalStore(subscribe, herdrTabName, herdrTabName);
}

/** How the Agents list orders its rows (#18750): `smart` composite urgency + pin + recent-focus + recency score
 *  (stored in this browser and paired with hub `priority` for cross-device compatibility); `priority` the hub's rank
 *  (error, needs you, done, working, idle), then the latest update, as the iPhone orders them; `updated` the latest
 *  update only; `structural` the stable order of computers, workspaces, tabs and panes (#11801). */
export type AgentSort = "smart" | "priority" | "updated" | "structural";
type HubAgentSort = Exclude<AgentSort, "smart">;
const HUB_AGENT_SORTS: readonly HubAgentSort[] = ["priority", "updated", "structural"];
const LOCAL_SORT = "persona.agentSort";
function readLocalSort(): AgentSort {
  try {
    const v = localStorage.getItem(LOCAL_SORT);
    if (v === "smart" || v === "structural") return v;
    return "priority";
  } catch {
    return "priority";
  }
}
let localSort: AgentSort | undefined;
/** The order shown now: local `smart` preference over hub default/priority, else the hub's choice, else this browser's own. */
const agentSort = (): AgentSort => {
  const v = state.value;
  const savedLocal = (localSort ??= readLocalSort());
  const hub = HUB_AGENT_SORTS.find((x) => x === v?.sort);
  if (hub) {
    if (hub === "priority" && savedLocal === "smart") return "smart";
    return hub;
  }
  if (v?.sort_by_activity === true) return "updated";
  return savedLocal;
};

/** The Agents list's order now, read once (Forward to's, lib/forward-targets.ts); a view follows it with useAgentSort. */
export const currentAgentSort = (): AgentSort => agentSort();

/** The Agents list's order, the same on every device on a hub that keeps it. */
export function useAgentSort(): AgentSort {
  return useSyncExternalStore(subscribe, agentSort, agentSort);
}

/** Chooses the Agents list's order: on the hub when it keeps one (every device follows), else its activity switch for
 *  the two orders it can say, and this browser keeps the choice either way (including browser-side `smart` sorting). */
export function chooseAgentSort(sort: AgentSort) {
  localSort = sort === "updated" ? (localSort === "smart" ? "priority" : localSort) : sort;
  try {
    if (sort !== "updated") localStorage.setItem(LOCAL_SORT, sort);
    else if (localStorage.getItem(LOCAL_SORT) === "smart") localStorage.setItem(LOCAL_SORT, "priority");
  } catch { /* the hub keeps it where it can */ }
  set({ ...state });
  const hubSort: HubAgentSort = sort === "smart" ? "priority" : sort;
  if (state.value?.sort !== undefined) void saveAgentsDisplay({ sort: hubSort });
  else if (state.value?.sort_by_activity !== undefined && (hubSort === "updated" || state.value.sort_by_activity)) void saveAgentsDisplay({ sort_by_activity: hubSort === "updated" });
}

/** How an Agent's row is drawn (#18851), the iPhone's four: `avatar` (the agent's avatar, title and time, two lines of
 *  what it last said, where it runs), `compact` (title and time, one line of what it said), `cards` (a card per agent,
 *  its state's colour down the side), `list` (one line: the agent's mark, its state, title and time; the default). */
export type AgentRowStyle = "avatar" | "compact" | "cards" | "list";
const ROW_STYLES: readonly AgentRowStyle[] = ["avatar", "compact", "cards", "list"];
const LOCAL_ROW_STYLE = "persona.agentRowStyle";
let localRowStyle: AgentRowStyle | undefined;
const readLocalRowStyle = (): AgentRowStyle => {
  try {
    return ROW_STYLES.find((x) => x === localStorage.getItem(LOCAL_ROW_STYLE)) ?? "list";
  } catch {
    return "list";
  }
};
/** The style shown now: the hub's choice, else this browser's own. */
const rowStyle = (): AgentRowStyle => ROW_STYLES.find((x) => x === state.value?.row_style) ?? (localRowStyle ??= readLocalRowStyle());
export function useAgentRowStyle(): AgentRowStyle {
  return useSyncExternalStore(subscribe, rowStyle, rowStyle);
}
/** Chooses the row style: on the hub when it keeps one (every device follows), and in this browser either way. */
export function chooseAgentRowStyle(style: AgentRowStyle) {
  localRowStyle = style;
  try {
    localStorage.setItem(LOCAL_ROW_STYLE, style);
  } catch { /* the hub keeps it where it can */ }
  set({ ...state });
  if (state.value?.row_style !== undefined) void saveAgentsDisplay({ row_style: style });
}

/** The hub's grouping for the Agents list ("" or undefined: none, or an older hub). */
const hubGrouping = () => state.value?.grouping || undefined;
export function useHubGrouping(): string | undefined {
  return useSyncExternalStore(subscribe, hubGrouping, hubGrouping);
}

/** Saves the Agents list's grouping on the hub, when it keeps one, so every device follows it. */
export function shareGrouping(grouping: string) {
  if (state.value?.grouping !== undefined && state.value.grouping !== grouping) void saveAgentsDisplay({ grouping });
}

const sortByActivity = () => state.value?.sort_by_activity === true;

/** Settings › Agents › "Sort Agents by recent activity": off until the hub says on (older hubs never do). */
export function useSortByActivity(): boolean {
  return useSyncExternalStore(subscribe, sortByActivity, sortByActivity);
}

const keepSeenUnread = () => state.value?.keep_seen_unread === true;

/** Settings › Agents › "Keep read Agents in Unread": off until the hub says on (older hubs never do). */
export function useKeepSeenUnread(): boolean {
  return useSyncExternalStore(subscribe, keepSeenUnread, keepSeenUnread);
}

export const hasSelectiveUnreadRules = (v: AgentsDisplay | null | undefined): boolean =>
  Boolean(v && (v.hide_background_unread || v.hide_routine_task_unread || v.unread_quiet_origins?.length || v.unread_quiet_prefixes?.length || (v.unread_settle_hours ?? 0) > 0));
// All quiet preferences share the reveal control. Only the manager chooses the rows.
const broadHideAgentIntroducedUnread = () => state.value?.hide_agent_introduced_unread === true;
const selectiveOnlyUnread = () => hasSelectiveUnreadRules(state.value) && !broadHideAgentIntroducedUnread();
const hideAgentIntroducedUnread = () => hasSelectiveUnreadRules(state.value) || broadHideAgentIntroducedUnread();
const agentIntroducedUnreadSupported = () => state.value?.hide_agent_introduced_unread !== undefined;

/** Non-reactive check for whether broad Agent-introduced hiding is enabled. */
export const isBroadHideAgentIntroducedUnread = (): boolean => broadHideAgentIntroducedUnread();

/** Non-reactive check for whether only selective Unread quiet rules are active (never fall back broadly). */
export const isSelectiveOnlyUnread = (): boolean => selectiveOnlyUnread();

/** Non-reactive check for whether any Unread quiet filtering is currently active. */
export const isHideAgentIntroducedUnread = (): boolean => hideAgentIntroducedUnread();

export function useSelectiveOnlyUnread(): boolean {
  return useSyncExternalStore(subscribe, selectiveOnlyUnread, selectiveOnlyUnread);
}

/** Whether the Unread list folds a group. Notification preferences are separate. */
export function useHideAgentIntroducedUnread(): boolean {
  return useSyncExternalStore(subscribe, hideAgentIntroducedUnread, hideAgentIntroducedUnread);
}

/** Whether the paired hub supports `hide_agent_introduced_unread`. */
export function useAgentIntroducedUnreadSupported(): boolean {
  return useSyncExternalStore(subscribe, agentIntroducedUnreadSupported, agentIntroducedUnreadSupported);
}

/** Tests: the hub's answer as already read (no request). */
export function seedAgentsDisplay(value: AgentsDisplay) {
  revision++;
  localSort = undefined;
  localRowStyle = undefined;
  set({ value, saving: false });
}
