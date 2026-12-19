// Where picked words sit in the transcript (#2437): a selection becomes a TextAnchor (the message it is in and the
// offsets in that message's text), and an anchor becomes a Range again after the transcript re-rendered, so the spot
// can be lit and numbered while its comment waits in the composer. A message's text is its text nodes joined, which is
// stable across renders as long as the words are the same; when they moved the words are looked for near where they were.
import type { TextAnchor } from "./comments";

const ITEM = "[data-items]";
const SELECTABLE = `${ITEM}, [data-answer="streaming"]`;
const REPLY = "[data-latest-text] [data-answer]";
/** How many characters before the words are kept to tell the same words apart when the text moved. */
const BEFORE = 16;

function textNodes(root: Node): Text[] {
  const out: Text[] = [];
  const walk = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  for (let n = walk.nextNode(); n; n = walk.nextNode()) out.push(n as Text);
  return out;
}

/** The text of an element as the anchors count it. */
export function textOf(root: Node): string {
  return textNodes(root)
    .map((n) => n.data)
    .join("");
}

// Represent a child index as the node immediately after the boundary in document order.
// A null node marks the end of the root. Only text contributes to the character count.
function boundary(root: Node, node: Node, offset: number) {
  if (!root.contains(node) || !Number.isInteger(offset) || offset < 0) return null;
  if (node instanceof CharacterData) {
    if (offset > node.length) return null;
    return { node, offset: node.nodeType === Node.TEXT_NODE ? offset : 0 };
  }
  if (offset > node.childNodes.length) return null;
  if (offset < node.childNodes.length) return { node: node.childNodes[offset], offset: 0 };
  while (node !== root && !node.nextSibling) node = node.parentNode!;
  return { node: node === root ? null : node.nextSibling, offset: 0 };
}

/** Where (node, offset) is in the root's text; -1 for an invalid or external point. */
export function offsetIn(root: Node, node: Node, offset: number): number {
  const point = boundary(root, node, offset);
  if (!point) return -1;
  const walk = document.createTreeWalker(root);
  let seen = 0;
  for (let n: Node | null = root; n && n !== point.node; n = walk.nextNode()) {
    if (n.nodeType === Node.TEXT_NODE) seen += (n as Text).length;
  }
  return seen + point.offset;
}

/** The anchor of a selection inside one message of the transcript; null for words across messages or outside any. */
export function anchorOf(range: Range): TextAnchor | null {
  const edge = (node: Node, offset: number, end: boolean) => {
    const el = node instanceof Element ? node : node.parentElement;
    const own = el?.closest<HTMLElement>(SELECTABLE);
    if (own || !(node instanceof Element)) return own;
    const child = node.children.length ? node.childNodes[offset - Number(end)] : undefined;
    if (!(child instanceof Element)) return undefined;
    if (child.matches(SELECTABLE)) return child as HTMLElement;
    const roots = child.querySelectorAll<HTMLElement>(SELECTABLE);
    return roots[end ? roots.length - 1 : 0];
  };
  const root = edge(range.startContainer, range.startOffset, false);
  if (!root || root !== edge(range.endContainer, range.endOffset, true)) return null;
  const from = boundary(root, range.startContainer, range.startOffset);
  const to = boundary(root, range.endContainer, range.endOffset);
  const walk = document.createTreeWalker(root);
  let start = from ? -1 : 0;
  let text = "";
  for (let n = walk.nextNode(); n; n = walk.nextNode()) {
    if (n === from?.node) start = text.length + from.offset;
    if (n === to?.node) {
      if (to.offset) text += (n as Text).data.slice(0, to.offset);
      break;
    }
    if (n.nodeType === Node.TEXT_NODE) text += (n as Text).data;
  }
  const end = text.length;
  if (start < 0 || end <= start) return null;
  const item = (root.dataset.items ?? "").split(/\s+/)[0];
  const turn = item ? undefined : root.closest<HTMLElement>("[data-comment-turn]")?.dataset.commentTurn;
  const id = item || turn;
  const exact = text.slice(start, end);
  // Wrapper boundaries can include text outside the message.
  if (!id || ((!from || !to) && exact !== range.toString())) return null;
  return { item: id, ...(turn ? { turn: true } : {}), version: root.dataset.replyTranslation ?? "original", start, end, exact, before: text.slice(Math.max(0, start - BEFORE), start) };
}

/** The offset of `exact` in `text` for an anchor that was at `near` with `before` in front of it: the matches that still
 *  have the same words in front come first, then the one nearest to where it was; -1 when it is not there. */
export function nearest(text: string, exact: string, near: number, before = ""): number {
  if (!exact) return -1;
  let best = -1;
  let bestSame = false;
  for (let at = text.indexOf(exact); at >= 0; at = text.indexOf(exact, at + 1)) {
    const same = Boolean(before) && text.slice(Math.max(0, at - before.length), at) === before;
    if (best < 0 || (same && !bestSame) || (same === bestSame && Math.abs(at - near) < Math.abs(best - near))) {
      best = at;
      bestSame = same;
    }
  }
  return best;
}

/** The anchor's words as a Range in the message under `scope`; null when the message or the words are not there. */
export function rangeFor(scope: ParentNode, a: TextAnchor): Range | null {
  if (a.turn) {
    const segment = [...scope.querySelectorAll<HTMLElement>("[data-comment-turn]")].find((el) => el.dataset.commentTurn === a.item);
    const reply = segment?.querySelector<HTMLElement>(REPLY);
    return reply ? rangeInMessage(reply, a) : null;
  }
  const root = [...scope.querySelectorAll<HTMLElement>(ITEM)].find((el) => (el.dataset.items ?? "").split(/\s+/).includes(a.item));
  return root ? rangeInMessage(root, a) : null;
}

export function turnCommentReply(message: HTMLElement): HTMLElement | null | undefined {
  return message.closest("[data-comment-turn]")?.querySelector<HTMLElement>(REPLY);
}

export function rangeInMessage(root: HTMLElement, a: TextAnchor): Range | null {
  if (!a.exact) return null;
  const nodes = textNodes(root);
  const text = nodes.map((n) => n.data).join("");
  // Offsets and preceding text describe one language version. Across versions only an unambiguous literal match is safe.
  const withoutOffsets = a.start === a.end || a.version !== undefined && a.version !== (root.dataset.replyTranslation ?? "original");
  const start = withoutOffsets
    ? text.indexOf(a.exact)
    : text.slice(a.start, a.end) === a.exact ? a.start : nearest(text, a.exact, a.start, a.before);
  if (start < 0) return null;
  if (withoutOffsets && text.indexOf(a.exact, start + 1) >= 0) return null;
  return rangeAt(nodes, start, start + a.exact.length);
}

/** A range in the joined text of a DOM subtree. */
export function rangeInText(root: Node, start: number, end: number): Range | null {
  return rangeAt(textNodes(root), start, end);
}

function rangeAt(nodes: readonly Text[], start: number, end: number): Range | null {
  const range = document.createRange();
  let seen = 0;
  let began = false;
  for (const n of nodes) {
    const next = seen + n.data.length;
    if (!began && start < next) {
      range.setStart(n, start - seen);
      began = true;
    }
    if (began && end <= next) {
      range.setEnd(n, end - seen);
      return range;
    }
    seen = next;
  }
  return null;
}

// ── going back to a comment's spot ───────────────────────

type Jumper = (id: string) => boolean;
const jumpers = new Set<Jumper>();

/** The transcript says it can scroll to a comment's words (while it is mounted). Returns the way to take it back. */
export function onJumpToComment(fn: Jumper): () => void {
  jumpers.add(fn);
  return () => {
    jumpers.delete(fn);
  };
}

/** Scrolls the transcript to the words of the comment with this id; false when no transcript shows them. */
export function jumpToComment(id: string): boolean {
  for (const j of jumpers) if (j(id)) return true;
  return false;
}

export interface PaneBounds {
  left: number;
  top: number;
  right: number;
  bottom: number;
}

/** Measures an element's viewport bounds, returning null when detached or zero-sized. */
export function readElementBounds(el: Element | null | undefined): PaneBounds | null {
  if (!el) return null;
  const r = el.getBoundingClientRect();
  if (r.width <= 0 || r.height <= 0) return null;
  return { left: r.left, top: r.top, right: r.right, bottom: r.bottom };
}

export function sameBounds(a: PaneBounds | null, b: PaneBounds | null): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  return a.left === b.left && a.top === b.top && a.right === b.right && a.bottom === b.bottom;
}
