// The Terminal page (`/shell`, docs/web/web.md "Terminal"; docs/integrations/terminal.md §19): a shell on one of your
// computers, back where you left it. Each computer keeps one home space for the user's own shells (My terminals); this
// page opens the last one used there, or asks the hub for one (`POST /machines/{mid}/panes {home, reuse}`), and lists the
// space's shells as tabs. Which computer and which shell is lib/home-terminal.ts's (resolveHome); this draws it.
//
// The terminal is the single-pane surface alone (session/TerminalPanel.tsx PaneTerminal): no Full view and no switch to
// it here, since herdr's own client shows every space and moves the computer's focus. A desktop has the computer, the
// tabs and "+" in the header; a touch screen has them in a bar at the bottom, over the key bar, out of the way while
// the keyboard is up (styles.css `data-shell-bar`), and back in the header on a phone on its side (SHORT), where the
// terminal needs every row.
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { t } from "../../i18n";
import { api, ApiError, enc, errorText } from "../../lib/api";
import { useScopedMachines } from "../../lib/current-assistant";
import {
  byRecency,
  forgetShell,
  homeShells,
  homeUnavailable,
  listsTerminal,
  noteShown,
  openFailure,
  pruneOpenings,
  readRecency,
  resolveHome,
  retryReuse,
  settledListing,
  terminalKey,
  writeRecency,
  type HomeOpening,
  type HomeRecency,
  type Resolution,
} from "../../lib/home-terminal";
import { tabTerminals } from "../../lib/home-tabs";
import { machineWithHub } from "../../lib/mesh";
import { onNodeChanged, setKnownTree } from "../../lib/node-palette";
import { openPanel } from "../../lib/panel";
import { navigate, type Route } from "../../lib/router";
import { useHomeShells } from "../../lib/shell-entry";
import { refresh as refreshStore, useStore } from "../../lib/store";
import { usePanes, type Listing } from "../../lib/terminal-panes";
import { SHELL_SHORTCUTS } from "../../lib/terminal";
import { buildTerminalTree, paneCwd, sameTerminal, type OpenTerminal, type TermSpace } from "../../lib/terminals";
import type { Machine } from "../../lib/types";
import { usePublicUIPlacements } from "../../lib/ui-placements-client";
import { NARROW, PHONE, SHORT, useFinePointer, useMedia } from "../../lib/viewport";
import { Button, cx, IconButton, Loading, Menu, type MenuItem } from "../../ui/atoms";
import { Empty } from "../../ui/Empty";
import { Icon } from "../../ui/icons";
import { NoComputers, useAddComputer } from "../machines/AddComputerEntry";
import { KeptPanelShownContext, useKeptPanelShown } from "../KeptPanelShown";
import { PaneTerminal } from "../session/TerminalPanel";
import type { TerminalFeed } from "../session/terminal/feed";
import { useKeptTerminals } from "./kept-terminals";
import { Strip, useTabActions } from "./ShellTabs";
import { usePendingPaste } from "./pending-paste";
import { projectTerminalActions, TERMINAL_NEW } from "./terminal-actions-placements";

type ShellRoute = Extract<Route, { name: "shell" }>;

/** The pane's own "Close this pane", which "Close tab" stands for on a tab of one pane. */
const SOLE_PANE_OMIT = ["node-close-pane"] as const;

/** Nothing is said for this long (the answer usually comes first); then "Opening…"; after SLOW_MS, Retry. */
const SAY_MS = 250;
const SLOW_MS = 10_000;

/** How long the page has waited for `key`: 0 under SAY_MS, 1 after, 2 after SLOW_MS (a new key starts again). */
function useWaited(key: string | null): 0 | 1 | 2 {
  const [at, setAt] = useState<{ key: string | null; phase: 0 | 1 | 2 }>({ key, phase: 0 });
  useEffect(() => {
    if (!key) return;
    const say = setTimeout(() => setAt({ key, phase: 1 }), SAY_MS);
    const slow = setTimeout(() => setAt({ key, phase: 2 }), SLOW_MS);
    return () => {
      clearTimeout(say);
      clearTimeout(slow);
    };
  }, [key]);
  return at.key === key ? at.phase : 0;
}

/** Why a computer cannot be picked in the switcher; undefined: it can. */
function whyNot(m: Machine, l: Listing | undefined): string | undefined {
  if (!m.online) return t("terminal-shellpage.reason_offline");
  if (!l?.data) return l?.error ? t("terminal-shellpage.reason_read_failed") : t("terminal-shellpage.reason_reading");
  const why = homeUnavailable(l.data);
  if (why === "outdated") return t("terminal-shellpage.reason_outdated");
  if (why === "other_engine") return t("terminal-shellpage.reason_other_engine");
  if (why === "no_engine") return t("terminal-shellpage.reason_no_engine");
  return undefined;
}

export function ShellPage({ route, onToggleSidebar }: { route: ShellRoute; onToggleSidebar: () => void }) {
  const parentShown = useKeptPanelShown();
  const loaded = useStore((s) => s.loaded);
  const hub = useHomeShells();
  const scoped = useScopedMachines();
  const all = useStore((s) => s.machines);
  const sessions = useStore((s) => s.sessions);
  // an address may name another assistant's computer: it is offered too (the standalone terminal does the same)
  const targets = useMemo(
    () => (route.mid && !scoped.some((m) => m.id === route.mid) ? all.filter((m) => scoped.includes(m) || m.id === route.mid) : scoped),
    [scoped, all, route.mid],
  );
  const { listing, refresh, reload } = usePanes(targets, hub);
  const fine = useFinePointer();
  const phone = useMedia(PHONE);
  const narrow = useMedia(NARROW);
  const publicPlacements = usePublicUIPlacements();
  const newTerminalVis = useMemo(
    () => projectTerminalActions(publicPlacements, narrow ? "compact" : "regular").visibility[TERMINAL_NEW],
    [publicPlacements, narrow],
  );
  // a phone on its side has no row to spare under the terminal: the header, there anyway, holds them
  const short = useMedia(SHORT);
  const bottom = (!fine || phone) && !short;

  // ── this browser's recency (written when it changes, never on the first read) ──
  const [rec, setRec] = useState<HomeRecency>(() => readRecency());
  const firstRec = useRef(rec);
  useEffect(() => {
    if (rec !== firstRec.current) writeRecency(rec);
  }, [rec]);

  // ── terminals a fresh read no longer lists ──
  const [checked, setChecked] = useState<ReadonlySet<string>>(() => new Set());
  const checking = useRef(new Set<string>());
  // ── and those of tabs closed here (ShellTabs.tsx useTabActions), gone for the page as soon as the hub said so ──
  const [closedHere, setClosedHere] = useState<ReadonlySet<string>>(() => new Set());
  const gone = useMemo(() => {
    const out = new Set<string>(closedHere);
    for (const k of checked) {
      const [mid, id] = k.split("\n");
      const data = listing[mid]?.data;
      if (data && !listsTerminal(data, id)) out.add(k);
    }
    return out;
  }, [checked, closedHere, listing]);
  const noteGone = useCallback((keys: readonly string[]) => setChecked((s) => new Set([...s, ...keys])), []);

  const [opening, setOpening] = useState<Readonly<Record<string, HomeOpening>>>({});

  const computers = useMemo(() => targets.map((m) => ({ id: m.id, online: m.online })), [targets]);
  const r: Resolution | null = loaded
    ? resolveHome({ hub, computers, mid: route.mid, id: route.id, recency: rec, listings: listing, gone })
    : null;
  const rKey = r ? JSON.stringify(r) : "";
  const mid = r && "mid" in r ? r.mid : undefined;
  const shown: OpenTerminal | undefined = r?.kind === "show" && !r.replace ? { mid: r.mid, id: r.id } : undefined;

  // the computer the page is on: an answer for another one (the user moved on meanwhile) does not take the page back
  const onComputer = useRef(mid);
  onComputer.current = mid;
  useEffect(() => () => void (onComputer.current = undefined), []);

  const attempts = useRef(0);
  // per computer, the requests whose answer the page still takes: the last one asked, and a slow one its Retry asked
  // again (the first of them to answer is used, so a "+" and its Retry never show two new tabs)
  const live = useRef(new Map<string, Set<number>>());
  const open = useCallback(
    async (on: string, reuse: boolean, at?: string, again?: number) => {
      const attempt = ++attempts.current;
      const taken = again !== undefined && live.current.get(on)?.has(again) ? live.current.get(on)! : new Set<number>();
      taken.add(attempt);
      live.current.set(on, taken);
      const asked: HomeOpening = { attempt, reuse, ...(at !== undefined && { at }) };
      setOpening((o) => ({ ...o, [on]: asked }));
      try {
        const res = await api<{ terminal: string }>(`/machines/${enc(on)}/panes`, { method: "POST", json: { home: true, reuse } });
        await reload([on]); // the strip lists it, and the page does not take it for gone
        if (live.current.get(on) !== taken || !taken.has(attempt)) return;
        taken.clear(); // answered: the other one's answer, when it comes, is not used
        setOpening((o) => ({ ...o, [on]: { ...asked, opened: res.terminal } }));
        if (onComputer.current === on) navigate({ name: "shell", mid: on, id: res.terminal }, true);
      } catch (e) {
        if (live.current.get(on) !== taken || !taken.delete(attempt) || taken.size) return; // the other one may still answer
        const kind = openFailure(e instanceof ApiError ? e.status : undefined, e instanceof ApiError ? e.code : undefined);
        setOpening((o) => ({ ...o, [on]: { ...asked, error: { kind, text: errorText(e) } } }));
      }
    },
    [reload],
  );

  useEffect(() => {
    if (!r) return;
    if (r.kind === "show") {
      if (r.replace) navigate({ name: "shell", mid: r.mid, id: r.id }, true);
      else setRec((cur) => noteShown(cur, r.mid, r.id));
    } else if (r.kind === "create") {
      const o = opening[r.mid];
      if (o?.opened) navigate({ name: "shell", mid: r.mid, id: o.opened }, true);
      else if (!o) void open(r.mid, true);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- the resolution's key and the requests out decide
  }, [rKey, opening, open]);
  // an answer is done once its shell is on screen; a failure is said only where it happened (another shell or computer
  // on screen: it goes, and its Retry with it)
  const shownId = shown?.id;
  useEffect(() => {
    setOpening((o) => pruneOpenings(o, mid, shownId));
  }, [mid, shownId, opening]);

  // the shell on screen is not listed: read again, and only a read after that decides it is gone
  const missing = Boolean(shown && listing[shown.mid]?.data && !listsTerminal(listing[shown.mid]?.data, shown.id));
  useEffect(() => {
    if (!missing || !shown) return;
    const k = terminalKey(shown.mid, shown.id);
    if (checking.current.has(k)) return;
    checking.current.add(k);
    void reload([shown.mid]).finally(() => {
      checking.current.delete(k);
      setChecked((s) => (s.has(k) ? s : new Set(s).add(k)));
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps -- the terminal's address decides
  }, [missing, shown?.mid, shown?.id, reload]);
  useEffect(() => {
    if (!gone.size) return;
    setRec((cur) => [...gone].reduce((next, k) => forgetShell(next, ...(k.split("\n") as [string, string])), cur));
  }, [gone]);

  // node commands in ⌘K see these computers' spaces, as on the standalone terminal
  const trees = useMemo(() => {
    const out: Record<string, TermSpace[]> = {};
    for (const m of targets) out[m.id] = buildTerminalTree(listing[m.id]?.data, sessions[m.id] ?? []);
    return out;
  }, [targets, listing, sessions]);
  useEffect(() => {
    if (!hub) return;
    for (const m of targets) setKnownTree(m.id, trees[m.id] ?? []);
  }, [hub, targets, trees]);
  useEffect(() => (hub ? onNodeChanged(() => void refresh()) : undefined), [hub, refresh]);

  const { kept, drop } = useKeptTerminals(shown);
  const [slot, setSlot] = useState<HTMLElement | null>(null);
  // a command Put in terminal brought from a chat is typed into the shell on screen (without Enter)
  const [feed, setFeed] = useState<TerminalFeed | null>(null);
  usePendingPaste({ route, resolution: r, feed, data: route.mid ? listing[route.mid]?.data : undefined, touch: !fine });

  // ── My terminals: the strip, and each tab's menu (rename, close) ──
  const listed = useMemo(() => (mid ? homeShells(listing[mid]?.data) : []), [mid, listing]);
  const online = Boolean(mid && targets.find((m) => m.id === mid)?.online);
  const onShownClosed = useCallback((next: string | undefined) => {
    // the next tab, in place; none left: the page says the terminal was closed (it is gone already), and asks for none
    if (next && onComputer.current) navigate({ name: "shell", mid: onComputer.current, id: next }, true);
  }, []);
  const onClosed = useCallback((on: string, ids: readonly string[]) => {
    for (const id of ids) drop({ mid: on, id });
  }, [drop]);
  const tabs = useTabActions({
    mid, online, listing, space: mid ? trees[mid]?.find((sp) => sp.home) : undefined, shells: listed, shownId: shown?.id,
    reload, onShownClosed, onClosed, closed: closedHere, setClosed: setClosedHere, onGone: noteGone,
  });
  const shells = tabs.shells;
  const out = mid ? opening[mid] : undefined;
  const pendingOpen = Boolean(out && !out.error && !out.opened);
  const waitKey =
    !r ? "start"
      : r.kind === "reading" || r.kind === "loading" ? `${r.kind}:${mid ?? ""}`
        : pendingOpen ? `open:${mid}:${out!.attempt}`
          : null;
  const waited = useWaited(waitKey);
  const name = (id: string) => machineWithHub(id, all);
  const computer = mid ? name(mid) : "";
  const canAdd = Boolean(mid && r && (r.kind === "show" || r.kind === "create" || r.kind === "closed") && !pendingOpen);
  const add = () => mid && canAdd && void open(mid, false, shownId);
  // Retry asks what failed again (the last shell, or a new tab after "+"); a slow one is asked again for the last shell,
  // whichever answers first is shown (retryReuse)
  const retryOpen = () => mid && void open(mid, out ? retryReuse(out) : true, shownId, out && !out.error && !out.opened ? out.attempt : undefined);
  // while no computer is chosen yet: read again every online one whose terminals are not read yet (and the hub's lists,
  // before they came)
  const recheck = () => {
    if (!r) void refreshStore().catch(() => {});
    const unread = targets.filter((m) => m.online && !settledListing(listing[m.id])).map((m) => m.id);
    if (unread.length) void reload(unread);
  };
  const pick = (id: string) => id !== mid && navigate({ name: "shell", mid: id });
  const current = shells.find((s) => s.id === shown?.id);

  const switcher = (big: boolean) => (
    <ComputerSwitch machines={targets} current={mid} listing={listing} rec={rec} name={name} onPick={pick} big={big} />
  );
  // "Opening…" in the strip only on a chosen computer (none is while the computers are read)
  const strip = (big: boolean) => (
    <Strip mid={mid} shells={shells} shownId={shown?.id} pending={pendingOpen || (!shown && mid !== undefined && waitKey !== null)} big={big} fine={fine} items={tabs.items} />
  );
  // the open tab's menu in the header's ⋯ too, reachable with any pointer; its "Close tab" stands for the pane's "Close
  // this pane" on a tab of one pane
  const currentTabItems = current ? tabs.items(current) : [];
  const currentItems: MenuItem[] = [
    ...(newTerminalVis === "more" && mid
      ? [
          // overflow row for tucked core/terminal.new
          { key: "shell-new-terminal", label: t("terminal-shellpage.new"), icon: "plus" as const, disabled: !canAdd, onSelect: () => { void add(); } },
        ]
      : []),
    ...currentTabItems,
  ];
  const soleCloses = Boolean(current && mid && currentTabItems.some((it) => it.key === "shell-tab-close") && tabTerminals(listing[mid]?.data, current.tabId).length <= 1);
  const plus = (big: boolean) => newTerminalVis === "pinned" ? (
    <span data-ui-placement={TERMINAL_NEW} className="inline-flex shrink-0 items-center">
      {/* projected core/terminal.new button */}
      <IconButton icon="plus" label={t("terminal-shellpage.new")} onClick={add} disabled={!canAdd} size={big ? 44 : 28} iconSize={big ? 18 : 15} />
    </span>
  ) : null;
  // a hub from before Terminal offers no computer to switch to and no shell to add: the page only says so
  const offered = r?.kind !== "hub_outdated";
  const bar = bottom && offered ? (
    <div data-shell-bar className="flex shrink-0 items-center gap-1 border-t border-line bg-page px-1.5 py-0.5">
      {switcher(true)}
      {strip(true)}
      {plus(true)}
    </div>
  ) : null;

  // an answer that failed on the shell on screen ("+"), or one taking long: said over the terminal, with Retry
  const notice = shown && out && ((out.error && out.at === shown.id) || (pendingOpen && waited === 2)) ? (
    <div role={out.error ? "alert" : "status"} className="flex shrink-0 flex-wrap items-center gap-x-2 gap-y-1 border-b border-line bg-inset px-3 py-1.5 text-xs text-ink-2">
      <Icon name={out.error ? "warning" : "info"} size={13} className="shrink-0 text-ink-3" />
      <span className="min-w-0 flex-1 basis-48 break-words">{out.error ? openError(out.error, computer) : t("terminal-shellpage.still_opening")}</span>
      {out.error?.kind === "outdated" ? (
        // error recovery link to update computer node
        <Button size="sm" tone="secondary" icon="machine" className="pointer-coarse:min-h-11" onClick={() => navigate({ name: "machine", mid: mid! })}>
          {t("terminal-shellpage.open_computer", { computer })}
        </Button>
      ) : out.error?.kind !== "forbidden" && (
        // error recovery retry for slow/failed terminal open
        <Button size="sm" tone="secondary" icon="retry" className="pointer-coarse:min-h-11" onClick={retryOpen}>
          {t("terminal-shellpage.retry")}
        </Button>
      )}
    </div>
  ) : null;

  return (
    <div data-shell-page className="flex h-full min-w-0 flex-1 flex-col">
      {/* over the terminal: what opens from it (the saved commands) is drawn over the terminal too */}
      <header data-shell-header className="relative z-10 flex h-11 shrink-0 items-center gap-2 border-b border-line bg-page/85 px-3 backdrop-blur-md">
        {/* host-protected mobile sidebar drawer toggle */}
        <IconButton icon="sidebar" label={t("shellswitch.sidebar")} onClick={onToggleSidebar} className="lg:hidden" />
        {bottom ? (
          <div className="flex min-w-0 flex-1 items-baseline gap-1.5 overflow-hidden text-meta" title={[current?.label, computer].filter(Boolean).join(" · ") || undefined}>
            <span className="truncate font-medium text-ink">{current ? current.label || t("sidebar.nav_shell") : t("sidebar.nav_shell")}</span>
            {computer && <span className="min-w-0 shrink truncate text-label text-ink-3">· {computer}</span>}
          </div>
        ) : offered && (
          <>
            {switcher(false)}
            <span aria-hidden className="h-4 w-px shrink-0 bg-line" />
            {strip(false)}
            {plus(false)}
          </>
        )}
        <span ref={setSlot} className="flex shrink-0 items-center gap-1.5" />
      </header>
      {notice}
      <div className="relative min-h-0 flex-1">
        {kept.map((item) => {
          const on = sameTerminal(item, shown);
          const cwd = paneCwd(trees[item.mid] ?? [], item.id);
          return (
            <div key={`${item.mid}\n${item.id}`} inert={!on || undefined} className={cx("absolute inset-0 flex flex-col", !on && "pointer-events-none invisible")}>
              <KeptPanelShownContext.Provider value={parentShown && on}>
                <PaneTerminal
                  mid={item.mid}
                  sid={item.id}
                  cwd={cwd}
                  onFiles={() => openPanel({ kind: "files", mid: item.mid, sid: "", cwd })}
                  slot={on ? slot : null}
                  live={on}
                  compact
                  fullSupported={false}
                  aboveKeyBar={on ? bar : null}
                  shortcutDefaults={SHELL_SHORTCUTS}
                  shortcutsInHeader
                  tabItems={on ? currentItems : undefined}
                  omitPaneItems={on && soleCloses ? SOLE_PANE_OMIT : undefined}
                  onFeed={on ? setFeed : undefined}
                />
              </KeptPanelShownContext.Provider>
            </div>
          );
        })}
        {!shown && (
          <div className="absolute inset-0 flex flex-col">
            <div className="flex min-h-0 flex-1 flex-col overflow-y-auto">
              <State r={r} waited={waited} out={out} computer={computer} name={name} machines={targets} listing={listing}
                onRetryOpen={retryOpen} onReload={() => mid && void reload([mid])} onRecheck={recheck} onNew={add} onPick={pick} />
            </div>
            {bar && <div data-toast-clear className="shrink-0">{bar}</div>}
          </div>
        )}
      </div>
    </div>
  );
}

/** A failed open in plain words: an older Persona on the computer, a device that may not open terminals, or the hub's. */
function openError(e: NonNullable<HomeOpening["error"]>, computer: string): string {
  if (e.kind === "outdated") return t("terminal-shellpage.outdated_title", { computer });
  if (e.kind === "forbidden") return t("terminal-shellpage.forbidden");
  return t("terminal-terminalpage.new_failed", { error: e.text });
}

/** What the page says where no shell is on screen yet (super rule 5: each wait and each failure says what it is). */
function State({ r, waited, out, computer, name, machines, listing, onRetryOpen, onReload, onRecheck, onNew, onPick }: {
  r: Resolution | null;
  waited: 0 | 1 | 2;
  out: HomeOpening | undefined;
  computer: string;
  name: (id: string) => string;
  machines: Machine[];
  listing: Record<string, Listing>;
  onRetryOpen: () => void;
  onReload: () => void;
  /** Read again the computers not read yet (no computer chosen). */
  onRecheck: () => void;
  onNew: () => void;
  onPick: (mid: string) => void;
}) {
  const adding = useAddComputer();
  // a finger's reach on a touch screen, as the pick buttons and the bottom bar have
  const reach = "pointer-coarse:min-h-11";
  const toMachines = (
    // empty-state navigation to computers page
    <Button className={reach} onClick={() => navigate({ name: "machines" })}>{t("sidebar.nav_machines")}</Button>
  );
  const toComputer = (mid: string) => (
    // empty-state navigation to computer details
    <Button icon="machine" className={reach} onClick={() => navigate({ name: "machine", mid })}>{t("terminal-shellpage.open_computer", { computer })}</Button>
  );
  const retry = (onClick: () => void) => (
    // empty-state retry action
    <Button icon="retry" className={reach} onClick={onClick}>{t("terminal-shellpage.retry")}</Button>
  );
  // a request of the page's that failed, said with what to do: update Persona there, nothing (403), or Retry it
  const failed = (mid: string) =>
    out?.error?.kind === "outdated" ? (
      <Empty icon="machine" title={t("terminal-shellpage.outdated_title", { computer })} detail={t("terminal-shellpage.outdated_detail")} action={toComputer(mid)} />
    ) : out?.error?.kind === "forbidden" ? (
      <Empty icon="lock" title={t("terminal-shellpage.forbidden")} />
    ) : out?.error ? (
      <Empty icon="warning" title={t("terminal-shellpage.open_failed", { computer })} detail={out.error.text} action={retry(onRetryOpen)} />
    ) : null;
  // a wait, said after SAY_MS and with Retry after SLOW_MS: a shell being opened, or (no computer chosen yet, `checking`)
  // the computers being read
  const waiting = (label: string, onRetry: () => void, checking = false) =>
    waited === 2 ? (
      checking ? (
        <Empty icon="machine" title={t("terminal-shellpage.still_checking")} detail={r ? t("terminal-shellpage.still_checking_detail") : undefined} action={retry(onRetry)} />
      ) : (
        <Empty icon="terminal" title={t("terminal-shellpage.still_opening")} detail={computer ? t("terminal-shellpage.still_opening_detail", { computer }) : undefined} action={retry(onRetry)} />
      )
    ) : waited === 1 ? (
      <div className="flex flex-1 items-center justify-center p-6"><Loading label={label} /></div>
    ) : null;

  if (!r) return waiting(t("common.loading"), onRecheck, true);
  switch (r.kind) {
    case "hub_outdated":
      return <Empty icon="terminal" title={t("terminal-shellpage.hub_outdated_title")} detail={t("terminal-shellpage.hub_outdated_detail")} />;
    case "no_computers":
      return (
        <>
          <NoComputers body={t("terminal-shellpage.no_computers_body")} onAdd={adding.open} />
          {adding.dialog}
        </>
      );
    case "none_online":
      return <Empty icon="machine" title={t("terminal-shellpage.none_online_title")} detail={t("terminal-shellpage.none_online_detail")} action={toMachines} />;
    case "none_capable":
      return <Empty icon="machine" title={t("terminal-shellpage.none_capable_title")} detail={t("terminal-shellpage.none_capable_detail")} action={toMachines} />;
    case "pick": {
      const capable = machines.filter((m) => !whyNot(m, listing[m.id]));
      return (
        <Empty
          icon="machine"
          title={t("terminal-shellpage.pick_title")}
          detail={t("terminal-shellpage.pick_detail")}
          action={
            <div className="flex flex-wrap justify-center gap-2">
              {capable.map((m) => (
                // empty-state computer selection button
                <Button key={m.id} icon="machine" onClick={() => onPick(m.id)} className={reach}>
                  {name(m.id)}
                </Button>
              ))}
            </div>
          }
        />
      );
    }
    case "reading":
      return waiting(t("terminal-shellpage.reason_reading"), onRecheck, true);
    case "unknown":
      return <Empty icon="machine" title={t("terminal-shellpage.unknown_title")} detail={t("terminal-shellpage.unknown_detail")} action={toMachines} />;
    case "offline":
      return <Empty icon="machine" title={t("terminal-shellpage.offline_title", { computer })} detail={t("terminal-shellpage.offline_detail")} />;
    case "loading":
      return waiting(t("terminal-shellpage.opening", { computer }), onReload);
    case "error":
      return <Empty icon="warning" title={t("terminal-shellpage.read_failed", { computer })} detail={r.error} action={retry(onReload)} />;
    case "unsupported":
      return r.why === "outdated" ? (
        <Empty icon="machine" title={t("terminal-shellpage.outdated_title", { computer })} detail={t("terminal-shellpage.outdated_detail")} action={toComputer(r.mid)} />
      ) : r.why === "other_engine" ? (
        <Empty icon="machine" title={t("terminal-shellpage.other_engine_title", { computer })} detail={t("terminal-shellpage.other_engine_detail")} action={toComputer(r.mid)} />
      ) : (
        <Empty icon="machine" title={t("terminal-shellpage.no_engine_title", { computer })} detail={t("terminal-shellpage.no_engine_detail")} action={toComputer(r.mid)} />
      );
    case "closed":
      // a new one that failed is said here too, with Retry asking for a new one again
      return failed(r.mid) ?? (
        <Empty icon="terminal" title={t("terminal-shellpage.closed_title")} detail={t("terminal-shellpage.closed_detail", { computer })}
          action={
            // closed-state recovery action to open a terminal
            <Button tone="primary" icon="plus" className={reach} busy={Boolean(out && !out.error && !out.opened)} onClick={onNew}>{t("terminal-shellpage.new")}</Button>
          } />
      );
    case "create":
    case "show":
      return failed(r.mid) ?? waiting(t("terminal-shellpage.opening", { computer }), onRetryOpen);
  }
}

/** The computer the page is on, and the menu of the others: the ones used here first; one that cannot keep a shell
 *  now is listed, not chosen, with the reason. */
function ComputerSwitch({ machines, current, listing, rec, name, onPick, big }: {
  machines: Machine[];
  current?: string;
  listing: Record<string, Listing>;
  rec: HomeRecency;
  name: (id: string) => string;
  onPick: (mid: string) => void;
  big: boolean;
}) {
  const [anchor, setAnchor] = useState<HTMLElement | null>(null);
  if (!machines.length) return null;
  const items: MenuItem[] = byRecency(machines, rec).map((m) => {
    const why = m.id === current ? undefined : whyNot(m, listing[m.id]);
    return { key: m.id, label: name(m.id), icon: "machine", radio: true, checked: m.id === current, disabled: Boolean(why), detail: why, onSelect: () => onPick(m.id) };
  });
  return (
    <>
      {/* host-protected computer switcher in terminal header */}
      <button
        type="button"
        data-shell-switcher
        aria-haspopup="menu"
        aria-expanded={Boolean(anchor)}
        title={t("terminal-shellpage.computer")}
        onClick={(e) => setAnchor(anchor ? null : e.currentTarget)}
        className={cx(
          "touch-hit flex min-w-0 shrink-0 items-center gap-1.5 rounded-control px-2 text-ink-2 transition-colors duration-150 hover:bg-hover hover:text-ink",
          // with none chosen yet there is no strip beside it: room for the whole "Choose a computer"
          big ? cx("h-11 text-meta", current ? "max-w-[40%]" : "max-w-[70%]") : "h-7 max-w-56 text-meta",
          anchor && "bg-hover text-ink",
        )}
      >
        <Icon name="machine" size={big ? 16 : 14} className="shrink-0" />
        <span className="min-w-0 truncate font-medium">{current ? name(current) : t("terminal-shellpage.computer")}</span>
        <Icon name="chevron" size={12} className="shrink-0 text-ink-3" />
      </button>
      {anchor && (
        // computer switcher dropdown menu
        <Menu items={items} anchor={anchor} onClose={() => setAnchor(null)} side={big ? "top" : "bottom"} width={248} header={t("terminal-shellpage.computer")} />
      )}
    </>
  );
}
