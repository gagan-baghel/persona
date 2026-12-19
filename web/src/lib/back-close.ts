// Phone overlays have one same-address history entry per visible level (#1996, #11643).
import { useEffect, useRef } from "react";

const KEY = "personaOverlay";
const DEPTH = "personaOverlayDepth";
/** The address the overlay stack opened on: the base entry under it has this URL (see settleOverlayEntry). */
const AT = "personaOverlayAt";
/** How long one Back traversal may take to land before waiting callers continue anyway. */
const BACK_MS = 500;

type State = Record<string, unknown>;
type Close = (navigating?: boolean) => void;
type Slot = { id: string; close?: Close };

let next = 0;
let slots: Slot[] = [];
let timer: ReturnType<typeof setTimeout> | undefined;
let moving = false;
let navigation: (() => void) | undefined;
let replaced: { url: string; origin: string; state: State | null } | undefined;

/** The state an overlay's entry carries (kept apart from whatever the page's state is). */
export function overlayState(base: unknown, id: string): State {
  return { ...(base && typeof base === "object" ? (base as State) : {}), [KEY]: id };
}

/** Whether `state` is an open overlay's entry (any overlay's). */
export function onOverlayEntry(state: unknown = typeof history !== "undefined" ? history.state : null): boolean {
  return Boolean(state && typeof state === "object" && typeof (state as State)[KEY] === "string");
}

/** How many overlay entries are stacked at `state`; entries written before the depth field count as one. */
export function overlayDepth(state: unknown = typeof history !== "undefined" ? history.state : null): number {
  if (!onOverlayEntry(state)) return 0;
  const n = (state as State)[DEPTH];
  return typeof n === "number" && Number.isSafeInteger(n) && n > 0 ? n : 1;
}

/** Whether `state` is the entry the overlay `id` pushed. */
export function isOverlayEntry(state: unknown, id: string): boolean {
  return Boolean(state && typeof state === "object" && (state as State)[KEY] === id);
}

/** Returns `state` without overlay metadata, preserving the page's own history state. */
export function withoutOverlayState(state: unknown): State | null {
  if (!state || typeof state !== "object") return null;
  const rest = { ...(state as State) };
  delete rest[KEY];
  delete rest[AT];
  delete rest[DEPTH];
  return Object.keys(rest).length ? rest : null;
}

function go(n: number) {
  if (n === 1) history.back();
  else history.go(-n);
}

function sweep() {
  clearTimeout(timer);
  timer = undefined;
  if (moving || !slots.length || !isOverlayEntry(history.state, slots.at(-1)!.id)) return;
  let n = 0;
  while (n < slots.length && !slots[slots.length - 1 - n].close) n++;
  if (n) {
    moving = true;
    go(n);
  }
}

function forget() {
  removeEventListener("popstate", landed, true);
  clearTimeout(timer);
  slots = [];
  timer = undefined;
  moving = false;
  replaced = undefined;
  navigation = undefined;
}

function landed(event?: Event) {
  const depth = overlayDepth();
  // An Inbox or Settings return can traverse both overlays and pages at once. A user Back only removes levels above its target.
  const removed = slots.splice(depth && slots[depth - 1]?.id === (history.state as State)[KEY] ? depth : 0);
  const target = navigation;
  const redirect = replaced;
  navigation = undefined;
  moving = false;
  if (redirect && (slots.length || location.href === redirect.origin)) {
    const state = history.state as State | null;
    history.replaceState(
      depth && state ? { ...redirect.state, [KEY]: state[KEY], [AT]: state[AT], [DEPTH]: depth } : redirect.state,
      "",
      redirect.url,
    );
  }
  if (!slots.length) forget();
  if (target) event?.stopImmediatePropagation();
  for (const slot of removed.reverse()) slot.close?.(Boolean(target));
  if (target) target();
  else sweep(); // Dismissed lower levels become removable when there is no live overlay above them.
}

/** Takes a single top overlay entry in place for callers that write their own same-URL history entry (e.g. extension
 *  sub-pages) without closing the overlay via callback. Deeper or replaced stacks should use `navigateOverlay`. */
export function takeOverlayEntry(): boolean {
  if (moving || overlayDepth() !== 1 || replaced) return false;
  forget();
  return true;
}

/** Opens one overlay's history entry: Back calls `onClose`. Opening again during the same commit reuses the first
 *  vacated position in the top suffix (including StrictMode double-effects and deferred menu hand-off). */
export function openOverlay(onClose: Close): () => void {
  if (moving) {
    let cancelled = false;
    let close: (() => void) | undefined;
    afterBack((popped) => {
      if (!popped) moving = false;
      if (!cancelled) close = openOverlay(onClose);
    });
    return () => {
      cancelled = true;
      close?.();
    };
  }
  if (slots.length && !isOverlayEntry(history.state, slots.at(-1)!.id)) forget();
  let i = slots.length;
  while (i && !slots[i - 1].close) i--;
  const slot = slots[i] ?? { id: `o${++next}` };
  if (i === slots.length) {
    if (!i) addEventListener("popstate", landed, true);
    slots.push(slot);
    const current = history.state as State | null;
    history.pushState(
      { ...overlayState(current, slot.id), [DEPTH]: overlayDepth(current) + 1, [AT]: current?.[AT] ?? location.href },
      "",
      location.href,
    );
  }
  slot.close = onClose;
  return () => {
    if (slot.close !== onClose || !slots.includes(slot)) return;
    slot.close = undefined;
    // Sibling cleanups and remounts in the same React commit settle before choosing how far to go.
    timer ??= setTimeout(sweep, 0);
  };
}

/** Stack-aware navigation from inside overlays: a single unreplaced entry can be replaced immediately; deeper stacks
 *  unwind back to the real origin first and push the destination so no dead overlay copies remain. A replace under
 *  open layers carries the new URL and page state down to the base as layers close. */
export function navigateOverlay(to: string, state: State | null, replace: boolean, notify: () => void): boolean {
  const depth = overlayDepth();
  if (!depth) return false;
  // Forward can revisit a stored stack whose UI was already closed. Its unwind still needs a listener.
  addEventListener("popstate", landed, true);
  if (replace) {
    const st = history.state as State;
    replaced = { url: to, origin: (typeof st[AT] === "string" ? st[AT] : undefined) ?? location.href, state: withoutOverlayState(state ?? st) };
    history.replaceState({ ...replaced.state, [KEY]: st[KEY], [DEPTH]: depth, [AT]: st[AT] }, "", to);
    notify();
  } else if (depth === 1 && !moving && !replaced) {
    clearTimeout(timer);
    timer = undefined;
    const removed = slots;
    forget();
    history.replaceState(state, "", to);
    for (const slot of removed.reverse()) slot.close?.(true);
    notify();
  } else {
    clearTimeout(timer);
    timer = undefined;
    // A close can already be traversing history. Finish on its landing and consume whatever layers remain there.
    navigation = () => {
      if (!navigateOverlay(to, state, false, notify)) {
        history.pushState(state, "", to);
        notify();
      }
    };
    if (!moving) {
      moving = true;
      go(depth);
    }
  }
  return true;
}

/** Goes back `pages` history entries past any currently open overlays, even if a close traversal is already in flight. */
export function backPastOverlays(pages: number): void {
  clearTimeout(timer);
  timer = undefined;
  if (moving) {
    navigation = () => backPastOverlays(pages);
    return;
  }
  moving = slots.length > 0;
  go(pages + overlayDepth());
}

/** Runs `then` once the next Back lands (its popstate: true), or after `ms` without one (false). */
export function afterBack(then: (popped: boolean) => void, ms = BACK_MS): void {
  const t = setTimeout(() => (removeEventListener("popstate", pop), then(false)), ms);
  const pop = () => (clearTimeout(t), removeEventListener("popstate", pop), then(true));
  addEventListener("popstate", pop);
}

/** For the page's first load, before anything draws: a reload keeps overlay history entries without their UI (#5134,
 *  #11643). Unwinds any stored depth in one traversal (falling back step by step for legacy or truncated histories) and
 *  carries a replaced URL and page state down to the base. */
export async function settleOverlayEntry(ms = BACK_MS): Promise<void> {
  const first = history.state as State | null;
  if (!onOverlayEntry(first)) return;
  const url = location.href;
  const moved = first !== null && typeof first[AT] === "string" && first[AT] !== url;
  while (onOverlayEntry()) {
    const id = (history.state as State)[KEY] as string;
    const depth = overlayDepth();
    let popped = await new Promise<boolean>((done) => {
      afterBack(done, ms);
      go(depth);
    });
    if (!popped && depth > 1) {
      popped = await new Promise<boolean>((done) => {
        afterBack(done, ms);
        history.back();
      });
    }
    if (!popped || isOverlayEntry(history.state, id)) break;
  }
  if (moved || onOverlayEntry()) {
    history.replaceState(withoutOverlayState(moved ? first : history.state), "", moved ? url : location.href);
  }
}

/** While `open` (and `enabled`, e.g. only on a narrow screen), Back closes it through `onClose`. A navigation away while
 *  it is open unwinds the overlay stack so no dead copies remain. Bump `step` when Back popped an inner level while the
 *  overlay stays open so another Back entry is armed; `before` runs before registering (e.g. deferred menu takeover). */
export function useCloseOnBack(open: boolean, onClose: Close, enabled = true, step = 0, before?: () => void): void {
  const close = useRef(onClose);
  close.current = onClose;
  const takeover = useRef(before);
  takeover.current = before;
  useEffect(() => {
    takeover.current?.();
    return open && enabled ? openOverlay((navigating) => close.current(navigating)) : undefined;
  }, [open, enabled, step]);
}
