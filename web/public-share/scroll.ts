// Scroll positioning and prepend anchor preservation for bidirectional chat scrolling.

export interface ScrollAnchor {
  element: HTMLElement | null;
  topBefore: number;
  scrollHeightBefore: number;
  scrollYBefore: number;
}

/** Captures the first message visible below the sticky header before older messages are prepended. */
export function captureScrollAnchor(
  container: HTMLElement,
  stickyBottom = 0,
  doc: Document = document,
  win: Window = window,
): ScrollAnchor {
  const items = container.querySelectorAll<HTMLElement>(".public-message");
  let anchor: HTMLElement | null = null;
  for (const item of items) {
    const rect = item.getBoundingClientRect();
    if (rect.bottom > stickyBottom) {
      anchor = item;
      break;
    }
  }
  if (!anchor && items.length > 0) {
    anchor = items[0];
  }
  return {
    element: anchor,
    topBefore: anchor ? anchor.getBoundingClientRect().top : 0,
    scrollHeightBefore: doc.documentElement.scrollHeight,
    scrollYBefore: win.scrollY,
  };
}

/** Restores the viewport position after prepending older messages so the reader sees zero visual jump. */
export function restoreScrollAnchor(
  anchor: ScrollAnchor,
  doc: Document = document,
  win: Window = window,
): number {
  if (anchor.element && anchor.element.isConnected) {
    const rect = anchor.element.getBoundingClientRect();
    const hasLayout = rect.height > 0 || rect.top !== 0 || rect.bottom !== 0;
    if (hasLayout) {
      const delta = rect.top - anchor.topBefore;
      if (Math.abs(delta) > 0.5) {
        win.scrollBy({ top: delta, behavior: "auto" });
      }
      return delta;
    }
  }
  const heightDelta = doc.documentElement.scrollHeight - anchor.scrollHeightBefore;
  if (heightDelta > 0) {
    win.scrollTo({ top: anchor.scrollYBefore + heightDelta, behavior: "auto" });
    return heightDelta;
  }
  return 0;
}

export function scrollToStart(smooth = false, win: Window = window): void {
  win.scrollTo({ top: 0, behavior: smooth ? "smooth" : "auto" });
}

export function scrollToLatest(
  lastMessage: HTMLElement | null,
  smooth = false,
  doc: Document = document,
  win: Window = window,
): void {
  const behavior: ScrollBehavior = smooth ? "smooth" : "auto";
  const maxScroll = Math.max(0, doc.documentElement.scrollHeight - win.innerHeight);
  if (maxScroll > 0) {
    win.scrollTo({ top: maxScroll, behavior });
  } else if (lastMessage?.scrollIntoView) {
    lastMessage.scrollIntoView({ behavior, block: "end" });
  }
}

export function scrollToMessage(target: HTMLElement, smooth = false): void {
  target.scrollIntoView?.({ behavior: smooth ? "smooth" : "auto", block: "start" });
}

export function distanceFromBottom(doc: Document = document, win: Window = window): number {
  return Math.max(0, doc.documentElement.scrollHeight - (win.scrollY + win.innerHeight));
}
