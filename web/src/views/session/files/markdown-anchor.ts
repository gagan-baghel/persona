import { clearInstanceHighlights, setInstanceHighlights, supportsCustomHighlight } from "../../../lib/comment-highlights";
import { offsetIn, rangeInText, textOf } from "../../../lib/comment-marks";
import type { MarkdownAnchor } from "../../../lib/comments";
import { scrollBehavior } from "../../../ui/stream/motion";

const BLOCK = "p,h1,h2,h3,h4,h5,h6,li,td,th,blockquote,pre";
const CONTEXT = 32;

function elementAt(node: Node): Element | null {
  return node instanceof Element ? node : node.parentElement;
}

export function captureMarkdownAnchor(root: HTMLElement, range: Range, file: Pick<MarkdownAnchor, "mid" | "path">, revision: string | null): MarkdownAnchor | null {
  if (!root.contains(range.commonAncestorContainer)) return null;
  const exact = range.toString();
  if (!exact.trim()) return null;
  const start = offsetIn(root, range.startContainer, range.startOffset);
  const text = textOf(root);
  const nearest = elementAt(range.startContainer)?.closest(BLOCK);
  const block = nearest && root.contains(nearest) ? nearest : root;
  const path: number[] = [];
  for (let el = block; el !== root; el = el.parentElement!) path.unshift([...el.parentElement!.children].indexOf(el));
  const end = start + exact.length;
  if (text.slice(start, end) !== exact) return null;
  return {
    v: 1, ...file, revision, block: path, offset: offsetIn(block, range.startContainer, range.startOffset), exact,
    prefix: text.slice(Math.max(0, start - CONTEXT), start), suffix: text.slice(end, end + CONTEXT),
  };
}

/** Positional recovery is only for the same revision. After edits, the complete snapshot must have exactly one match. */
export function findMarkdownRange(root: HTMLElement, a: MarkdownAnchor, revision: string | undefined, complete: boolean): Range | null {
  const text = textOf(root);
  const matches = (at: number) => at >= a.prefix.length && text.startsWith(a.prefix, at - a.prefix.length) &&
    text.startsWith(a.exact, at) && text.startsWith(a.suffix, at + a.exact.length);
  const range = (at: number) => rangeInText(root, at, at + a.exact.length);
  if (revision && a.revision === revision) {
    const block = a.block.reduce<Element | null>((el, i) => el?.children.item(i) ?? null, root);
    if (block) {
      const start = offsetIn(root, block, 0) + a.offset;
      if (matches(start)) return range(start);
    }
  }
  if (!complete) return null;
  let match = -1;
  for (let at = text.indexOf(a.exact); at >= 0; at = text.indexOf(a.exact, at + 1)) {
    if (!matches(at)) continue;
    if (match >= 0) return null;
    match = at;
  }
  return match < 0 ? null : range(match);
}

/** Jump within the file scroller, not to the top of a potentially very long Markdown block. */
export function revealMarkdownRange(scroller: HTMLElement, range: Range): () => void {
  const start = elementAt(range.startContainer);
  const chunk = start?.closest<HTMLElement>("[data-markdown-chunk]");
  // A skipped chunk has no usable Range geometry yet. Lay out only the destination before measuring it.
  const visibility = chunk?.style.contentVisibility;
  if (chunk) chunk.style.contentVisibility = "visible";
  const position = () => {
    const rect = range.getClientRects?.()[0];
    if (!rect) return;
    const frame = scroller.getBoundingClientRect();
    const top = scroller.scrollTop + rect.top - frame.top - (scroller.clientHeight - rect.height) / 2;
    return { top, outside: rect.top < frame.top || rect.bottom > frame.bottom };
  };
  const target = position();
  let frame = 0;
  if (target) {
    const distant = Math.abs(target.top - scroller.scrollTop) > scroller.clientHeight;
    scroller.scrollTo({ top: target.top, behavior: distant ? "instant" : scrollBehavior() });
    if (distant) {
      // Nearby chunks can expand as they enter the viewport. Correct their estimate without animating through them.
      let passes = 4;
      const settle = () => {
        const next = position();
        if (next?.outside) scroller.scrollTo({ top: next.top, behavior: "instant" });
        if (--passes > 0) frame = requestAnimationFrame(settle);
      };
      frame = requestAnimationFrame(settle);
    }
  } else {
    start?.scrollIntoView?.({ block: "center", behavior: scrollBehavior() });
  }
  const owner = Symbol();
  if (supportsCustomHighlight()) setInstanceHighlights(owner, [], [range]);
  const clear = () => {
    if (chunk) chunk.style.contentVisibility = visibility ?? "";
    clearInstanceHighlights(owner);
  };
  const timer = window.setTimeout(clear, 2500);
  return () => { cancelAnimationFrame(frame); window.clearTimeout(timer); clear(); };
}
