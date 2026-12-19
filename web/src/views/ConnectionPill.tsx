// The pill over the page once the socket has dropped (after the app's ConnectionTitle): which phase ("No network" /
// "Connecting…" / "Hub is updating…" / "Can't reach the hub, retrying…"), and on a click the details (why, the next try, since when) with
// "Retry now". The page that never reached the hub has its own empty state (App.tsx Offline) instead.
import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode, type Ref } from "react";
import { t } from "../i18n";
import type { ClientCompatRefusal } from "../lib/api";
import { reloadClearingShell } from "../lib/chunk-recovery";
import { BREATHING, connFacts, connPhase, phaseExplanation, phaseTitle, phaseTone, type ConnLink, type ConnPhase } from "../lib/connection";
import { navigate } from "../lib/router";
import { reconnectNow, useStore } from "../lib/store";
import type { Conn } from "../lib/store";
import { usePublicUIPlacements } from "../lib/ui-placements-client";
import { Button, cx, EASE, useNow } from "../ui/atoms";
import { NARROW, useMedia } from "../ui/media-query";
import { DEVICES_CONNECTION_DETAILS, projectDevicesActions } from "./machines/devices-actions-placements";

export interface ConnectionState {
  conn: Conn;
  link: ConnLink;
}

export interface ConnectionDetailsDeps {
  /** Trigger an immediate reconnect attempt (defaults to `store.reconnectNow`). */
  reconnectNow?: () => void;
  /** Fixed timestamp or clock reader (ms) for relative timing facts (disables `useNow` interval when supplied). */
  now?: number | (() => number);
}

export interface ConnectionPillDeps extends ConnectionDetailsDeps {
  /** Controlled connection snapshot or reader (bypasses `useStore` when supplied). */
  connection?: ConnectionState | (() => ConnectionState);
  /** Controlled `conn` value (bypasses `useStore(s => s.conn)` when supplied). */
  conn?: Conn;
  /** Controlled `link` value (bypasses `useStore(s => s.link)` when supplied). */
  link?: ConnLink;
  /** Subscribe to external connection updates when `connection` is a reader. */
  subscribe?: (listener: () => void) => () => void;
  /** Controlled compatibility refusal (bypasses `useStore(s => s.compatIssue)` when supplied). */
  compatIssue?: ClientCompatRefusal | null;
  /** Trigger a shell-clearing page reload for `app_too_old` (defaults to `chunk-recovery.reloadClearingShell`). */
  reloadClearingShell?: () => void;
  /** Open Hub update settings for `hub_too_old` (defaults to navigating to `/settings?tab=hub`). */
  openHubSettings?: () => void;
}

export interface ConnectionPillViewProps {
  conn: Conn;
  link: ConnLink;
  open: boolean;
  onToggle: () => void;
  /** Custom details popover node when `open` (defaults to `<ConnectionDetails>`). */
  details?: ReactNode;
  /** Ref attached to the pill wrapper for outside-click containment. */
  containerRef?: Ref<HTMLDivElement>;
  /** Whether the projected `core/devices.connection-details` disclosure is enabled (defaults to true). */
  allowDetails?: boolean;
  deps?: ConnectionDetailsDeps;
}

export interface ConnectionDetailsViewProps {
  conn: Conn;
  link: ConnLink;
  now: number;
  trying: boolean;
  onRetry: () => void;
}

/** The dot's color and whether it breathes: still trying vs given up for now. */
function Dot({ phase }: { phase: ConnPhase }) {
  const tone = phaseTone(phase);
  return <span aria-hidden className={cx("size-1.5 shrink-0 rounded-full", tone.color)} style={tone.breathing ? BREATHING : undefined} />;
}

const PILL_BASE_CLASS = "flex items-center gap-2 rounded-full bg-tooltip-bg px-3 py-1.5 text-[12px] whitespace-nowrap text-tooltip-fg shadow-overlay";
const PILL_BTN_CLASS = `${PILL_BASE_CLASS} transition-[opacity,transform] duration-150 hover:opacity-90 active:scale-[0.97]`;

function CompatRecoveryPill({ issue, deps }: { issue: ClientCompatRefusal; deps?: ConnectionPillDeps }) {
  const app = issue.code === "app_too_old";
  const label = t(app ? "lib-connection.compat_app_too_old" : "lib-connection.compat_hub_too_old");
  const recover = () => (deps?.reloadClearingShell ?? reloadClearingShell)();
  const openSettings = () => (deps?.openHubSettings ?? (() => navigate("/settings?tab=hub")))();
  return (
    <div className="pointer-events-auto relative flex flex-col items-center">
      {app ? (
        /* host-protected compatibility reload recovery pill */
        <button type="button" onClick={recover} title={issue.message || label} data-connection-pill data-compat-issue={issue.code} className={PILL_BTN_CLASS}>
          <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-orange" />
          {label}
        </button>
      ) : (
        /* host-protected compatibility hub-settings recovery pill */
        <button type="button" onClick={openSettings} title={issue.message || label} data-connection-pill data-compat-issue={issue.code} className={PILL_BTN_CLASS}>
          <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-red" />
          {label}
        </button>
      )}
    </div>
  );
}

/** Pure presentational view for the floating connection pill and optional details popover. */
export function ConnectionPillView({ conn, link, open, onToggle, details, containerRef, allowDetails = true, deps }: ConnectionPillViewProps) {
  const phase = connPhase(conn, link);
  const title = phaseTitle(phase);
  return (
    <div ref={containerRef} className="pointer-events-auto relative flex flex-col items-center">
      {allowDetails ? (
        /* projected connection-details disclosure trigger */
        <button
          type="button"
          onClick={onToggle}
          aria-haspopup="dialog"
          aria-expanded={open}
          aria-label={t("lib-connection.show_details", { state: title })}
          data-connection-pill
          data-ui-placement={DEVICES_CONNECTION_DETAILS}
          className={PILL_BTN_CLASS}
        >
          <Dot phase={phase} />
          {title}
        </button>
      ) : (
        <span
          role="status"
          data-connection-pill
          className={PILL_BASE_CLASS}
        >
          <Dot phase={phase} />
          {title}
        </span>
      )}
      {allowDetails && open && (details ?? <ConnectionDetails conn={conn} link={link} deps={deps} />)}
    </div>
  );
}

export function ConnectionPill({ deps }: { deps?: ConnectionPillDeps } = {}) {
  if (deps?.compatIssue) {
    return <CompatRecoveryPill issue={deps.compatIssue} deps={deps} />;
  }
  if (deps?.connection !== undefined) {
    if (deps.subscribe && typeof deps.connection === "function") {
      return <SubscribedConnectionPill read={deps.connection} subscribe={deps.subscribe} deps={deps} />;
    }
    const state = typeof deps.connection === "function" ? deps.connection() : deps.connection;
    return <ConnectionPillBody conn={state.conn} link={state.link} deps={deps} />;
  }
  if (deps?.conn !== undefined && deps?.link !== undefined) {
    return <ConnectionPillBody conn={deps.conn} link={deps.link} deps={deps} />;
  }
  if (deps?.conn !== undefined) return <LinkOnlyStoreConnectionPill conn={deps.conn} deps={deps} />;
  if (deps?.link !== undefined) return <ConnOnlyStoreConnectionPill link={deps.link} deps={deps} />;
  return <DefaultStoreConnectionPill deps={deps} />;
}

function DefaultStoreConnectionPill({ deps }: { deps?: ConnectionPillDeps }) {
  const conn = useStore((s) => s.conn);
  const link = useStore((s) => s.link);
  const compatIssue = useStore((s) => s.compatIssue);
  if (compatIssue) return <CompatRecoveryPill issue={compatIssue} deps={deps} />;
  return <ConnectionPillBody conn={conn} link={link} deps={deps} />;
}

function LinkOnlyStoreConnectionPill({ conn, deps }: { conn: Conn; deps: ConnectionPillDeps }) {
  const link = useStore((s) => s.link);
  return <ConnectionPillBody conn={conn} link={link} deps={deps} />;
}

function ConnOnlyStoreConnectionPill({ link, deps }: { link: ConnLink; deps: ConnectionPillDeps }) {
  const conn = useStore((s) => s.conn);
  return <ConnectionPillBody conn={conn} link={link} deps={deps} />;
}

function sameConnLink(a: ConnLink, b: ConnLink): boolean {
  return a === b || (
    a.lastOnline === b.lastOnline
    && a.nextTry === b.nextTry
    && a.restarting === b.restarting
    && a.networkUp === b.networkUp
    && a.lastError === b.lastError
  );
}

function SubscribedConnectionPill({
  read, subscribe, deps,
}: { read: () => ConnectionState; subscribe: (listener: () => void) => () => void; deps: ConnectionPillDeps }) {
  const cache = useRef<ConnectionState | null>(null);
  const getSnapshot = useCallback(() => {
    const next = read();
    const prev = cache.current;
    if (prev && prev.conn === next.conn && sameConnLink(prev.link, next.link)) return prev;
    cache.current = next;
    return next;
  }, [read]);
  const state = useSyncExternalStore(subscribe, getSnapshot, getSnapshot);
  return <ConnectionPillBody conn={state.conn} link={state.link} deps={deps} />;
}

function ConnectionPillBody({ conn, link, deps }: { conn: Conn; link: ConnLink; deps?: ConnectionDetailsDeps }) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  const publicPlacements = usePublicUIPlacements();
  const narrow = useMedia(NARROW);
  const detailsVis = useMemo(
    () => projectDevicesActions(publicPlacements, narrow ? "compact" : "regular").visibility[DEVICES_CONNECTION_DETAILS],
    [publicPlacements, narrow],
  );
  const allowDetails = detailsVis !== "hidden";

  useEffect(() => {
    if (!allowDetails && open) setOpen(false);
  }, [allowDetails, open]);

  useEffect(() => {
    if (!open) return;
    const down = (e: PointerEvent) => {
      if (!ref.current?.contains(e.target as Node)) setOpen(false);
    };
    const key = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    addEventListener("pointerdown", down, true);
    addEventListener("keydown", key);
    return () => {
      removeEventListener("pointerdown", down, true);
      removeEventListener("keydown", key);
    };
  }, [open]);

  return (
    <ConnectionPillView
      conn={conn}
      link={link}
      open={allowDetails && open}
      onToggle={() => setOpen((o) => !o)}
      containerRef={ref}
      allowDetails={allowDetails}
      deps={deps}
    />
  );
}

/** Pure presentational view for the connection details popover. */
export function ConnectionDetailsView({ conn, link, now, trying, onRetry }: ConnectionDetailsViewProps) {
  const phase = connPhase(conn, link);
  const facts = connFacts(phase, link, now);
  return (
    <div
      role="dialog"
      aria-label={phaseTitle(phase)}
      data-connection-details
      className="absolute top-full z-20 mt-2 w-[300px] max-w-[calc(100vw-32px)] rounded-card bg-surface p-4 text-left shadow-overlay"
      style={{ animation: `pop-in 160ms ${EASE} both`, transformOrigin: "top center" }}
    >
      <div className="flex flex-col gap-3">
        <div className="flex items-center gap-2">
          <Dot phase={phase} />
          <span className="min-w-0 truncate text-[13.5px] font-medium text-ink">{phaseTitle(phase)}</span>
        </div>
        <p className="text-[12.5px] leading-relaxed text-ink-2">{phaseExplanation(phase)}</p>
        {facts.length > 0 && (
          <ul className="flex flex-col gap-1 text-[11.5px] text-ink-3 tabular-nums">
            {facts.map((f) => <li key={f}>{f}</li>)}
          </ul>
        )}
        {phase !== "online" && (
          /* host-protected reconnect control inside connection details */
          <Button tone="primary" icon="retry" busy={trying} onClick={onRetry} className="w-full">
            {t("lib-connection.retry_now")}
          </Button>
        )}
      </div>
    </div>
  );
}

/** Why the pill says what it says, the next try and since when, and "Retry now". `now` fixed: tests and screenshots. */
export function ConnectionDetails({ conn, link, now: fixed, deps }: { conn: Conn; link: ConnLink; now?: number; deps?: ConnectionDetailsDeps }) {
  const fixedNow = fixed ?? deps?.now;
  const tick = useNow(1000, fixedNow === undefined);
  const now = fixedNow === undefined ? tick : typeof fixedNow === "function" ? fixedNow() : fixedNow;
  // a click shows that it is trying for a moment (the socket answers within that, or the next try's line says when)
  const [trying, setTrying] = useState(false);
  const tryingRef = useRef(false);
  useEffect(() => {
    if (!trying) {
      tryingRef.current = false;
      return;
    }
    const id = setTimeout(() => {
      tryingRef.current = false;
      setTrying(false);
    }, 900);
    return () => clearTimeout(id);
  }, [trying]);
  useEffect(() => () => { tryingRef.current = false; }, []);
  const onRetry = () => {
    if (tryingRef.current) return;
    tryingRef.current = true;
    setTrying(true);
    (deps?.reconnectNow ?? reconnectNow)();
  };
  return <ConnectionDetailsView conn={conn} link={link} now={now} trying={trying} onRetry={onRetry} />;
}
