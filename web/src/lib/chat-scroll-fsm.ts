// Explicit single-owner state machine and atomic scrollTop helpers for ChatView.
// Keeps layout pinning, ResizeObserver compensation, disclosure anchors, target landings,
// and jump-to-bottom glides mutually exclusive so concurrent observers cannot ping-pong.

export type ScrollMode =
  | "following"
  | "reading"
  | "jumping_to_end"
  | "landing_target"
  | "disclosure_anchored";

export interface ScrollWriterState {
  lastTop: number;
  programmaticWrites: number;
  lastWriteAt: number;
}

export function createScrollWriterState(initialTop = 0): ScrollWriterState {
  return { lastTop: initialTop, programmaticWrites: 0, lastWriteAt: 0 };
}

/** Single programmatic scrollTop writer: updates `lastTop` atomically with clamped `el.scrollTop`. */
export function writeScrollTop(
  el: HTMLElement,
  nextTop: number,
  state: ScrollWriterState,
  now = typeof performance !== "undefined" ? performance.now() : Date.now(),
): number {
  el.scrollTop = nextTop;
  const clamped = el.scrollTop;
  state.lastTop = clamped;
  state.programmaticWrites++;
  state.lastWriteAt = now;
  return clamped;
}

/** Only active following mode allows layout effects to snap directly to the bottom. */
export function canPinEndInLayout(mode: ScrollMode): boolean {
  return mode === "following";
}

export interface AutoLoadEarlierGuard {
  mode: ScrollMode;
  detached: boolean;
  scrollTop: number;
  hasMore: boolean;
  loadingEarlier: boolean;
  loading: boolean;
  replacing: boolean;
  first: boolean;
  suppressAutoEarlier: boolean;
  hasPendingEarlierRead: boolean;
}

/** Preconditions for automatically paging older history when the reader scrolls near the top. */
export function canAutoLoadEarlier(args: AutoLoadEarlierGuard): boolean {
  if (args.mode === "jumping_to_end" || args.mode === "disclosure_anchored") return false;
  if (
    args.detached ||
    args.scrollTop >= 300 ||
    !args.hasMore ||
    args.loadingEarlier ||
    args.loading ||
    args.replacing ||
    args.first ||
    args.suppressAutoEarlier ||
    args.hasPendingEarlierRead
  ) {
    return false;
  }
  return true;
}

export type ToEndStrategy = "instant" | "short_hop_glide" | "glide";

export const LONG_JUMP_VIEWPORTS = 2.5;
export const LONG_JUMP_MIN_PX = 1600;
export const SHORT_HOP_OFFSET_MAX_PX = 320;
export const SHORT_HOP_GLIDE_MAX_MS = 220;
export const SCROLLBAR_EDGE_HIT_PX = 24;

/** Chooses between instant snap, short-hop glide, and normal glide based on distance and deferred content. */
export function decideToEndStrategy(args: {
  distance: number;
  clientHeight: number;
  hasDeferredBetween: boolean;
  reducedMotion: boolean;
}): ToEndStrategy {
  if (args.reducedMotion || args.distance <= 0) return "instant";
  const longThreshold = Math.max(args.clientHeight * LONG_JUMP_VIEWPORTS, LONG_JUMP_MIN_PX);
  if (args.hasDeferredBetween || args.distance > longThreshold) return "short_hop_glide";
  return "glide";
}

export interface ScrollbarPressInput {
  targetIsView: boolean;
  clientX?: number;
  rectLeft?: number;
  rectRight?: number;
  clientWidth?: number;
  offsetWidth?: number;
  dir?: string;
}

/** Distinguishes a pointer press on the scrollbar track/gutter from clicks on empty centering margins. */
export function isScrollbarTrackPress(m: ScrollbarPressInput): boolean {
  if (!m.targetIsView) return false;
  // Synthetic pointer/test events without layout geometry fall back to `targetIsView`.
  if (
    m.clientX === undefined ||
    m.rectLeft === undefined ||
    m.rectRight === undefined ||
    m.rectRight <= m.rectLeft
  ) {
    return true;
  }
  const rtl = m.dir === "rtl";
  if (m.offsetWidth !== undefined && m.clientWidth !== undefined && m.offsetWidth > m.clientWidth) {
    return rtl ? m.clientX <= m.rectRight - m.clientWidth : m.clientX >= m.rectLeft + m.clientWidth;
  }
  return rtl
    ? m.clientX <= m.rectLeft + SCROLLBAR_EDGE_HIT_PX
    : m.clientX >= m.rectRight - SCROLLBAR_EDGE_HIT_PX;
}

/** Consumes the one-shot `?at=` URL query parameter without triggering a router navigation. */
export function clearAtQuery(
  win: Pick<Window, "location" | "history"> | undefined = typeof window !== "undefined" ? window : undefined,
  expectedAt?: string,
  onCleared?: () => void,
): boolean {
  if (!win) return false;
  try {
    const url = new URL(win.location.href);
    const currentAt = url.searchParams.get("at");
    if (currentAt === null) return false;
    if (expectedAt !== undefined && currentAt !== expectedAt) return false;
    url.searchParams.delete("at");
    win.history.replaceState(win.history.state, "", `${url.pathname}${url.search}${url.hash}`);
    onCleared?.();
    return true;
  } catch {
    return false;
  }
}
