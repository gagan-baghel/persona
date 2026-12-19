// The sidebar's pages as a list in groups, as Lark arranges its own (the owner's choice, 2026-12-01: P-D1..P-D4): the
// everyday pages on top (Overview, Inbox, To-dos), the user's own groups and the extensions' under their titles, and
// every other page under More, folded. A page's right-click (⋯ on touch, the menu key) moves it up or down in its group,
// or to another group, a new one, More or the top, and resets the arrangement (with Undo); a group's renames or deletes
// it. With a mouse, a trackpad or a pen a page is dragged (#24252): onto another page it lands beside it, in that page's
// group; onto a group's heading (More's, folded or not) it goes first in that group. The arrangement is the hub's
// navigation `pages` (lib/sidebar-pages.ts), so every device shows the same; each move is one change.
import { memo, useRef, useState } from "react";
import { t } from "../i18n";
import { chosen, getSidebarPrefs, placePage, removePageGroup, resetSidebarPrefs, undoSidebarReset, type PageSection } from "../lib/sidebar-pages";
import { useFolded } from "../lib/use-folded";
import { useFinePointer } from "../lib/viewport";
import { Collapse, Menu, SidebarFoldChevron, toast, type MenuItem } from "../ui/atoms";
import { contextMenuProps } from "../ui/context-menu";
import type { MenuAt } from "../ui/menu-model";
import { lazyDialog } from "./LazyOverlay";
import { pageLabel, type GoFn, type NavPage, type RegFn } from "./SidebarParts";
import { NavRow } from "./shell/navigation/SidebarRows";

const PageGroupNameDialog = lazyDialog(() => import("./PageGroupNameDialog").then((m) => m.PageGroupNameDialog));

export const MORE_GROUP = "more";

export type PageArrangement = { top: NavPage[]; groups: PageSection<NavPage>[]; more: NavPage[]; ids: string[]; keys: string[] };

/** The list as drawn: `top` (the Pages group from `arrangeSections`), the other groups in their order (a user's own
 *  even while empty, so a page can be moved into it), then More (every page not in the list, in the user's order).
 *  `ids`: every group's id in order, for the group operations; `keys`: every page in the user's order (`arrangeSections`'
 *  `keys`), for the moves. */
export function arrangePageList(sections: PageSection<NavPage>[], more: NavPage[], keys?: string[]): PageArrangement {
  return {
    top: sections.find((g) => !g.id)?.pages ?? [],
    groups: sections.filter((g) => g.id && (g.pages.length > 0 || g.id.startsWith("u:"))),
    more,
    ids: sections.map((g) => g.id),
    keys: keys ?? [...sections.flatMap((g) => g.pages), ...more].map((p) => p.k),
  };
}

/** The pages of group `id` as drawn (`""` the top, `MORE_GROUP` More). */
const pagesOf = (list: PageArrangement, id: string) => (id === MORE_GROUP ? list.more : id ? list.groups.find((g) => g.id === id)?.pages ?? [] : list.top);

/** Moves page `k` beside page `near` (`after` it or before), into `near`'s group if that is another; or into group
 *  `to` (`MORE_GROUP`: under More), `first` there or where the order puts it. One change, none when it stays put. */
export function movePageIn(list: PageArrangement, k: string, place: { near?: string; after?: boolean; to?: string; first?: boolean }) {
  const from = groupIn(list, k);
  const to = place.near !== undefined ? groupIn(list, place.near) : place.to ?? from;
  const near = place.near ?? (place.first ? pagesOf(list, to).find((p) => p.k !== k)?.k : undefined);
  placePage(list.keys, k, {
    near,
    after: place.near !== undefined && place.after,
    ...(to === from ? {} : { group: to === MORE_GROUP ? null : to }),
  });
}

/** The group page `k` is drawn in: `MORE_GROUP`, a group's id, or `""` the top. */
const groupIn = (list: PageArrangement, k: string) => (list.more.some((p) => p.k === k) ? MORE_GROUP : list.groups.find((g) => g.pages.some((p) => p.k === k))?.id ?? "");

/** Back to the default arrangement, with Undo in the notice (never over a newer arrangement made meanwhile). */
export function resetPagesWithUndo() {
  const before = resetSidebarPrefs();
  toast(t("sidebar.pages_reset_done"), "info", {
    label: t("sidebar.pages_reset_undo"),
    run: () => {
      if (!undoSidebarReset(before)) toast(t("sidebar.pages_reset_undo_stale"), "info");
    },
  });
}

/** Where a dragged page would land: beside page `over` (after it or before), or first in the group whose heading it is
 *  over (`heading`). */
type PageDrop = { k: string; over?: string; after?: boolean; heading?: string };

/** The 2 px line where a dragged page lands, as the Pinned Agents' (views/shell/navigation/Sidebar.tsx PinnedRows; inline: no class for
 *  the first screen's CSS). */
const DROP_LINE = { position: "absolute", left: 8, right: 8, height: 2, borderRadius: 1, background: "var(--color-accent)", zIndex: 30, pointerEvents: "none" } as const;

/** Whether a group of the list is open: More starts folded, the others open; each kept with the sidebar's folds. */
export function usePageGroupOpen(id: string, holds = false): [boolean, () => void] {
  const [folded, toggle] = useFolded(`pages:${id}`, id === MORE_GROUP, { all: false, holds });
  return [!folded, toggle];
}

/** Whether a group is open as the open sidebar left it (read where a hook per group cannot be: the rail), More folded
 *  until opened. */
export function pageGroupOpen(id: string): boolean {
  let stored: string | null = null;
  try { stored = localStorage.getItem(`fold:pages:${id}`); } catch { /* storage off: the default */ }
  return stored === null ? id !== MORE_GROUP : stored !== "1";
}

/** The rail's runs of icons, a line between them (P-D4): the top, then each open group; a folded group's pages and More
 *  (folded) wait behind the rail's More. */
export function railPageRuns(list: PageArrangement): { runs: NavPage[][]; tucked: NavPage[] } {
  const runs: NavPage[][] = [list.top];
  const tucked: NavPage[] = [];
  for (const g of list.groups) {
    if (pageGroupOpen(g.id)) runs.push(g.pages);
    else tucked.push(...g.pages);
  }
  if (pageGroupOpen(MORE_GROUP)) runs.push(list.more);
  else tucked.push(...list.more);
  return { runs: runs.filter((r) => r.length > 0), tucked };
}

type Naming = { mode: "new"; page?: string } | { mode: "rename"; id: string; title: string };
type OpenMenu = { at: MenuAt; items: MenuItem[]; header?: string };

// Every sessions push re-renders the sidebar: memoized (its props are stable: the list is memoized on the pages and
// the arrangement), and each row keeps one menu function for its life, so a push renders no page row again (NavRow's
// sameProps) and a badge renders only its own row.
export const SidebarPageList = memo(function SidebarPageList({ list, reg, hover, activeKey, go }: { list: PageArrangement; reg: RegFn; hover: (k: string | null) => void; activeKey: string; go: GoFn }) {
  const [menu, setMenu] = useState<OpenMenu | null>(null);
  const [naming, setNaming] = useState<Naming | null>(null);
  const [drop, setDrop] = useState<PageDrop | null>(null);
  // a mouse, a trackpad or a pen drags a page; a finger scrolls the list and moves a page from its menu
  const movable = useFinePointer();
  const latest = useRef(list);
  latest.current = list;
  const openPageMenu = (k: string, at: MenuAt) => {
    const now = latest.current;
    const p = [...now.top, ...now.groups.flatMap((g) => g.pages), ...now.more].find((x) => x.k === k);
    if (!p) return;
    const here = groupIn(now, k);
    const mates = pagesOf(now, here);
    const i = mates.findIndex((x) => x.k === k);
    const to = (id: string, label: string): MenuItem => ({ key: `to:${id}`, label, checked: here === id, onSelect: () => movePageIn(latest.current, k, { to: id }) });
    // up and down within its group (the keyboard's and a screen reader's way to do what a drag does)
    const step = (by: -1 | 1) => () => {
      const next = pagesOf(latest.current, here)[i + by];
      if (next) movePageIn(latest.current, k, { near: next.k, after: by > 0 });
    };
    setMenu({
      at,
      header: p.label,
      items: [
        { key: "move-up", label: t("sidebar.move_page_up"), icon: "up", disabled: i <= 0, onSelect: step(-1) },
        { key: "move-down", label: t("sidebar.move_page_down"), icon: "arrowDown", disabled: i < 0 || i >= mates.length - 1, onSelect: step(1) },
        {
          key: "move",
          label: t("sidebar.move_page_to_group"),
          icon: "arrowRight",
          onSelect: () => {},
          children: [
            { key: "new", label: t("sidebar.new_page_group"), icon: "plus", onSelect: () => setNaming({ mode: "new", page: k }) },
            ...now.groups.map((g) => to(g.id, g.title ?? g.id)),
            to(MORE_GROUP, t("sidebar.more_pages")),
            to("", t("sidebar.pages_top")),
          ],
        },
        ...(chosen(getSidebarPrefs()) ? [{ key: "reset", label: t("sidebar.pages_reset"), icon: "undo" as const, divider: true, onSelect: resetPagesWithUndo }] : []),
      ],
    });
  };
  // a drag: the page lifts (half faded), a line shows where it lands, the drop moves it (Escape or a drop elsewhere: nothing)
  const finish = () => setDrop(null);
  const land = (d: PageDrop | null) => {
    if (d?.over !== undefined && d.over !== d.k) movePageIn(latest.current, d.k, { near: d.over, after: d.after });
    else if (d?.heading !== undefined) movePageIn(latest.current, d.k, { to: d.heading, first: true });
  };
  const dragRow = (k: string) => ({
    draggable: true,
    onDragStart: (e: React.DragEvent) => {
      e.dataTransfer.effectAllowed = "move";
      e.dataTransfer.setData("text/plain", k);
      setDrop({ k });
    },
    onDragOver: (e: React.DragEvent) => {
      if (!drop) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = "move";
      const box = e.currentTarget.getBoundingClientRect();
      const after = e.clientY > box.top + box.height / 2;
      if (drop.over !== k || drop.after !== after) setDrop({ k: drop.k, over: k, after });
    },
    onDrop: (e: React.DragEvent) => {
      e.preventDefault();
      land(drop);
      finish();
    },
    onDragEnd: finish,
  });
  const dragHeading = (id: string) => ({
    onDragOver: (e: React.DragEvent) => {
      if (!drop) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = "move";
      if (drop.heading !== id) setDrop({ k: drop.k, heading: id });
    },
    onDrop: (e: React.DragEvent) => {
      e.preventDefault();
      land(drop);
      finish();
    },
  });
  const menus = useRef(new Map<string, (at: MenuAt) => void>());
  const pageMenu = (k: string) => {
    let open = menus.current.get(k);
    if (!open) {
      open = (at: MenuAt) => openPageMenu(k, at);
      menus.current.set(k, open);
    }
    return open;
  };
  const groupMenu = (g: PageSection<NavPage>) => (at: MenuAt) => setMenu({
    at,
    header: g.title,
    items: [
      { key: "rename", label: t("sidebar.rename_page_group"), icon: "pencil", onSelect: () => setNaming({ mode: "rename", id: g.id, title: g.title ?? "" }) },
      { key: "delete", label: t("sidebar.delete_group"), icon: "trash", danger: true, onSelect: () => removePageGroup(g.id) },
    ],
  });
  const navRow = (p: NavPage) => <NavRow key={p.k} {...p} reg={reg} hover={hover} active={activeKey === p.k} go={go} onMenu={pageMenu(p.k)} menuLabel={t("sidebar.page_actions", { name: p.label })} />;
  const row = (p: NavPage) => {
    if (!movable) return navRow(p);
    const line = drop?.over === p.k && drop.k !== p.k ? drop.after : undefined;
    return (
      <div key={p.k} data-page-row={p.k} {...dragRow(p.k)} style={{ position: "relative", opacity: drop?.k === p.k ? 0.5 : undefined }}>
        {line !== undefined && <span aria-hidden data-page-drop-line style={{ ...DROP_LINE, [line ? "bottom" : "top"]: -1.5 }} />}
        {navRow(p)}
      </div>
    );
  };
  const heading = (id: string) => (movable && drop ? { drop: dragHeading(id), landing: drop.heading === id } : undefined);
  return (
    <div data-page-list className="mb-1 flex flex-col gap-px">
      {list.top.map(row)}
      {list.groups.map((g) => (
        <PageFold key={g.id} id={g.id} title={g.title ?? g.id} pages={g.pages} activeKey={activeKey} onMenu={groupMenu(g)} drag={heading(g.id)}>{g.pages.map(row)}</PageFold>
      ))}
      {list.more.length > 0 && <PageFold id={MORE_GROUP} title={t("sidebar.more_pages")} pages={list.more} activeKey={activeKey} drag={heading(MORE_GROUP)}>{list.more.map(row)}</PageFold>}
      {menu && <Menu anchor={menu.at.anchor ?? null} point={menu.at.point} onClose={() => setMenu(null)} width={208} header={menu.header} headerAsWritten items={menu.items} />}
      {naming && (
        <PageGroupNameDialog
          open
          onClose={() => setNaming(null)}
          ids={list.ids}
          initial={naming.mode === "rename" ? naming.title : ""}
          rename={naming.mode === "rename" ? naming.id : undefined}
          page={naming.mode === "new" ? naming.page : undefined}
        />
      )}
    </div>
  );
});

/** A group's heading (chevron, title, the counts it hides while folded) and its pages, a step in as in Lark. While a
 *  page is dragged (`drag`) the heading takes it, first in the group, the line under the heading. */
function PageFold({ id, title, pages, activeKey, onMenu, drag, children }: { id: string; title: string; pages: NavPage[]; activeKey: string; onMenu?: (at: MenuAt) => void; drag?: { drop: React.HTMLAttributes<HTMLElement>; landing: boolean }; children: React.ReactNode }) {
  const [open, toggle] = usePageGroupOpen(id, pages.some((p) => p.k === activeKey));
  const waiting = open ? 0 : pages.reduce((n, p) => n + (typeof p.badge === "number" ? p.badge : 0), 0);
  const waitingLabel = pages.filter((p) => typeof p.badge === "number").map(pageLabel).join(t("sidebar.list_separator"));
  return (
    // the pages fold as every sidebar group does (Section: Collapse sidebarFold, the chevron on the same timing); the
    // 1 px between rows lives inside the fold, so a folded group leaves no gap under its heading
    <div data-page-group={id} className="flex flex-col">
      <button
        type="button"
        aria-expanded={open}
        onClick={toggle}
        {...(onMenu ? contextMenuProps((at) => onMenu(at)) : {})}
        {...drag?.drop}
        style={drag ? { position: "relative" } : undefined}
        className="flex min-w-0 items-center gap-2 rounded-row px-2 sidebar-row text-left text-meta text-ink-2 hover:bg-hover hover:text-ink [@media(pointer:coarse)]:min-h-11"
      >
        <span aria-hidden className="flex size-4 shrink-0 items-center justify-center text-ink-3">
          <SidebarFoldChevron open={open} size={11} stroke={2.2} />
        </span>
        <span className="min-w-0 flex-1 truncate font-medium">{title}</span>
        {waiting > 0 && <span title={waitingLabel} className="shrink-0 text-label font-semibold text-status-needs-ink tabular-nums"><span aria-hidden>{waiting}</span><span className="sr-only">{waitingLabel}</span></span>}
        {drag?.landing && <span aria-hidden data-page-drop-line style={{ ...DROP_LINE, bottom: -1.5 }} />}
      </button>
      <Collapse open={open} sidebarFold>
        <div className="flex flex-col gap-px pt-px pl-3" inert={!open || undefined}>{children}</div>
      </Collapse>
    </div>
  );
}
