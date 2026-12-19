/**
 * Viewport scrolling and settlement helpers for the desktop acceptance smoke (e2e-main.mjs).
 *
 * Kept pure ESM with zero Electron imports so every retry, container-clipping, stability and
 * diagnostic path is unit-tested deterministically under `node --test`.
 */

const DEFAULT_TIMEOUT_MS = 30_000;
const DEFAULT_INTERVAL_MS = 100;
const DEFAULT_STABLE_MS = 300;
const DEFAULT_MIN_STABLE_SAMPLES = 3;
const DEFAULT_POSITION_TOLERANCE_PX = 2;

/**
 * Self-contained DOM probe executed either directly in unit tests or serialized into
 * `webContents.executeJavaScript(...)`. Finds `targetSelector` (and optional clickable
 * `controlSelector` inside it), resolves its enclosing vertical scroll container, optionally
 * scrolls the target to the center of the visible area, and returns geometry diagnostics.
 */
export function inspectAndScrollViewport(doc, win, options) {
  const { targetSelector, controlSelector = "", scroll = false } = options;
  const round = (value) => (Number.isFinite(value) ? Math.round(value * 10) / 10 : 0);
  const readRect = (element) => {
    const r = element.getBoundingClientRect();
    return {
      top: round(r.top),
      bottom: round(r.bottom),
      left: round(r.left),
      right: round(r.right),
      width: round(r.width),
      height: round(r.height),
    };
  };
  const currentURL = () => `${win.location?.pathname ?? ""}${win.location?.search ?? ""}`;

  const target = doc.querySelector(targetSelector);
  if (!target) {
    return { found: false, inViewport: false, scrolled: false, reason: "target-missing", url: currentURL() };
  }
  const control = controlSelector ? target.querySelector(controlSelector) : target;
  if (!control) {
    return {
      found: false,
      inViewport: false,
      scrolled: false,
      reason: "control-missing",
      url: currentURL(),
      entry: readRect(target),
    };
  }

  let overflowing = null;
  let styled = null;
  for (let node = target.parentElement; node && node !== doc.documentElement && node !== doc.body; node = node.parentElement) {
    const style = typeof win.getComputedStyle === "function" ? win.getComputedStyle(node) : null;
    const overflowY = style?.overflowY ?? "";
    if (!/(auto|scroll|overlay)/.test(overflowY)) continue;
    if (!styled && (node.clientHeight ?? 0) > 0) styled = node;
    if ((node.scrollHeight ?? 0) > (node.clientHeight ?? 0) + 1) {
      overflowing = node;
      break;
    }
  }
  const scroller = overflowing ?? styled ?? doc.scrollingElement ?? doc.documentElement ?? null;
  const hasBoxScroller = Boolean(scroller && scroller !== doc.documentElement && scroller !== doc.body);

  const measure = () => {
    const innerWidth = Number.isFinite(win.innerWidth) ? win.innerWidth : 0;
    const innerHeight = Number.isFinite(win.innerHeight) ? win.innerHeight : 0;
    const entry = readRect(target);
    const controlRect = readRect(control);
    const scrollerRect = hasBoxScroller
      ? readRect(scroller)
      : { top: 0, bottom: innerHeight, left: 0, right: innerWidth, width: innerWidth, height: innerHeight };
    const visibleTop = round(Math.max(0, scrollerRect.top));
    const visibleBottom = round(Math.min(innerHeight, scrollerRect.bottom));
    const visibleLeft = round(Math.max(0, scrollerRect.left));
    const visibleRight = round(Math.min(innerWidth, scrollerRect.right));
    const visibleHeight = visibleBottom - visibleTop;
    const fits = (rect) =>
      rect.width > 0
      && rect.height > 0
      && rect.top >= visibleTop - 1
      && rect.bottom <= visibleBottom + 1
      && rect.left >= visibleLeft - 1
      && rect.right <= visibleRight + 1;
    const controlFits = fits(controlRect);
    const entryFits = fits(entry);
    const tallerThanViewport = visibleHeight > 0 && entry.height > visibleHeight;
    const inViewport = tallerThanViewport
      ? controlFits && entry.top < visibleBottom && entry.bottom > visibleTop
      : entryFits && controlFits;

    return {
      inViewport,
      innerWidth,
      innerHeight,
      visibleTop,
      visibleBottom,
      visibleLeft,
      visibleRight,
      scrollTop: scroller ? round(scroller.scrollTop ?? 0) : round(win.scrollY ?? 0),
      scrollHeight: scroller ? round(scroller.scrollHeight ?? 0) : 0,
      clientHeight: scroller ? round(scroller.clientHeight ?? 0) : innerHeight,
      scrollerRect,
      entry,
      controlRect,
    };
  };

  let state = measure();
  let scrolled = false;
  if (scroll && !state.inViewport) {
    scrolled = true;
    target.scrollIntoView?.({ block: "center", inline: "nearest", behavior: "instant" });
    state = measure();
    if (!state.inViewport && scroller && (scroller.scrollHeight ?? 0) > (scroller.clientHeight ?? 0) + 1) {
      const targetCenter = (state.controlRect.top + state.controlRect.bottom) / 2;
      const visibleCenter = (state.visibleTop + state.visibleBottom) / 2;
      const maxTop = Math.max(0, scroller.scrollHeight - scroller.clientHeight);
      const nextTop = Math.max(0, Math.min(maxTop, (scroller.scrollTop ?? 0) + (targetCenter - visibleCenter)));
      if (Math.abs(nextTop - (scroller.scrollTop ?? 0)) > 0.5) {
        scroller.scrollTop = nextTop;
        state = measure();
      }
    }
  }

  return {
    found: true,
    inViewport: state.inViewport,
    scrolled,
    url: currentURL(),
    viewport: { width: state.innerWidth, height: state.innerHeight },
    visible: { top: state.visibleTop, bottom: state.visibleBottom, left: state.visibleLeft, right: state.visibleRight },
    scroller: {
      scrollTop: state.scrollTop,
      scrollHeight: state.scrollHeight,
      clientHeight: state.clientHeight,
      rect: state.scrollerRect,
    },
    entry: state.entry,
    control: state.controlRect,
  };
}

/** Builds the renderer expression evaluated via `webContents.executeJavaScript`. */
export function buildViewportProbeScript(options) {
  return `(${inspectAndScrollViewport.toString()})(document, window, ${JSON.stringify(options)})`;
}

function geometrySettled(previous, current, tolerancePx) {
  if (!previous?.found || !current?.found) return false;
  return (
    Math.abs((current.entry?.top ?? 0) - (previous.entry?.top ?? 0)) <= tolerancePx
    && Math.abs((current.control?.top ?? 0) - (previous.control?.top ?? 0)) <= tolerancePx
    && Math.abs((current.scroller?.scrollTop ?? 0) - (previous.scroller?.scrollTop ?? 0)) <= tolerancePx
    && Math.abs((current.scroller?.scrollHeight ?? 0) - (previous.scroller?.scrollHeight ?? 0)) <= tolerancePx
  );
}

/**
 * Scrolls a target element into the visible viewport, re-scrolls if a competing navigation jump or
 * asynchronous layout expansion pushes it back out, and requires consecutive settled readings across
 * `stableMs` before succeeding. Fails with full geometry diagnostics when the target cannot settle.
 */
export async function waitForTargetInViewport({
  label = "target in viewport",
  probe,
  now = () => Date.now(),
  sleep = (ms) => new Promise((done) => setTimeout(done, ms)),
  timeoutMs = DEFAULT_TIMEOUT_MS,
  intervalMs = DEFAULT_INTERVAL_MS,
  stableMs = DEFAULT_STABLE_MS,
  minStableSamples = DEFAULT_MIN_STABLE_SAMPLES,
  positionTolerancePx = DEFAULT_POSITION_TOLERANCE_PX,
}) {
  const deadline = now() + timeoutMs;
  let attempts = 0;
  let scrollCount = 0;
  let resets = 0;
  let stableSince = null;
  let stableSamples = 0;
  let previousStable = null;
  let last = null;

  for (;;) {
    attempts += 1;
    let sample;
    try {
      sample = await probe({ scroll: stableSince === null });
    } catch (error) {
      sample = { found: false, inViewport: false, error: error instanceof Error ? error.message : String(error) };
    }
    last = sample;
    if (sample?.scrolled) scrollCount += 1;

    const currentTime = now();
    if (sample?.found && sample.inViewport) {
      if (stableSince === null) {
        stableSince = currentTime;
        stableSamples = 1;
        previousStable = sample;
      } else if (geometrySettled(previousStable, sample, positionTolerancePx)) {
        stableSamples += 1;
        previousStable = sample;
      } else {
        // Still inside the viewport, but layout or scrollTop shifted: restart the settle window.
        resets += 1;
        stableSince = currentTime;
        stableSamples = 1;
        previousStable = sample;
      }
      if (stableSamples >= minStableSamples && currentTime - stableSince >= stableMs) {
        return { ...sample, attempts, scrollCount, resets, stableSamples };
      }
    } else if (stableSince !== null) {
      resets += 1;
      stableSince = null;
      stableSamples = 0;
      previousStable = null;
    }

    if (currentTime > deadline) {
      throw new Error(
        `${label}: not reached in ${timeoutMs} ms (${JSON.stringify({ attempts, scrollCount, resets, stableSamples, last })})`,
      );
    }
    await sleep(intervalMs);
  }
}
