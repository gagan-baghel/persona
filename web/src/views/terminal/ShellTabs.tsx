// The Terminal page's strip of tabs (My terminals, `/shell`; docs/web/web.md "Terminal" › Tabs) and what each tab's menu
// does: Rename tab… and Close tab, the node menu's own (lib/node-actions.ts: `tabs/rename`, `tabs/close`), offered only
// where the computer's terminal host does them (`abilities`) and while it is online. The menu opens from a right click
// or the tab's ⋯ with a mouse, a long press with a finger (and a tap on the tab already open), and from the header's ⋯
// for the open tab with any pointer. A new name shows at once and goes back with the hub's words if it refuses; a tab
// closes once the hub says so, asking first when a program other than the shell runs there, and the page then shows the
// next tab, or says the terminal was closed: it never asks the hub for a new shell by itself. The rules are pure in
// lib/home-tabs.ts.
import { useCallback, useEffect, useMemo, useRef, useState, type Dispatch, type MouseEvent, type PointerEvent, type SetStateAction } from "react";
import { t } from "../../i18n";
import { agentName } from "../../lib/agent-kind";
import { errorText } from "../../lib/api";
import { listsTerminal, terminalKey, type HomeListing, type HomeShell } from "../../lib/home-terminal";
import { closeStops, NO_EDITS, nextAfterClose, nextTabName, stripShells, tabKey, tabTerminals, type StripShell, type TabEdits } from "../../lib/home-tabs";
import { askText } from "../../lib/node-ask";
import { defaultNodeDeps, nodeActions, termTabNode, type NodeActionDeps } from "../../lib/node-actions";
import { href, navigate, type Route } from "../../lib/router";
import type { TermSpace } from "../../lib/terminals";
import { usePublicUIPlacements } from "../../lib/ui-placements-client";
import { NARROW, useMedia } from "../../lib/viewport";
import { cx, Menu, Spinner, toast, type MenuItem } from "../../ui/atoms";
import { askConfirm } from "../../ui/confirm";
import { contextMenuProps } from "../../ui/context-menu";
import { Icon } from "../../ui/icons";
import type { MenuAt } from "../../ui/menu-model";
import { useSidewaysRow } from "../../ui/use-sideways-row";
import {
  projectTerminalActions,
  TERMINAL_CLOSE_TAB,
  TERMINAL_RENAME_TAB,
} from "./terminal-actions-placements";

// ── what a tab's menu does ───────────────────────────────

export interface TabActionsInput {
  /** The computer the page is on. */
  mid: string | undefined;
  online: boolean;
  /** Every computer's listing (a close on one computer settles after the page moved to another). */
  listing: Readonly<Record<string, HomeListing | undefined>>;
  /** The home space as the terminal tree has it (its host's abilities, its tabs): the node menu's own tab node. */
  space: TermSpace | undefined;
  /** The home space's shells as the listing has them (lib/home-terminal.ts homeShells). */
  shells: readonly HomeShell[];
  /** The shell on screen. */
  shownId: string | undefined;
  reload: (ids: string[]) => Promise<void>;
  /** The tab on screen was closed: show this shell of it instead (undefined: none is left). */
  onShownClosed: (next: string | undefined) => void;
  /** Terminals of a tab closed here: let go of them (their streams), forget them as the last one used. */
  onClosed: (mid: string, ids: readonly string[]) => void;
  /** Terminals of tabs closed here that a read still lists (`terminalKey`): the page counts them gone already. Kept by
   *  the page, which reads them before it knows which shell is on screen. */
  closed: ReadonlySet<string>;
  setClosed: Dispatch<SetStateAction<ReadonlySet<string>>>;
  /** Terminals closed here that a read no longer lists: gone, as any terminal a read no longer lists. */
  onGone: (keys: readonly string[]) => void;
  /** The hub calls (tests pass their own). */
  deps?: NodeActionDeps;
}

export interface TabActions {
  /** The strip as the user's edits leave it (lib/home-tabs.ts stripShells). */
  shells: StripShell[];
  /** A tab's menu: Rename tab…, Close tab, those its host does; empty when it does neither (or the computer is away). */
  items: (s: StripShell) => MenuItem[];
}

export function useTabActions(input: TabActionsInput): TabActions {
  const { mid, online, listing, space, shells, shownId, reload, onShownClosed, onClosed, closed, setClosed, onGone, deps: given } = input;
  const publicPlacements = usePublicUIPlacements();
  const narrow = useMedia(NARROW);
  const terminalPlacement = useMemo(
    () => projectTerminalActions(publicPlacements, narrow ? "compact" : "regular"),
    [publicPlacements, narrow],
  );
  const [edits, setEdits] = useState<TabEdits>(NO_EDITS);
  // the hub calls; reading the listing again is the page's own (after the answer, so the strip has it)
  const deps = useMemo(() => given ?? defaultNodeDeps(() => {}), [given]);
  const strip = useMemo(() => (mid ? stripShells(shells, mid, edits, closed) : []), [shells, mid, edits, closed]);

  // what a callback reads when the hub answers, not when it was asked (the page may be on another computer by then)
  const now = useRef({ mid, strip, shownId, onShownClosed, onClosed });
  now.current = { mid, strip, shownId, onShownClosed, onClosed };

  // a closed tab's terminals, once a read no longer lists them, are gone as any other (and stop being hidden here: a
  // terminal listed again under the same address later is a new one)
  useEffect(() => {
    const unlisted = [...closed].filter((k) => {
      const [m, id] = k.split("\n");
      const data = listing[m]?.data;
      return Boolean(data && !listsTerminal(data, id));
    });
    if (!unlisted.length) return;
    onGone(unlisted);
    setClosed((s) => {
      const next = new Set(s);
      for (const k of unlisted) next.delete(k);
      return next;
    });
  }, [closed, listing, onGone, setClosed]);

  const nodeOf = useCallback(
    (s: StripShell) => {
      const tab = space?.tabs.find((x) => x.id === s.tabId);
      return mid && space && tab ? termTabNode(mid, space, { ...tab, label: s.label }, online) : undefined;
    },
    [mid, space, online],
  );
  const actionOf = useCallback(
    (s: StripShell, key: "node-rename" | "node-close-tab") => {
      const node = nodeOf(s);
      return node ? nodeActions(node, deps).find((it) => it.key === key) : undefined;
    },
    [nodeOf, deps],
  );

  const rename = useCallback(
    async (s: StripShell) => {
      const item = actionOf(s, "node-rename");
      if (!mid || !item?.rename) return;
      const typed = await askText(t("terminal-shellpage.rename_title"), t("lib-node-actions.tab_name"), s.label);
      const name = nextTabName(typed, s.label);
      if (!name) return;
      const k = tabKey(mid, s.tabId);
      // shown at once; the computer keeps the name, and the next listing says it
      setEdits((e) => ({ ...e, names: { ...e.names, [k]: name } }));
      const settle = () =>
        setEdits((e) => {
          if (e.names[k] !== name) return e;
          const { [k]: _sent, ...names } = e.names;
          return { ...e, names };
        });
      try {
        await item.rename.commit(name);
      } catch (e) {
        settle(); // back to the name the computer has
        toast(e instanceof Error ? e.message : errorText(e), "error");
        return;
      }
      await reload([mid]).catch(() => {});
      settle();
    },
    [actionOf, mid, reload],
  );

  const close = useCallback(
    async (s: StripShell) => {
      const item = actionOf(s, "node-close-tab");
      if (!mid || !item) return;
      const k = tabKey(mid, s.tabId);
      const data = listing[mid]?.data;
      const stops = closeStops(data, s.tabId);
      if (stops) {
        // an Agent by the name the app gives it ("Claude Code"), another program by its own ("npm")
        const program = "agent" in stops ? agentName(stops.agent) : stops.program;
        const ok = await askConfirm({
          title: t("terminal-shellpage.close_title", { name: s.label || t("sidebar.nav_shell") }),
          message: program ? t("terminal-shellpage.close_running", { program }) : t("terminal-shellpage.close_running_unknown"),
          confirmLabel: t("lib-node-actions.close_tab"),
          destructive: true,
        });
        if (!ok) return;
      }
      const ids = tabTerminals(data, s.tabId);
      if (!ids.includes(s.id)) ids.push(s.id);
      setEdits((e) => ({ ...e, closing: new Set(e.closing).add(k) }));
      try {
        await item.onSelect();
        const at = now.current;
        // the tab on screen, still on this computer (terminal ids are numbered per computer: another's may read the
        // same): the next one, picked from the strip as it is now (no other tab on its way out)
        if (at.mid === mid && at.shownId && ids.includes(at.shownId)) at.onShownClosed(nextAfterClose(at.strip.filter((x) => x.tabId === s.tabId || !x.closing), s.tabId));
        setClosed((c) => {
          const next = new Set(c);
          for (const id of ids) next.add(terminalKey(mid, id));
          return next;
        });
        at.onClosed(mid, ids);
        void reload([mid]).catch(() => {});
      } catch (e) {
        toast(e instanceof Error ? e.message : errorText(e), "error");
      } finally {
        setEdits((e) => {
          const closing = new Set(e.closing);
          closing.delete(k);
          return { ...e, closing };
        });
      }
    },
    [actionOf, listing, mid, reload, setClosed],
  );

  const items = useCallback(
    (s: StripShell): MenuItem[] => {
      const out: MenuItem[] = [];
      const vis = terminalPlacement.visibility;
      for (const id of terminalPlacement.order) {
        if (id === TERMINAL_RENAME_TAB && vis[TERMINAL_RENAME_TAB] !== "hidden" && actionOf(s, "node-rename")) {
          out.push(
            // projected core/terminal.rename-tab row
            { key: "shell-tab-rename", label: t("terminal-shellpage.rename_tab"), icon: "pencil", accel: "r", disabled: s.closing, onSelect: () => void rename(s) },
          );
        } else if (id === TERMINAL_CLOSE_TAB && vis[TERMINAL_CLOSE_TAB] !== "hidden" && actionOf(s, "node-close-tab")) {
          out.push(
            // projected core/terminal.close-tab row
            { key: "shell-tab-close", label: t("lib-node-actions.close_tab"), icon: "x", danger: true, divider: out.length > 0, disabled: s.closing, onSelect: () => void close(s) },
          );
        }
      }
      return out;
    },
    [terminalPlacement, actionOf, rename, close],
  );

  return { shells: strip, items };
}

// ── the strip ────────────────────────────────────────────

/** A finger held this long on a tab opens its menu (the app's long press, views/shell/chat/MessageActions.tsx). */
const HOLD_MS = 450;
/** A finger that moves this far scrolls the strip instead. */
const SLOP_PX = 8;

/** A tab, or the shell picked in the strip: in place (the strip is tabs, not pages); a modified click opens it elsewhere. */
function goInPlace(e: MouseEvent, to: Route) {
  if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
  e.preventDefault();
  navigate(to, true);
}

/** My terminals: the home space's shells as tabs ("<number> <name>"), one on its way, and each tab's menu. */
export function Strip({ mid, shells, shownId, pending, big, fine, items }: {
  mid?: string;
  shells: StripShell[];
  shownId?: string;
  pending: boolean;
  /** The bottom bar's size (a touch screen): 44 px tabs. */
  big: boolean;
  /** A mouse: each tab has a ⋯ (the open one always, the others on hover); a finger long-presses a tab instead, or taps
   *  the one already open. */
  fine: boolean;
  items: (s: StripShell) => MenuItem[];
}) {
  const ref = useRef<HTMLElement>(null);
  const row = useSidewaysRow({ ref });
  const [menu, setMenu] = useState<{ id: string; at: MenuAt } | null>(null);
  const press = useRef<{ id: string; x: number; y: number; timer: ReturnType<typeof setTimeout> } | null>(null);
  // when a long press opened a menu: the lift's click and the browser's own contextmenu after it do nothing more
  const held = useRef(0);
  // the tab on screen is scrolled into the strip
  useEffect(() => {
    ref.current?.querySelector('[aria-current="page"]')?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [shownId, shells.length]);
  useEffect(() => () => clearTimeout(press.current?.timer), []);
  const shown = menu ? shells.find((s) => s.id === menu.id) : undefined;
  const menuItems = shown ? items(shown) : [];
  // the menu goes with its tab (closed, gone) or once nothing in it can be chosen
  useEffect(() => {
    if (menu && !menuItems.length) setMenu(null);
  }, [menu, menuItems.length]);

  const cancel = () => {
    clearTimeout(press.current?.timer);
    press.current = null;
  };
  const open = (s: StripShell, at: MenuAt) => items(s).length > 0 && setMenu({ id: s.id, at });

  return (
    <nav ref={row} aria-label={t("lib-terminals.my_terminals")} className="flex min-w-0 flex-1 items-center gap-1 self-stretch overflow-x-auto [scrollbar-width:none]">
      {mid && shells.map((s) => {
        const on = s.id === shownId;
        const to: Route = { name: "shell", mid, id: s.id };
        const name = s.label || t("sidebar.nav_shell");
        const has = !s.closing && items(s).length > 0;
        const context = contextMenuProps((at) => {
          if (Date.now() - held.current < 1000) return; // the long press opened it already
          open(s, at);
        });
        return (
          <div
            key={s.id}
            data-shell-tab={s.tabId}
            aria-busy={s.closing || undefined}
            {...(has ? context : {})}
            onPointerDown={(e: PointerEvent<HTMLElement>) => {
              if (e.pointerType !== "touch" || !has) return;
              cancel();
              const el = e.currentTarget;
              press.current = { id: s.id, x: e.clientX, y: e.clientY, timer: setTimeout(() => {
                press.current = null;
                held.current = Date.now();
                open(s, { anchor: el });
              }, HOLD_MS) };
            }}
            onPointerMove={(e) => {
              const p = press.current;
              if (p && Math.hypot(e.clientX - p.x, e.clientY - p.y) > SLOP_PX) cancel();
            }}
            onPointerUp={cancel}
            onPointerCancel={cancel}
            onClickCapture={(e) => {
              if (Date.now() - held.current < 1000) {
                e.preventDefault();
                e.stopPropagation();
              }
            }}
            className={cx(
              "group/tab flex shrink-0 items-center rounded-chip transition-[background-color,color,opacity] duration-150",
              big ? "h-11" : "h-7",
              on ? "bg-surface font-medium text-ink shadow-btn" : "text-ink-2 hover:bg-hover hover:text-ink",
              s.closing && "opacity-50",
              menu?.id === s.id && !on && "bg-hover text-ink",
            )}
          >
            <a
              href={href(to)}
              onClick={(e) => {
                // a finger on the open tab: its menu (it is open already); anything else goes to the tab
                if (on && !fine && has && e.button === 0) {
                  e.preventDefault();
                  open(s, { anchor: e.currentTarget.parentElement ?? e.currentTarget });
                  return;
                }
                goInPlace(e, to);
              }}
              aria-current={on ? "page" : undefined}
              aria-haspopup={on && !fine && has ? "menu" : undefined}
              title={s.title || undefined}
              className={cx(
                // touch-hit: a 44 px reach for a finger where the tab is the header's size (a phone on its side); a long
                // press is the menu's, not the browser's (its link preview, a text selection)
                "touch-hit flex h-full items-center gap-1.5 whitespace-nowrap select-none [-webkit-touch-callout:none]",
                big ? "px-3 text-meta" : "px-2 text-label",
                fine && has && "pr-1",
              )}
            >
              {s.number !== undefined && <span className="font-mono text-ink-3 tabular-nums">{s.number}</span>}
              <span className="max-w-40 truncate">{name}</span>
              {s.closing && <Spinner size={11} />}
              {/* a finger's hint that the open tab has a menu: a tap on it opens it */}
              {on && !fine && has && <Icon name="more" size={big ? 15 : 13} className="shrink-0 text-ink-3" />}
            </a>
            {fine && has && (
              // opens governed shell tab actions menu
              <button
                type="button"
                aria-haspopup="menu"
                aria-expanded={menu?.id === s.id}
                aria-label={t("terminal-shellpage.tab_actions", { name })}
                title={t("terminal-shellpage.tab_actions", { name })}
                onClick={(e) => (menu?.id === s.id ? setMenu(null) : open(s, { anchor: e.currentTarget.parentElement ?? e.currentTarget }))}
                className={cx(
                  "mr-1 flex size-5 shrink-0 items-center justify-center rounded-chip text-ink-3 transition-[opacity,background-color,color] duration-150 hover:bg-hover hover:text-ink focus-visible:opacity-100",
                  on || menu?.id === s.id ? "opacity-100" : "opacity-0 group-hover/tab:opacity-100",
                )}
              >
                <Icon name="more" size={13} />
              </button>
            )}
          </div>
        );
      })}
      {pending && (
        <span role="status" className={cx("flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-chip text-ink-3", big ? "h-11 px-3 text-meta" : "h-7 px-2 text-label")}>
          <Spinner size={11} />
          {t("terminal-shellpage.opening_tab")}
        </span>
      )}
      {menu && shown && menuItems.length > 0 && (
        // dropdown container for governed shell tab actions
        <Menu
          items={menuItems}
          anchor={menu.at.anchor ?? null}
          point={menu.at.point}
          side={big ? "top" : "bottom"}
          width={208}
          header={shown.label || t("sidebar.nav_shell")}
          headerAsWritten
          onClose={() => setMenu(null)}
        />
      )}
    </nav>
  );
}
