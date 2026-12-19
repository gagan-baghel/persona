import assert from "node:assert/strict";
import test from "node:test";
import vm from "node:vm";
import { buildViewportProbeScript, inspectAndScrollViewport, waitForTargetInViewport } from "./e2e-viewport.mjs";

function makeRect(top, height, left = 520, width = 440) {
  return { top, bottom: top + height, left, right: left + width, width, height };
}

function createFakeDom({
  innerWidth = 1024,
  innerHeight = 649,
  scrollerTop = 63,
  scrollerHeight = 579,
  scrollHeight = 12000,
  initialScrollTop = 9971,
  targetOffsetInContent = 11083,
  targetHeight = 97,
  buttonInsetTop = 28,
  buttonHeight = 60,
  canScroll = true,
  overflowY = "auto",
  includeControl = true,
  includeTarget = true,
} = {}) {
  const state = {
    scrollTop: initialScrollTop,
    scrollHeight,
    targetOffsetInContent,
    scrollIntoViewCalls: 0,
  };

  const scroller = {
    clientHeight: scrollerHeight,
    get scrollHeight() { return state.scrollHeight; },
    get scrollTop() { return state.scrollTop; },
    set scrollTop(value) {
      if (!canScroll) return;
      const maxTop = Math.max(0, state.scrollHeight - scrollerHeight);
      state.scrollTop = Math.max(0, Math.min(maxTop, value));
    },
    parentElement: null,
    getBoundingClientRect: () => makeRect(scrollerTop, scrollerHeight, 500, 500),
  };

  const button = {
    getBoundingClientRect: () => {
      const top = scrollerTop + state.targetOffsetInContent - state.scrollTop + buttonInsetTop;
      return makeRect(top, buttonHeight, 530, 420);
    },
  };

  const target = {
    parentElement: scroller,
    querySelector: (selector) => (selector === "button" && includeControl ? button : null),
    getBoundingClientRect: () => {
      const top = scrollerTop + state.targetOffsetInContent - state.scrollTop;
      return makeRect(top, targetHeight, 520, 440);
    },
    scrollIntoView(opts) {
      state.scrollIntoViewCalls += 1;
      if (!canScroll) return;
      if (opts?.block === "center") {
        const desiredTop = state.targetOffsetInContent - (scrollerHeight - targetHeight) / 2;
        scroller.scrollTop = desiredTop;
      } else {
        scroller.scrollTop = state.targetOffsetInContent;
      }
    },
  };

  const documentElement = { clientHeight: innerHeight, scrollHeight: innerHeight, scrollTop: 0 };
  const doc = {
    documentElement,
    body: { parentElement: documentElement },
    scrollingElement: documentElement,
    querySelector: (selector) => (selector === '[data-settings-group="desktop-options"]' && includeTarget ? target : null),
  };
  scroller.parentElement = doc.body;

  const win = {
    innerWidth,
    innerHeight,
    scrollY: 0,
    location: { pathname: "/settings", search: "" },
    getComputedStyle: (el) => (el === scroller ? { overflowY } : { overflowY: "visible" }),
  };

  return { doc, win, scroller, target, button, state };
}

test("inspectAndScrollViewport centers an off-screen target inside its scroll container", () => {
  const { doc, win, state } = createFakeDom();
  const first = inspectAndScrollViewport(doc, win, {
    targetSelector: '[data-settings-group="desktop-options"]',
    controlSelector: "button",
    scroll: false,
  });
  assert.equal(first.found, true);
  assert.equal(first.inViewport, false);
  assert.equal(first.scrolled, false);
  assert.equal(first.entry.top, 1175);

  const second = inspectAndScrollViewport(doc, win, {
    targetSelector: '[data-settings-group="desktop-options"]',
    controlSelector: "button",
    scroll: true,
  });
  assert.equal(second.found, true);
  assert.equal(second.inViewport, true);
  assert.equal(second.scrolled, true);
  assert.equal(state.scrollIntoViewCalls, 1);
  assert.ok(second.entry.top >= second.visible.top);
  assert.ok(second.entry.bottom <= second.visible.bottom);
  assert.ok(second.control.top >= second.visible.top);
  assert.ok(second.control.bottom <= second.visible.bottom);
});

test("inspectAndScrollViewport rejects entries clipped behind a top header even when window.top >= 0", () => {
  // Entry top is 20px (inside window >= 0), but scroller starts below a 63px Settings header.
  const { doc, win } = createFakeDom({ initialScrollTop: 11126 });
  const sample = inspectAndScrollViewport(doc, win, {
    targetSelector: '[data-settings-group="desktop-options"]',
    controlSelector: "button",
    scroll: false,
  });
  assert.equal(sample.found, true);
  assert.equal(sample.entry.top, 20);
  assert.equal(sample.visible.top, 63);
  assert.equal(sample.inViewport, false);
});

test("inspectAndScrollViewport falls back to scroller.scrollTop when scrollIntoView is a no-op", () => {
  const { doc, win, target } = createFakeDom();
  target.scrollIntoView = () => {};
  const sample = inspectAndScrollViewport(doc, win, {
    targetSelector: '[data-settings-group="desktop-options"]',
    controlSelector: "button",
    scroll: true,
  });
  assert.equal(sample.found, true);
  assert.equal(sample.scrolled, true);
  assert.equal(sample.inViewport, true);
});

test("inspectAndScrollViewport allows a tall group when its clickable control fits in the visible container", () => {
  const { doc, win } = createFakeDom({
    targetHeight: 800,
    buttonInsetTop: 20,
    buttonHeight: 44,
    initialScrollTop: 11083,
  });
  const sample = inspectAndScrollViewport(doc, win, {
    targetSelector: '[data-settings-group="desktop-options"]',
    controlSelector: "button",
    scroll: false,
  });
  assert.equal(sample.found, true);
  assert.equal(sample.inViewport, true);
});

test("buildViewportProbeScript executes cleanly as a serialized renderer script", () => {
  const { doc, win } = createFakeDom();
  const script = buildViewportProbeScript({
    targetSelector: '[data-settings-group="desktop-options"]',
    controlSelector: "button",
    scroll: true,
  });
  const result = vm.runInNewContext(script, { document: doc, window: win });
  assert.equal(result.found, true);
  assert.equal(result.inViewport, true);
  assert.equal(result.scrolled, true);
});

test("waitForTargetInViewport recovers from a competing snap-back jump and async content growth", async () => {
  const { doc, win, state } = createFakeDom({
    initialScrollTop: 3278,
    scrollHeight: 5300,
    targetOffsetInContent: 4390,
  });
  let clock = 0;
  let tick = 0;
  const result = await waitForTargetInViewport({
    label: "settings entry in the captured viewport",
    now: () => clock,
    sleep: async (ms) => {
      clock += ms;
      tick += 1;
      // An anchor jump competes with the viewport probe's first scroll.
      if (tick === 2) {
        state.scrollTop = 3278;
      }
      // Content above the target arrives and increases the scroll height.
      if (tick === 4) {
        state.scrollHeight += 6693;
        state.targetOffsetInContent += 6693;
      }
    },
    probe: async ({ scroll }) =>
      inspectAndScrollViewport(doc, win, {
        targetSelector: '[data-settings-group="desktop-options"]',
        controlSelector: "button",
        scroll,
      }),
    timeoutMs: 5_000,
    intervalMs: 100,
    stableMs: 300,
    minStableSamples: 3,
  });

  assert.equal(result.inViewport, true);
  assert.ok(result.scrollCount >= 3, `expected retries after snap-back and growth, got ${result.scrollCount}`);
  assert.ok(result.resets >= 2, `expected stability resets, got ${result.resets}`);
  assert.ok(result.stableSamples >= 3);
  assert.ok(result.entry.top >= result.visible.top && result.entry.bottom <= result.visible.bottom);
});

test("waitForTargetInViewport still fails with rich diagnostics when the container cannot scroll", async () => {
  const { doc, win } = createFakeDom({ canScroll: false });
  let clock = 0;
  await assert.rejects(
    waitForTargetInViewport({
      label: "settings entry in the captured viewport",
      now: () => clock,
      sleep: async (ms) => { clock += ms; },
      probe: async ({ scroll }) =>
        inspectAndScrollViewport(doc, win, {
          targetSelector: '[data-settings-group="desktop-options"]',
          controlSelector: "button",
          scroll,
        }),
      timeoutMs: 500,
      intervalMs: 100,
      stableMs: 300,
    }),
    (error) => {
      assert.match(error.message, /settings entry in the captured viewport: not reached in 500 ms/);
      assert.match(error.message, /"scrollCount":/);
      assert.match(error.message, /"scrollTop":9971/);
      assert.match(error.message, /"top":1175/);
      assert.match(error.message, /"inViewport":false/);
      return true;
    },
  );
});

test("waitForTargetInViewport fails cleanly with reason when target or control is missing", async () => {
  const { doc, win } = createFakeDom({ includeControl: false });
  let clock = 0;
  await assert.rejects(
    waitForTargetInViewport({
      label: "settings entry in the captured viewport",
      now: () => clock,
      sleep: async (ms) => { clock += ms; },
      probe: async ({ scroll }) =>
        inspectAndScrollViewport(doc, win, {
          targetSelector: '[data-settings-group="desktop-options"]',
          controlSelector: "button",
          scroll,
        }),
      timeoutMs: 200,
      intervalMs: 100,
    }),
    /"reason":"control-missing"/,
  );
});
