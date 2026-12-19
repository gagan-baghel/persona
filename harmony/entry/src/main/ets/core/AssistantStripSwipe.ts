/**
 * Pure phone strip navigation ordering, swipe-to-More state machine (#25823 / #25697),
 * and bottom bar room retention math (#25900 / #25538).
 *
 * Zero ArkUI / @kit dependencies so every slot transition, drag clamp, overlay offset,
 * and push-room invariant runs in host Node tests without a device.
 */

export type AssistantStripLayout = 'separate' | 'merged' | 'tabs';

export const PHONE_TAB_BAR_HEIGHT_VP: number = 52;

export interface AssistantStripState {
  readonly layout: AssistantStripLayout;
  readonly placeCount: number;
  readonly page: number;
  readonly moreShown: boolean;
  readonly moreDepth: number;
  readonly position: number;
  readonly moving: boolean;
}

export interface CreateAssistantStripOptions {
  readonly layout?: AssistantStripLayout;
  readonly placeCount?: number;
  readonly page?: number;
  readonly moreShown?: boolean;
  readonly moreDepth?: number;
  readonly moving?: boolean;
}

function clampPageIndex(page: number, placeCount: number): number {
  const count = Math.max(1, Math.floor(placeCount));
  if (!Number.isFinite(page)) return 0;
  return Math.min(Math.max(0, Math.floor(page)), count - 1);
}

/**
 * Returns the slot index of `More` after all page slots in `'tabs'` layout (#25823).
 * Returns `null` in `'separate'` and `'merged'` layouts, where More lives in the drawer instead.
 */
export function stripMoreSlot(layout: AssistantStripLayout, placeCount: number): number | null {
  if (layout !== 'tabs') return null;
  return Math.max(1, Math.floor(placeCount));
}

/** Number of actual place pages on the strip (excludes the trailing More overlay slot). */
export function stripPlaceCount(state: AssistantStripState): number {
  return Math.max(1, Math.floor(state.placeCount));
}

/** Total pager slot count: pages plus the optional trailing `More` slot in `'tabs'` layout. */
export function stripSlotCount(state: AssistantStripState): number {
  const places = stripPlaceCount(state);
  const moreSlot = stripMoreSlot(state.layout, places);
  return places + (moreSlot !== null ? 1 : 0);
}

/**
 * Maps logical page (`0 = Assistant`, `1 = Agents`, `2 = Messages`) to visual strip slot.
 * In `'tabs'` layout the bar reads `Agents · [Messages ·] Assistant · More`, placing Assistant
 * directly left of `More` so swiping left off Assistant reaches `More` (#25823).
 */
export function stripSlotForPlace(layout: AssistantStripLayout, placeCount: number, page: number): number {
  const count = Math.max(1, Math.floor(placeCount));
  void layout;
  return clampPageIndex(page, count);
}

/** Maps a settled visual slot back to its logical page index, or `null` when landing on `More` (#26012). */
export function stripPlaceForSlot(layout: AssistantStripLayout, placeCount: number, slot: number): number | null {
  const count = Math.max(1, Math.floor(placeCount));
  const moreSlot = stripMoreSlot(layout, count);
  if (moreSlot !== null && slot === moreSlot) return null;
  return clampPageIndex(slot, count);
}

/** Slot the pager rests on: `More` when shown in `'tabs'` layout, otherwise the active page's slot. */
export function stripRestingSlot(state: AssistantStripState): number {
  const places = stripPlaceCount(state);
  const moreSlot = stripMoreSlot(state.layout, places);
  if (state.moreShown && moreSlot !== null) return moreSlot;
  return stripSlotForPlace(state.layout, places, state.page);
}

export function createAssistantStripState(options: CreateAssistantStripOptions = {}): AssistantStripState {
  const layout: AssistantStripLayout = options.layout || 'separate';
  const placeCount = Math.max(1, Math.floor(options.placeCount ?? 2));
  const page = clampPageIndex(options.page ?? 0, placeCount);
  const moreShown = Boolean(options.moreShown);
  const moreDepth = Math.max(0, Math.floor(options.moreDepth ?? 0));
  const base: AssistantStripState = {
    layout,
    placeCount,
    page,
    moreShown,
    moreDepth,
    position: 0,
    moving: Boolean(options.moving)
  };
  return {
    layout,
    placeCount,
    page,
    moreShown,
    moreDepth,
    position: stripRestingSlot(base),
    moving: Boolean(options.moving)
  };
}

/** Settling on `moreSlot` reveals `More` without altering `page`; any other slot clears `More` and picks that page. */
export function stripSettleSlot(state: AssistantStripState, slot: number): AssistantStripState {
  const places = stripPlaceCount(state);
  const moreSlot = stripMoreSlot(state.layout, places);
  if (moreSlot !== null && slot === moreSlot) {
    return {
      layout: state.layout,
      placeCount: places,
      page: state.page,
      moreShown: true,
      moreDepth: state.moreDepth,
      position: moreSlot,
      moving: false
    };
  }
  const targetPage = stripPlaceForSlot(state.layout, places, slot);
  const nextPage = targetPage === null ? state.page : targetPage;
  return {
    layout: state.layout,
    placeCount: places,
    page: nextPage,
    moreShown: false,
    moreDepth: state.moreDepth,
    position: stripSlotForPlace(state.layout, places, nextPage),
    moving: false
  };
}

/** Selects `More` from the bottom bar; if already inside a pushed More child, pops More back to its root cards. */
export function stripShowMore(state: AssistantStripState): { state: AssistantStripState; popMoreToRoot: boolean } {
  if (state.moreShown && state.moreDepth > 0) {
    return {
      state: {
        layout: state.layout,
        placeCount: state.placeCount,
        page: state.page,
        moreShown: true,
        moreDepth: 0,
        position: stripRestingSlot(state),
        moving: false
      },
      popMoreToRoot: true
    };
  }
  const next: AssistantStripState = {
    layout: state.layout,
    placeCount: state.placeCount,
    page: state.page,
    moreShown: true,
    moreDepth: state.moreDepth,
    position: state.position,
    moving: false
  };
  return {
    state: {
      layout: next.layout,
      placeCount: next.placeCount,
      page: next.page,
      moreShown: next.moreShown,
      moreDepth: next.moreDepth,
      position: stripRestingSlot(next),
      moving: false
    },
    popMoreToRoot: false
  };
}

/** Leaves `More` back to the page currently resting underneath the strip (#25823). */
export function stripLeaveMore(state: AssistantStripState, resetMoreDepth: boolean = false): AssistantStripState {
  if (!state.moreShown) return state;
  return {
    layout: state.layout,
    placeCount: state.placeCount,
    page: state.page,
    moreShown: false,
    moreDepth: resetMoreDepth ? 0 : state.moreDepth,
    position: stripSlotForPlace(state.layout, state.placeCount, state.page),
    moving: false
  };
}

/** Chooses a strip page: clears `More` first so the strip slides back off `More` onto the chosen slot. */
export function stripSelectPlace(state: AssistantStripState, place: number): AssistantStripState {
  const nextPage = clampPageIndex(place, state.placeCount);
  return {
    layout: state.layout,
    placeCount: state.placeCount,
    page: nextPage,
    moreShown: false,
    moreDepth: state.moreDepth,
    position: stripSlotForPlace(state.layout, state.placeCount, nextPage),
    moving: false
  };
}

/** Updates layout / placeCount (e.g., Messages pinned/unpinned) while preserving `More` in front (#25823). */
export function stripWithLayoutAndPlaces(
  state: AssistantStripState,
  nextLayout: AssistantStripLayout,
  nextPlaceCount: number
): AssistantStripState {
  const count = Math.max(1, Math.floor(nextPlaceCount));
  const clampedPage = clampPageIndex(state.page, count);
  const updated: AssistantStripState = {
    layout: nextLayout,
    placeCount: count,
    page: clampedPage,
    moreShown: state.moreShown,
    moreDepth: state.moreDepth,
    position: state.position,
    moving: false
  };
  return {
    layout: updated.layout,
    placeCount: updated.placeCount,
    page: updated.page,
    moreShown: updated.moreShown,
    moreDepth: updated.moreDepth,
    position: stripRestingSlot(updated),
    moving: false
  };
}

/** Horizontal offset of the More overlay while riding a swipe across `moreSlot`, or `null` when off-screen. */
export function stripMoreOffsetVp(state: AssistantStripState, widthVp: number): number | null {
  const moreSlot = stripMoreSlot(state.layout, state.placeCount);
  if (moreSlot === null) return state.moreShown ? 0 : null;
  const delta = moreSlot - state.position;
  if (!state.moreShown && Math.abs(delta) >= 1) return null;
  return state.moving ? delta * widthVp : 0;
}

/** More only receives hits/accessibility while settled in front and not sliding across pages. */
export function isStripMoreInteractive(state: AssistantStripState): boolean {
  return state.moreShown && !state.moving;
}

/** Pages stay uncovered mid-drag so Assistant and More slide side by side as siblings (#25823). */
export function doesStripMoreCoverPages(state: AssistantStripState): boolean {
  return state.moreShown && !state.moving;
}

/**
 * Bottom bar room retention (#25900 / #25538):
 * Reserves bottom room across navigation pushes ONLY when a `'tabs'` bottom bar is actually rendered
 * and keyboard is down; `'separate'` and `'merged'` phone modes never render a bottom bar, so they keep 0 room.
 */
export function shouldKeepStripBottomRoom(
  layout: AssistantStripLayout,
  keyboardUp: boolean,
  bottomBarRendered: boolean = false
): boolean {
  return layout === 'tabs' && bottomBarRendered && !keyboardUp;
}

/**
 * Whether the bottom bar itself renders: visible only on place roots or `More` when the bar is active,
 * hidden while drawer is out or pushed pages are on top (while `shouldKeepStripBottomRoom` continues reserving room through pushes).
 */
export function shouldShowStripBottomBar(
  layout: AssistantStripLayout,
  keyboardUp: boolean,
  atRoot: boolean,
  moreShown: boolean,
  drawerOpen: boolean,
  bottomBarRendered: boolean = false
): boolean {
  return shouldKeepStripBottomRoom(layout, keyboardUp, bottomBarRendered) && (moreShown || atRoot) && !drawerOpen;
}

export function computeStripBottomRoomVp(
  layout: AssistantStripLayout,
  keyboardUp: boolean,
  bottomBarRendered: boolean = false,
  barHeightVp: number = PHONE_TAB_BAR_HEIGHT_VP
): number {
  return shouldKeepStripBottomRoom(layout, keyboardUp, bottomBarRendered) ? Math.max(0, barHeightVp) : 0;
}

/** Progress fraction `[0, 1]` for the right-edge `More` overlay during a sideways swipe (#25823). */
export function computeMoreOverlayFraction(
  gestureKind: string,
  moreShown: boolean,
  dx: number,
  phoneWidth: number
): number {
  const w = Math.max(1, phoneWidth);
  if (gestureKind === 'more') return Math.max(0, Math.min(1, -dx / w));
  if (gestureKind === 'leave_more') return Math.max(0, Math.min(1, 1 - Math.max(0, dx) / w));
  return moreShown ? 1 : 0;
}

/** Horizontal translation X (in vp) for a right-edge `More` overlay (`0` at rest open, `+width` offscreen right). */
export function computeMoreOverlayTranslateX(fraction: number, phoneWidth: number): number {
  const clamped = Math.max(0, Math.min(1, Number.isFinite(fraction) ? fraction : 0));
  return (1 - clamped) * Math.max(1, phoneWidth);
}

/** Whether root shell horizontal pan should defer to a child horizontal scroller, slider, or custom PanGesture. */
export function shouldYieldPhonePanToChild(
  isHorizontalPan: boolean,
  targetId: string,
  isScrollable: boolean,
  atScrollBegin: boolean,
  atScrollEnd: boolean,
  dx: number,
  startX: number
): boolean {
  if (!isHorizontalPan || targetId === 'phone.shell.pan') return false;
  if (isScrollable) return (dx < 0 && !atScrollEnd) || (dx > 0 && !atScrollBegin);
  return startX >= 28;
}

export function clampPhonePeerDrag(here: number, maxSlot: number, dx: number, phoneWidth: number): number {
  return Math.max(-here, Math.min(maxSlot - here, -dx / Math.max(phoneWidth, 1)));
}
