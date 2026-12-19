import { afterEach, describe, expect, it, vi } from "vitest";
import {
  canAutoLoadEarlier,
  canPinEndInLayout,
  clearAtQuery,
  createScrollWriterState,
  decideToEndStrategy,
  isScrollbarTrackPress,
  LONG_JUMP_MIN_PX,
  SCROLLBAR_EDGE_HIT_PX,
  writeScrollTop,
  type ScrollMode,
} from "./chat-scroll-fsm";

describe("chat-scroll-fsm", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("writes clamped scrollTop atomically with writer state", () => {
    const state = createScrollWriterState(0);
    let stored = 0;
    const el = {
      get scrollTop() {
        return stored;
      },
      set scrollTop(v: number) {
        stored = Math.max(0, Math.min(1200, v));
      },
    } as unknown as HTMLElement;

    const result = writeScrollTop(el, 5000, state, 42);
    expect(result).toBe(1200);
    expect(state.lastTop).toBe(1200);
    expect(state.programmaticWrites).toBe(1);
    expect(state.lastWriteAt).toBe(42);
  });

  it("allows layout pin-to-end strictly in following mode", () => {
    const modes: ScrollMode[] = ["following", "reading", "jumping_to_end", "landing_target", "disclosure_anchored"];
    expect(modes.filter((mode) => canPinEndInLayout(mode))).toEqual(["following"]);
  });

  it("guards automatic loadEarlierNearTop during jumps, disclosures, and pending reads", () => {
    const base = {
      mode: "reading" as ScrollMode,
      detached: false,
      scrollTop: 80,
      hasMore: true,
      loadingEarlier: false,
      loading: false,
      replacing: false,
      first: false,
      suppressAutoEarlier: false,
      hasPendingEarlierRead: false,
    };

    expect(canAutoLoadEarlier(base)).toBe(true);
    expect(canAutoLoadEarlier({ ...base, mode: "jumping_to_end" })).toBe(false);
    expect(canAutoLoadEarlier({ ...base, mode: "disclosure_anchored" })).toBe(false);
    expect(canAutoLoadEarlier({ ...base, detached: true })).toBe(false);
    expect(canAutoLoadEarlier({ ...base, scrollTop: 300 })).toBe(false);
    expect(canAutoLoadEarlier({ ...base, hasMore: false })).toBe(false);
    expect(canAutoLoadEarlier({ ...base, loadingEarlier: true })).toBe(false);
    expect(canAutoLoadEarlier({ ...base, loading: true })).toBe(false);
    expect(canAutoLoadEarlier({ ...base, replacing: true })).toBe(false);
    expect(canAutoLoadEarlier({ ...base, first: true })).toBe(false);
    expect(canAutoLoadEarlier({ ...base, suppressAutoEarlier: true })).toBe(false);
    expect(canAutoLoadEarlier({ ...base, hasPendingEarlierRead: true })).toBe(false);
  });

  it("chooses instant, short_hop_glide, or glide strategy based on distance and deferred segments", () => {
    expect(
      decideToEndStrategy({ distance: 200, clientHeight: 800, hasDeferredBetween: false, reducedMotion: true }),
    ).toBe("instant");
    expect(
      decideToEndStrategy({ distance: 0, clientHeight: 800, hasDeferredBetween: false, reducedMotion: false }),
    ).toBe("instant");
    expect(
      decideToEndStrategy({ distance: 400, clientHeight: 800, hasDeferredBetween: false, reducedMotion: false }),
    ).toBe("glide");
    expect(
      decideToEndStrategy({ distance: 400, clientHeight: 800, hasDeferredBetween: true, reducedMotion: false }),
    ).toBe("short_hop_glide");
    expect(
      decideToEndStrategy({ distance: -20, clientHeight: 800, hasDeferredBetween: false, reducedMotion: false }),
    ).toBe("instant");
    expect(
      decideToEndStrategy({
        distance: Math.max(800 * 2.5, LONG_JUMP_MIN_PX),
        clientHeight: 800,
        hasDeferredBetween: false,
        reducedMotion: false,
      }),
    ).toBe("glide");
    expect(
      decideToEndStrategy({
        distance: Math.max(800 * 2.5, LONG_JUMP_MIN_PX) + 1,
        clientHeight: 800,
        hasDeferredBetween: false,
        reducedMotion: false,
      }),
    ).toBe("short_hop_glide");
  });

  it("distinguishes scrollbar track/gutter presses from clicks on wide side margins", () => {
    expect(isScrollbarTrackPress({ targetIsView: false, clientX: 1435, rectLeft: 0, rectRight: 1440, clientWidth: 1424, offsetWidth: 1440 })).toBe(false);
    // Synthetic events without geometry keep targetIsView fallback.
    expect(isScrollbarTrackPress({ targetIsView: true })).toBe(true);

    // Classic scrollbar gutter on the right (offsetWidth > clientWidth), including non-zero rectLeft (sidebar open).
    expect(
      isScrollbarTrackPress({ targetIsView: true, clientX: 120, rectLeft: 0, rectRight: 1440, clientWidth: 1424, offsetWidth: 1440 }),
    ).toBe(false);
    expect(
      isScrollbarTrackPress({ targetIsView: true, clientX: 1430, rectLeft: 0, rectRight: 1440, clientWidth: 1424, offsetWidth: 1440 }),
    ).toBe(true);
    expect(
      isScrollbarTrackPress({ targetIsView: true, clientX: 380, rectLeft: 260, rectRight: 1440, clientWidth: 1164, offsetWidth: 1180 }),
    ).toBe(false);
    expect(
      isScrollbarTrackPress({ targetIsView: true, clientX: 1430, rectLeft: 260, rectRight: 1440, clientWidth: 1164, offsetWidth: 1180 }),
    ).toBe(true);

    // Overlay scrollbar edge strip (macOS/iOS).
    expect(
      isScrollbarTrackPress({
        targetIsView: true,
        clientX: 1440 - SCROLLBAR_EDGE_HIT_PX - 10,
        rectLeft: 0,
        rectRight: 1440,
        clientWidth: 1440,
        offsetWidth: 1440,
      }),
    ).toBe(false);
    expect(
      isScrollbarTrackPress({
        targetIsView: true,
        clientX: 1440 - 8,
        rectLeft: 0,
        rectRight: 1440,
        clientWidth: 1440,
        offsetWidth: 1440,
      }),
    ).toBe(true);

    // RTL flips classic gutter and overlay edge to the left side.
    expect(
      isScrollbarTrackPress({
        targetIsView: true,
        clientX: 6,
        rectLeft: 0,
        rectRight: 1440,
        clientWidth: 1424,
        offsetWidth: 1440,
        dir: "rtl",
      }),
    ).toBe(true);
    expect(
      isScrollbarTrackPress({
        targetIsView: true,
        clientX: 20,
        rectLeft: 0,
        rectRight: 1440,
        clientWidth: 1424,
        offsetWidth: 1440,
        dir: "rtl",
      }),
    ).toBe(false);
    expect(
      isScrollbarTrackPress({
        targetIsView: true,
        clientX: 10,
        rectLeft: 0,
        rectRight: 1440,
        clientWidth: 1440,
        offsetWidth: 1440,
        dir: "rtl",
      }),
    ).toBe(true);
    expect(
      isScrollbarTrackPress({
        targetIsView: true,
        clientX: SCROLLBAR_EDGE_HIT_PX + 1,
        rectLeft: 0,
        rectRight: 1440,
        clientWidth: 1440,
        offsetWidth: 1440,
        dir: "rtl",
      }),
    ).toBe(false);
    expect(
      isScrollbarTrackPress({
        targetIsView: true,
        clientX: 500,
        rectLeft: 0,
        rectRight: 1440,
        clientWidth: 1440,
        offsetWidth: 1440,
        dir: "rtl",
      }),
    ).toBe(false);
  });

  it("consumes only matching ?at= query params, preserves other params/hash, and invokes onCleared", () => {
    let url = "https://example.test/persona/chat-1?machine=m1&at=u42%230&manager=mgr#frag";
    const calls: string[] = [];
    const onCleared = vi.fn();
    const fakeWin = {
      location: { get href() { return url; } } as Location,
      history: {
        state: { keep: true },
        replaceState(_s: unknown, _t: string, next: string) {
          calls.push(next);
          url = new URL(next, "https://example.test").href;
        },
      } as unknown as History,
    };

    expect(clearAtQuery(fakeWin, "u99#0", onCleared)).toBe(false);
    expect(calls).toHaveLength(0);
    expect(onCleared).not.toHaveBeenCalled();

    expect(clearAtQuery(fakeWin, "u42#0", onCleared)).toBe(true);
    expect(calls).toEqual(["/persona/chat-1?machine=m1&manager=mgr#frag"]);
    expect(onCleared).toHaveBeenCalledTimes(1);
    expect(clearAtQuery(fakeWin, "u42#0", onCleared)).toBe(false);
    expect(calls).toHaveLength(1);
  });

  it("is a safe no-op in Node environments where window is undefined", () => {
    expect(typeof window).toBe("undefined");
    const onCleared = vi.fn();
    expect(clearAtQuery(undefined, undefined, onCleared)).toBe(false);
    expect(clearAtQuery(undefined, "u42#0", onCleared)).toBe(false);
    expect(onCleared).not.toHaveBeenCalled();
  });
});
