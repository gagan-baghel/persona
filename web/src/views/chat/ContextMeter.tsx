// A session's context & usage meter (#2430, moved from the header to the usage row under the composer in #5056,
// enabled for Assistant chats with lazy Session Insights popover in #12541): shows context window share when known
// (or the latest context size, then cumulative tokens from loaded items), and opens the lazy Session Insights popover
// on click. "Show details in Agent rows" does not gate it. Nothing renders while both window and token usage are unknown.
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState, type ReactNode, type RefObject } from "react";
import { t } from "../../i18n";
import { contextHint } from "../../lib/context-notes";
import { contextLabel, contextTier, contextTooltip, contextUsage, currentContextTokens, type ContextTier, type ContextUsage } from "../../lib/context-usage";
import { bareModel } from "../../lib/model-change";
import { formatTokens } from "../../lib/tokens";
import { cx } from "../../ui/atoms";
import { ContextUsageBar } from "../../ui/ContextUsageBar";
import { Icon } from "../../ui/icons";
import type { Item, Session } from "../../lib/types";
import "./ContextMeter.css";

const SessionInsightsPopover = lazy(() => import("./SessionInsightsPopover").then((m) => ({ default: m.SessionInsightsPopover })));

export type ContextMeterVariant = "bar" | "ring" | "percent";

const TIER_TEXT: Record<ContextTier, string> = { ok: "", warn: "font-medium text-orange", danger: "font-medium text-orange" };

const RING_SIZE = 14;
const RING_VIEWBOX = 18;
const RING_RADIUS = 7;
const RING_STROKE = 2.2;
const RING_CIRCUMFERENCE = 2 * Math.PI * RING_RADIUS;

function ContextUsageRing({ usage, tip }: { usage: ContextUsage; tip: string }) {
  const clamped = Math.min(100, Math.max(0, usage.used));
  const dashOffset = RING_CIRCUMFERENCE * (1 - clamped / 100);
  const center = RING_VIEWBOX / 2;
  return (
    <span
      role="progressbar"
      aria-label={tip}
      aria-valuenow={usage.used}
      aria-valuemin={0}
      aria-valuemax={100}
      className="inline-flex shrink-0 items-center justify-center"
    >
      <svg
        width={RING_SIZE}
        height={RING_SIZE}
        viewBox={`0 0 ${RING_VIEWBOX} ${RING_VIEWBOX}`}
        fill="none"
        aria-hidden="true"
        className="context-meter-ring-svg"
      >
        <circle
          cx={center}
          cy={center}
          r={RING_RADIUS}
          strokeWidth={RING_STROKE}
          className="context-meter-ring-track"
        />
        <circle
          cx={center}
          cy={center}
          r={RING_RADIUS}
          strokeWidth={RING_STROKE}
          strokeLinecap="round"
          strokeDasharray={RING_CIRCUMFERENCE}
          strokeDashoffset={dashOffset}
          strokeOpacity={clamped > 0 ? 1 : 0}
          className="context-meter-ring-arc"
        />
      </svg>
    </span>
  );
}

function ContextTierCue({ tier }: { tier: ContextTier }) {
  if (tier === "ok") return null;
  return (
    <span
      aria-hidden="true"
      data-context-alert={tier}
      className={cx("inline-flex shrink-0 items-center", tier === "danger" ? "text-red" : "text-orange")}
    >
      <Icon name={tier === "danger" ? "alertCircle" : "warning"} size={11} stroke={2.1} />
    </span>
  );
}

const positive = (v: unknown): number => (typeof v === "number" && Number.isFinite(v) && v > 0 ? v : 0);

/** Lightweight cumulative token total from loaded items, matching aggregateSessionTokens' per-field maxima for
 *  deduplicated `(id, bareModel, fast)` subagent reports so the L1 pill and lazy popover never disagree. */
function sessionTokenTotal(items?: readonly Item[]): number {
  if (!items?.length) return 0;
  let sum = 0;
  const reports = new Map<string, { inp: number; out: number; read: number; write: number }>();
  for (const it of items) {
    for (const list of [it.usage, it.fold?.usage]) {
      if (!list?.length) continue;
      for (const u of list) {
        const inp = positive(u.in);
        const out = positive(u.out);
        const read = positive(u.cache_read);
        const write = positive(u.cache_write);
        if (inp + out + read + write === 0) continue;
        if (u.id) {
          const model = u.model ? bareModel(u.model) : "";
          const key = `${u.id}\n${model}\n${u.fast ? 1 : 0}`;
          const prev = reports.get(key);
          if (prev) {
            prev.inp = Math.max(prev.inp, inp);
            prev.out = Math.max(prev.out, out);
            prev.read = Math.max(prev.read, read);
            prev.write = Math.max(prev.write, write);
          } else {
            reports.set(key, { inp, out, read, write });
          }
        } else {
          sum += inp + out + read + write;
        }
      }
    }
  }
  for (const r of reports.values()) sum += r.inp + r.out + r.read + r.write;
  return sum;
}

/** True when any loaded item carries positive token usage. */
export function hasSessionTokenUsage(items?: readonly Item[]): boolean {
  if (!items?.length) return false;
  for (const it of items) {
    for (const list of [it.usage, it.fold?.usage]) {
      if (!list?.length) continue;
      for (const u of list) {
        if (positive(u.in) + positive(u.out) + positive(u.cache_read) + positive(u.cache_write) > 0) return true;
      }
    }
  }
  return false;
}

export interface ContextMeterPopoverProps {
  anchor: RefObject<HTMLElement | null>;
  session: Session;
  items?: readonly Item[];
  assistant?: boolean;
  onCompact?: () => boolean | void | Promise<boolean | void | unknown>;
  compactBlocked?: boolean;
  onJumpToItem?: (id: string) => void;
  onClose: () => void;
}

export interface ContextMeterProps {
  session: Session;
  menuLabel?: string;
  compact?: boolean;
  /** Visual variant: default bar (status row), compact SVG ring + %, or standalone % badge. */
  variant?: ContextMeterVariant;
  /** Show the short percent label alongside the bar in the status line trial. */
  refined?: boolean;
  items?: readonly Item[];
  assistant?: boolean;
  onCompact?: () => boolean | void | Promise<boolean | void | unknown>;
  compactBlocked?: boolean;
  onJumpToItem?: (id: string) => void;
  /** Controlled popover open state; omitted uses internal toggle state. */
  open?: boolean;
  /** Called when the trigger toggles, the popover closes, or usage becomes unknown while open. */
  onOpenChange?: (open: boolean) => void;
  /** Custom popover renderer bypassing the default lazy `SessionInsightsPopover`. */
  renderPopover?: (props: ContextMeterPopoverProps) => ReactNode;
  /** Controlled context-window usage (`null` forces the token-only fallback). */
  usage?: ContextUsage | null;
  /** Controlled token total used when window usage is absent; skips scanning `items`. */
  tokens?: number;
}

export function ContextMeter({
  session,
  menuLabel,
  compact = false,
  variant = "bar",
  refined = false,
  items,
  assistant,
  onCompact,
  compactBlocked,
  onJumpToItem,
  open: controlledOpen,
  onOpenChange,
  renderPopover,
  usage: controlledUsage,
  tokens: controlledTokens,
}: ContextMeterProps) {
  const buttonRef = useRef<HTMLButtonElement>(null);
  const [internalOpen, setInternalOpen] = useState(false);
  const isOpen = controlledOpen ?? internalOpen;
  const openRef = useRef(isOpen);
  openRef.current = isOpen;
  const onOpenChangeRef = useRef(onOpenChange);
  onOpenChangeRef.current = onOpenChange;
  const setOpenState = useCallback((next: boolean) => {
    if (controlledOpen === undefined) setInternalOpen(next);
    if (next !== openRef.current) onOpenChangeRef.current?.(next);
  }, [controlledOpen]);
  const close = useCallback(() => setOpenState(false), [setOpenState]);
  const usage = controlledUsage !== undefined ? controlledUsage : contextUsage(session);
  const current = currentContextTokens(session);
  const tokens = useMemo(
    () => (controlledTokens !== undefined ? positive(controlledTokens) : current || sessionTokenTotal(items)),
    [controlledTokens, current, items],
  );
  const known = usage !== null || tokens > 0;
  useEffect(() => {
    if (!known && isOpen) setOpenState(false);
  }, [known, isOpen, setOpenState]);

  const tier = usage ? contextTier(usage) : "ok";
  const tip = known
    ? (usage ? contextTooltip(usage) : t(controlledTokens === undefined && current ? "context.current_tokens" : "chat-runningstatusbar.token_count", { tokens: formatTokens(tokens) }))
    : "";
  // one format whatever the model (#26534): the context's size, and its share of the window where the window is known
  const shownTokens = usage ? usage.tokens : controlledTokens === undefined ? current : 0;
  const label = known
    ? (shownTokens
      ? t(usage ? "context.meter_share" : "context.meter", { tokens: formatTokens(shownTokens), percent: usage?.used ?? 0 })
      : usage ? contextLabel(usage) : tip)
    : "";
  if (!known) return null;

  const description = usage ? contextHint(usage) : undefined;
  const title = description ? [tip, description].join("\n") : tip;
  const compactTokenLabel = !usage && tokens > 0 ? t("chat-runningstatusbar.token_count", { tokens: formatTokens(tokens) }) : "";
  const buttonClass = variant === "ring"
    ? "context-meter-ring-btn touch-hit inline-flex shrink-0 items-center gap-1.5 rounded-full px-2 text-submeta whitespace-nowrap transition-colors duration-150 focus-visible:rounded-full!"
    : variant === "percent"
      ? "context-meter-percent-btn touch-hit inline-flex shrink-0 items-center gap-1 rounded-chip px-1.5 text-submeta whitespace-nowrap transition-colors duration-150"
      : cx("touch-hit -mx-1.5 flex shrink-0 items-center gap-1.5 rounded-chip px-1.5 text-submeta whitespace-nowrap text-ink-3 transition-colors", refined && "hover:bg-hover hover:text-ink", isOpen && "bg-hover");

  const trigger = (
    // renders the projected inline context meter
    <button
      ref={buttonRef}
      type="button"
      data-ui-placement="core/composer.context-meter"
      onClick={() => setOpenState(!isOpen)}
      aria-haspopup="dialog"
      aria-expanded={isOpen}
      aria-label={tip}
      aria-description={description}
      title={isOpen ? undefined : title}
      data-context-variant={variant}
      data-context-tier={usage ? tier : undefined}
      className={cx(buttonClass, menuLabel && "mx-0! h-9 w-full rounded-control! px-2! text-meta hover:bg-hover")}
    >
      {menuLabel && <span className="mr-auto min-w-0 truncate text-ink">{menuLabel}</span>}
      {variant === "bar" ? (
        usage ? (
          <>
            {!compact && <ContextUsageBar usage={usage} className={refined ? "h-1 w-8 @min-[28rem]/agent-status:w-10" : "h-1 w-10"} />}
            <span className={cx("tabular-nums", TIER_TEXT[tier])}>{refined ? `${usage.used}%` : label}</span>
          </>
        ) : (
          <span className="tabular-nums" data-context-tokens>{refined ? compactTokenLabel : label}</span>
        )
      ) : variant === "ring" ? (
        usage ? (
          <>
            <ContextUsageRing usage={usage} tip={tip} />
            <span className={cx("tabular-nums", tier === "danger" ? "font-semibold" : tier === "warn" ? "font-medium" : "")}>
              {usage.used}%
            </span>
            <ContextTierCue tier={tier} />
          </>
        ) : (
          <span className="tabular-nums" data-context-tokens>{compactTokenLabel}</span>
        )
      ) : (
        usage ? (
          <>
            <ContextTierCue tier={tier} />
            <span className={cx("tabular-nums", tier === "danger" ? "font-semibold" : "font-medium")}>
              {usage.used}%
            </span>
          </>
        ) : (
          <span className="tabular-nums" data-context-tokens>{compactTokenLabel}</span>
        )
      )}
    </button>
  );
  return (
    <>
      {trigger}
      {isOpen && (renderPopover ? (
        renderPopover({
          anchor: buttonRef,
          session,
          items,
          assistant,
          onCompact,
          compactBlocked,
          onJumpToItem,
          onClose: close,
        })
      ) : (
        <Suspense fallback={null}>
          <SessionInsightsPopover
            anchor={buttonRef}
            session={session}
            items={items}
            assistant={assistant}
            onCompact={onCompact}
            compactBlocked={compactBlocked}
            onJumpToItem={onJumpToItem}
            onClose={close}
          />
        </Suspense>
      ))}
    </>
  );
}
