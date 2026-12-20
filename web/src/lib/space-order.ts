// The Agents list's space order as the hub works it out (#19150, feature `sessions_space_order`, docs/protocol/agent-states.md
// "Space order"): the iPhone's rule computed once by the manager, so every client orders a computer's spaces the same.
// The hub sends it on its paged sessions list (`with_space_order=1`, over all of a computer's rows, not the page), so one
// one-row page reads it, again after the list changes (debounced) and at once on a hint that only the order moved
// (`sessions_list` with `space_order: true`: a pin changes no row). An older hub has no feature: nothing is read and the
// sidebar keeps its own order. While the Agents list (runtimeAgents) is loaded, the order rides on that list's own reads
// (SessionList.setRider): the hub works it out from the computers a read covers, not its filters or page
// (hub/sessions_space_order.go), so the list's read after a change brings it and this module reads only on connect, for
// an order-only hint (the list's revision did not move, so the list does not read) and when the list is not loaded.
import { useEffect, useMemo, useSyncExternalStore } from "react";
import { api } from "./api";
import { afterFirstMessages } from "./first-screen-gate";
import { getState, onHubEvent, useStore } from "./store";
import { runtimeAgents, supportsPagedAgents } from "./runtime-list";
import type { PageRider } from "./session-list";

export const SESSIONS_SPACE_ORDER_FEATURE = "sessions_space_order";
type SpaceRef = { machine_id: string; id: string };

let order: readonly SpaceRef[] | null = null;
let users = 0;
let timer: ReturnType<typeof setTimeout> | undefined;
let reading = false;
let again = false;
const listeners = new Set<() => void>();
const changed = () => listeners.forEach((l) => l());

async function read() {
  if (reading) { again = true; return; }
  reading = true;
  try {
    const r = await api<{ space_order?: SpaceRef[] }>("/sessions?agents_only=1&summary=1&limit=1&with_space_order=1");
    if (Array.isArray(r.space_order)) {
      order = r.space_order;
      changed();
    }
  } catch {
    // the sidebar keeps its own order until the next read
  } finally {
    reading = false;
    if (again) { again = false; void read(); }
  }
}

const rider: PageRider = {
  query: () => ({ with_space_order: "1" }),
  take: (page) => {
    if (!users || !Array.isArray(page.space_order)) return;
    order = page.space_order as SpaceRef[];
    changed();
  },
};

/** Whether the Agents list reads after the next list hint (store.ts invalidates it), bringing the order. */
function riding() {
  const list = runtimeAgents.getSnapshot();
  return supportsPagedAgents(getState().features) && list.loaded && list.error === null && list.supported !== false;
}

/** A read after the list changed: one for a burst of hints; `now` for an order-only hint. */
function schedule(now = false, listHint = false) {
  if (!users || !getState().features.includes(SESSIONS_SPACE_ORDER_FEATURE)) return;
  if (listHint && !now && riding()) return;
  clearTimeout(timer);
  timer = setTimeout(() => void read(), now ? 0 : 1500);
}

let stop: () => void;
function start() {
  let dead = false;
  let offEvents: (() => void)[] = [];
  // The initial read already covers any hints that came in while the transcript was loading.
  void afterFirstMessages().then(() => {
    if (dead) return;
    runtimeAgents.setRider(rider);
    offEvents = [
      onHubEvent("sessions_list", (msg) => schedule((msg as { space_order?: boolean } | undefined)?.space_order === true, true)),
      onHubEvent("sessions_delta", () => schedule()),
      onHubEvent("hello", () => schedule(true)),
    ];
    schedule(true);
  });
  return () => {
    dead = true;
    runtimeAgents.setRider(undefined);
    offEvents.forEach((off) => off());
    clearTimeout(timer);
  };
}

function subscribe(l: () => void) {
  listeners.add(l);
  return () => { listeners.delete(l); };
}

/** The hub's order of the spaces as `machine/id` → place, null while it is not read or the hub has none. `on`: whether
 *  the list is ordered by priority (the order is the priority rule's; the other orders do not read it). */
export function useSpaceOrder(on: boolean): ReadonlyMap<string, number> | null {
  const has = useStore((s) => s.features.includes(SESSIONS_SPACE_ORDER_FEATURE));
  const active = on && has;
  useEffect(() => {
    if (!active) return;
    if (users++ === 0) stop = start();
    return () => { if (--users === 0) stop(); };
  }, [active]);
  const list = useSyncExternalStore(subscribe, () => order, () => null);
  return useMemo(() => (active && list ? new Map(list.map((x, i) => [`${x.machine_id}/${x.id}`, i])) : null), [active, list]);
}
