// Subscription rate-limit windows (#2432, docs/server/usage-windows.md): GET /api/v1/usage/windows lists the accounts the
// machines' agents are signed in to with how much of each window (5h, 7d …) is used. Pure helpers here cover
// countdowns, sample age and what the sidebar in views/UsageBars.tsx shows.
import { useSyncExternalStore } from "react";
import { formatDate, t as tr } from "../i18n";
import { api, ApiError, credentialOwner, getToken, subscribeCredentialOwner } from "./api";
import { afterFirstMessages, isFirstScreenGateOpen } from "./first-screen-gate";
import { USAGE_ALERT_DEFAULT, usageAlertAt } from "./sidebar-usage";
import { isBalanceAccount, liveAccounts } from "./usage-live";

export { isBalanceAccount, isWarn, liveAccounts, SAMPLE_MAX_AGE_MS, sampleAge, WARN_PERCENT, windowMinutes } from "./usage-live";

export interface UsageWindow {
  label: string;
  window_minutes: number;
  used_percent: number;
  resets_at?: string;
  /** An allowance a provider keeps for one model next to the plan's own (#2595); absent for the plan's window. */
  model?: string;
  /** Optional group heading from a usage extension; windows sharing a group render together under one heading. */
  group?: string;
  /** Optional row display name from a usage extension. */
  title?: string;
  /** Optional short remark under the window row from a usage extension. */
  note?: string;
  /** Where scheduling stops using this window's account, 0-100; it can differ per account and per window. Absent
   *  when the hub (older, or no such rule) does not say: nothing is drawn then (#13173). */
  protect_percent?: number;
}
/** UsageAccount.use: "active" (an agent works on it, on `active_on`), "standby" (signed in and waiting) or "cooling"
 *  (every quota it has is used up until `cooling_until`, which is also set on an active account whose quota ran out). */
export interface UsageAccountUse {
  state: "active" | "standby" | "cooling" | (string & {});
  active_on?: string[];
  cooling_until?: string;
}

/** A prepaid balance (#11825): the provider's own decimal amount and currency, never turned into a percentage. */
export interface UsageBalance {
  amount: string;
  currency: string;
}
export interface UsageAccount {
  id: string;
  provider: string;
  name: string;
  account_label?: string;
  plan?: string;
  windows: UsageWindow[];
  /** A remaining amount, for a provider with no rate-limit window (the official DeepSeek launcher). Such an account
   *  may have no windows; a genuine zero is `amount: "0.00"`, not a missing balance. */
  balance?: UsageBalance;
  sampled_at: string;
  stale?: boolean;
  /** When it turns stale if nothing newer comes (#1905): kept numbers are judged again against it (`liveAccounts`). */
  stale_at?: string;
  /** Where the numbers came from (#2595): an agent's files on one of the computers, and/or account-pool gateways by name. */
  local?: boolean;
  /** Present only for values read from a saved Codex session. Older hubs omit the field. */
  reading_source?: "rollout";
  /** A local collector named this account's email or plan: the dialog asks GET /api/v1/usage/windows/details for them
   *  (docs/server/usage-windows.md "Account details"). The values never enter this shared answer. */
  has_account_details?: boolean;
  sources?: string[];
  /** The computers (by name) that read it (#1907); an older hub only says `local`. */
  machines?: string[];
  /** Per-machine local launcher names whose readings backed this account (e.g. `{"m1": ["agy", "agy-alt"]}`). */
  machine_launchers?: Record<string, string[]>;
  /** How an Antigravity account the computers sign in to themselves is used now (docs/server/usage-windows.md
   *  "Antigravity accounts in use"); absent for every other account and from older hubs. */
  use?: UsageAccountUse;
  /** Why a gateway's numbers are old: "error" (it could not read this account just now) or, when its own last read
   *  failed, "rejected" (the key was turned away), "unreachable" or "failed" (docs/server/usage-windows.md). */
  problem?: string;
  /** Optional summary line from a usage extension (plain text in the user's language). */
  headline?: string;
  /** Optional status or explanation from a usage extension (e.g. cooldown or why no windows are drawn). */
  notice?: string;
}

/** Remaining headroom thresholds (percentage points above protection reserve R): green from the alert level the user
 *  chose (lib/sidebar-usage.ts, 20 by default), orange from 5, red below 5. */
export const REMAINING_OK_HEADROOM = USAGE_ALERT_DEFAULT;
export const REMAINING_WARN_HEADROOM = 5;
const POLL_MS = 60_000;

export type RemainingTone = "green" | "orange" | "red";

const clampPercent = (p: number) => (Number.isFinite(p) ? Math.min(100, Math.max(0, p)) : 0);
const roundPct = (p: number) => Math.round(p * 1e6) / 1e6;

/** Remaining quota share `r = 100 - used`, clamped to [0, 100]. */
export function remainingPercent(usedPercent: number): number {
  return roundPct(100 - clampPercent(usedPercent));
}

/** Used quota share clamped to [0, 100], rounded consistently with `remainingPercent`. */
export function usedPercent(used: number): number {
  return roundPct(clampPercent(used));
}

/** Protection reserve `R = 100 - protect_percent` on the remaining-quota scale, or null when unprotected. */
export function protectReserve(protectPercent: number | undefined): number | null {
  if (typeof protectPercent !== "number" || !Number.isFinite(protectPercent) || protectPercent < 0 || protectPercent > 100) return null;
  return roundPct(100 - protectPercent);
}

/** Semantic tone from remaining percentage `r` and protection reserve `R` (0 when unprotected), classified by headroom
 *  `h = r - R`: green (--green) when h >= the alert level `okAt` (the user's, 20 by default), orange (--orange) when
 *  5 <= h < okAt, red (--red) when h < 5. A view drawing tones subscribes with useUsageAlertAt to follow a change. */
export function remainingTone(remaining: number, reserve = 0, okAt = usageAlertAt()): RemainingTone {
  const r = Number.isFinite(remaining) ? remaining : 0;
  const R = Number.isFinite(reserve) && reserve > 0 ? reserve : 0;
  const h = roundPct(r - R);
  if (h < REMAINING_WARN_HEADROOM) return "red";
  if (h < okAt) return "orange";
  return "green";
}

/** Distance `h = r - R` between remaining quota and protection reserve, plus pause/timeline helpers live in
 *  `lib/usage-timeline.ts` so popover-only code stays off the first screen (FIRST_SCREEN_BUDGET). */

export interface TightestWindow {
  remaining: number;
  reserve: number;
  headroom: number;
  paused: boolean;
}

function windowTightness(w: UsageWindow): TightestWindow {
  const remaining = remainingPercent(w.used_percent);
  const rawReserve = protectReserve(w.protect_percent);
  const reserve = rawReserve ?? 0;
  const headroom = roundPct(remaining - reserve);
  const paused = rawReserve !== null && headroom <= 0;
  return { remaining, reserve, headroom, paused };
}

function tightestOf(windows: readonly UsageWindow[]): TightestWindow {
  let best = windowTightness(windows[0]);
  for (let i = 1; i < windows.length; i++) {
    const cur = windowTightness(windows[i]);
    if (
      cur.headroom < best.headroom ||
      (cur.headroom === best.headroom && (cur.remaining < best.remaining || (cur.remaining === best.remaining && cur.paused && !best.paused)))
    ) {
      best = cur;
    }
  }
  return best;
}

/** Most constrained window of an account by headroom `h = r - R` (smallest first, then smallest `r`).
 *  Per-model windows do not override plan windows while plan windows exist. When an account has only
 *  per-model pools (no plan windows), each pool is constrained by its own tightest window and the account
 *  takes the pool with the most headroom so one exhausted model pool does not hide healthy sibling pools. */
export function tightestRemaining(a: Pick<UsageAccount, "windows">): TightestWindow {
  if (!a.windows.length) return { remaining: 100, reserve: 0, headroom: 100, paused: false };
  const plan = a.windows.filter((w) => !w.model?.trim());
  if (plan.length) return tightestOf(plan);
  const byModel = new Map<string, UsageWindow[]>();
  for (const w of a.windows) {
    const k = w.model!.trim().toLowerCase();
    const list = byModel.get(k);
    if (list) list.push(w);
    else byModel.set(k, [w]);
  }
  let best: TightestWindow | null = null;
  for (const pool of byModel.values()) {
    const cur = tightestOf(pool);
    if (
      !best ||
      cur.headroom > best.headroom ||
      (cur.headroom === best.headroom && (cur.remaining > best.remaining || (cur.remaining === best.remaining && !cur.paused && best.paused)))
    ) {
      best = cur;
    }
  }
  return best!;
}

type Countdown = { kind: "due" | "clock" | "span"; text: string };

/** When a window starts over: the span ("45m", "2d 3h", "5d" with no hours left over; each language's own units, "2 天 3 小时"),
 *  the local clock time when that is today, or "due". null without a time. */
function countdownOf(resetsAt: string | undefined, now: number): Countdown | null {
  const at = resetsAt ? Date.parse(resetsAt) : NaN;
  if (!Number.isFinite(at)) return null;
  const ms = at - now;
  if (ms <= 0) return { kind: "due", text: tr("usage.due") };
  const mins = Math.ceil(ms / 60_000);
  if (mins < 60) return { kind: "span", text: tr("usage.minutes", { m: mins }) };
  if (new Date(at).toDateString() === new Date(now).toDateString()) return { kind: "clock", text: formatDate(at, { timeStyle: "short" }) };
  const hours = Math.floor(mins / 60);
  const d = Math.floor(hours / 24);
  const h = hours % 24;
  return { kind: "span", text: d === 0 ? tr("usage.hours", { h: hours }) : h === 0 ? tr("usage.days", { d }) : tr("usage.days_hours", { d, h }) };
}

/** When a window starts over, as it reads in the popover: "45m" within the hour, the clock time when it is today,
 *  otherwise "2d 3h" (days and hours, "5d" without a zero hour). "" without a time; "Resets soon" when it is due. */
export function countdown(resetsAt: string | undefined, now = Date.now()): string {
  return countdownOf(resetsAt, now)?.text ?? "";
}

/** The countdown as a phrase: "Resets in 55m", "Resets in 2d 3h", but a clock time reads "Resets at 1:05 PM". */
export function resetLabel(resetsAt: string | undefined, now = Date.now()): string {
  const c = countdownOf(resetsAt, now);
  if (!c) return "";
  if (c.kind === "due") return c.text;
  return c.kind === "clock" ? tr("usage.reset_at", { time: c.text }) : tr("usage.reset_in", { countdown: c.text });
}

/** The used percentage of an account's fullest window. A per-model allowance does not count while the plan's own windows
 *  are there: one model running out is not the account running out. With only per-model pools, each pool uses its own
 *  fullest window and the account takes the least-used pool. */
export function fullest(a: UsageAccount): number {
  const plan = a.windows.filter((w) => !w.model?.trim());
  if (plan.length) return plan.reduce((m, w) => Math.max(m, w.used_percent), 0);
  if (!a.windows.length) return 0;
  const byModel = new Map<string, number>();
  for (const w of a.windows) {
    const k = w.model!.trim().toLowerCase();
    byModel.set(k, Math.max(byModel.get(k) ?? 0, w.used_percent));
  }
  return Math.min(...byModel.values());
}

/** Where an account was seen, for people: the computers that read it by name (an older hub only says "a computer"),
 *  then the gateways'. Never "this computer": the numbers were read on a node, not on the device in hand (#1907). */
export function sourceNames(a: UsageAccount): string[] {
  const machines = a.machines?.length ? a.machines : a.local ? [tr("usage.source_local")] : [];
  return [...machines, ...(a.sources ?? [])];
}

export const windowKey = (w: UsageWindow) =>
  w.group || w.title
    ? `${w.label}:${w.window_minutes}:${w.model ?? ""}:${w.group ?? ""}:${w.title ?? ""}`
    : `${w.label}:${w.window_minutes}:${w.model ?? ""}`;

/** The usage provider ID shared by older node samples, gateways and visibility settings. */
export function canonicalUsageProvider(provider: string): string {
  const id = provider.trim().toLowerCase();
  return id === "agy" ? "antigravity" : id;
}

export function isHistoricalCodexReading(a: UsageAccount): boolean {
  return a.reading_source === "rollout" && a.stale === true && canonicalUsageProvider(a.provider) === "codex";
}

/** The hub's public Codex row ID survives quota resets. Saved session readings can describe an unidentified source. */
export function canAliasUsageAccount(a: UsageAccount): boolean {
  return Boolean(a.id) && canonicalUsageProvider(a.provider) === "codex" && a.reading_source !== "rollout";
}

/** The sidebar takes the two accounts with lowest headroom `h = r - R`, with stale accounts last. Rank whole
 *  percentages as displayed so sub-percent jitter keeps the same order. Balance accounts have their own rows. */
export function topAccounts(accounts: UsageAccount[], n = 2): UsageAccount[] {
  return accounts
    .filter((a) => !isBalanceAccount(a) && a.windows.length > 0)
    .sort((a, b) => {
      const ta = tightestRemaining(a);
      const tb = tightestRemaining(b);
      return Number(!!a.stale) - Number(!!b.stale)
        || Math.round(ta.headroom) - Math.round(tb.headroom)
        || Math.round(ta.remaining) - Math.round(tb.remaining)
        || canonicalUsageProvider(a.provider).localeCompare(canonicalUsageProvider(b.provider))
        || a.id.localeCompare(b.id);
    })
    .slice(0, n);
}

/** Browser-local storage key for user-pinned sidebar usage account/window IDs (#12418, #13870, display-only). */
export const PINNED_USAGE_ACCOUNTS_KEY = "persona.usage.pinnedAccounts";

const WINDOW_PIN_PREFIX = "window:";

/** Stable pin ID for one specific usage window of an account in the sidebar strip (#13870). */
export function usageWindowPinId(accountId: string, w: UsageWindow): string {
  return `${WINDOW_PIN_PREFIX}${encodeURIComponent(accountId)}:${windowKey(w)}`;
}

/** Decode a window pin ID into its account ID and `windowKey`, or null for an account-level pin or malformed value. */
export function parseUsageWindowPinId(id: string): { accountId: string; windowKey: string } | null {
  if (!id.startsWith(WINDOW_PIN_PREFIX)) return null;
  const rest = id.slice(WINDOW_PIN_PREFIX.length);
  const sep = rest.indexOf(":");
  if (sep <= 0) return null;
  const key = rest.slice(sep + 1);
  if (!key) return null;
  try {
    const accountId = decodeURIComponent(rest.slice(0, sep));
    return accountId ? { accountId, windowKey: key } : null;
  } catch {
    return null;
  }
}

/** Concise account + optional model title for a pinned window row in the collapsed sidebar strip. */
export function sidebarWindowTitle(account: Pick<UsageAccount, "name">, w: Pick<UsageWindow, "model">): string {
  const model = (w.model ?? "").trim();
  return model && account.name.toLowerCase() !== model.toLowerCase() ? `${account.name} · ${model}` : account.name;
}

const emptyPinned: readonly string[] = [];
let pinnedRaw: string | null | undefined;
let pinnedCache: readonly string[] = emptyPinned;
let pinnedVolatile = false;
const pinnedListeners = new Set<() => void>();
let stopPinnedSync: (() => void) | undefined;

function normalizePinnedIds(ids: readonly unknown[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const v of ids) {
    if (typeof v !== "string") continue;
    const id = v.trim();
    if (id && !seen.has(id)) {
      seen.add(id);
      out.push(id);
    }
  }
  return out;
}

/** Parse a stored pinned-account/window ID list, returning [] on missing or malformed values. */
export function parsePinnedUsageAccounts(raw: string | null): string[] {
  if (!raw) return [];
  try {
    const parsed: unknown = JSON.parse(raw);
    return Array.isArray(parsed) ? normalizePinnedIds(parsed) : [];
  } catch {
    return [];
  }
}

function readPinnedRaw(): { ok: true; value: string | null } | { ok: false } {
  try {
    if (typeof localStorage === "undefined") return { ok: false };
    return { ok: true, value: localStorage.getItem(PINNED_USAGE_ACCOUNTS_KEY) };
  } catch {
    return { ok: false };
  }
}

function getPinnedSnapshot(): readonly string[] {
  if (pinnedVolatile) return pinnedCache;
  const res = readPinnedRaw();
  if (!res.ok) return pinnedCache;
  if (res.value === pinnedRaw) return pinnedCache;
  pinnedRaw = res.value;
  const parsed = parsePinnedUsageAccounts(res.value);
  pinnedCache = parsed.length ? parsed : emptyPinned;
  return pinnedCache;
}

function notifyPinned(): void {
  for (const l of pinnedListeners) l();
}

/** Persist the user's chosen sidebar usage account/window pin IDs in this browser (display-only). */
export function setPinnedUsageAccounts(ids: readonly string[]): readonly string[] {
  const next = normalizePinnedIds(ids);
  const raw = next.length ? JSON.stringify(next) : null;
  let persisted = false;
  let storageFailed = false;
  try {
    if (typeof localStorage !== "undefined") {
      if (raw) localStorage.setItem(PINNED_USAGE_ACCOUNTS_KEY, raw);
      else localStorage.removeItem(PINNED_USAGE_ACCOUNTS_KEY);
      persisted = true;
    }
  } catch {
    // storage unavailable: keep in-memory state for this tab without overwriting from stale storage
    storageFailed = true;
  }
  pinnedVolatile = !persisted && (next.length > 0 || storageFailed);
  pinnedRaw = persisted ? raw : undefined;
  pinnedCache = next.length ? next : emptyPinned;
  notifyPinned();
  return pinnedCache;
}

export function togglePinnedUsageAccount(id: string): readonly string[] {
  const cur = getPinnedSnapshot();
  return setPinnedUsageAccounts(cur.includes(id) ? cur.filter((x) => x !== id) : [...cur, id]);
}

export function resetPinnedUsageAccounts(): readonly string[] {
  return setPinnedUsageAccounts([]);
}

function subscribePinned(listener: () => void) {
  pinnedListeners.add(listener);
  if (!stopPinnedSync && typeof addEventListener === "function") {
    const onStorage = (e: StorageEvent) => {
      if ((e.key === null || e.key === PINNED_USAGE_ACCOUNTS_KEY) && !pinnedVolatile) {
        const res = readPinnedRaw();
        if (res.ok && res.value !== pinnedRaw) notifyPinned();
      }
    };
    addEventListener("storage", onStorage);
    stopPinnedSync = () => removeEventListener("storage", onStorage);
  }
  return () => {
    pinnedListeners.delete(listener);
    if (pinnedListeners.size === 0) {
      stopPinnedSync?.();
      stopPinnedSync = undefined;
    }
  };
}

/** Browser-local pinned account/window IDs for the collapsed sidebar usage strip. */
export function usePinnedUsageAccounts(): readonly string[] {
  return useSyncExternalStore(subscribePinned, getPinnedSnapshot, getPinnedSnapshot);
}

/** Display scale for subscription usage percentages: remaining headroom (default) or used share. */
export type UsagePercentScale = "remaining" | "used";
/** Browser-local storage key for the Remaining / Used display toggle (display-only, shared by sidebar strip and popover). */
export const USAGE_PERCENT_SCALE_KEY = "persona.usage.percentScale";

export function parseUsagePercentScale(raw: string | null): UsagePercentScale {
  return raw === "used" ? "used" : "remaining";
}

let scaleRaw: string | null | undefined;
let scaleCache: UsagePercentScale = "remaining";
let scaleVolatile = false;
const scaleListeners = new Set<() => void>();
let stopScaleSync: (() => void) | undefined;

function readScaleRaw(): { ok: true; value: string | null } | { ok: false } {
  try {
    if (typeof localStorage === "undefined") return { ok: false };
    return { ok: true, value: localStorage.getItem(USAGE_PERCENT_SCALE_KEY) };
  } catch {
    return { ok: false };
  }
}

export function getUsagePercentScale(): UsagePercentScale {
  if (scaleVolatile) return scaleCache;
  const res = readScaleRaw();
  if (!res.ok) return scaleCache;
  if (res.value === scaleRaw) return scaleCache;
  scaleRaw = res.value;
  scaleCache = parseUsagePercentScale(res.value);
  return scaleCache;
}

function notifyScale(): void {
  for (const l of scaleListeners) l();
}

/** Persist the user's chosen Remaining / Used display scale in this browser (default "remaining" stores nothing). */
export function setUsagePercentScale(next: UsagePercentScale): UsagePercentScale {
  const normalized: UsagePercentScale = next === "used" ? "used" : "remaining";
  const raw = normalized === "remaining" ? null : normalized;
  let persisted = false;
  let storageFailed = false;
  try {
    if (typeof localStorage !== "undefined") {
      if (raw) localStorage.setItem(USAGE_PERCENT_SCALE_KEY, raw);
      else localStorage.removeItem(USAGE_PERCENT_SCALE_KEY);
      persisted = true;
    }
  } catch {
    storageFailed = true;
  }
  scaleVolatile = !persisted && (normalized !== "remaining" || storageFailed);
  scaleRaw = persisted ? raw : undefined;
  scaleCache = normalized;
  notifyScale();
  return scaleCache;
}

export function resetUsagePercentScale(): UsagePercentScale {
  return setUsagePercentScale("remaining");
}

function subscribeScale(listener: () => void) {
  scaleListeners.add(listener);
  if (!stopScaleSync && typeof addEventListener === "function") {
    const onStorage = (e: StorageEvent) => {
      if ((e.key === null || e.key === USAGE_PERCENT_SCALE_KEY) && !scaleVolatile) {
        const res = readScaleRaw();
        if (res.ok && res.value !== scaleRaw) notifyScale();
      }
    };
    addEventListener("storage", onStorage);
    stopScaleSync = () => removeEventListener("storage", onStorage);
  }
  return () => {
    scaleListeners.delete(listener);
    if (scaleListeners.size === 0) {
      stopScaleSync?.();
      stopScaleSync = undefined;
    }
  };
}

/** Browser-local Remaining / Used display scale shared by UsageBars, UsagePopover, and UsagePanel. */
export function useUsagePercentScale(): UsagePercentScale {
  return useSyncExternalStore(subscribeScale, getUsagePercentScale, getUsagePercentScale);
}

/** Whether an account can be pinned to the collapsed sidebar strip (has usage windows or a prepaid balance). */
export function isPinnableUsageAccount(a: UsageAccount): boolean {
  return isBalanceAccount(a) || a.windows.length > 0;
}

export type SidebarUsageItem =
  | { kind: "account"; key: string; account: UsageAccount }
  | { kind: "window"; key: string; account: UsageAccount; window: UsageWindow }
  | { kind: "balance"; key: string; account: UsageAccount };

/** Choose which live accounts or specific usage windows appear in the collapsed sidebar strip:
 *  when pinned IDs match at least one live pinnable account or window, show those matched items in pinned order;
 *  otherwise fall back to the default automatic ranking (`topAccounts(live)` followed by live balance accounts). */
export function selectSidebarUsageItems(
  readings: UsageAccount[],
  pinnedIds: readonly string[],
  attentionOnly = false,
): { items: SidebarUsageItem[]; custom: boolean } {
  const live = readings.filter((a) => !isHistoricalCodexReading(a));
  if (pinnedIds.length > 0) {
    const byId = new Map(live.map((a) => [a.id, a]));
    const items: SidebarUsageItem[] = [];
    for (const id of pinnedIds) {
      const a = byId.get(id);
      if (a) {
        if (isPinnableUsageAccount(a)) {
          items.push({ kind: isBalanceAccount(a) ? "balance" : "account", key: a.id, account: a });
        }
        continue;
      }
      const parsed = parseUsageWindowPinId(id);
      if (!parsed) continue;
      const acct = byId.get(parsed.accountId);
      const win = acct?.windows.find((w) => windowKey(w) === parsed.windowKey);
      if (acct && win) items.push({ kind: "window", key: id, account: acct, window: win });
    }
    if (items.length > 0) return { items, custom: true };
  }
  const automatic = attentionOnly ? live.filter(sidebarUsageAccountNeedsAttention) : live;
  return {
    items: [
      ...topAccounts(automatic).map((account): SidebarUsageItem => ({ kind: "account", key: account.id, account })),
      ...automatic.filter(isBalanceAccount).map((account): SidebarUsageItem => ({ kind: "balance", key: account.id, account })),
    ],
    custom: false,
  };
}

/** Whether this account's own row earns the sidebar: degraded source, text notice, a balance that needs attention, or
 *  usage outside the calm headroom band. Historical-only readings are premises of the card, not rows. */
export function sidebarUsageAccountNeedsAttention(a: UsageAccount): boolean {
  if (a.notice?.trim() || a.headline?.trim() || a.problem) return true;
  if (isBalanceAccount(a)) {
    const amount = a.balance ? Number(a.balance.amount) : NaN;
    return !Number.isFinite(amount) || amount <= 0;
  }
  if (!a.windows.length) return false;
  const tightest = tightestRemaining(a);
  return remainingTone(tightest.remaining, tightest.reserve) !== "green";
}

/** Whether the sidebar card earns its room: an account or pinned window has left the green headroom band, or a prepaid
 *  balance is empty or unreadable. The bands are the remaining-quota tones (remainingTone: the user's alert level and
 *  `REMAINING_WARN_HEADROOM`) relative to each window's protection reserve, not a second threshold. */
export function sidebarUsageNeedsAttention(
  accounts: UsageAccount[],
  pinnedIds: readonly string[] = [],
  now = Date.now(),
): boolean {
  const live = liveAccounts(accounts, now);
  const { items, custom } = selectSidebarUsageItems(live, pinnedIds, true);
  if (custom && items.length > 0) return true;
  if (items.some((item) => {
    const a = item.account;
    if (item.kind === "balance") {
      const amount = a.balance ? Number(a.balance.amount) : NaN;
      return !Number.isFinite(amount) || amount <= 0;
    }
    if (a.notice?.trim() || a.headline?.trim() || a.problem) return true;
    if (item.kind === "window") {
      return remainingTone(remainingPercent(item.window.used_percent), protectReserve(item.window.protect_percent) ?? 0) !== "green";
    }
    const tightest = tightestRemaining(a);
    return remainingTone(tightest.remaining, tightest.reserve) !== "green";
  })) return true;
  // Notice/headline extensions and a historical-only Codex reading have no ranked item, but UsageBars draws them directly.
  return live.some((a) => Boolean(a.notice?.trim() || a.headline?.trim() || a.problem)) ||
    (!live.some((a) => !isHistoricalCodexReading(a) && Boolean(a.windows.length || isBalanceAccount(a))) &&
      live.some(isHistoricalCodexReading));
}

/** Choose which live accounts appear in the collapsed sidebar strip (account-level projection of `selectSidebarUsageItems`). */
export function selectSidebarUsageAccounts(
  live: UsageAccount[],
  pinnedIds: readonly string[],
): { bars: UsageAccount[]; balances: UsageAccount[]; custom: boolean } {
  const { items, custom } = selectSidebarUsageItems(live, pinnedIds);
  const bars: UsageAccount[] = [];
  const balances: UsageAccount[] = [];
  for (const item of items) {
    if (item.kind === "balance") balances.push(item.account);
    else bars.push(item.account);
  }
  return { bars, balances, custom };
}

export interface UnconnectedProvider {
  id: string;
  title: string;
  agent: string;
  base_url?: string;
}

const emptyAccounts: UsageAccount[] = [];
const noProviders: readonly string[] = [];
let usageAccounts = emptyAccounts;
/** Providers the owner hid from the bars (`usage.hidden_providers`, #13179), as the hub last said; none from an old hub. */
let usageHidden = noProviders;
let usageReady = false;
let stopPolling: (() => void) | undefined;
const listeners = new Set<() => void>();

function publishUsage(accounts: UsageAccount[], ready = usageReady, hidden = usageHidden) {
  usageAccounts = accounts;
  usageHidden = hidden;
  usageReady = ready;
  for (const listener of listeners) listener();
}

/** What POST /api/v1/usage/windows/refresh answers: the ordinary answer plus `details`, the same accounts as the
 *  details route names them (docs/server/usage-windows.md "Refresh now"). */
export interface UsageRefresh {
  accounts: UsageAccount[];
  hidden_providers?: string[];
  can_refresh?: boolean;
  details?: UsageAccount[];
}

// The poll and Refresh now share one sequence: the newest request decides, whichever kind it is.
let sequence = 0;
/** The hub's manager answers Refresh now: its last answer said `can_refresh` (an older one does not). */
let refreshable = false;
export const usageCanRefresh = () => refreshable;
/** The Refresh now in flight, for the credential it was made with: the poll leaves the windows to it meanwhile. */
let refreshing: { owner: string } | undefined;

function take(r: UsageRefresh) {
  refreshable = r.can_refresh === true;
  if (listeners.size) publishUsage(r.accounts ?? emptyAccounts, true, r.hidden_providers?.map(canonicalUsageProvider) ?? noProviders);
}

/** A Refresh now starts (lib/usage-refresh.ts, which only the usage dialog loads): the poll waits for it, its answer
 *  counts while it is still the newest request for this credential, and `take` puts that answer in the store. */
export function startUsageRefresh(owner: string) {
  const mine = ++sequence;
  const hold = { owner };
  refreshing = hold;
  return {
    current: () => sequence === mine && owner === credentialOwner(),
    take,
    end: () => {
      if (refreshing === hold) refreshing = undefined;
    },
  };
}

function pollUsage() {
  let dead = false;
  let activeOwner = credentialOwner();
  // The tab coming back to the front can overlap the poll or a refresh. Only the newest reply counts.
  const load = () => {
    if (dead || !isFirstScreenGateOpen()) return;
    const prev = activeOwner;
    const owner = credentialOwner();
    if (owner !== prev || document.visibilityState !== "visible" || refreshing?.owner === owner) return;
    const mine = ++sequence;
    const current = () => !dead && mine === sequence && owner === credentialOwner();
    api<UsageRefresh>("/usage/windows")
      .then((r) => current() && take(r))
      .catch((e: unknown) => {
        if (!current()) return;
        const missing = e instanceof ApiError && e.status === 404;
        if (missing) refreshable = false;
        publishUsage(missing ? emptyAccounts : usageAccounts.slice(), missing ? false : usageReady, missing ? noProviders : usageHidden);
      });
  };
  const onCred = () => {
    if (dead) return;
    const next = credentialOwner();
    if (next === activeOwner) return;
    activeOwner = next;
    sequence++;
    refreshing = undefined;
    refreshable = false;
    publishUsage(emptyAccounts, false, noProviders);
    if (getToken()) load();
  };
  const stopCred = subscribeCredentialOwner(onCred);
  if (isFirstScreenGateOpen()) load();
  else void afterFirstMessages().then(load);
  const timer = setInterval(load, POLL_MS);
  document.addEventListener("visibilitychange", load);
  return () => {
    dead = true;
    clearInterval(timer);
    document.removeEventListener("visibilitychange", load);
    stopCred();
  };
}

function subscribeUsage(listener: () => void) {
  listeners.add(listener);
  stopPolling ??= pollUsage();
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0) {
      stopPolling?.();
      stopPolling = undefined;
      sequence++;
      refreshing = undefined;
      refreshable = false;
      usageAccounts = emptyAccounts;
      usageHidden = noProviders;
      usageReady = false;
    }
  };
}

const unsubscribed = () => () => {};
const readEmptyAccounts = () => emptyAccounts;

/** The sidebar and Agent status lines share one poll, including while switching chats. */
export function useUsageWindows(enabled = true): UsageAccount[] {
  return useSyncExternalStore(enabled ? subscribeUsage : unsubscribed, enabled ? () => usageAccounts : readEmptyAccounts, readEmptyAccounts);
}

/** The canonical providers the owner hid from the usage bars, so the strip leaves them out everywhere (#13179). */
export function useHiddenUsageProviders(): readonly string[] {
  return useSyncExternalStore(subscribeUsage, () => usageHidden, () => noProviders);
}

/** True once GET /api/v1/usage/windows has completed a supported (non-404) response. */
export function useUsageWindowsReady(): boolean {
  return useSyncExternalStore(subscribeUsage, () => usageReady, () => false);
}
