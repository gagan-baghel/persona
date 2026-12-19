// Where a group of the sidebar's Agents block starts, for Forward to's order (lib/sidebar-order.ts): its heading and
// every Agent it holds, folded or not. Only inside the block (SidebarOrderScope, which the block provides): the same
// trees drawn elsewhere note nothing. No box: a hidden mark, as WindowedRows' parts have, so no gap or rule moves.
import { createContext, useContext, useLayoutEffect, useMemo, useRef } from "react";
import { dropMark, noteMark } from "../lib/sidebar-order";
import type { Session } from "../lib/types";

/** Inside the sidebar's Agents block (Sidebar.tsx AgentsBlock). */
export const SidebarOrderScope = createContext(false);

const NONE: readonly Session[] = [];

export function SidebarOrderMark(props: { title?: string; sessions?: readonly Session[] }) {
  return useContext(SidebarOrderScope) ? <Mark {...props} /> : null;
}

function Mark({ title = "", sessions = NONE }: { title?: string; sessions?: readonly Session[] }) {
  const el = useRef<HTMLSpanElement>(null);
  const keys = useMemo(() => sessions.map((s) => `${s.machine_id}/${s.session_id}`), [sessions]);
  useLayoutEffect(() => {
    if (el.current) noteMark(el.current, title, keys);
  }, [title, keys]);
  // the order is read as the mark goes, its block's elements still in the page (a layout effect's cleanup runs before
  // React takes them out)
  useLayoutEffect(() => {
    const mark = el.current;
    return () => {
      if (mark) dropMark(mark);
    };
  }, []);
  return <span ref={el} hidden data-sidebar-order-mark />;
}
