import { useEffect, useSyncExternalStore } from "react";
import type { AgentSession } from "../lib/agents";
import { subscribeRoute } from "../lib/router";
import type { draftLine } from "../lib/row-line";
import type { Session } from "../lib/types";
import { publicPlacementsSnapshot, usePublicUIPlacements } from "../lib/ui-placements-client";
import { NARROW, useMedia } from "../lib/viewport";
import { isContextKey } from "../ui/menu-model";
import { lazyOverlay } from "./LazyOverlay";
import { projectSidebarConversations } from "./sidebar-placements";

export type RowHoverDetail = { title: string } & (
  | { session: Session; titleDetail?: string; draft?: ReturnType<typeof draftLine>; working?: boolean; tab?: string; directionId?: string }
  | { agent: AgentSession }
);
export type RowHover = { row: HTMLElement; sidebar: HTMLElement; detail: RowHoverDetail };

const Card = lazyOverlay(() => import("./SidebarRowHoverCard").then((m) => m.default));
const listeners = new Set<() => void>();
let open: RowHover | null = null;
let anchor: HTMLElement | null = null;
let stop: (() => void) | undefined;

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}
const snapshot = () => open;

/** Closes the card (and one about to open): an overlay opening beside the rows (ConversationGroupEditor). */
export function dismissRowHover() {
  dismiss();
}

function dismiss() {
  stop?.();
  stop = undefined;
  anchor = null;
  if (!open) return;
  open = null;
  listeners.forEach((listener) => listener());
}

export function sidebarRowHover(read: () => RowHoverDetail) {
  return {
    onPointerEnter(e: React.PointerEvent<HTMLElement>) {
      const row = e.currentTarget;
      const sidebar = row.closest<HTMLElement>("[data-sidebar-root]");
      if (!sidebar || sidebar.dataset.sidebarHoverCard === "off" || e.pointerType === "touch" || e.buttons) return;
      const formFactor = window.matchMedia?.(NARROW)?.matches ? "compact" : "regular";
      if (!projectSidebarConversations(publicPlacementsSnapshot(), formFactor).showHoverCard) return;
      const media = window.matchMedia?.("(hover: hover) and (pointer: fine)");
      if (!media?.matches) return;
      dismiss();
      anchor = row;

      const controller = new AbortController();
      const { signal } = controller;
      const capture = { capture: true, signal };
      for (const event of ["pointerdown", "click", "contextmenu"]) window.addEventListener(event, dismiss, capture);
      sidebar.addEventListener("scroll", dismiss, capture);
      window.addEventListener("resize", dismiss, { signal });
      window.addEventListener("keydown", (event) => {
        if (event.key === "Escape" || isContextKey(event)) dismiss();
      }, capture);
      media.addEventListener("change", dismiss, { signal });
      const unroute = subscribeRoute(dismiss);
      const timer = window.setTimeout(() => {
        // not over a group's editor beside the rows (#25940), which may have opened after the pointer came in
        if (!row.isConnected || !media.matches || document.querySelector("[data-conversation-group-editor]")) return dismiss();
        open = { row, sidebar, detail: read() };
        listeners.forEach((listener) => listener());
      }, 250);
      stop = () => {
        window.clearTimeout(timer);
        controller.abort();
        unroute();
      };
    },
    onPointerLeave(e: React.PointerEvent<HTMLElement>) {
      if (anchor === e.currentTarget) dismiss();
    },
  };
}

/** The only hover subscriber. The lazy import runs after a dwell leaves an open card. */
export function SidebarRowHoverHost() {
  const hover = useSyncExternalStore(subscribe, snapshot, () => null);
  const placements = usePublicUIPlacements();
  const narrow = useMedia(NARROW);
  const enabled = projectSidebarConversations(placements, narrow ? "compact" : "regular").showHoverCard;
  useEffect(() => {
    if (!enabled) dismiss();
  }, [enabled]);
  useEffect(() => dismiss, []);
  return enabled && hover ? <Card hover={hover} onClose={dismiss} /> : null;
}
