// The account windows and error details behind a click on the sidebar's usage bars (#10082): these are not needed
// for the cold first screen, so the overlay, its CSS transitions, and its long strings load on intent.
import { createContext, useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type CSSProperties, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { formatDate, t as tr } from "../i18n";
import { api, credentialOwner, subscribeCredentialOwner } from "../lib/api";
import { sendDraft } from "../lib/drafts";
import { navigate } from "../lib/router";
import { here } from "../lib/hubs";
import { useShownManager } from "../lib/manager-choice";
import { getState } from "../lib/store";
import { balanceEmpty, balanceText } from "../lib/usage-balance";
import { useCloseOnBack } from "../lib/back-close";
import { useUsageAlertAt } from "../lib/sidebar-usage";
import { refreshUsageWindows } from "../lib/usage-refresh";
import { AGY_QUOTA_COOLDOWN_MS, checkAGYQuota, readUsageWindows } from "../lib/manual-quota";
import { accountPace } from "../lib/usage-pace";
import { accountUseLine, groupByProvider, planNote, popoverResetLabel as resetLabel, providerTitle, remainingText, TIMELINE_CAP_MS, TIMELINE_TICKS_HOURS, timelinePosition, type PopoverAccount, type ProviderGroup } from "../lib/usage-popover";
import {
  buildUsageTable,
  createUsageAliasStore,
  USAGE_ALIAS_MAX_LENGTH,
  detectLocalExternalOverlaps,
  groupAccountWindows,
  nextTimelineReset,
  setUsageTimelineOpen,
  setUsageViewMode,
  shouldMergeSingleAccountHeader,
  shortPoolLabel,
  tableWindowSubLabel,
  useUsageTimelineOpen,
  useUsageViewMode,
  windowRowDisplay,
  type UsageTableSort,
  type UsageViewMode,
} from "../lib/usage-popover-model";
import { isWindowPaused, unifiedTimeline, type TimelineLane, type UnifiedTimelineRow } from "../lib/usage-timeline";
import { canAliasUsageAccount, canonicalUsageProvider, isBalanceAccount, isPinnableUsageAccount, liveAccounts, protectReserve, remainingPercent, remainingTone, resetPinnedUsageAccounts, sampleAge, selectSidebarUsageItems, setUsagePercentScale, sourceNames, togglePinnedUsageAccount, usageCanRefresh, usageWindowPinId, usedPercent, usePinnedUsageAccounts, useUsagePercentScale, useUsageWindows, windowKey, type UnconnectedProvider, type UsageAccount, type UsagePercentScale, type UsageWindow } from "../lib/usage-windows";
import { useMacTitlebarInset } from "../lib/mac-chrome";
import { mediaMatches, NARROW } from "../lib/viewport";
import { AgentMark } from "../ui/AgentMark";
import { Collapse, cx, IconButton } from "../ui/atoms";
import { InlineRename } from "../ui/InlineRename";
import { DisclosureSection } from "../ui/DisclosureSection";
import { Icon } from "../ui/icons";
import { reducedMotion } from "../ui/motion";
import { NARROW_QUERY, returnFocus, useMedia } from "../ui/overlay";
import { PanelHeader } from "../ui/PanelHeader";
import { TONE_BG, TONE_TEXT } from "./UsageBars";
import { UsageUnconnectedLoader } from "./UsageUnconnectedLoader";
import { usePublicUIPlacements } from "../lib/ui-placements-client";
import {
  projectUsagePopover,
  USAGE_PINNED_BAR,
  USAGE_REFRESH,
  USAGE_RESET_TIMELINE,
  USAGE_SCALE_TOGGLE,
  USAGE_UNCONNECTED,
  USAGE_VIEW_TOGGLE,
} from "./usage-popover-placements";
import "./usage-popover.css";

const percent = (p: number) => Math.min(100, Math.max(0, p));
const roundPct = (p: number) => Math.round(p * 1e6) / 1e6;
const shown = (p: number) => `${Math.round(p)}%`;

/** Quota meter bar for the popover.
 *  - In "remaining" scale: fills left-to-right to `remaining%`, draws optional `[0, R]` hatched reserve zone on the
 *    left with line/flag at `R`, and places the pace tick at `expectedRemaining` (`100 - expectedUsed`).
 *  - In "used" scale: fills left-to-right to `used%` (`100 - remaining`), draws optional `[protect_percent, 100]`
 *    hatched cap zone on the right with line/flag at `protect_percent` (`100 - R`), and places the pace tick at
 *    `expectedUsed` (`100 - expectedRemaining`). Color tone always reflects remaining headroom. */
export function Meter({
  remaining,
  expectedRemaining,
  reserve,
  scale = "remaining",
  label,
  tall,
  barClass,
  reserveTop = true,
}: {
  remaining: number;
  expectedRemaining?: number;
  reserve?: number;
  scale?: UsagePercentScale;
  label: string;
  tall?: boolean;
  barClass?: string;
  reserveTop?: boolean;
}) {
  const hasReserve = typeof reserve === "number" && Number.isFinite(reserve) && reserve >= 0 && reserve <= 100;
  const r = percent(remaining);
  const R = hasReserve ? percent(reserve) : 0;
  const isUsed = scale === "used";
  const value = isUsed ? roundPct(100 - r) : r;
  const protectPos = isUsed ? roundPct(100 - R) : R;
  const flagAlign = protectPos <= 18 ? "left-0" : protectPos >= 82 ? "right-0" : "-translate-x-1/2";
  const flagStyle = protectPos <= 18 || protectPos >= 82 ? undefined : { left: `${protectPos}%` };
  const protectAria = isUsed ? tr("usage.protect_label_used", { percent: Math.round(protectPos) }) : tr("usage.protect_label", { percent: Math.round(R) });
  const protectFlag = isUsed ? tr("usage.protect_flag_used", { percent: Math.round(protectPos) }) : tr("usage.protect_flag", { percent: Math.round(R) });
  const paceTickPos = expectedRemaining !== undefined
    ? (isUsed ? roundPct(100 - percent(expectedRemaining)) : percent(expectedRemaining))
    : undefined;
  return (
    <div
      role="progressbar"
      aria-label={hasReserve ? `${label}, ${protectAria}` : label}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(value)}
      className={cx("relative w-full rounded-full bg-inset", tall ? "h-1.5" : "h-1", hasReserve && reserveTop && "mt-3.5")}
    >
      <div className={cx("h-full rounded-full transition-[width] duration-300", barClass ?? TONE_BG[remainingTone(r, R)])} style={{ width: `${value}%` }} />
      {hasReserve && (
        <>
          <span
            aria-hidden
            data-protect-zone
            className={cx("pointer-events-none absolute inset-y-0", isUsed ? "right-0" : "left-0")}
            style={{
              width: `${R}%`,
              ...(isUsed
                ? { borderTopRightRadius: "9999px", borderBottomRightRadius: "9999px" }
                : { borderTopLeftRadius: "9999px", borderBottomLeftRadius: "9999px" }),
              backgroundImage: "repeating-linear-gradient(135deg, transparent 0 2px, color-mix(in srgb, var(--orange) 45%, transparent) 2px 3px)",
            }}
          />
          <span aria-hidden data-protect-line className="pointer-events-none absolute -top-1 -bottom-1 w-0.5 -translate-x-1/2 rounded-full bg-orange" style={{ left: `${protectPos}%` }} />
          <span aria-hidden data-protect-flag className={cx("pointer-events-none absolute -top-4 whitespace-nowrap rounded-sm bg-surface px-0.5 text-submeta font-bold leading-none text-orange", flagAlign)} style={flagStyle}>
            {protectFlag}
          </span>
        </>
      )}
      {paceTickPos !== undefined && <span aria-hidden data-pace-tick className="pointer-events-none absolute -top-px -bottom-px w-px -translate-x-1/2 rounded-full bg-ink-3 ring-1 ring-surface" style={{ left: `${paceTickPos}%` }} />}
    </div>
  );
}

/** Adaptive multi-column popover geometry constants. */
export const POPOVER_COL_WIDTH = 340;
export const POPOVER_SINGLE_COL_WIDTH = 360;
export const POPOVER_COL_GAP = 12;
export const POPOVER_COL_STEP = POPOVER_COL_WIDTH + POPOVER_COL_GAP; // 352px
export const POPOVER_MAX_COLS = 3;
export const POPOVER_PAD_X = 24;
export const POPOVER_PAD_Y = 24;
export const POPOVER_GAP_PX = 8;
export const POPOVER_EDGE_PX = 16;
export const POPOVER_HYSTERESIS_PX = 24;
export const POPOVER_SINGLE_COL_COMFORT_H = 440;
export const POPOVER_FLUSH_MIN_WIDTH = 220;
export const POPOVER_FLUSH_FALLBACK_WIDTH = 264;
export const POPOVER_FLUSH_PAD_X = 16;
export const POPOVER_TABLE_MIN_WIDTH = 660;
export const POPOVER_TABLE_MAX_WIDTH = 880;
const CLOSE_MS = 160;
const REDUCED_CLOSE_MS = 120;

/** The least height a run of cards takes in `cols` CSS columns: cards keep their order (`break-inside: avoid`), so this
 *  is the smallest possible tallest column over every split of the sequence into at most `cols` contiguous runs. */
export function packedColumnHeight(cards: readonly number[], cols: number, gap = POPOVER_COL_GAP): number {
  const hs = cards.filter((h) => h > 0);
  const n = hs.length;
  if (!n) return 0;
  const c = Math.max(1, Math.min(cols, n));
  const prefix = [0];
  for (const h of hs) prefix.push(prefix[prefix.length - 1] + h);
  const run = (i: number, j: number) => prefix[j] - prefix[i] + (j - i - 1) * gap;
  let best = hs.map((_, j) => run(0, j + 1));
  for (let k = 2; k <= c; k++) {
    const next = best.slice();
    for (let j = 0; j < n; j++) {
      for (let i = 0; i < j; i++) next[j] = Math.min(next[j], Math.max(best[i], run(i + 1, j + 1)));
    }
    best = next;
  }
  return best[n - 1];
}

export interface UsagePopoverLayoutInput {
  /** Natural height when laid out in a single column (including vertical padding); used when `cardHeights` is absent. */
  naturalHeight?: number;
  /** Measured height of each provider card (unsplittable, flowed in order into the columns). */
  cardHeights?: readonly number[];
  /** Total height of the full-width blocks (`column-span: all`: header, pinned bar, unified timeline, unconnected rows) with their gaps. */
  spanHeight?: number;
  viewportWidth: number;
  viewportHeight: number;
  anchorRect?: { left: number; top: number; right?: number; bottom?: number; width?: number } | null;
  /** Keep Cards view single-column and flush with the anchor trigger's width (0px overflow past the sidebar, #20073). */
  fitAnchor?: boolean;
  /** Previous settled column count for 24px hysteresis; omit or pass null on initial layout. */
  prevCols?: number | null;
  /** Number of provider cards; caps columns so multi-column never creates empty columns. */
  providerCount?: number;
  /** Display mode: cards (adaptive 1..3 columns) or table (single full-width span sized to table columns). */
  viewMode?: UsageViewMode;
  /** Number of data columns in table view (window columns + optional Other). */
  tableColCount?: number;
  /** Band at the window's top the popover never enters (the macOS titlebar, lib/mac-chrome.ts); taller content scrolls. */
  topInset?: number;
}

export interface UsagePopoverLayout {
  cols: number;
  colWidth: number;
  width: number;
  left: number;
  bottom: number;
  availH: number;
  availW: number;
}

/** Pure adaptive multi-column layout calculator: stays single-column (356px inner / 380px outer, clamped to availW)
 *  when compact or when only one provider card exists; on wide viewports with >=2 provider cards, expands to 2+ columns
 *  once single-column height exceeds `min(availH, POPOVER_SINGLE_COL_COMFORT_H)` (440px) so multi-provider desktop
 *  popovers never look like a skinny vertical tower, and expands to 3 columns when 2 columns would overflow `availH`.
 *  24px hysteresis on later resizes keeps the column count from flickering.
 *  In table mode, uses a single wide column tailored to the number of aligned window columns (clamped to availW). */
export function computeUsagePopoverLayout(input: UsagePopoverLayoutInput): UsagePopoverLayout {
  const vw = Math.max(240, input.viewportWidth);
  const vh = Math.max(160, input.viewportHeight);
  const anchor = input.anchorRect;
  const rawLeft = anchor ? Math.max(8, anchor.left) : POPOVER_EDGE_PX;
  const availW = Math.max(200, vw - POPOVER_EDGE_PX - rawLeft);
  // the top edge stays below the macOS titlebar: there the traffic lights cover the header and clicks drag the window
  const topEdge = Math.max(POPOVER_EDGE_PX, (input.topInset ?? 0) + POPOVER_GAP_PX);
  const viewportAvailH = Math.max(120, vh - topEdge - POPOVER_EDGE_PX);

  let availH = viewportAvailH;
  let bottom = POPOVER_EDGE_PX;
  if (anchor) {
    const spaceAbove = anchor.top - POPOVER_GAP_PX - topEdge;
    if (spaceAbove >= 120) {
      availH = Math.min(viewportAvailH, spaceAbove);
      bottom = Math.max(POPOVER_EDGE_PX, vh - anchor.top + POPOVER_GAP_PX);
    }
  }

  if (input.viewMode === "table") {
    const dataCols = Math.max(1, input.tableColCount ?? 2);
    const desired = Math.min(POPOVER_TABLE_MAX_WIDTH, Math.max(POPOVER_TABLE_MIN_WIDTH, 270 + dataCols * 190 + POPOVER_PAD_X));
    if (input.fitAnchor) {
      const maxW = Math.max(200, vw - POPOVER_EDGE_PX * 2);
      const width = Math.round(Math.min(maxW, desired));
      const colWidth = Math.max(160, width - POPOVER_PAD_X);
      const left = Math.round(Math.max(POPOVER_EDGE_PX, (vw - width) / 2));
      return { cols: 1, colWidth, width, left, bottom: Math.round(bottom), availH: Math.round(availH), availW: Math.round(maxW) };
    }
    const width = Math.round(Math.min(availW, desired));
    const colWidth = Math.max(160, width - POPOVER_PAD_X);
    const left = Math.round(Math.max(8, Math.min(rawLeft, vw - POPOVER_EDGE_PX - width)));
    return { cols: 1, colWidth, width, left, bottom: Math.round(bottom), availH: Math.round(availH), availW: Math.round(availW) };
  }

  if (input.fitAnchor) {
    const anchorW = anchor && typeof anchor.width === "number" && anchor.width > 0
      ? anchor.width
      : anchor && typeof anchor.right === "number"
        ? anchor.right - anchor.left
        : 0;
    const desired = anchorW > 0 ? Math.max(POPOVER_FLUSH_MIN_WIDTH, anchorW) : POPOVER_FLUSH_FALLBACK_WIDTH;
    const width = Math.round(Math.min(availW, desired));
    const colWidth = Math.max(160, width - POPOVER_FLUSH_PAD_X);
    const left = Math.round(Math.max(8, Math.min(rawLeft, vw - POPOVER_EDGE_PX - width)));
    return { cols: 1, colWidth, width, left, bottom: Math.round(bottom), availH: Math.round(availH), availW: Math.round(availW) };
  }

  const cards = input.cardHeights?.filter((h) => h > 0);
  const cardCap = cards ? Math.max(1, cards.length) : input.providerCount;
  const maxPossibleCols = cardCap !== undefined ? Math.max(1, Math.min(POPOVER_MAX_COLS, cardCap)) : POPOVER_MAX_COLS;
  const rawMaxByWidth = Math.max(1, Math.min(maxPossibleCols, Math.floor(availW / POPOVER_COL_STEP)));
  const H = Math.max(0, input.naturalHeight ?? 0);
  const spans = Math.max(0, input.spanHeight ?? 0);
  const singleColLimit = Math.min(availH, POPOVER_SINGLE_COL_COMFORT_H);
  /** Whether `c` columns hold everything within the target height for `c`, less `slack`. */
  const fits = (c: number, slack = 0) => {
    const limit = c === 1 && maxPossibleCols > 1 && rawMaxByWidth > 1 ? singleColLimit : availH;
    return cards ? POPOVER_PAD_Y + spans + packedColumnHeight(cards, c) <= limit - slack : H <= c * limit - slack;
  };
  let rawNeeded = maxPossibleCols;
  for (let c = 1; c <= maxPossibleCols; c++) {
    if (fits(c)) {
      rawNeeded = c;
      break;
    }
  }
  const rawCols = Math.max(1, Math.min(rawNeeded, rawMaxByWidth));

  let cols = rawCols;
  if (input.prevCols != null) {
    const prev = Math.max(1, Math.min(maxPossibleCols, input.prevCols));
    if (rawCols === prev) {
      cols = prev;
    } else if (rawCols < prev) {
      if (prev > rawMaxByWidth) {
        // Viewport narrowed past the current column count: shrink immediately so we never clip horizontally.
        cols = rawMaxByWidth;
      } else {
        // Height decreased / availH grew: require 24px headroom before collapsing to fewer columns.
        cols = prev;
        for (let c = rawCols; c < prev; c++) {
          if (fits(c, POPOVER_HYSTERESIS_PX)) {
            cols = c;
            break;
          }
        }
      }
    } else {
      // Wants more columns: require 24px width hysteresis past the column step to avoid width-edge bounce.
      cols = prev;
      for (let c = rawCols; c > prev; c--) {
        if (!fits(c - 1) && availW >= c * POPOVER_COL_STEP + POPOVER_HYSTERESIS_PX) {
          cols = c;
          break;
        }
      }
    }
  }

  const idealWidth = cols === 1
    ? POPOVER_SINGLE_COL_WIDTH + POPOVER_PAD_X
    : cols * POPOVER_COL_WIDTH + (cols - 1) * POPOVER_COL_GAP + POPOVER_PAD_X;
  const width = Math.round(Math.min(availW, idealWidth));
  const innerW = Math.max(160, width - POPOVER_PAD_X);
  const colWidth = cols === 1
    ? Math.min(POPOVER_SINGLE_COL_WIDTH, innerW)
    : Math.max(160, Math.min(POPOVER_COL_WIDTH, Math.floor((innerW - (cols - 1) * POPOVER_COL_GAP) / cols)));
  const left = Math.round(Math.max(8, Math.min(rawLeft, vw - POPOVER_EDGE_PX - width)));

  return { cols, colWidth, width, left, bottom: Math.round(bottom), availH: Math.round(availH), availW: Math.round(availW) };
}

/** Provider brand dot color from the design system's --hue-* palette (no raw hex). */
const PROVIDER_HUE: Record<string, string> = {
  claude: "var(--hue-orange)",
  codex: "var(--hue-green)",
  openai: "var(--hue-green)",
  gemini: "var(--hue-blue)",
  antigravity: "var(--hue-blue)",
  deepseek: "var(--hue-indigo)",
  kimi: "var(--hue-purple)",
  cursor: "var(--hue-teal)",
  copilot: "var(--hue-indigo)",
  trae: "var(--hue-green)",
  grok: "var(--hue-gray)",
  xai: "var(--hue-gray)",
};

export function providerHue(provider: string): string {
  return PROVIDER_HUE[canonicalUsageProvider(provider)] ?? "var(--hue-gray)";
}

function modelMarkAgent(label: string | undefined): string | undefined {
  const m = label?.trim().toLowerCase();
  if (!m) return undefined;
  if (m.includes("gemini")) return "gemini";
  if (m.includes("claude")) return "claude";
  if (m.includes("codex") || m.includes("gpt")) return "codex";
  return undefined;
}

const HOUR_MS = 3600_000;
const DAY_HOURS = 24;
const CAP_HOURS = TIMELINE_CAP_MS / HOUR_MS;
/** Minimum center-to-center spacing for secondary ticks and clear pixel gap between adjacent label bounding boxes. */
export const TIMELINE_MIN_TICK_GAP_PX = 20;
const TIMELINE_MIN_LABEL_GAP_PX = 6;
const ALL_TIMELINE_TICKS: readonly number[] = [0, ...TIMELINE_TICKS_HOURS];
/** Interior ticks dropped in priority order when narrow width causes spacing or bounding-box collisions. */
const DROPPABLE_TIMELINE_TICKS = [6, 120, 12, 72, 24] as const;

function tickLabel(hours: number): string {
  if (hours === 0) return tr("usage.timeline_now");
  if (hours < DAY_HOURS) return tr("usage.tick_hours", { h: hours });
  return tr("usage.tick_days", { d: hours / DAY_HOURS });
}

/** Conservative rendered width estimate in px for a text-submeta (11.5px) tick label so collision checks hold across locales. */
function estimateTickWidth(hours: number): number {
  const text = tickLabel(hours);
  let width = 0;
  for (const ch of text) width += ch.charCodeAt(0) > 0x7f ? 12 : 7;
  if (hours === 0) width += 2; // Now is font-semibold
  return Math.max(14, width);
}

function tickBounds(hours: number, axisWidthPx: number, widthPx: number): [number, number] {
  if (hours === 0) return [0, widthPx];
  if (hours === CAP_HOURS) return [axisWidthPx - widthPx, axisWidthPx];
  const cxPos = timelinePosition(hours * HOUR_MS) * axisWidthPx;
  return [cxPos - widthPx / 2, cxPos + widthPx / 2];
}

/** Visible timeline tick hours for an axis width: enforces both >=20px tick spacing and non-overlapping label bounds,
 *  progressively dropping 6h, 5d, 12h, 3d, 1d so narrow widths never overlap or wrap. */
export function visibleTimelineTickHours(axisWidthPx: number | null, labelWidths?: Readonly<Record<number, number>>): number[] {
  const ticks = [...ALL_TIMELINE_TICKS];
  if (axisWidthPx === null || axisWidthPx <= 0) return ticks;
  const widthOf = (h: number) => labelWidths?.[h] ?? estimateTickWidth(h);
  const collides = (a: number, b: number) => {
    const centerGap = (timelinePosition(b * HOUR_MS) - timelinePosition(a * HOUR_MS)) * axisWidthPx;
    const [, aRight] = tickBounds(a, axisWidthPx, widthOf(a));
    const [bLeft] = tickBounds(b, axisWidthPx, widthOf(b));
    return centerGap < TIMELINE_MIN_TICK_GAP_PX || bLeft - aRight < TIMELINE_MIN_LABEL_GAP_PX;
  };
  for (const drop of DROPPABLE_TIMELINE_TICKS) {
    const idx = ticks.indexOf(drop);
    if (idx <= 0 || idx >= ticks.length - 1) continue;
    if (collides(ticks[idx - 1], ticks[idx]) || collides(ticks[idx], ticks[idx + 1])) {
      ticks.splice(idx, 1);
    }
  }
  return ticks;
}

/** Compact duration for narrow (<300px) cards and table cells: "45m", "1.5h", "2d 3h", "5d", or "Resets soon". */
export function compactResetText(resetsAt: string | undefined, now: number): string {
  const at = resetsAt ? Date.parse(resetsAt) : NaN;
  if (!Number.isFinite(at)) return "";
  return remainingText(at - now, true);
}

function problemText(a: UsageAccount): string {
  switch (a.problem) {
    case "rejected":
      return tr("usage.problem_rejected");
    case "unreachable":
      return tr("usage.problem_unreachable");
    case "failed":
      return tr("usage.problem_failed");
    case "error":
      return tr("usage.problem_error");
    default:
      return "";
  }
}

/** Why a balance could not be read, or why the amount shown is the last one the manager had. */
function balanceProblemText(a: UsageAccount): string {
  if (!isBalanceAccount(a)) return "";
  switch (a.problem) {
    case "rejected":
      return a.balance ? tr("usage.balance_rejected_kept") : tr("usage.balance_rejected");
    case "unreachable":
      return a.balance ? tr("usage.balance_unreachable_kept") : tr("usage.balance_unreachable");
    case "failed":
      return a.balance ? tr("usage.balance_failed_kept") : tr("usage.balance_failed");
    default:
      return "";
  }
}

function isBuiltinUnconnected(p: UnconnectedProvider): boolean {
  return !p.base_url && (
    (p.agent === "claude" && p.id === "claude")
    || p.agent === "agy"
    || p.agent === "antigravity"
    || (p.agent === "codex" && p.id === "codex")
  );
}

function connectHint(p: UnconnectedProvider): string {
  if (p.agent === "claude" && p.id === "claude" && !p.base_url) return tr("usage.connect_hint_claude");
  if (!p.base_url && (p.agent === "agy" || p.agent === "antigravity" || (p.agent === "codex" && p.id === "codex"))) return tr("usage.connect_hint_pending", { name: p.title });
  return tr("usage.connect_hint_other");
}

interface UnconnectedGroup {
  hint: string;
  providers: UnconnectedProvider[];
}

/** Group unconnected providers sharing the exact same hint text so generic relay notices render once instead of
 *  repeating verbatim per provider, placing built-in pending providers before generic relay entries. */
function groupUnconnectedProviders(providers: readonly UnconnectedProvider[]): UnconnectedGroup[] {
  const ordered = [
    ...providers.filter(isBuiltinUnconnected),
    ...providers.filter((p) => !isBuiltinUnconnected(p)),
  ];
  const groups: UnconnectedGroup[] = [];
  const byHint = new Map<string, UnconnectedGroup>();
  for (const p of ordered) {
    const hint = connectHint(p);
    let bucket = byHint.get(hint);
    if (!bucket) {
      bucket = { hint, providers: [] };
      byHint.set(hint, bucket);
      groups.push(bucket);
    }
    bucket.providers.push(p);
  }
  return groups;
}

function connectPrompt(p: UnconnectedProvider): string {
  if (p.agent === "claude" && p.id === "claude" && !p.base_url) return tr("usage.connect_prompt_claude", { id: p.id });
  if (!p.base_url && (p.agent === "agy" || p.agent === "antigravity")) return tr("usage.connect_prompt_agy", { id: p.id });
  return tr("usage.connect_prompt_other", { name: p.title, id: p.id });
}

/** The body's blocks as the column choice needs them: each provider card's height (unsplittable) and the full-width
 *  blocks' total with the 12px gap each keeps. `natural`: the single-column height, the fallback without any card. */
function measureBody(bodyEl: HTMLElement | null, scrollEl: HTMLElement | null): { cards: number[]; spans: number; natural: number } {
  const cards: number[] = [];
  let spans = 0;
  if (bodyEl) {
    for (const child of Array.from(bodyEl.children) as HTMLElement[]) {
      const h = child.offsetHeight;
      if (h <= 0) continue;
      if (child.classList.contains("usage-popover-card")) cards.push(h);
      else spans += h + POPOVER_COL_GAP;
    }
  }
  const natural = cards.length || spans ? POPOVER_PAD_Y + spans + packedColumnHeight(cards, 1) : (scrollEl?.scrollHeight ?? 0);
  return { cards, spans, natural };
}

function sameLayout(a: UsagePopoverLayout, b: UsagePopoverLayout): boolean {
  return a.cols === b.cols && a.colWidth === b.colWidth && a.width === b.width && a.left === b.left && a.bottom === b.bottom && a.availH === b.availH && a.availW === b.availW;
}

function readViewport(): { width: number; height: number } {
  if (typeof window === "undefined") return { width: 1280, height: 800 };
  const vv = window.visualViewport;
  return {
    width: vv ? Math.min(window.innerWidth, vv.width) : window.innerWidth,
    height: vv ? Math.min(window.innerHeight, vv.height) : window.innerHeight,
  };
}

type RefreshStatus = "loading" | "success" | "error";

// The accounts with details: their IDs, or with `samples` also what was read of them (new numbers may come with a new
// plan, or be another seat's under the same ID).
const detailsKey = (accounts: readonly UsageAccount[], samples = false) =>
  accounts
    .filter((a) => a.has_account_details)
    .map((a) => (samples ? JSON.stringify([a.id, a.sampled_at, a.windows.map((w) => [w.used_percent, w.resets_at])]) : a.id))
    .sort()
    .join("\n");

function hasAGYQuotaTarget(accounts: readonly UsageAccount[], unconnected: readonly UnconnectedProvider[]): boolean {
  return accounts.some((a) => canonicalUsageProvider(a.provider) === "antigravity")
    || unconnected.some((p) => canonicalUsageProvider(p.agent ?? "") === "antigravity" || canonicalUsageProvider(p.id) === "antigravity");
}

/** The dialog's account details and Refresh now (docs/server/usage-windows.md "Account details", "Refresh now").
 *  While it is open and an account has details, it asks the details route and names those accounts by the email and
 *  plan there; they stay in this dialog, for the credential they were read with, and never reach the shared store.
 *  `detailsUnavailable`: they were asked for and could not be read (the usual names are shown). */
function useUsageDialogDetails(
  given: UsageAccount[],
  open: boolean,
  options: { refreshWindows: boolean; checkAGY: boolean },
) {
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, credentialOwner);
  // `ids`: the accounts the rows were read for. Once they change, an ID may now be another seat's (two seats that
  // share a reset second are numbered), so the usual names show until the new rows come.
  const [reply, setReply] = useState<{ owner: string; ids: string; rows: UsageAccount[] | null }>();
  const [refresh, setRefresh] = useState<{ owner: string; status: RefreshStatus }>();
  const key = detailsKey(given);
  const samples = detailsKey(given, true);
  const asking = useRef<AbortController | null>(null);
  // The samples a refresh just answered with their details: the store's accounts that follow need no second request
  // (once; closing the dialog forgets it).
  const fresh = useRef<string | null>(null);
  // The press in flight, for the credential it was made with: signing in elsewhere does not wait for it.
  const pending = useRef<{ owner: string; request: Promise<void> } | null>(null);
  // Client-side 30s cooldown for native AGY quota checks so repeated global refreshes don't re-probe AGY.
  const agyCooldownUntil = useRef<{ owner: string; until: number } | null>(null);
  useEffect(() => () => void (pending.current = null), []);
  useEffect(() => {
    if (!open) fresh.current = null;
    if (!open || !key) return;
    if (fresh.current === `${owner}\n${samples}`) {
      fresh.current = null;
      return;
    }
    const request = new AbortController();
    asking.current = request;
    api<{ accounts?: UsageAccount[] }>("/usage/windows/details", { signal: request.signal, cache: "no-store" })
      .then((r) => {
        if (!request.signal.aborted) setReply({ owner, ids: key, rows: r.accounts ?? [] });
      })
      .catch(() => {
        if (!request.signal.aborted) setReply({ owner, ids: key, rows: null });
      });
    return () => request.abort();
  }, [open, key, samples, owner]);

  const refreshNow = () => {
    if (pending.current?.owner === owner) return pending.current.request;
    const mine = owner;
    const runWindows = options.refreshWindows;
    const agyCooling = agyCooldownUntil.current?.owner === mine && Date.now() < agyCooldownUntil.current.until;
    const runAGY = options.checkAGY && !agyCooling;
    const isAbort = (err: unknown) => err instanceof DOMException && err.name === "AbortError";

    let request!: Promise<void>;
    const run = async () => {
      if (!runWindows) {
        if (runAGY) {
          await checkAGYQuota();
          if (pending.current?.request !== request) return;
          agyCooldownUntil.current = { owner: mine, until: Date.now() + AGY_QUOTA_COOLDOWN_MS };
        }
        await readUsageWindows(mine);
        if (pending.current?.request !== request) return;
        setRefresh({ owner: mine, status: "success" });
        return;
      }

      const windowsPromise = refreshUsageWindows((r) => {
        if (pending.current?.request !== request) return;
        asking.current?.abort(); // an older details answer must not land over these
        const accounts = r.accounts ?? [];
        fresh.current = `${mine}\n${detailsKey(accounts, true)}`;
        setReply({ owner: mine, ids: detailsKey(accounts), rows: r.details ?? null });
      });

      if (!runAGY) {
        await windowsPromise;
        if (pending.current?.request !== request) return;
        setRefresh({ owner: mine, status: "success" });
        return;
      }

      const [windowsOutcome, agyOutcome] = await Promise.allSettled([
        windowsPromise,
        checkAGYQuota(),
      ]);
      if (pending.current?.request !== request) return;

      if (
        (windowsOutcome.status === "rejected" && isAbort(windowsOutcome.reason))
        || (agyOutcome.status === "rejected" && isAbort(agyOutcome.reason))
      ) {
        setRefresh(undefined);
        return;
      }

      if (agyOutcome.status === "fulfilled") {
        agyCooldownUntil.current = { owner: mine, until: Date.now() + AGY_QUOTA_COOLDOWN_MS };
        try {
          await readUsageWindows(mine);
          if (pending.current?.request !== request) return;
        } catch (err) {
          if (pending.current?.request !== request) return;
          if (isAbort(err)) {
            setRefresh(undefined);
            return;
          }
          // Non-AGY windows already refreshed; degrade gracefully if the post-AGY readback fails.
          if (windowsOutcome.status !== "fulfilled") throw err;
        }
        setRefresh({ owner: mine, status: "success" });
        return;
      }

      // AGY check failed; keep the global refresh successful if general windows refreshed.
      if (windowsOutcome.status === "fulfilled") {
        setRefresh({ owner: mine, status: "success" });
        return;
      }
      throw windowsOutcome.reason;
    };

    request = run()
      .catch((e: unknown) => {
        if (pending.current?.request !== request) return;
        // Superseded (the user signed in elsewhere, the strip went away): nothing to report.
        setRefresh(isAbort(e) ? undefined : { owner: mine, status: "error" });
      })
      .finally(() => {
        if (pending.current?.request === request) pending.current = null;
      });
    pending.current = { owner: mine, request };
    setRefresh({ owner: mine, status: "loading" });
    return request;
  };

  const rows = reply?.owner === owner && reply.ids === key ? reply.rows : undefined;
  // An account with details is drawn whole from the details answer, so its email and plan never sit on numbers of
  // another read; until the answer for the current reading comes, the last one stands.
  const accounts = useMemo(() => {
    if (!rows) return given;
    const byId = new Map(rows.map((r) => [r.id, r]));
    return given.map((a) => (a.has_account_details && byId.get(a.id)) || a);
  }, [given, rows]);
  return {
    accounts,
    detailsUnavailable: Boolean(key) && rows === null,
    refreshStatus: refresh?.owner === owner ? refresh.status : undefined,
    refreshNow,
  };
}

function refreshText(status: RefreshStatus | undefined): string {
  if (status === "loading") return tr("usage.refresh_loading");
  if (status === "success") return tr("usage.refresh_success");
  if (status === "error") return tr("usage.refresh_error");
  return "";
}

/** Every live account, grouped by provider with Cards/Table view toggle, collapsible unified reset timeline,
 *  and active providers without usage data yet. */
export function UsagePopover({
  open = true,
  accounts: given,
  unconnected = [],
  anchor,
  fitAnchor = false,
  now: fixed,
  defaultViewMode,
  defaultPercentScale,
  defaultTimelineOpen,
  defaultUnconnectedOpen,
  refreshable = usageCanRefresh(),
  onClose,
}: {
  open?: boolean;
  accounts: UsageAccount[];
  unconnected?: readonly UnconnectedProvider[];
  anchor?: HTMLElement | null;
  /** Pin Cards view to the anchor width directly above the sidebar strip (0px overflow into chat, #20073). */
  fitAnchor?: boolean;
  now?: number;
  /** Optional initial view mode override (for isolated previews / tests); when omitted, reads browser-local preference (default "cards"). */
  defaultViewMode?: UsageViewMode;
  /** Optional initial percent scale override (for isolated previews / tests); when omitted, reads browser-local preference (default "remaining"). */
  defaultPercentScale?: UsagePercentScale;
  /** Optional initial timeline fold override (for isolated previews / tests); when omitted, reads browser-local preference (default collapsed). */
  defaultTimelineOpen?: boolean;
  /** Optional initial unconnected-section fold override when connected accounts exist (default collapsed). */
  defaultUnconnectedOpen?: boolean;
  /** Whether the hub answers Refresh now (its usage answer said `can_refresh`); a prop for isolated previews / tests. */
  refreshable?: boolean;
  onClose?: () => void;
}) {
  const [phase, setPhase] = useState<"open" | "closing" | "closed">(open ? "open" : "closed");
  const [prevOpen, setPrevOpen] = useState(open);
  const [tick, setTick] = useState(() => Date.now());
  if (open !== prevOpen) {
    setPrevOpen(open);
    if (open) {
      setPhase("open");
      // Reopened: draw the countdowns from now, not from when it last closed.
      setTick(Date.now());
    } else if (phase === "open") setPhase("closing");
  }
  const hasAGY = hasAGYQuotaTarget(given, unconnected);
  const { accounts, detailsUnavailable, refreshStatus, refreshNow } = useUsageDialogDetails(given, open, {
    refreshWindows: given.length > 0 && refreshable,
    checkAGY: hasAGY,
  });
  useUsageAlertAt(); // the bars' tones follow the alert level (lib/sidebar-usage.ts)
  const dialogRef = useRef<HTMLDivElement>(null);
  const narrow = useMedia(NARROW_QUERY);
  const publicPlacements = usePublicUIPlacements();
  const usagePlacement = useMemo(
    () => projectUsagePopover(publicPlacements, narrow ? "compact" : "regular"),
    [publicPlacements, narrow],
  );
  const close = useCallback(() => onClose?.(), [onClose]);
  // On a narrow screen Back closes the popover before the drawer under it (lib/back-close.ts).
  useCloseOnBack(open, close, narrow);
  // A press outside closes it, whichever host opened it (the sidebar's strip, Settings › General). A press on the
  // trigger is the host's own: the strip's toggles it, Settings' opens it. Escape is the host's too (useEscapeClose),
  // so it works while this chunk still loads and closes only the topmost overlay.
  useEffect(() => {
    if (!open) return;
    const down = (e: PointerEvent) => {
      const target = e.target;
      if (target instanceof Node && anchor?.contains(target)) return;
      if (target instanceof Element && target.closest("[data-usage-popover]")) return;
      close();
    };
    addEventListener("pointerdown", down, true);
    return () => removeEventListener("pointerdown", down, true);
  }, [open, anchor, close]);
  // Opened: the keyboard focus moves into the popover. Closed (Escape, Back, its trigger): it goes back to the trigger,
  // unless the close moved it elsewhere on purpose (a click on another control).
  useLayoutEffect(() => {
    const el = dialogRef.current;
    if (!el) return;
    if (open) {
      if (!el.contains(document.activeElement)) el.focus({ preventScroll: true });
    } else {
      returnFocus(el, anchor ?? null);
    }
  }, [open, anchor]);

  useEffect(() => {
    if (phase !== "closing") return;
    const ms = reducedMotion() ? REDUCED_CLOSE_MS : CLOSE_MS;
    const timer = setTimeout(() => setPhase("closed"), ms);
    return () => clearTimeout(timer);
  }, [phase]);

  const persistedViewMode = useUsageViewMode();
  const [localViewMode, setLocalViewMode] = useState<UsageViewMode | undefined>(defaultViewMode);
  const viewMode: UsageViewMode = defaultViewMode !== undefined ? (localViewMode ?? defaultViewMode) : persistedViewMode;
  const pickViewMode = useCallback(
    (next: UsageViewMode) => {
      if (defaultViewMode !== undefined) setLocalViewMode(next);
      else setUsageViewMode(next);
    },
    [defaultViewMode],
  );

  const persistedScale = useUsagePercentScale();
  const [localScale, setLocalScale] = useState<UsagePercentScale | undefined>(defaultPercentScale);
  const percentScale: UsagePercentScale = defaultPercentScale !== undefined ? (localScale ?? defaultPercentScale) : persistedScale;
  const pickPercentScale = useCallback(
    (next: UsagePercentScale) => {
      if (defaultPercentScale !== undefined) setLocalScale(next);
      else setUsagePercentScale(next);
    },
    [defaultPercentScale],
  );

  const persistedTimelineOpen = useUsageTimelineOpen();
  const [localTimelineOpen, setLocalTimelineOpen] = useState<boolean | undefined>(defaultTimelineOpen);
  const timelineOpen = defaultTimelineOpen !== undefined ? (localTimelineOpen ?? defaultTimelineOpen) : persistedTimelineOpen;
  const toggleTimeline = useCallback(() => {
    const next = !timelineOpen;
    if (defaultTimelineOpen !== undefined) setLocalTimelineOpen(next);
    else setUsageTimelineOpen(next);
  }, [defaultTimelineOpen, timelineOpen]);

  const [unconnectedOpen, setUnconnectedOpen] = useState<boolean>(defaultUnconnectedOpen ?? false);
  const toggleUnconnected = useCallback(() => setUnconnectedOpen((v) => !v), []);

  const [tableSort, setTableSort] = useState<UsageTableSort | null>(null);

  const hub = here();
  const manager = useShownManager();
  const aliasStore = useMemo(() => createUsageAliasStore(hub, manager), [hub, manager]);
  const aliases = aliasStore.useValue();
  const [aliasEdit, editAlias] = useAliasEdit(aliasStore);
  const groups = useMemo(() => groupByProvider(accounts, aliases), [accounts, aliases]);
  const hasAnyWindows = groups.some((g) => g.accounts.some((a) => a.windows.length > 0));
  const hasAnyScaleData = hasAnyWindows || groups.some((g) => g.historicalReadings.length > 0);
  const sortSubtitle = percentScale === "used" ? tr("usage.card_sort_subtitle_used") : tr("usage.card_sort_subtitle");
  const pinnedIds = usePinnedUsageAccounts();
  const pinnedSet = new Set(pinnedIds);
  const { items: selectedPins, custom: hasLivePins } = selectSidebarUsageItems(accounts, pinnedIds);
  const livePinnedCount = hasLivePins ? selectedPins.length : 0;
  useEffect(() => {
    if (fixed !== undefined || phase !== "open") return;
    const t = setInterval(() => setTick(Date.now()), 1000);
    return () => clearInterval(t);
  }, [fixed, phase]);
  const now = fixed ?? tick;

  const overlaps = useMemo(() => detectLocalExternalOverlaps(accounts, now, aliases), [accounts, now, aliases]);
  const tableModel = useMemo(
    () => (viewMode === "table" && accounts.length > 0 ? buildUsageTable(groups, tableSort, percentScale) : null),
    [viewMode, accounts.length, groups, tableSort, percentScale],
  );
  const tableColCount = tableModel ? tableModel.columns.length + (tableModel.hasOther ? 1 : 0) : 2;
  const timelineRows = useMemo(() => unifiedTimeline(groups, now), [groups, now]);

  const effectiveViewMode: UsageViewMode = accounts.length > 0 ? viewMode : "cards";
  const scrollRef = useRef<HTMLDivElement>(null);
  const bodyRef = useRef<HTMLDivElement>(null);
  const prevColsRef = useRef<number | null>(null);
  const [ready, setReady] = useState(false);
  const [reflow, setReflow] = useState<"none" | "a" | "b">("none");
  const [scrollState, setScrollState] = useState({ scrollable: false, fadeTop: false, fadeBottom: false });
  const topInset = useMacTitlebarInset();
  const [layout, setLayout] = useState<UsagePopoverLayout>(() => {
    const vp = readViewport();
    const rect = anchor?.getBoundingClientRect();
    return computeUsagePopoverLayout({
      naturalHeight: 0,
      viewportWidth: vp.width,
      viewportHeight: vp.height,
      anchorRect: rect,
      fitAnchor,
      prevCols: null,
      providerCount: groups.length || 1,
      viewMode: effectiveViewMode,
      tableColCount,
      topInset,
    });
  });

  const updateScrollEdges = useCallback((availH: number) => {
    const el = scrollRef.current;
    if (!el) return;
    const scrollable = el.scrollHeight > availH + 1;
    const fadeTop = scrollable && el.scrollTop > 1;
    const fadeBottom = scrollable && el.scrollTop + el.clientHeight < el.scrollHeight - 1;
    setScrollState((s) => (s.scrollable === scrollable && s.fadeTop === fadeTop && s.fadeBottom === fadeBottom ? s : { scrollable, fadeTop, fadeBottom }));
  }, []);

  const recompute = useCallback(() => {
    const vp = readViewport();
    const rect = anchor?.getBoundingClientRect();
    const measured = measureBody(bodyRef.current, scrollRef.current);
    const next = computeUsagePopoverLayout({
      naturalHeight: measured.natural,
      ...(measured.cards.length ? { cardHeights: measured.cards, spanHeight: measured.spans } : {}),
      viewportWidth: vp.width,
      viewportHeight: vp.height,
      anchorRect: rect,
      fitAnchor,
      prevCols: effectiveViewMode === "table" ? null : prevColsRef.current,
      providerCount: groups.length || 1,
      viewMode: effectiveViewMode,
      tableColCount,
      topInset,
    });
    if (prevColsRef.current !== null && next.cols !== prevColsRef.current) {
      setReflow((r) => (r === "a" ? "b" : "a"));
    }
    prevColsRef.current = next.cols;
    setLayout((cur) => (sameLayout(cur, next) ? cur : next));
    updateScrollEdges(next.availH);
  }, [anchor, fitAnchor, groups.length, effectiveViewMode, tableColCount, topInset, updateScrollEdges]);

  useLayoutEffect(() => {
    if (phase !== "open") {
      prevColsRef.current = null;
      setReady(false);
      return;
    }
    recompute();
    const frame = typeof requestAnimationFrame === "function" ? requestAnimationFrame(() => setReady(true)) : 0;
    const onResize = () => recompute();
    window.addEventListener("resize", onResize);
    const vv = window.visualViewport;
    vv?.addEventListener("resize", onResize);
    let ro: ResizeObserver | undefined;
    if (typeof ResizeObserver !== "undefined" && (bodyRef.current || anchor)) {
      ro = new ResizeObserver(() => recompute());
      if (bodyRef.current) ro.observe(bodyRef.current);
      if (anchor) ro.observe(anchor);
    }
    return () => {
      if (frame && typeof cancelAnimationFrame === "function") cancelAnimationFrame(frame);
      window.removeEventListener("resize", onResize);
      vv?.removeEventListener("resize", onResize);
      ro?.disconnect();
    };
  }, [phase, recompute, accounts.length, unconnected.length, pinnedIds.length, effectiveViewMode, timelineOpen, unconnectedOpen, usagePlacement]);

  useLayoutEffect(() => {
    if (phase === "open") updateScrollEdges(layout.availH);
  }, [phase, layout, updateScrollEdges]);

  if (phase === "closed") return null;

  const askAssistant = (p: UnconnectedProvider) => {
    sendDraft("persona-new", { type: "replace", text: connectPrompt(p) });
    onClose?.();
    const onStarter = typeof location !== "undefined" && (location.pathname === "/persona/new" || (location.pathname === "/persona" && !getState().assistant?.main));
    if (!onStarter) navigate("/persona/new");
  };
  const flushCards = Boolean(fitAnchor && effectiveViewMode !== "table");
  const bodyStyle = {
    "--usage-cols": String(layout.cols),
    "--usage-col-w": `${layout.colWidth}px`,
  } as CSSProperties;

  const dialog = (
    <div
      ref={dialogRef}
      role="dialog"
      aria-label={tr("usage.title")}
      tabIndex={-1}
      aria-hidden={phase === "closing" || undefined}
      inert={phase === "closing" || undefined}
      data-usage-popover={phase}
      data-state={phase}
      data-ready={ready ? "true" : undefined}
      data-cols={layout.cols}
      data-view={viewMode}
      data-scale={percentScale}
      data-fit-anchor={flushCards ? "true" : undefined}
      className="usage-popover fixed z-50 rounded-card bg-surface shadow-overlay outline-none"
      style={{ left: `${layout.left}px`, bottom: `${layout.bottom}px`, width: `${layout.width}px` }}
      onAnimationEnd={(e) => {
        if (e.target === e.currentTarget && phase === "closing") setPhase("closed");
      }}
    >
      <div
        ref={scrollRef}
        data-usage-scroll
        data-scrollable={scrollState.scrollable ? "true" : "false"}
        data-fade-top={scrollState.fadeTop ? "true" : "false"}
        data-fade-bottom={scrollState.fadeBottom ? "true" : "false"}
        className={cx("usage-popover-scroll", flushCards ? "p-2" : "p-3")}
        style={{ maxHeight: `${layout.availH}px` }}
        onScroll={() => updateScrollEdges(layout.availH)}
      >
        <div
          className="usage-popover-content"
          data-reflow={reflow !== "none" ? reflow : undefined}
          onAnimationEnd={(e) => {
            if (e.target === e.currentTarget && reflow !== "none") setReflow("none");
          }}
        >
          <div ref={bodyRef} className="usage-popover-body" data-cols={layout.cols} style={bodyStyle}>
            {accounts.length > 0 ? (
              <header data-usage-header className="usage-popover-span usage-popover-header flex flex-col gap-1.5 border-b border-line pb-2">
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0 flex-1">
                    <h2 className="truncate text-meta font-semibold text-ink">{tr("usage.title")}</h2>
                    {!flushCards && hasAnyWindows && (
                      <p data-usage-sort-subtitle className="mt-0.5 truncate text-submeta text-ink-3" title={sortSubtitle}>
                        {sortSubtitle}
                      </p>
                    )}
                    <p role="status" aria-live="polite" data-usage-refresh-status={refreshStatus} className={cx("text-submeta empty:hidden", refreshStatus === "error" ? "text-orange" : "text-ink-3")}>
                      {refreshText(refreshStatus)}
                    </p>
                    {detailsUnavailable && (
                      <p data-usage-details-unavailable className="text-submeta text-ink-3">
                        {tr("usage.details_unavailable")}
                      </p>
                    )}
                  </div>
                  <div className="flex shrink-0 items-center gap-1">
                    {usagePlacement.headerActionOrder.map((id) => {
                      if (id === USAGE_REFRESH) {
                        return refreshable || hasAGY ? (
                          <span key={id} data-usage-refresh data-ui-placement={id} className="shrink-0">
                            <IconButton icon="retry" size={24} iconSize={13} label={tr("usage.refresh_now")} active={refreshStatus === "loading"} onClick={refreshNow} />
                          </span>
                        ) : null;
                      }
                      if (id === USAGE_SCALE_TOGGLE) {
                        return !flushCards && hasAnyScaleData ? (
                          <UsageScaleToggle key={id} placementId={id} scale={percentScale} onPick={pickPercentScale} />
                        ) : null;
                      }
                      if (id === USAGE_VIEW_TOGGLE) {
                        return <UsageViewToggle key={id} placementId={id} viewMode={viewMode} onPick={pickViewMode} />;
                      }
                      return null;
                    })}
                    {fitAnchor && onClose && (
                      <IconButton icon="x" size={24} iconSize={13} label={tr("ui-atoms.close")} onClick={close} />
                    )}
                  </div>
                </div>
                {flushCards && (hasAnyWindows || (usagePlacement.showScaleToggle && hasAnyScaleData)) && (
                  <div className="flex items-center justify-between gap-2">
                    {hasAnyWindows ? (
                      <p data-usage-sort-subtitle className="min-w-0 flex-1 truncate text-submeta text-ink-3" title={sortSubtitle}>
                        {sortSubtitle}
                      </p>
                    ) : (
                      <span className="flex-1" />
                    )}
                    {usagePlacement.showScaleToggle && hasAnyScaleData && (
                      <UsageScaleToggle placementId={USAGE_SCALE_TOGGLE} scale={percentScale} onPick={pickPercentScale} />
                    )}
                  </div>
                )}
              </header>
            ) : unconnected.length > 0 ? (
              <header data-usage-header className="usage-popover-span usage-popover-header flex flex-col gap-1 border-b border-line pb-2">
                <div className="flex items-center justify-between gap-2">
                  <div className="flex min-w-0 items-baseline gap-2">
                    <h2 className="truncate text-meta font-semibold text-ink">{tr("usage.title")}</h2>
                    <span className="shrink-0 whitespace-nowrap text-submeta text-ink-3">{tr("usage.unconnected_title")}</span>
                  </div>
                  <div className="flex shrink-0 items-center gap-1">
                    {usagePlacement.showRefresh && hasAGY && (
                      <span data-usage-refresh data-ui-placement={USAGE_REFRESH} className="shrink-0">
                        <IconButton icon="retry" size={24} iconSize={13} label={tr("usage.refresh_now")} active={refreshStatus === "loading"} onClick={refreshNow} />
                      </span>
                    )}
                    {fitAnchor && onClose && (
                      <IconButton icon="x" size={24} iconSize={13} label={tr("ui-atoms.close")} onClick={close} />
                    )}
                  </div>
                </div>
                <p role="status" aria-live="polite" data-usage-refresh-status={refreshStatus} className={cx("text-submeta empty:hidden", refreshStatus === "error" ? "text-orange" : "text-ink-3")}>
                  {refreshText(refreshStatus)}
                </p>
              </header>
            ) : null}
            {usagePlacement.showPinnedBar && pinnedIds.length > 0 && (accounts.length > 0 || unconnected.length > 0) && (
              <div data-usage-pinned-bar data-ui-placement={USAGE_PINNED_BAR} className="usage-popover-span usage-popover-pinned flex items-center justify-between gap-2 border-b border-line pb-2 text-submeta">
                <span className="min-w-0 truncate text-ink-3">
                  {livePinnedCount > 0 ? tr("usage.pinned_summary", { count: livePinnedCount }) : tr("usage.pinned_fallback")}
                </span>
                <button
                  type="button"
                  data-usage-reset-pins
                  onClick={() => resetPinnedUsageAccounts()}
                  className="shrink-0 font-medium whitespace-nowrap text-accent-ink hover:underline"
                >
                  {tr("usage.reset_pinned")}
                </button>
              </div>
            )}
            {viewMode === "table" && tableModel ? (
              <>
                {tableModel.rows.length > 0 && (
                  <UsageTable onEditAlias={editAlias} model={tableModel} sort={tableSort} onSort={setTableSort} pinnedSet={pinnedSet} overlaps={overlaps} scale={percentScale} now={now} />
                )}
                {groups.flatMap((g) => g.historicalReadings.map((a) => <HistoricalReading key={a.id} a={a} scale={percentScale} now={now} />))}
              </>
            ) : (
              groups.map((g) => (
                <ProviderCard key={g.provider} g={g} now={now} pinnedSet={pinnedSet} overlaps={overlaps} onEditAlias={editAlias} scale={percentScale} compact={flushCards} />
              ))
            )}
            {((usagePlacement.showResetTimeline && timelineRows.length > 0) || (usagePlacement.showUnconnected && unconnected.length > 0)) && (
              <div className={cx("usage-popover-span flex flex-col gap-0.5", accounts.length > 0 && "usage-popover-footer")}>
                {usagePlacement.showResetTimeline && (
                  <UnifiedTimelineSection groups={groups} rows={timelineRows} open={timelineOpen} onToggle={toggleTimeline} now={now} compact={flushCards} />
                )}
                {usagePlacement.showUnconnected && (
                  <UnconnectedSection providers={unconnected} collapsible={accounts.length > 0} open={unconnectedOpen} onToggle={toggleUnconnected} onConnect={askAssistant} />
                )}
              </div>
            )}
            {accounts.length > 0 && (
              <div className="usage-popover-span flex justify-end">
                {/* the same cards on the Resources page's quota section, beside the tokens and the computers (#21789) */}
                <button
                  type="button"
                  data-usage-view-in-resources
                  className="text-submeta font-medium text-accent-ink hover:underline"
                  onClick={() => {
                    onClose?.();
                    navigate({ name: "machines" }, false, { resourcesSection: "quotas" });
                  }}
                >
                  {tr("usage.view_in_resources")} ›
                </button>
              </div>
            )}
          </div>
        </div>
      </div>
    </div>
  );

  const tree = <AliasEditContext.Provider value={aliasEdit}>{dialog}</AliasEditContext.Provider>;
  return anchor && typeof document !== "undefined" ? createPortal(tree, document.body) : tree;
}

const EMPTY_PANEL_UNCONNECTED: readonly UnconnectedProvider[] = [];

function UsageScaleToggle({ scale, onPick, placementId }: { scale: UsagePercentScale; onPick: (scale: UsagePercentScale) => void; placementId?: string }) {
  return (
    <div
      role="group"
      aria-label={tr("usage.scale_label")}
      data-usage-scale-toggle
      data-ui-placement={placementId}
      className="inline-flex shrink-0 items-center rounded-control border border-line bg-inset p-0.5 text-submeta"
    >
      {(["remaining", "used"] as const).map((mode) => {
        const active = scale === mode;
        return (
          <button
            key={mode}
            type="button"
            data-usage-scale={mode}
            aria-pressed={active}
            onClick={() => onPick(mode)}
            className={cx(
              "whitespace-nowrap rounded-chip px-2 py-0.5 transition-colors",
              active ? "bg-surface font-medium text-ink shadow-hairline" : "text-ink-3 hover:text-ink",
            )}
          >
            {mode === "remaining" ? tr("usage.scale_remaining") : tr("usage.scale_used")}
          </button>
        );
      })}
    </div>
  );
}

function UsageViewToggle({ viewMode, onPick, placementId }: { viewMode: UsageViewMode; onPick: (mode: UsageViewMode) => void; placementId?: string }) {
  return (
    <div
      role="group"
      aria-label={tr("usage.view_label")}
      data-usage-view-toggle
      data-ui-placement={placementId}
      className="inline-flex shrink-0 items-center rounded-control border border-line bg-inset p-0.5 text-submeta"
    >
      {(["cards", "table"] as const).map((mode) => {
        const active = viewMode === mode;
        return (
          <button
            key={mode}
            type="button"
            data-usage-view={mode}
            aria-pressed={active}
            onClick={() => onPick(mode)}
            className={cx(
              "whitespace-nowrap rounded-chip px-2 py-0.5 transition-colors",
              active ? "bg-surface font-medium text-ink shadow-hairline" : "text-ink-3 hover:text-ink",
            )}
          >
            {mode === "cards" ? tr("usage.view_cards") : tr("usage.view_table")}
          </button>
        );
      })}
    </div>
  );
}

function ProviderCard({
  g,
  now,
  pinnedSet,
  overlaps,
  onEditAlias,
  scale = "remaining",
  compact = false,
  className,
}: {
  g: ProviderGroup;
  now: number;
  pinnedSet: ReadonlySet<string>;
  overlaps: ReadonlyMap<string, string>;
  onEditAlias: (a: PopoverAccount) => void;
  scale?: UsagePercentScale;
  compact?: boolean;
  className?: string;
}) {
  const title = providerTitle(g.provider);
  const headerAge = g.sampledAt ? sampleAge(g.sampledAt, now) : "";
  const mergedSingle = shouldMergeSingleAccountHeader(g, title);
  const singleAcct = mergedSingle ? g.accounts[0] : undefined;
  const singlePlan = singleAcct ? planNote(singleAcct) : "";
  const singlePinned = singleAcct ? pinnedSet.has(singleAcct.id) : false;
  const singleShowPin = singleAcct ? (isPinnableUsageAccount(singleAcct) || singlePinned) : false;
  const singleHeaderAge = singleAcct?.stale
    ? tr("usage.stale_age", { age: sampleAge(singleAcct.sampled_at, now) })
    : headerAge;
  const cardAlign: CardWindowAlign = {
    hasReset: g.accounts.some((acct) =>
      acct.windows.some((w) => Boolean(resetLabel(w.resets_at, now) || isWindowPaused(w))),
    ),
    hasDetail: g.accounts.some((acct) =>
      acct.windows.some((w) => Boolean(
        resetLabel(w.resets_at, now)
          || isWindowPaused(w)
          || accountPace({ stale: Boolean(acct.stale) }, w, now)?.state === "over",
      )),
    ),
    hasPinnedWindow: g.accounts.some((acct) =>
      acct.windows.some((w) => pinnedSet.has(usageWindowPinId(acct.id, w))),
    ),
  };
  return (
    <section
      data-usage-provider={g.provider}
      aria-label={title}
      className={cx(
        "usage-popover-card @container flex flex-col rounded-control border border-line",
        compact ? "gap-1.5 bg-inset p-2" : "gap-2 bg-surface p-2.5",
        className,
      )}
    >
      <header className="relative flex items-center gap-1.5">
        <span className="flex min-w-0 flex-1 items-center gap-1.5">
          <AgentMark agent={g.provider} label={title} size={14} decorative className="text-ink" />
          <AliasName account={singleAcct} name={title}><h3 className="truncate text-meta font-semibold text-ink">{title}</h3></AliasName>
          {mergedSingle && singlePlan && (
            <span data-usage-plan className="max-w-36 shrink-0 truncate whitespace-nowrap rounded-chip bg-inset px-1.5 py-px text-submeta font-medium text-ink-2" title={singlePlan}>
              {singlePlan}
            </span>
          )}
          {(g.accounts.length > 1 || g.historicalReadings.length > 0) && (
            <span className="shrink-0 whitespace-nowrap text-submeta text-ink-3">{tr("usage.provider_accounts", { count: g.accounts.length })}</span>
          )}
        </span>
        {singleHeaderAge && (
          <span data-usage-card-age className="shrink-0 whitespace-nowrap text-submeta text-ink-3">
            {singleHeaderAge}
          </span>
        )}
        {singleAcct && (canAliasUsageAccount(singleAcct) || (mergedSingle && singleShowPin)) && (
          <span className="usage-acct-actions flex shrink-0 items-center gap-0.5" data-has-pinned={singlePinned ? "true" : "false"}>
            <AliasButton account={singleAcct} onEdit={onEditAlias} size={20} iconSize={11} className="usage-row-action" />
            {mergedSingle && singleShowPin && (
              <PinToggle
                pinned={singlePinned}
                pinAttr={singleAcct.id}
                label={singlePinned ? tr("usage.unpin_account", { name: singleAcct.name }) : tr("usage.pin_account", { name: singleAcct.name })}
                onClick={() => togglePinnedUsageAccount(singleAcct.id)}
                className="usage-row-action"
              />
            )}
          </span>
        )}
      </header>
      {g.accounts.map((a, i) => (
        <div key={a.id} className={cx("flex flex-col", i > 0 && "border-t border-line pt-2")}>
          <AccountSection
            a={a}
            now={now}
            pinnedSet={pinnedSet}
            headerAge={headerAge}
            onEditAlias={onEditAlias}
            mergedHeader={mergedSingle}
            overlapWith={overlaps.get(a.id)}
            scale={scale}
            align={cardAlign}
            usedAccounts={g.accounts.filter((x) => x.use).length}
          />
        </div>
      ))}
      {g.historicalReadings.map((a) => <HistoricalReading key={a.id} a={a} scale={scale} now={now} />)}
    </section>
  );
}

/** Right-hand side panel view for subscription usage limits (#19348): renders inside Persona's native `<SidePanel>`
 *  so desktop conversations stay unobstructed and "Set up with assistant" populates the composer right beside it. */
export function UsagePanel({
  onClose,
  accounts: controlledAccounts,
  unconnected: controlledUnconnected,
  now: fixed,
  defaultViewMode,
  defaultPercentScale,
  defaultTimelineOpen,
  defaultUnconnectedOpen,
  refreshable = usageCanRefresh(),
  inPage,
}: {
  onClose: () => void;
  /** On the Resources page (#21789): its section's own, no panel header (its actions on a row of their own) and no scroll of its own. */
  inPage?: boolean;
  accounts?: UsageAccount[];
  unconnected?: readonly UnconnectedProvider[];
  now?: number;
  defaultViewMode?: UsageViewMode;
  defaultPercentScale?: UsagePercentScale;
  defaultTimelineOpen?: boolean;
  defaultUnconnectedOpen?: boolean;
  refreshable?: boolean;
}) {
  const storeAccounts = useUsageWindows();
  const [loadedUnconnected, setLoadedUnconnected] = useState<readonly UnconnectedProvider[]>(EMPTY_PANEL_UNCONNECTED);
  const [tick, setTick] = useState(() => Date.now());
  useEffect(() => {
    if (fixed !== undefined) return;
    const t = setInterval(() => setTick(Date.now()), 1000);
    return () => clearInterval(t);
  }, [fixed]);
  const now = fixed ?? tick;
  const given = useMemo(
    () => (controlledAccounts ?? liveAccounts(storeAccounts, now)),
    [controlledAccounts, storeAccounts, now],
  );
  const unconnected = controlledUnconnected ?? loadedUnconnected;

  const hasAGY = hasAGYQuotaTarget(given, unconnected);
  const { accounts, detailsUnavailable, refreshStatus, refreshNow } = useUsageDialogDetails(given, true, {
    refreshWindows: given.length > 0 && refreshable,
    checkAGY: hasAGY,
  });
  useUsageAlertAt();
  const narrow = useMedia(NARROW_QUERY);
  const publicPlacements = usePublicUIPlacements();
  const usagePlacement = useMemo(
    () => projectUsagePopover(publicPlacements, narrow ? "compact" : "regular"),
    [publicPlacements, narrow],
  );

  const persistedViewMode = useUsageViewMode();
  const [localViewMode, setLocalViewMode] = useState<UsageViewMode | undefined>(defaultViewMode);
  const viewMode: UsageViewMode = defaultViewMode !== undefined ? (localViewMode ?? defaultViewMode) : persistedViewMode;
  const pickViewMode = useCallback(
    (next: UsageViewMode) => {
      if (defaultViewMode !== undefined) setLocalViewMode(next);
      else setUsageViewMode(next);
    },
    [defaultViewMode],
  );

  const persistedScale = useUsagePercentScale();
  const [localScale, setLocalScale] = useState<UsagePercentScale | undefined>(defaultPercentScale);
  const percentScale: UsagePercentScale = defaultPercentScale !== undefined ? (localScale ?? defaultPercentScale) : persistedScale;
  const pickPercentScale = useCallback(
    (next: UsagePercentScale) => {
      if (defaultPercentScale !== undefined) setLocalScale(next);
      else setUsagePercentScale(next);
    },
    [defaultPercentScale],
  );

  const persistedTimelineOpen = useUsageTimelineOpen();
  const [localTimelineOpen, setLocalTimelineOpen] = useState<boolean | undefined>(defaultTimelineOpen);
  const timelineOpen = defaultTimelineOpen !== undefined ? (localTimelineOpen ?? defaultTimelineOpen) : persistedTimelineOpen;
  const toggleTimeline = useCallback(() => {
    const next = !timelineOpen;
    if (defaultTimelineOpen !== undefined) setLocalTimelineOpen(next);
    else setUsageTimelineOpen(next);
  }, [defaultTimelineOpen, timelineOpen]);

  const [unconnectedOpen, setUnconnectedOpen] = useState<boolean>(defaultUnconnectedOpen ?? false);
  const toggleUnconnected = useCallback(() => setUnconnectedOpen((v) => !v), []);
  const [tableSort, setTableSort] = useState<UsageTableSort | null>(null);

  const hub = here();
  const manager = useShownManager();
  const aliasStore = useMemo(() => createUsageAliasStore(hub, manager), [hub, manager]);
  const aliases = aliasStore.useValue();
  const [aliasEdit, editAlias] = useAliasEdit(aliasStore);

  const groups = useMemo(() => groupByProvider(accounts, aliases), [accounts, aliases]);
  const hasAnyWindows = groups.some((g) => g.accounts.some((a) => a.windows.length > 0));
  const hasAnyScaleData = hasAnyWindows || groups.some((g) => g.historicalReadings.length > 0);
  const sortSubtitle = percentScale === "used" ? tr("usage.card_sort_subtitle_used") : tr("usage.card_sort_subtitle");
  const pinnedIds = usePinnedUsageAccounts();
  const pinnedSet = new Set(pinnedIds);
  const { items: selectedPins, custom: hasLivePins } = selectSidebarUsageItems(accounts, pinnedIds);
  const livePinnedCount = hasLivePins ? selectedPins.length : 0;
  const overlaps = useMemo(() => detectLocalExternalOverlaps(accounts, now, aliases), [accounts, now, aliases]);
  const tableModel = useMemo(
    () => (viewMode === "table" && accounts.length > 0 ? buildUsageTable(groups, tableSort, percentScale) : null),
    [viewMode, accounts.length, groups, tableSort, percentScale],
  );
  const timelineRows = useMemo(() => unifiedTimeline(groups, now), [groups, now]);

  const askAssistant = (p: UnconnectedProvider) => {
    sendDraft("persona-new", { type: "replace", text: connectPrompt(p) });
    if (mediaMatches(NARROW)) onClose();
    const onStarter = typeof location !== "undefined" && (location.pathname === "/persona/new" || (location.pathname === "/persona" && !getState().assistant?.main));
    if (!onStarter) navigate("/persona/new");
  };

  const effectiveViewMode: UsageViewMode = accounts.length > 0 ? viewMode : "cards";

  return (
    <AliasEditContext.Provider value={aliasEdit}>
    <div data-usage-panel data-view={effectiveViewMode} data-scale={percentScale} data-in-page={inPage || undefined} className={inPage ? undefined : "flex min-h-0 flex-1 flex-col bg-surface"}>
      {controlledUnconnected === undefined && (
        <UsageUnconnectedLoader accounts={controlledAccounts ?? storeAccounts} onChange={setLoadedUnconnected} />
      )}
      {(() => {
        const actions = (
          <div className="flex shrink-0 flex-wrap items-center justify-end gap-1.5">
            {usagePlacement.headerActionOrder.map((id) => {
              if (id === USAGE_REFRESH) {
                return (accounts.length > 0 && refreshable) || hasAGY ? (
                  <span key={id} data-usage-refresh data-ui-placement={id} className="shrink-0">
                    <IconButton icon="retry" size={24} iconSize={13} label={tr("usage.refresh_now")} active={refreshStatus === "loading"} onClick={refreshNow} />
                  </span>
                ) : null;
              }
              if (id === USAGE_SCALE_TOGGLE) {
                return hasAnyScaleData ? (
                  <UsageScaleToggle key={id} placementId={id} scale={percentScale} onPick={pickPercentScale} />
                ) : null;
              }
              if (id === USAGE_VIEW_TOGGLE) {
                return accounts.length > 0 ? (
                  <UsageViewToggle key={id} placementId={id} viewMode={viewMode} onPick={pickViewMode} />
                ) : null;
              }
              return null;
            })}
          </div>
        );
        if (inPage) return <div className="flex items-center justify-end gap-1.5 pb-2">{actions}</div>;
        return (
          <PanelHeader
            icon="activity"
            title={tr("usage.title")}
            subtitle={hasAnyWindows ? sortSubtitle : (!accounts.length && unconnected.length > 0 ? tr("usage.unconnected_title") : undefined)}
            actions={actions}
            onClose={onClose}
          />
        );
      })()}
      <div data-usage-panel-body className={inPage ? "@container" : "@container min-h-0 flex-1 overflow-y-auto p-3"}>
        <div className="flex flex-col gap-2.5">
          {(refreshStatus || detailsUnavailable) && (
            <div className="flex flex-col gap-0.5">
              <p role="status" aria-live="polite" data-usage-refresh-status={refreshStatus} className={cx("text-submeta empty:hidden", refreshStatus === "error" ? "text-orange" : "text-ink-3")}>
                {refreshText(refreshStatus)}
              </p>
              {detailsUnavailable && (
                <p data-usage-details-unavailable className="text-submeta text-ink-3">
                  {tr("usage.details_unavailable")}
                </p>
              )}
            </div>
          )}
          {usagePlacement.showPinnedBar && pinnedIds.length > 0 && (accounts.length > 0 || unconnected.length > 0) && (
            <div data-usage-pinned-bar data-ui-placement={USAGE_PINNED_BAR} className="flex items-center justify-between gap-2 border-b border-line pb-2 text-submeta">
              <span className="min-w-0 truncate text-ink-3">
                {livePinnedCount > 0 ? tr("usage.pinned_summary", { count: livePinnedCount }) : tr("usage.pinned_fallback")}
              </span>
              <button
                type="button"
                data-usage-reset-pins
                onClick={() => resetPinnedUsageAccounts()}
                className="shrink-0 font-medium whitespace-nowrap text-accent-ink hover:underline"
              >
                {tr("usage.reset_pinned")}
              </button>
            </div>
          )}
          {viewMode === "table" && tableModel ? (
            <>
              {tableModel.rows.length > 0 && (
                <UsageTable onEditAlias={editAlias} model={tableModel} sort={tableSort} onSort={setTableSort} pinnedSet={pinnedSet} overlaps={overlaps} scale={percentScale} now={now} />
              )}
              {groups.flatMap((g) => g.historicalReadings.map((a) => <HistoricalReading key={a.id} a={a} scale={percentScale} now={now} />))}
            </>
          ) : groups.length > 0 ? (
            <div className="grid grid-cols-1 gap-2.5 @[680px]:grid-cols-2">
              {groups.map((g) => (
                <ProviderCard key={g.provider} g={g} now={now} pinnedSet={pinnedSet} overlaps={overlaps} onEditAlias={editAlias} scale={percentScale} className="!mb-0" />
              ))}
            </div>
          ) : null}
          {((usagePlacement.showResetTimeline && timelineRows.length > 0) || (usagePlacement.showUnconnected && unconnected.length > 0)) && (
            <div className="flex flex-col gap-0.5">
              {usagePlacement.showResetTimeline && (
                <UnifiedTimelineSection groups={groups} rows={timelineRows} open={timelineOpen} onToggle={toggleTimeline} now={now} />
              )}
              {usagePlacement.showUnconnected && (
                <UnconnectedSection providers={unconnected} collapsible={accounts.length > 0} open={unconnectedOpen} onToggle={toggleUnconnected} onConnect={askAssistant} />
              )}
            </div>
          )}
        </div>
      </div>
    </div>
    </AliasEditContext.Provider>
  );
}

interface CardWindowAlign {
  hasReset: boolean;
  hasDetail: boolean;
  hasPinnedWindow: boolean;
}

function windowPinLabel(name: string, w: UsageWindow, pinned: boolean): string {
  const scope = w.model?.trim()
    || (w.title?.trim() && w.title.trim().toLowerCase() !== w.label.trim().toLowerCase() ? w.title.trim() : "")
    || w.group?.trim()
    || "";
  if (scope) {
    return pinned
      ? tr("usage.unpin_window_model", { name, window: w.label, model: scope })
      : tr("usage.pin_window_model", { name, window: w.label, model: scope });
  }
  return pinned ? tr("usage.unpin_window", { name, window: w.label }) : tr("usage.pin_window", { name, window: w.label });
}

/** Which account's alias is being edited where its name is shown (#23695), and how that ends. */
interface AliasEdit {
  editing: string | null;
  save: (a: PopoverAccount, alias: string) => void;
  done: () => void;
}
const AliasEditContext = createContext<AliasEdit | null>(null);

/** The pencil starts editing an account's alias in place; saving writes it (an empty one clears it). */
function useAliasEdit(aliasStore: { setAlias: (id: string, value: string) => void }): [AliasEdit, (a: PopoverAccount) => void] {
  const [editing, setEditing] = useState<string | null>(null);
  const edit = useMemo<AliasEdit>(() => ({
    editing,
    save: (a, alias) => {
      aliasStore.setAlias(a.id, alias);
      setEditing(null);
    },
    done: () => setEditing(null),
  }), [editing, aliasStore]);
  return [edit, (a) => setEditing(a.id)];
}

/** An account's name as drawn (`children`), or the alias's inline field while that account is being edited. */
function AliasName({ account, name, children }: { account?: PopoverAccount; name: string; children: ReactNode }) {
  const edit = useContext(AliasEditContext);
  if (!account || !edit || edit.editing !== account.id) return <>{children}</>;
  return (
    <InlineRename
      value={account.alias ?? ""}
      placeholder={account.name}
      label={tr("usage.edit_alias", { name })}
      validate={(text) => (Array.from(text.trim()).length > USAGE_ALIAS_MAX_LENGTH ? tr("usage.alias_too_long", { limit: USAGE_ALIAS_MAX_LENGTH }) : "")}
      onCommit={(alias) => edit.save(account, alias)}
      onCancel={edit.done}
      // room for the row's pencil and pin, drawn over its end while the row has focus (usage-popover.css)
      className="min-w-0 flex-1 pr-11"
    />
  );
}

function AliasButton({
  account,
  onEdit,
  size = 24,
  iconSize = 13,
  className,
}: {
  account: PopoverAccount;
  onEdit: (a: PopoverAccount) => void;
  size?: number;
  iconSize?: number;
  className?: string;
}) {
  if (!canAliasUsageAccount(account)) return null;
  const label = tr("usage.edit_alias", { name: account.alias ?? account.name });
  return (
    <span data-usage-alias={account.id} className={cx("shrink-0 transition-opacity", className)}>
      <IconButton icon="pencil" size={size} iconSize={iconSize} label={label} onClick={() => onEdit(account)} />
    </span>
  );
}

function PinToggle({
  pinned,
  label,
  onClick,
  pinAttr,
  windowAttr,
  pinOverlay,
  iconSize = 12,
  className,
}: {
  pinned: boolean;
  label: string;
  onClick: () => void;
  pinAttr?: string;
  windowAttr?: string;
  pinOverlay?: boolean;
  iconSize?: number;
  className?: string;
}) {
  return (
    <button
      type="button"
      data-usage-pin={pinAttr}
      data-usage-pin-window={windowAttr}
      data-pin-pinned={pinAttr || windowAttr ? (pinned ? "true" : "false") : undefined}
      data-pin-overlay={pinOverlay ? "true" : undefined}
      aria-pressed={pinned}
      aria-label={label}
      title={pinned ? tr("usage.unpin_title") : tr("usage.pin_title")}
      onClick={onClick}
      className={cx(
        "inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-control transition-[color,background-color,opacity]",
        pinned ? "bg-hover-2 text-accent-ink" : "text-ink-3 hover:bg-hover hover:text-ink",
        className,
      )}
    >
      <Icon name="pin" size={iconSize} />
    </button>
  );
}

/** A file sample is inspectable even when the hub has no current subscription reading. */
function HistoricalReading({ a, scale = "remaining", now }: { a: UsageAccount; scale?: UsagePercentScale; now: number }) {
  return (
    <DisclosureSection data-usage-historical-reading className="rounded-control bg-inset px-2.5 text-submeta text-ink-2" headerClassName="flex min-h-11 w-full min-w-0 items-center gap-2 py-3.5 font-medium"
      header={<span className="min-w-0 break-words">{[tr("usage.codex_local_reading"), sourceNames(a).join(" · "), sampleAge(a.sampled_at, now)].filter(Boolean).join(" · ")}</span>}>
      <p className="mt-1 leading-snug">{tr("usage.codex_local_explanation")}</p>
      <time dateTime={a.sampled_at} className="text-ink-3">{formatDate(a.sampled_at, { dateStyle: "medium", timeStyle: "short" })}</time>
      <dl className="mt-1 flex flex-col gap-1 pb-2">
        {a.windows.map((w) => (
          <div key={windowKey(w)} className="flex flex-wrap items-baseline justify-between gap-x-2">
            <dt>{w.label}</dt>
            <dd className="flex flex-wrap justify-end gap-x-2 tabular-nums">
              <span>
                {scale === "used"
                  ? tr("usage.used_short", { percent: shown(usedPercent(w.used_percent)) })
                  : tr("usage.left_short", { percent: shown(remainingPercent(w.used_percent)) })}
              </span>
              {w.resets_at && (
                <time dateTime={w.resets_at} className="text-ink-3">
                  {tr("usage.reset_at", { time: formatDate(w.resets_at, { dateStyle: "short", timeStyle: "short" }) })}
                </time>
              )}
            </dd>
          </div>
        ))}
      </dl>
    </DisclosureSection>
  );
}

function AccountSection({
  a,
  now,
  pinnedSet,
  headerAge = "",
  onEditAlias,
  mergedHeader = false,
  overlapWith,
  scale = "remaining",
  align,
  usedAccounts = 0,
}: {
  a: PopoverAccount;
  onEditAlias: (a: PopoverAccount) => void;
  now: number;
  pinnedSet: ReadonlySet<string>;
  headerAge?: string;
  mergedHeader?: boolean;
  overlapWith?: string;
  scale?: UsagePercentScale;
  align: CardWindowAlign;
  /** How many of the card's accounts the hub reported a use for (accountUseLine). */
  usedAccounts?: number;
}) {
  const [staleOverlapOpen, setStaleOverlapOpen] = useState(false);
  const name = a.alias ?? a.name;
  const from = sourceNames(a);
  const plan = planNote(a);
  const pinned = pinnedSet.has(a.id);
  const showPin = isPinnableUsageAccount(a) || pinned;
  // A balance's failure is about the provider's balance route, not a usage gateway's stored windows (#11825).
  const problem = isBalanceAccount(a) ? balanceProblemText(a) : problemText(a);
  const acctAge = sampleAge(a.sampled_at, now);
  const showAge = !mergedHeader && Boolean(acctAge) && (Boolean(a.stale) || acctAge !== headerAge);
  const sections = groupAccountWindows(a);
  const collapseStaleOverlap = Boolean(a.stale && overlapWith);
  const use = accountUseLine(a.use, usedAccounts, now);
  const useLine = use && (
    <div data-usage-account-use={use.state} className="flex min-w-0 items-center gap-1.5 text-submeta leading-snug text-ink-2">
      <span aria-hidden className={cx("size-1.5 shrink-0 rounded-full", use.state === "active" ? "bg-green" : use.state === "cooling" ? "bg-orange" : "bg-ink-3")} />
      <span className="min-w-0 truncate" title={use.text}>{use.text}</span>
    </div>
  );

  const renderBody = () => (
    <>
      {a.balance && (
        <div data-usage-balance className="flex items-baseline justify-between gap-2 rounded-control border border-line/60 bg-surface/80 px-2.5 py-1.5">
          <span className="text-xs text-ink-3">{tr("usage.balance_label")}</span>
          <span className={cx("text-sm font-medium tabular-nums", a.stale ? "text-ink-2" : balanceEmpty(a.balance) ? "text-orange" : "text-ink")}>{balanceText(a.balance)}</span>
        </div>
      )}
      {!a.balance && isBalanceAccount(a) && <div data-usage-balance-unavailable className="text-xs text-orange">{tr("usage.balance_unavailable")}</div>}
      {sections.map((section, idx) => {
        if (section.kind === "plain") {
          return (
            <div key={`plain:${idx}`} className="flex flex-col gap-1.5">
              {section.windows.map((w) => {
                const pinId = usageWindowPinId(a.id, w);
                return <WindowRow key={windowKey(w)} name={name} w={w} stale={Boolean(a.stale)} scale={scale} now={now} pinId={pinId} pinned={pinnedSet.has(pinId)} align={align} />;
              })}
            </div>
          );
        }
        if (section.kind === "inline-model") {
          const pinId = usageWindowPinId(a.id, section.window);
          return (
            <WindowRow
              key={windowKey(section.window)}
              name={name}
              w={section.window}
              inlineModel={section.model}
              stale={Boolean(a.stale)}
              scale={scale}
              now={now}
              pinId={pinId}
              pinned={pinnedSet.has(pinId)}
              align={align}
            />
          );
        }
        const groupMark = section.source === "model" ? modelMarkAgent(section.title) : undefined;
        return (
          <div key={section.key} data-usage-window-group={section.title} className="flex flex-col gap-1 border-l-2 border-line pl-2">
            <div
              data-usage-group-title
              data-usage-model={section.source === "model" ? section.title : undefined}
              className="flex items-center gap-1 truncate text-submeta font-medium text-ink-2"
              title={section.title}
            >
              {groupMark && <AgentMark agent={groupMark} size={11} decorative className="text-ink" />}
              <span className="min-w-0 truncate">{section.title}</span>
            </div>
            <div className="flex flex-col gap-1">
              {section.windows.map((w) => {
                const pinId = usageWindowPinId(a.id, w);
                return <WindowRow key={windowKey(w)} name={name} w={w} groupContext={section.title} stale={Boolean(a.stale)} scale={scale} now={now} pinId={pinId} pinned={pinnedSet.has(pinId)} align={align} />;
              })}
            </div>
          </div>
        );
      })}
    </>
  );

  if (collapseStaleOverlap && overlapWith) {
    const staleSummary = tr("usage.overlap_stale_summary", { name: overlapWith });
    const fullTip = [name, acctAge ? tr("usage.stale_age", { age: acctAge }) : "", tr("usage.overlap_hint_title", { name: overlapWith })].filter(Boolean).join(" · ");
    return (
      <section aria-label={name} data-usage-stale="true" data-usage-stale-overlap={staleOverlapOpen ? "expanded" : "collapsed"} className="flex flex-col gap-1">
        <div className="flex items-center gap-1">
          <AliasName account={a} name={name}>
            <button
              type="button"
              data-usage-stale-overlap-toggle
              aria-expanded={staleOverlapOpen}
              aria-label={staleOverlapOpen ? tr("usage.overlap_stale_hide", { name }) : tr("usage.overlap_stale_show", { name })}
              title={fullTip}
              onClick={() => setStaleOverlapOpen((v) => !v)}
              className="flex min-w-0 flex-1 items-center gap-1.5 rounded-control px-1 py-0.5 text-left text-submeta text-ink-3 transition-colors hover:bg-hover/60"
            >
              <Icon name="info" size={11} className="shrink-0" />
              <span className="max-w-[42%] shrink-0 truncate font-medium text-ink-2">{name}</span>
              <span data-usage-overlap-hint className="min-w-0 flex-1 truncate text-ink-3">
                {staleSummary}
              </span>
              <span aria-hidden className={cx("inline-flex shrink-0 items-center transition-transform", staleOverlapOpen ? "rotate-180" : "-rotate-90")}>
                <Icon name="chevron" size={10} />
              </span>
            </button>
          </AliasName>
          <AliasButton account={a} onEdit={onEditAlias} />
          {pinned && (
            <PinToggle
              pinned={pinned}
              pinAttr={a.id}
              label={tr("usage.unpin_account", { name })}
              onClick={() => togglePinnedUsageAccount(a.id)}
            />
          )}
        </div>
        <Collapse open={staleOverlapOpen} lazy>
          <div data-usage-stale-overlap-body className="flex flex-col gap-1.5 pt-1">
            <div className="flex min-w-0 items-center justify-between gap-2 text-submeta text-ink-3">
              <span className="flex min-w-0 items-center gap-1.5">
                {plan && (
                  <span data-usage-plan className="shrink-0 whitespace-nowrap rounded-chip bg-inset px-1.5 py-px font-medium text-ink-2">
                    {plan}
                  </span>
                )}
                {from.length > 0 && (
                  <span data-usage-source className="min-w-0 truncate" title={tr("usage.sources_title", { sources: from.join(" · ") })}>
                    {from.join(" · ")}
                  </span>
                )}
              </span>
              <span className="flex shrink-0 items-center gap-1">
                {acctAge && <span data-usage-account-age className="whitespace-nowrap">{tr("usage.stale_age", { age: acctAge })}</span>}
                {showPin && !pinned && (
                  <PinToggle
                    pinned={false}
                    pinAttr={a.id}
                    label={tr("usage.pin_account", { name })}
                    onClick={() => togglePinnedUsageAccount(a.id)}
                  />
                )}
              </span>
            </div>
            {useLine}
            {problem && <div className="text-submeta leading-snug text-orange">{problem}</div>}
            {a.headline?.trim() && <div data-usage-headline className="text-submeta leading-snug text-ink-2">{a.headline.trim()}</div>}
            {a.notice?.trim() && <div data-usage-notice className="text-submeta leading-snug text-ink-3">{a.notice.trim()}</div>}
            {renderBody()}
          </div>
        </Collapse>
      </section>
    );
  }

  const hasSubMeta = from.length > 0 || showAge || Boolean(useLine || a.account_label || overlapWith || problem || a.headline?.trim() || a.notice?.trim());
  return (
    <section
      aria-label={name}
      data-usage-stale={a.stale ? "true" : undefined}
      data-usage-merged-header={mergedHeader ? "true" : undefined}
      className="flex flex-col gap-1.5"
    >
      {(!mergedHeader || hasSubMeta) && (
        <header className="flex flex-col gap-0.5">
          {!mergedHeader && (
            <div className="relative flex items-center gap-1.5">
              <AliasName account={a} name={name}>
                <h3 className={cx("min-w-0 flex-1 truncate text-label font-medium", a.stale ? "text-ink-2" : "text-ink")} title={name}>
                  {name}
                </h3>
              </AliasName>
              {plan && (
                <span data-usage-plan className="max-w-36 shrink-0 truncate whitespace-nowrap rounded-chip bg-inset px-1.5 py-px text-submeta font-medium text-ink-2" title={plan}>
                  {plan}
                </span>
              )}
              {(canAliasUsageAccount(a) || showPin) && (
                <span className="usage-acct-actions flex shrink-0 items-center gap-0.5" data-has-pinned={pinned ? "true" : "false"}>
                  <AliasButton account={a} onEdit={onEditAlias} size={20} iconSize={11} className="usage-row-action" />
                  {showPin && (
                    <PinToggle
                      pinned={pinned}
                      pinAttr={a.id}
                      label={pinned ? tr("usage.unpin_account", { name }) : tr("usage.pin_account", { name })}
                      onClick={() => togglePinnedUsageAccount(a.id)}
                      className="usage-row-action"
                    />
                  )}
                </span>
              )}
            </div>
          )}
          {a.account_label && <div data-usage-account-label className="truncate text-submeta text-ink-2" title={a.account_label}>{a.account_label}</div>}
          {(from.length > 0 || showAge) && (
            <div className="flex min-w-0 items-baseline justify-between gap-2 text-submeta text-ink-3">
              {from.length > 0 ? (
                <span data-usage-source className="min-w-0 truncate" title={tr("usage.sources_title", { sources: from.join(" · ") })}>
                  {from.join(" · ")}
                </span>
              ) : (
                <span aria-hidden />
              )}
              {showAge && (
                <span data-usage-account-age className="shrink-0 whitespace-nowrap">
                  {a.stale ? tr("usage.stale_age", { age: acctAge }) : acctAge}
                </span>
              )}
            </div>
          )}
          {overlapWith && (
            <div
              data-usage-overlap-hint
              className="flex min-w-0 items-center gap-1 text-submeta text-ink-3"
              title={tr("usage.overlap_hint_title", { name: overlapWith })}
            >
              <Icon name="info" size={11} className="shrink-0" />
              <span className="min-w-0 truncate">{tr("usage.overlap_hint", { name: overlapWith })}</span>
            </div>
          )}
          {useLine}
          {problem && <div className="text-submeta leading-snug text-orange">{problem}</div>}
          {a.headline?.trim() && <div data-usage-headline className="text-submeta leading-snug text-ink-2">{a.headline.trim()}</div>}
          {a.notice?.trim() && <div data-usage-notice className="text-submeta leading-snug text-ink-3">{a.notice.trim()}</div>}
        </header>
      )}
      {renderBody()}
    </section>
  );
}

function UsageTable({
  model,
  onEditAlias,
  sort,
  onSort,
  pinnedSet,
  overlaps,
  scale = "remaining",
  now,
}: {
  onEditAlias: (a: PopoverAccount) => void;
  model: ReturnType<typeof buildUsageTable>;
  sort: UsageTableSort | null;
  onSort: (next: UsageTableSort | null) => void;
  pinnedSet: ReadonlySet<string>;
  overlaps: ReadonlyMap<string, string>;
  scale?: UsagePercentScale;
  now: number;
}) {
  const [expandedStaleIds, setExpandedStaleIds] = useState<Set<string>>(() => new Set());
  const toggleStaleRow = (id: string) =>
    setExpandedStaleIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  const dataColSpan = Math.max(1, model.columns.length + (model.hasOther ? 1 : 0));
  const accountColPct = dataColSpan <= 2 ? 36 : 33;
  const dataColPct = (100 - accountColPct) / dataColSpan;
  const cycleSort = (key: "account" | string) => {
    const first: "asc" | "desc" = "asc";
    if (!sort || sort.key !== key) onSort({ key, dir: first });
    else if (sort.dir === first) onSort({ key, dir: "desc" });
    else onSort(null);
  };
  const sortHead = (key: "account" | string, label: string, sticky = false) => {
    const active = sort?.key === key;
    const ariaSort = active ? (sort.dir === "desc" ? "descending" : "ascending") : "none";
    const arrow = active ? (sort.dir === "desc" ? "↓" : "↑") : "";
    return (
      <th
        key={key}
        scope="col"
        aria-sort={ariaSort}
        className={cx(
          "border-b border-line px-3 py-2 text-left text-submeta font-medium whitespace-nowrap text-ink-3",
          sticky ? "usage-table-head-sticky" : "bg-inset",
        )}
      >
        <button
          type="button"
          data-table-sort={key}
          aria-label={tr("usage.table_sort_by", { column: label })}
          onClick={() => cycleSort(key)}
          className={cx("inline-flex items-center gap-1 whitespace-nowrap transition-colors hover:text-ink", active && "text-ink")}
        >
          <span>{label}</span>
          {arrow && <span aria-hidden>{arrow}</span>}
        </button>
      </th>
    );
  };

  return (
    <div data-usage-table className="usage-popover-span usage-table-wrap rounded-control border border-line bg-surface">
      <table className="usage-table text-submeta">
        <colgroup>
          <col style={{ width: `${accountColPct}%` }} />
          {model.columns.map((c) => (
            <col key={c.key} style={{ width: `${dataColPct}%` }} />
          ))}
          {model.hasOther && <col style={{ width: `${dataColPct}%` }} />}
        </colgroup>
        <thead>
          <tr>
            {sortHead("account", tr("usage.table_account"), true)}
            {model.columns.map((c) => sortHead(c.key, c.head))}
            {model.hasOther && (
              <th scope="col" className="border-b border-line bg-inset px-3 py-2 text-left text-submeta font-medium whitespace-nowrap text-ink-3">
                {tr("usage.table_other")}
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {model.rows.map((row, idx) => {
            const { account: a, provider, plan } = row;
            const name = a.alias ?? a.name;
            const from = sourceNames(a);
            const showPin = isPinnableUsageAccount(a) || pinnedSet.has(a.id);
            const problem = isBalanceAccount(a) ? balanceProblemText(a) : problemText(a);
            const overlapWith = overlaps.get(a.id);
            const providerBreak = !sort && idx > 0 && model.rows[idx - 1].provider !== provider;
            const rowBorder = idx === 0 ? "" : providerBreak ? "border-t border-line-strong" : "border-t border-line";
            const age = a.stale ? tr("usage.stale_age", { age: sampleAge(a.sampled_at, now) }) : sampleAge(a.sampled_at, now);
            const metaLine = [from.join(" · "), age].filter(Boolean).join(" · ");
            const isStaleOverlapCollapsed = Boolean(a.stale && overlapWith && !expandedStaleIds.has(a.id));

            if (isStaleOverlapCollapsed && overlapWith) {
              return (
                <tr
                  key={a.id}
                  data-usage-table-row={a.id}
                  data-usage-provider={provider}
                  data-usage-stale="true"
                  data-usage-stale-overlap="collapsed"
                >
                  <td colSpan={1 + dataColSpan} className={cx("px-2.5 py-1.5", rowBorder)}>
                    <button
                      type="button"
                      data-usage-stale-overlap-toggle
                      aria-expanded={false}
                      aria-label={tr("usage.overlap_stale_show", { name })}
                      title={[name, age, tr("usage.overlap_hint_title", { name: overlapWith })].filter(Boolean).join(" · ")}
                      onClick={() => toggleStaleRow(a.id)}
                      className="flex w-full items-center gap-1.5 rounded-control text-left text-submeta text-ink-3 transition-colors hover:text-ink"
                    >
                      <span aria-hidden data-provider-dot={provider} className="size-1.5 shrink-0 rounded-full opacity-60" style={{ background: providerHue(provider) }} />
                      <Icon name="info" size={11} className="shrink-0" />
                      <span className="max-w-[42%] shrink-0 truncate font-medium text-ink-2">{name}</span>
                      <span data-usage-overlap-hint className="min-w-0 flex-1 truncate">
                        {tr("usage.overlap_stale_summary", { name: overlapWith })}
                      </span>
                      <span aria-hidden className="inline-flex shrink-0 -rotate-90 items-center">
                        <Icon name="chevron" size={10} />
                      </span>
                    </button>
                  </td>
                </tr>
              );
            }

            return (
              <tr
                key={a.id}
                data-usage-table-row={a.id}
                data-usage-provider={provider}
                data-usage-stale={a.stale ? "true" : undefined}
                data-usage-stale-overlap={a.stale && overlapWith ? "expanded" : undefined}
              >
                <td className={cx("usage-table-sticky px-3 py-2.5 align-top", rowBorder)}>
                  <div className="flex items-start gap-2">
                    <span aria-hidden data-provider-dot={provider} className="mt-1.5 size-2 shrink-0 rounded-full" style={{ background: providerHue(provider) }} />
                    <div className="min-w-0 flex-1">
                      <div className="relative flex min-w-0 items-center gap-1">
                        <AliasName account={a} name={name}>
                          <span className={cx("min-w-0 flex-1 truncate text-label font-medium", a.stale ? "text-ink-2" : "text-ink")} title={name}>
                            {name}
                          </span>
                        </AliasName>
                        {(showPin || canAliasUsageAccount(a)) && (
                          <div className="usage-acct-actions flex shrink-0 items-center gap-0.5" data-has-pinned={pinnedSet.has(a.id) ? "true" : "false"}>
                            <AliasButton account={a} onEdit={onEditAlias} size={20} iconSize={11} className="usage-row-action" />
                            {showPin && (
                              <PinToggle
                                pinned={pinnedSet.has(a.id)}
                                pinAttr={a.id}
                                label={pinnedSet.has(a.id) ? tr("usage.unpin_account", { name }) : tr("usage.pin_account", { name })}
                                onClick={() => togglePinnedUsageAccount(a.id)}
                                iconSize={11}
                                className="usage-row-action"
                              />
                            )}
                          </div>
                        )}
                      </div>
                      {a.account_label && <div data-usage-account-label className="truncate text-submeta text-ink-2" title={a.account_label}>{a.account_label}</div>}
                      {(plan || metaLine) && (
                        <div className="mt-1 flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-0.5 text-submeta text-ink-3">
                          {plan && (
                            <span data-usage-plan className="max-w-full truncate whitespace-nowrap rounded-chip bg-inset px-1.5 py-px text-submeta font-medium text-ink-2" title={plan}>
                              {plan}
                            </span>
                          )}
                          {metaLine && (
                            <span data-usage-source className="min-w-0 truncate" title={metaLine}>
                              {metaLine}
                            </span>
                          )}
                        </div>
                      )}
                      {overlapWith && (
                        a.stale ? (
                          <button
                            type="button"
                            data-usage-stale-overlap-toggle
                            aria-expanded={true}
                            aria-label={tr("usage.overlap_stale_hide", { name })}
                            onClick={() => toggleStaleRow(a.id)}
                            className="mt-0.5 flex max-w-full items-center gap-1 text-submeta text-ink-3 hover:text-ink"
                          >
                            <Icon name="info" size={10} className="shrink-0" />
                            <span data-usage-overlap-hint className="min-w-0 truncate">{tr("usage.overlap_hint", { name: overlapWith })}</span>
                          </button>
                        ) : (
                          <div
                            data-usage-overlap-hint
                            className="mt-0.5 flex items-center gap-1 text-submeta text-ink-3"
                            title={tr("usage.overlap_hint_title", { name: overlapWith })}
                          >
                            <Icon name="info" size={10} className="shrink-0" />
                            <span className="min-w-0 truncate">{tr("usage.overlap_hint", { name: overlapWith })}</span>
                          </div>
                        )
                      )}
                      {problem && <div className="mt-0.5 text-submeta leading-snug text-orange">{problem}</div>}
                      {a.headline?.trim() && <div data-usage-headline className="mt-0.5 text-submeta leading-snug text-ink-2">{a.headline.trim()}</div>}
                      {!row.noticeOnly && a.notice?.trim() && <div data-usage-notice className="mt-0.5 text-submeta leading-snug text-ink-3">{a.notice.trim()}</div>}
                    </div>
                  </div>
                </td>
                {row.bareBalance ? (
                  <td colSpan={dataColSpan} className={cx("px-3 py-2.5 align-middle", rowBorder)}>
                    {a.balance ? (
                      <div data-usage-balance className="flex items-baseline gap-2">
                        <span className="text-submeta text-ink-3">{tr("usage.balance_label")}</span>
                        <span className={cx("text-label font-medium tabular-nums", a.stale ? "text-ink-2" : balanceEmpty(a.balance) ? "text-orange" : "text-ink")}>
                          {balanceText(a.balance)}
                        </span>
                      </div>
                    ) : (
                      <div data-usage-balance-unavailable className="text-submeta text-orange">{tr("usage.balance_unavailable")}</div>
                    )}
                  </td>
                ) : row.noticeOnly ? (
                  <td colSpan={dataColSpan} className={cx("px-3 py-2.5 align-middle text-submeta text-ink-3", rowBorder)}>
                    {a.notice?.trim() && <div data-usage-notice>{a.notice.trim()}</div>}
                  </td>
                ) : (
                  <>
                    {model.columns.map((col) => {
                      const list = row.cells[col.key] ?? [];
                      return (
                        <td key={col.key} data-table-col={col.key} className={cx("px-3 py-2.5 align-top", rowBorder)}>
                          {list.length > 0 ? (
                            <div className="flex flex-col gap-2.5">
                              {list.map((w) => {
                                const pinId = usageWindowPinId(a.id, w);
                                return (
                                  <TableWindowCell
                                    key={windowKey(w)}
                                    name={name}
                                    w={w}
                                    subLabel={tableWindowSubLabel(w, col.head, list.length, tr("usage.table_plan_window"))}
                                    stale={Boolean(a.stale)}
                                    scale={scale}
                                    now={now}
                                    pinId={pinId}
                                    pinned={pinnedSet.has(pinId)}
                                  />
                                );
                              })}
                            </div>
                          ) : (
                            <span aria-hidden className="text-ink-3/50">—</span>
                          )}
                        </td>
                      );
                    })}
                    {model.hasOther && (
                      <td data-table-col="other" className={cx("px-3 py-2.5 align-top", rowBorder)}>
                        <div className="flex flex-col gap-2.5">
                          {row.other.map((w) => {
                            const pinId = usageWindowPinId(a.id, w);
                            const sub = tableWindowSubLabel(w, "", 1, tr("usage.table_plan_window"));
                            return (
                              <TableWindowCell
                                key={windowKey(w)}
                                name={name}
                                w={w}
                                subLabel={{
                                  text: sub.text ? `${w.label} · ${sub.text}` : w.label,
                                  full: [w.group?.trim(), w.model?.trim(), sub.full, w.label].filter((v, i, arr) => Boolean(v) && arr.findIndex((x) => x?.toLowerCase() === v?.toLowerCase()) === i).join(" · "),
                                }}
                                stale={Boolean(a.stale)}
                                scale={scale}
                                now={now}
                                pinId={pinId}
                                pinned={pinnedSet.has(pinId)}
                              />
                            );
                          })}
                          {a.balance && (
                            <div data-usage-balance className="text-submeta font-medium tabular-nums text-ink">
                              {balanceText(a.balance)}
                            </div>
                          )}
                        </div>
                      </td>
                    )}
                  </>
                )}
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

function TableWindowCell({
  name,
  w,
  subLabel,
  stale,
  scale = "remaining",
  now,
  pinId,
  pinned,
}: {
  name: string;
  w: UsageWindow;
  subLabel: { text: string; full: string };
  stale: boolean;
  scale?: UsagePercentScale;
  now: number;
  pinId: string;
  pinned: boolean;
}) {
  const p = accountPace({ stale }, w, now);
  const remaining = remainingPercent(w.used_percent);
  const used = usedPercent(w.used_percent);
  const displayPercent = scale === "used" ? used : remaining;
  const reserve = protectReserve(w.protect_percent);
  const tone = remainingTone(remaining, reserve ?? 0);
  const paused = isWindowPaused(w);
  const expectedRemaining = p ? remainingPercent(p.expected) : undefined;
  const paceVerdict = p?.state === "over" ? tr("usage.pace_over") : "";
  const fullReset = resetLabel(w.resets_at, now);
  const shortReset = compactResetText(w.resets_at, now);
  const pausedLabel = paused ? tr("usage.paused") : "";
  const note = w.note?.trim() ?? "";
  const tipMetric = scale === "used" ? tr("usage.used_short", { percent: shown(used) }) : tr("usage.left_short", { percent: shown(remaining) });
  const tip = [subLabel.full, tipMetric, paceVerdict, pausedLabel, fullReset, note].filter(Boolean).join(" · ");
  const scope = w.model?.trim() || w.group?.trim() || w.title?.trim();
  const meterBase = scale === "used"
    ? (scope
      ? tr("usage.window_model_used_label", { name, window: w.label, model: scope, percent: shown(used) })
      : tr("usage.window_used_label", { name, window: w.label, percent: shown(used) }))
    : (scope
      ? tr("usage.window_model_remaining_label", { name, window: w.label, model: scope, percent: shown(remaining) })
      : tr("usage.window_remaining_label", { name, window: w.label, percent: shown(remaining) }));
  const pinLabel = windowPinLabel(name, w, pinned);
  const hasReset = Boolean(shortReset || paused);
  return (
    <div data-window-row={w.label} data-window-paused={paused ? "true" : undefined} className="usage-table-cell flex min-w-0 flex-col gap-1.5" title={tip}>
      <div className="relative flex min-w-0 items-baseline justify-between gap-2">
        <div className="flex min-w-0 flex-1 items-baseline gap-1">
          {subLabel.text && (
            <span
              data-usage-model={w.model?.trim() ? w.model.trim() : undefined}
              className="min-w-0 truncate text-submeta text-ink-2"
              title={subLabel.full}
            >
              {subLabel.text}
            </span>
          )}
          {hasReset && (
            <span
              data-usage-reset
              data-usage-paused={paused ? "true" : undefined}
              className={cx("text-submeta tabular-nums text-ink-3", subLabel.text ? "shrink-0 whitespace-nowrap" : "min-w-0 truncate")}
            >
              {subLabel.text && <span aria-hidden>· </span>}
              {paused && <span className="font-medium text-red">{pausedLabel}</span>}
              {paused && shortReset && <span aria-hidden> · </span>}
              {shortReset}
            </span>
          )}
        </div>
        <span data-usage-percent className={cx("shrink-0 whitespace-nowrap font-semibold tabular-nums", stale ? "text-ink-2" : TONE_TEXT[tone])}>
          {shown(displayPercent)}
        </span>
        <PinToggle
          pinned={pinned}
          windowAttr={pinId}
          pinOverlay={!pinned}
          label={pinLabel}
          onClick={() => togglePinnedUsageAccount(pinId)}
          iconSize={10}
          className="usage-win-pin h-4 w-4"
        />
      </div>
      <div className={cx("min-w-0", stale && "opacity-70", reserve !== null && "pt-0.5")}>
        <Meter
          remaining={remaining}
          expectedRemaining={expectedRemaining}
          reserve={reserve ?? undefined}
          scale={scale}
          barClass={TONE_BG[tone]}
          label={paceVerdict ? `${meterBase}, ${paceVerdict}` : meterBase}
          tall
        />
      </div>
      {note && <div data-usage-window-note className="truncate text-submeta text-ink-3" title={note}>{note}</div>}
    </div>
  );
}

const LANE_COLOR = { short: "var(--hue-teal)", long: "var(--hue-blue)" } as const;

/** Callback-ref width observer so re-mounting the timeline axis while the popover stays open rebinds ResizeObserver. */
function useAxisWidth(): [(el: HTMLDivElement | null) => void, number | null] {
  const [node, setNode] = useState<HTMLDivElement | null>(null);
  const [width, setWidth] = useState<number | null>(null);
  useEffect(() => {
    if (!node) {
      setWidth(null);
      return;
    }
    const measure = (w: number) => setWidth(w > 0 ? Math.round(w) : null);
    measure(node.clientWidth);
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(([entry]) => {
      if (entry) measure(entry.contentRect.width);
    });
    ro.observe(node);
    return () => ro.disconnect();
  }, [node]);
  return [setNode, width];
}

function uniqueLaneLabels(rows: readonly UnifiedTimelineRow[], long: boolean): string[] {
  const out: string[] = [];
  for (const r of rows) {
    for (const l of r.lanes) {
      if (l.long === long && !out.includes(l.label)) out.push(l.label);
    }
  }
  return out;
}

function formatLaneSummary(l: TimelineLane, now: number): string {
  const paused = l.paused ? ` · ${tr("usage.paused")}` : "";
  if (l.models.length > 0) {
    const entries: string[] = [];
    if (l.planResetsAt) entries.push(`${l.label} · ${resetLabel(l.planResetsAt, now)}`);
    for (const m of l.models) entries.push(`${m.model} · ${resetLabel(m.resetsAt, now)}`);
    return `${l.label}${paused} (${entries.join(", ")})`;
  }
  return `${l.label}${paused} · ${resetLabel(l.resetsAt, now)}`;
}

/** Collapsible reset-timeline footer: defaults to a compact one-line next-reset summary and opens the full
 *  UnifiedTimeline on click so multi-account timelines never dominate the popover unprompted. */
function UnifiedTimelineSection({
  groups,
  rows,
  open,
  onToggle,
  now,
  compact = false,
}: {
  groups: readonly ProviderGroup[];
  rows: readonly UnifiedTimelineRow[];
  open: boolean;
  onToggle: () => void;
  now: number;
  compact?: boolean;
}) {
  if (!rows.length) return null;
  const next = nextTimelineReset(rows);
  return (
    <div data-usage-timeline-section data-ui-placement={USAGE_RESET_TIMELINE} className="usage-popover-span">
      <button
        type="button"
        data-usage-timeline-toggle
        aria-expanded={open}
        aria-label={open ? tr("usage.timeline_toggle_hide") : tr("usage.timeline_toggle_show")}
        onClick={onToggle}
        className="flex w-full items-center gap-1.5 rounded-control px-1.5 py-1.5 text-left text-submeta transition-colors hover:bg-hover/60"
      >
        <span className="inline-flex shrink-0 items-center gap-1 font-medium text-ink-2">
          <Icon name="clock" size={12} className="shrink-0 text-ink-3" />
          <span className="whitespace-nowrap">{tr("usage.timeline_title")}</span>
        </span>
        {!open && next ? (
          <span
            data-usage-timeline-summary
            className="flex min-w-0 flex-1 items-baseline justify-end gap-1 overflow-hidden text-ink-3"
            title={tr("usage.timeline_next", { name: next.accountName, window: next.label, remaining: remainingText(next.remainingMs) })}
          >
            {!compact && <span className="shrink-0 whitespace-nowrap">{tr("usage.timeline_next_prefix")}</span>}
            <span data-usage-timeline-next-name className={compact ? "sr-only" : "min-w-0 truncate"}>{next.accountName}</span>
            <span data-usage-timeline-next-time className="shrink-0 whitespace-nowrap tabular-nums text-ink-2">
              {compact ? `${next.label} · ${compactResetText(next.resetsAt, now)}` : `· ${next.label} · ${compactResetText(next.resetsAt, now)}`}
            </span>
          </span>
        ) : (
          <span className="flex-1" />
        )}
        <span aria-hidden className={cx("inline-flex shrink-0 items-center text-ink-3 transition-transform", open ? "rotate-180" : "-rotate-90")}>
          <Icon name="chevron" size={10} />
        </span>
      </button>
      <Collapse open={open} lazy>
        <UnifiedTimeline groups={groups} rows={rows} now={now} embedded />
      </Collapse>
    </div>
  );
}

/** Deduplicated unconnected-provider list: renders shared explanations once per group, and folds into a single
 *  compact disclosure row when connected accounts already occupy the popover. */
function UnconnectedSection({
  providers,
  collapsible,
  open,
  onToggle,
  onConnect,
}: {
  providers: readonly UnconnectedProvider[];
  collapsible: boolean;
  open: boolean;
  onToggle: () => void;
  onConnect: (p: UnconnectedProvider) => void;
}) {
  if (!providers.length) return null;
  const groups = groupUnconnectedProviders(providers);
  const orderedProviders = groups.flatMap((g) => g.providers);
  const previewNames = orderedProviders.slice(0, 2).map((p) => p.title).join(" · ");
  const preview = orderedProviders.length > 2
    ? tr("usage.unconnected_more", { names: previewNames, more: orderedProviders.length - 2 })
    : previewNames;
  const fullNames = orderedProviders.map((p) => p.title).join(" · ");

  const list = (
    <div data-usage-unconnected-list className={cx("flex flex-col gap-2", collapsible && "px-1 pt-1.5 pb-0.5")}>
      {groups.map((g, idx) => (
        <div key={`ug:${idx}`} className="overflow-hidden rounded-control border border-line bg-surface">
          <div className="divide-y divide-line/70">
            {g.providers.map((p) => (
              <section
                key={`provider:${p.id}`}
                data-usage-unconnected-card={p.id}
                aria-label={p.title}
                className="flex items-center justify-between gap-2 px-2.5 py-1.5"
              >
                <span className="flex min-w-0 flex-1 items-center gap-2">
                  <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-ink-3/50" />
                  <h3 className="min-w-0 flex-1 truncate text-label font-medium text-ink" title={p.title}>{p.title}</h3>
                </span>
                <button
                  type="button"
                  data-usage-connect={p.id}
                  onClick={() => onConnect(p)}
                  className="shrink-0 rounded-chip px-2 py-0.5 text-submeta font-medium whitespace-nowrap text-accent-ink transition-colors hover:bg-hover"
                >
                  {tr("usage.connect_action")}
                </button>
              </section>
            ))}
          </div>
          <p className="border-t border-line/70 bg-inset/65 px-2.5 py-1.5 text-submeta leading-snug text-ink-3">{g.hint}</p>
        </div>
      ))}
    </div>
  );

  if (!collapsible) return <div data-usage-unconnected-section data-ui-placement={USAGE_UNCONNECTED} className="usage-popover-span">{list}</div>;

  return (
    <div data-usage-unconnected-section data-ui-placement={USAGE_UNCONNECTED} className="usage-popover-span">
      <button
        type="button"
        data-usage-unconnected-toggle
        aria-expanded={open}
        aria-label={open ? tr("usage.unconnected_toggle_hide", { count: providers.length }) : tr("usage.unconnected_toggle_show", { count: providers.length })}
        onClick={onToggle}
        className="flex w-full items-center gap-2 rounded-control px-2 py-1.5 text-left text-submeta transition-colors hover:bg-hover/60"
      >
        <span className="inline-flex shrink-0 items-center gap-1.5 font-medium text-ink-2">
          <Icon name="link" size={12} className="shrink-0 text-ink-3" />
          <span className="whitespace-nowrap">{tr("usage.unconnected_title")}</span>
          <span data-usage-unconnected-count className="rounded-chip bg-inset px-1.5 py-px text-submeta font-medium tabular-nums text-ink-3">
            {providers.length}
          </span>
        </span>
        {!open ? (
          <span data-usage-unconnected-summary className="min-w-0 flex-1 truncate text-right text-ink-3" title={fullNames}>
            {preview}
          </span>
        ) : (
          <span className="flex-1" />
        )}
        <span aria-hidden className={cx("inline-flex shrink-0 items-center text-ink-3 transition-transform", open ? "rotate-180" : "-rotate-90")}>
          <Icon name="chevron" size={10} />
        </span>
      </button>
      <Collapse open={open} lazy>
        {list}
      </Collapse>
    </div>
  );
}

/** Single aggregated reset timeline across all provider cards. Hidden completely when no account has any resettable window. */
export function UnifiedTimeline({
  groups,
  rows: precomputed,
  now,
  embedded = false,
}: {
  groups: readonly ProviderGroup[];
  rows?: readonly UnifiedTimelineRow[];
  now: number;
  embedded?: boolean;
}) {
  const rows = precomputed ?? unifiedTimeline(groups, now);
  const [axisRef, axisWidth] = useAxisWidth();
  if (!rows.length) return null;
  const ticks = visibleTimelineTickHours(axisWidth);
  const shortLabels = uniqueLaneLabels(rows, false);
  const longLabels = uniqueLaneLabels(rows, true);
  return (
    <div
      data-usage-timeline
      className={cx(!embedded && "usage-popover-span border-t border-line pt-2.5", embedded && "pt-1.5")}
      role="group"
      aria-label={tr("usage.timeline_title")}
    >
      {!embedded && <div className="mb-1.5 text-submeta text-ink-3">{tr("usage.timeline_title")}</div>}
      <div className="usage-timeline-grid items-center">
        <span aria-hidden />
        <div ref={axisRef} data-timeline-axis className="relative h-4 whitespace-nowrap text-submeta leading-none text-ink-3" aria-hidden>
          {ticks.map((h) => {
            const isNow = h === 0;
            const isEnd = h === CAP_HOURS;
            return (
              <span
                key={h}
                data-timeline-tick={h}
                className={cx("absolute top-0 whitespace-nowrap", isNow ? "left-0 font-semibold text-ink" : isEnd ? "right-0" : "-translate-x-1/2")}
                style={isNow || isEnd ? undefined : { left: `${timelinePosition(h * HOUR_MS) * 100}%` }}
              >
                {tickLabel(h)}
              </span>
            );
          })}
        </div>
      </div>
      <div className="relative">
        <div aria-hidden className="usage-timeline-grid pointer-events-none absolute inset-0">
          <span />
          <div className="relative">
            {TIMELINE_TICKS_HOURS.map((h) => (
              <span key={h} className={cx("absolute inset-y-0 z-[1] w-px bg-line-strong", h !== DAY_HOURS && "opacity-60")} style={{ left: `${timelinePosition(h * HOUR_MS) * 100}%` }} />
            ))}
            <span data-timeline-now className="absolute inset-y-0 z-[3] w-0.5 rounded-full bg-ink" />
          </div>
        </div>
        {rows.map((r, i) => {
          const providerBreak = i > 0 && rows[i - 1].provider !== r.provider;
          const parts = r.lanes.map((l) => formatLaneSummary(l, now));
          const firstPool = i === 0 || rows[i - 1].account.id !== r.account.id || providerBreak;
          const poolName = r.pool ? r.pool.name || tr("usage.table_plan_window") : "";
          const plan = planNote(r.account);
          const name = r.account.alias ?? r.account.name;
          const shaded = i % 2 === 0;
          return (
            <div
              key={JSON.stringify([r.provider, r.account.id, r.pool?.key])}
              data-timeline-row={r.account.id}
              data-timeline-provider={r.provider}
              data-timeline-paused={r.paused ? "true" : undefined}
              role="img"
              aria-label={`${[name, poolName].filter(Boolean).join(" · ")}: ${parts.join("; ")}`}
              title={[poolName, ...parts].filter(Boolean).join("\n")}
              className={cx("usage-timeline-grid relative min-h-7 items-center py-0.5", shaded && "rounded-md bg-inset")}
            >
              {providerBreak && <span aria-hidden data-timeline-provider-divider className="absolute inset-x-0 top-0 z-[2] border-t border-line" />}
              <span className="z-[1] flex min-w-0 flex-col justify-center pr-2 pl-1.5 text-submeta leading-tight text-ink-2">
                {firstPool && (
                  <>
                    <span className="flex min-w-0 items-center gap-1.5" title={name}>
                      <span aria-hidden data-timeline-provider-dot={r.provider} className="size-1.5 shrink-0 rounded-full" style={{ background: providerHue(r.provider) }} />
                      <span data-timeline-account-name className="min-w-0 truncate">{r.displayName}</span>
                    </span>
                    {r.account.account_label && <small data-usage-account-label className="truncate pl-3 text-ink-2" title={r.account.account_label}>{r.account.account_label}</small>}
                    {plan && <small className="truncate pl-3 text-ink-3">{plan}</small>}
                  </>
                )}
                {r.pool && <span data-timeline-pool className="break-words pl-3" title={poolName}>{shortPoolLabel(poolName)}</span>}
              </span>
              <div className="relative z-[2] flex min-w-0 flex-col justify-center gap-0.5">
                {r.lanes.map((l) => {
                  const color = l.long ? LANE_COLOR.long : LANE_COLOR.short;
                  const end = `${l.end * 100}%`;
                  const dotRadius = "calc(var(--spacing) * 1.25)";
                  const dotCenter = `clamp(${dotRadius}, ${end}, calc(100% - ${dotRadius}))`;
                  return (
                    <span key={l.key} data-timeline-lane={l.label} aria-hidden className="relative block">
                      <span className="mx-1 grid" style={{ gridTemplateColumns: `${l.end}fr auto ${1 - l.end}fr` }}>
                        <span data-timeline-remaining className={cx("col-start-2 min-w-0 text-submeta font-semibold leading-none text-ink", shaded ? "bg-inset" : "bg-surface")}>
                          {remainingText(l.remainingMs)}
                        </span>
                      </span>
                      <span className={cx("relative block h-2.5", r.account.stale && "opacity-60")}>
                        <span className={cx("absolute left-0 top-1/2 -translate-y-1/2 rounded", l.long ? "h-2" : "h-1.5")} style={{ width: end, backgroundImage: `linear-gradient(90deg, transparent, ${color})` }} />
                        <span
                          data-timeline-dot={l.paused ? "paused" : "active"}
                          className="absolute top-0 size-2.5 -translate-x-1/2 rounded-full border-2 bg-surface"
                          style={l.paused ? { left: dotCenter, borderColor: "var(--orange)", background: "var(--orange)" } : { left: dotCenter, borderColor: color }}
                        />
                      </span>
                    </span>
                  );
                })}
              </div>
            </div>
          );
        })}
      </div>
      <div data-timeline-legend aria-hidden className="mt-2 flex flex-wrap gap-x-3 gap-y-1 text-submeta text-ink-3">
        {shortLabels.map((windowLabel) => (
          <span key={`short:${windowLabel}`} data-legend-item="short" className={cx("inline-flex max-w-full items-center gap-1.5", windowLabel.length <= 12 && "whitespace-nowrap")}>
            <span className="inline-block h-1 w-3 shrink-0 rounded-full" style={{ background: LANE_COLOR.short }} />
            <span>{tr("usage.legend_window", { window: windowLabel })}</span>
          </span>
        ))}
        {longLabels.map((windowLabel) => (
          <span key={`long:${windowLabel}`} data-legend-item="long" className={cx("inline-flex max-w-full items-center gap-1.5", windowLabel.length <= 12 && "whitespace-nowrap")}>
            <span className="inline-block h-1 w-3 shrink-0 rounded-full" style={{ background: LANE_COLOR.long }} />
            <span>{tr("usage.legend_window", { window: windowLabel })}</span>
          </span>
        ))}
        <span data-legend-item="now" className="inline-flex items-center gap-1.5 whitespace-nowrap">
          <span className="inline-block h-1 w-3 shrink-0 rounded-full bg-ink" />
          <span>{tr("usage.timeline_now")}</span>
        </span>
        <span data-legend-item="protect" className="inline-flex items-center gap-1.5 whitespace-nowrap" title={tr("usage.legend_protect_title")}>
          <span className="inline-block h-1 w-3 shrink-0 rounded-full bg-orange" />
          <span>{tr("usage.legend_protect")}</span>
        </span>
      </div>
    </div>
  );
}

function WindowRow({
  name,
  w,
  inlineModel,
  groupContext,
  stale,
  scale = "remaining",
  now,
  pinId,
  pinned,
  align,
}: {
  name: string;
  w: UsageWindow;
  inlineModel?: string;
  groupContext?: string;
  stale: boolean;
  scale?: UsagePercentScale;
  now: number;
  pinId: string;
  pinned: boolean;
  align: CardWindowAlign;
}) {
  const [expanded, setExpanded] = useState(false);
  const p = accountPace({ stale }, w, now);
  const remaining = remainingPercent(w.used_percent);
  const used = usedPercent(w.used_percent);
  const displayPercent = scale === "used" ? used : remaining;
  const reserve = protectReserve(w.protect_percent);
  const hasProtect = reserve !== null;
  const tone = remainingTone(remaining, reserve ?? 0);
  const paused = isWindowPaused(w);
  const expectedRemaining = p ? remainingPercent(p.expected) : undefined;
  const paceVerdict = p?.state === "over" ? tr("usage.pace_over") : "";
  const fullReset = resetLabel(w.resets_at, now);
  const shortReset = compactResetText(w.resets_at, now);
  const pausedLabel = paused ? tr("usage.paused") : "";
  const fullResetWithPaused = paused ? (fullReset ? `${pausedLabel} · ${fullReset}` : pausedLabel) : fullReset;
  const hasDetail = Boolean(paceVerdict || fullResetWithPaused);
  const display = windowRowDisplay(w, inlineModel, groupContext);
  const scopeLabel = w.model?.trim() || groupContext || "";
  const distinctTitle = w.title?.trim()
    && w.title.trim().toLowerCase() !== w.label.trim().toLowerCase()
    && (!scopeLabel || w.title.trim().toLowerCase() !== scopeLabel.toLowerCase())
    ? w.title.trim()
    : "";
  const windowLabelForAria = distinctTitle ? `${distinctTitle} (${w.label})` : w.label;
  const meterBaseLabel = scale === "used"
    ? (scopeLabel
      ? tr("usage.window_model_used_label", { name, window: windowLabelForAria, model: scopeLabel, percent: shown(used) })
      : tr("usage.window_used_label", { name, window: windowLabelForAria, percent: shown(used) }))
    : (scopeLabel
      ? tr("usage.window_model_remaining_label", { name, window: windowLabelForAria, model: scopeLabel, percent: shown(remaining) })
      : tr("usage.window_remaining_label", { name, window: windowLabelForAria, percent: shown(remaining) }));
  const meterLabel = paceVerdict ? `${meterBaseLabel}, ${paceVerdict}` : meterBaseLabel;
  const rowMetric = scale === "used" ? tr("usage.used_short", { percent: shown(used) }) : tr("usage.left_short", { percent: shown(remaining) });
  const rowTitle = [display.span, display.caption, rowMetric, paceVerdict, fullResetWithPaused, display.note].filter(Boolean).join(" · ");
  const pinLabel = windowPinLabel(name, w, pinned);
  const gridCols = align.hasReset
    ? "grid-cols-[1.5rem_minmax(1.5rem,1fr)_2.125rem_3rem_0.625rem] @[300px]:grid-cols-[1.75rem_minmax(2.5rem,1fr)_2.25rem_6.75rem_0.75rem]"
    : align.hasDetail
      ? "grid-cols-[1.5rem_minmax(1.5rem,1fr)_2.125rem_0.625rem] @[300px]:grid-cols-[1.75rem_minmax(2.5rem,1fr)_2.25rem_0.75rem]"
      : "grid-cols-[1.5rem_minmax(1.5rem,1fr)_2.125rem] @[300px]:grid-cols-[1.75rem_minmax(2.5rem,1fr)_2.25rem]";
  const pinOverlay = !pinned && !align.hasPinnedWindow;
  return (
    <div className="flex flex-col">
      <div className={cx("usage-win-row relative flex items-end", align.hasPinnedWindow && "gap-1")}>
        <button
          type="button"
          data-window-row={w.label}
          data-window-paused={paused ? "true" : undefined}
          data-window-inline-model={display.isModelCaption ? "true" : undefined}
          aria-expanded={hasDetail ? expanded : undefined}
          aria-label={rowTitle}
          title={rowTitle}
          disabled={!hasDetail}
          onClick={() => hasDetail && setExpanded((v) => !v)}
          className={cx(
            "grid min-w-0 flex-1 items-center gap-x-1 @[300px]:gap-x-1.5 rounded-sm text-left text-submeta [@media(pointer:coarse)]:min-h-11",
            gridCols,
            hasProtect && !display.caption && "mt-3.5",
            hasDetail && "hover:bg-hover/60",
          )}
        >
          {display.caption && (
            <span
              data-usage-model={display.isModelCaption ? (inlineModel ?? w.model) : undefined}
              data-usage-window-title={display.hasTitle ? display.caption : undefined}
              className={cx(
                "col-start-2 col-end-[-1] min-w-0 truncate text-submeta leading-tight text-ink-3",
                hasProtect ? "pb-4" : "pb-0.5",
              )}
              title={display.caption}
            >
              {display.caption}
            </span>
          )}
          <span data-window-span className="col-start-1 truncate text-ink-2">{display.span}</span>
          <span className={cx("col-start-2 block min-w-0", stale && "opacity-70")}>
            <Meter
              remaining={remaining}
              expectedRemaining={expectedRemaining}
              reserve={reserve ?? undefined}
              scale={scale}
              barClass={TONE_BG[tone]}
              reserveTop={false}
              label={meterLabel}
              tall
            />
          </span>
          <span data-usage-percent className={cx("col-start-3 whitespace-nowrap text-right font-medium tabular-nums", stale ? "text-ink-2" : TONE_TEXT[tone])}>
            {shown(displayPercent)}
          </span>
          {align.hasReset && (
            fullResetWithPaused ? (
              <span data-usage-reset data-usage-paused={paused ? "true" : undefined} className="col-start-4 min-w-0 truncate text-right text-ink-3" title={fullResetWithPaused}>
                {paused && <span className="font-medium text-red">{pausedLabel}</span>}
                {paused && fullReset && <span aria-hidden> · </span>}
                {fullReset && (
                  <>
                    <span data-reset-full className="hidden @[300px]:inline">{fullReset}</span>
                    <span data-reset-short className="@[300px]:hidden">{shortReset}</span>
                  </>
                )}
              </span>
            ) : (
              <span aria-hidden data-window-reset-placeholder className="col-start-4" />
            )
          )}
          {(align.hasReset || align.hasDetail) && (
            hasDetail ? (
              <span aria-hidden data-window-chevron className={cx("inline-flex w-3 shrink-0 items-center justify-end text-ink-3 transition-transform", align.hasReset ? "col-start-5" : "col-start-4", expanded ? "rotate-180" : "-rotate-90")}>
                <Icon name="chevron" size={10} />
              </span>
            ) : (
              <span aria-hidden data-window-chevron-placeholder className={cx("w-3", align.hasReset ? "col-start-5" : "col-start-4")} />
            )
          )}
        </button>
        <PinToggle
          pinned={pinned}
          windowAttr={pinId}
          pinOverlay={pinOverlay}
          label={pinLabel}
          onClick={() => togglePinnedUsageAccount(pinId)}
          iconSize={11}
          className="usage-win-pin"
        />
      </div>
      {display.note && (
        <div data-usage-window-note className="pl-[2.125rem] pt-0.5 text-submeta leading-snug text-ink-3">
          {display.note}
        </div>
      )}
      {hasDetail && (
        <Collapse open={expanded} lazy>
          <div data-usage-pace-detail className="flex flex-wrap items-baseline justify-between gap-x-2 gap-y-0.5 pl-[2.125rem] pt-1 text-submeta">
            {paceVerdict && <span className="whitespace-nowrap text-orange">{paceVerdict}</span>}
            {fullResetWithPaused && <span className={cx(paused && !fullReset ? "font-medium text-red" : "text-ink-3")}>{fullResetWithPaused}</span>}
          </div>
        </Collapse>
      )}
    </div>
  );
}
