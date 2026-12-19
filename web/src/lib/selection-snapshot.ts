import { copyText } from "../ui/atoms";
import { clipboardHtml, copyRichClipboard } from "../ui/richClipboard";

// Selection DOM normalization & sanitization engine (#26108): converts an arbitrary DOM Range inside a chat
// message (transcript or side reading panel) into clean, sanitized rich HTML suitable for local share-image export.
//
// Core guarantees:
// 1. Single-block selections (within one <li>, <p>, <blockquote>, heading, or single table cell) strip isolated
//    list/quote/table shells into a clean left-aligned <p> while preserving inline formatting & KaTeX.
// 2. Cross-block selections preserve list semantics (<ol start={origIndex}>), attach restrained muted ellipses
//    (.share-ellipsis) when starting/ending mid-block, and compute an optional `expandedHtml` aligned to full
//    start/end block boundaries.
// 3. Complex structures stay intact: atomic inline nodes (.katex, inline <code>) snap to whole units, code blocks
//    keep their wrapper & language bar without interactive buttons, tables keep <thead> and full <tr> rows, and
//    comment pins/<mark> highlights/scripts/event handlers/unsafe URLs are stripped.

export interface SelectionSnapshot {
  /** Normalized, sanitized rich HTML of the user's exact selection. */
  html: string;
  /** Sanitized rich HTML expanded to complete start/end block boundaries when `hasPartialEdges` is true. */
  expandedHtml?: string;
  /** True when the selection starts or ends mid-block with non-whitespace content outside the range. */
  hasPartialEdges: boolean;
  /** Clean plain text of the selected content (excluding synthetic ellipses). */
  plainText: string;
}

export interface CaptureSelectionOptions {
  /** Message container boundary so DOM climbing and expansion never cross outside the owning message. */
  boundary?: Element | null;
}

const SINGLE_BLOCK_TAGS = new Set(["LI", "P", "BLOCKQUOTE", "H1", "H2", "H3", "H4", "H5", "H6", "TD", "TH", "DT", "DD"]);
const TEXT_BLOCK_TAGS = new Set(["LI", "P", "BLOCKQUOTE", "H1", "H2", "H3", "H4", "H5", "H6", "PRE", "TD", "TH", "DT", "DD"]);
const NESTED_BLOCK_SELECTOR = "p, ul, ol, li, pre, blockquote, table, h1, h2, h3, h4, h5, h6, hr, [data-code-block], [data-mermaid], .md-table";
const ATOMIC_BLOCK_SELECTOR = "[data-mermaid], [data-code-block], .code-block, .md-table, table";
const NON_CONTENT_SELECTOR = [
  "script",
  "style",
  "noscript",
  "template",
  "iframe",
  "object",
  "embed",
  "applet",
  "base",
  "meta",
  "link",
  "frame",
  "frameset",
  "xmp",
  "noembed",
  "noframes",
  "plaintext",
  "animate",
  "animatemotion",
  "animatetransform",
  "set",
  "discard",
  "form",
  "textarea",
  "select",
  "button",
  "input:not([type='checkbox'])",
  "[data-comment-pin]",
  "[data-comment-pin-id]",
  "[data-comment-mark]",
  "[data-comment-marks]",
  "[data-code-copy]",
  "[data-code-wrap]",
  "[data-code-share]",
  "[data-code-notice]",
  "[data-table-copy]",
  "[data-table-share]",
  "[data-mermaid-actions]",
  "[data-mermaid-source-head]",
  "[data-quote-copy]",
  "[data-quote-fold]",
  "[data-html-card-actions]",
  "[data-html-floating-bar]",
].join(", ");

const SVG_NAMESPACE = "http://www.w3.org/2000/svg";
const ELLIPSIS_SKIP_TAGS = new Set(["PRE", "TABLE", "HR", "IMG", "SVG"]);
const BLOCK_WRAP_TAGS = new Set(["OL", "UL", "LI", "BLOCKQUOTE", "DIV", "SECTION", "ARTICLE", "P", "H1", "H2", "H3", "H4", "H5", "H6"]);
const UNSAFE_CSS_DIRECTIVES =
  /expression\s*\(|@(?:import|font-face|namespace)\b|behavior\s*:|-moz-binding|javascript\s*:|(?:image-set|-webkit-image-set|image|cross-fade|element|src)\s*\(/i;
const UNSAFE_CSS_PATTERN =
  /url\s*\(|expression\s*\(|@(?:import|font-face|namespace)\b|behavior\s*:|-moz-binding|javascript\s*:|(?:image-set|-webkit-image-set|image|cross-fade|element|src)\s*\(/i;
const CSS_URL_CALL = /url\s*\(([^)]*)\)/gi;
// SVG/Mermaid styles may reference intra-document markers/gradients via url(#id) but never external/data/script URLs.
const SAFE_LOCAL_FRAGMENT_URL = /^\s*(?:#[\w.:-]+|"#[\w.:-]+"|'#[\w.:-]+')\s*$/;
const SAFE_DATA_IMAGE_URL = /^data:image\/(?:png|jpe?g|gif|webp|avif|bmp|x-icon|vnd\.microsoft\.icon)(?:;[^,]*)?,/i;
const URL_SCHEME_PREFIX = /^([a-z][a-z0-9+.-]*):/i;
const SRCSET_DESCRIPTOR = /^\d+(?:\.\d+)?[wx]$/i;

/** Strip CSS comments and decode backslash escapes before scanning for unsafe directives or URLs. */
function normalizeCssForSafety(raw: string): string {
  return raw
    .replace(/\/\*[\s\S]*?(?:\*\/|$)/g, "")
    .replace(/\\(?:\r\n|[\r\n\f])/g, "")
    .replace(/\\([0-9a-fA-F]{1,6})[\t\n\f\r ]?/g, (_, hex: string) => {
      const code = Number.parseInt(hex, 16);
      return code > 0 && code <= 0x10ffff ? String.fromCodePoint(code) : "\ufffd";
    })
    .replace(/\\([\s\S])/g, "$1");
}

function hasUnsafeCssUrl(css: string): boolean {
  CSS_URL_CALL.lastIndex = 0;
  let closed = 0;
  for (let m = CSS_URL_CALL.exec(css); m; m = CSS_URL_CALL.exec(css)) {
    closed++;
    if (!SAFE_LOCAL_FRAGMENT_URL.test(m[1] ?? "")) return true;
  }
  const opened = (css.match(/url\s*\(/gi) ?? []).length;
  return opened !== closed;
}

function hasUnsafeSvgCss(raw: string): boolean {
  // Reject `<` so serialized <style> blocks can never break out via `</style>` when re-parsed into HTML.
  if (raw.includes("<")) return true;
  const normalized = normalizeCssForSafety(raw);
  if (normalized.includes("<")) return true;
  if (UNSAFE_CSS_DIRECTIVES.test(raw) || UNSAFE_CSS_DIRECTIVES.test(normalized)) return true;
  return hasUnsafeCssUrl(raw) || hasUnsafeCssUrl(normalized);
}

/** Returns the selected element when `range` wraps exactly one whole rich block (e.g. `range.selectNode(block)`). */
function singleSelectedBlock(range: Range): Element | null {
  if (
    range.startContainer.nodeType !== Node.ELEMENT_NODE ||
    range.startContainer !== range.endContainer ||
    range.endOffset - range.startOffset !== 1
  ) {
    return null;
  }
  const node = range.startContainer.childNodes[range.startOffset];
  if (!(node instanceof Element)) return null;
  return node.matches(ATOMIC_BLOCK_SELECTOR) ? node : null;
}

function asElement(node: Node | null): Element | null {
  if (!node) return null;
  return node.nodeType === Node.ELEMENT_NODE ? (node as Element) : node.parentElement;
}

function isWithin(node: Node | null, boundary: Element | null): boolean {
  if (!node) return false;
  if (!boundary) return true;
  return boundary === node || boundary.contains(node);
}

/** Nearest ancestor (inclusive) matching `predicate`, stopping at `boundary` (inclusive if allowed). */
function closestWithin(node: Node | null, boundary: Element | null, predicate: (el: Element) => boolean, includeBoundary = false): Element | null {
  let cur = asElement(node);
  while (cur) {
    if (!includeBoundary && cur === boundary) break;
    if (predicate(cur)) return cur;
    if (cur === boundary) break;
    cur = cur.parentElement;
  }
  return null;
}

function isInlineCode(el: Element): boolean {
  return el.tagName === "CODE" && !el.closest("pre");
}

function isAtomicInline(el: Element): boolean {
  return el.classList.contains("katex-display") || el.classList.contains("katex") || isInlineCode(el);
}

/** Find outermost atomic inline unit (.katex-display > .katex > inline <code>) enclosing `node` within `boundary`. */
function enclosingAtom(node: Node, boundary: Element | null): Element | null {
  let found: Element | null = null;
  let cur = asElement(node);
  while (cur && cur !== boundary) {
    if (isAtomicInline(cur)) found = cur;
    cur = cur.parentElement;
  }
  return found;
}

/** Clamps `range` inside `boundary` so selections cannot escape the message card. Returns false if empty/outside. */
function clampToBoundary(range: Range, boundary: Element): boolean {
  const bRange = boundary.ownerDocument.createRange();
  bRange.selectNodeContents(boundary);
  // DOM spec: A_TO_B compares `range.B` against `bRange.A`.
  // Range starts at/after boundary end, or ends at/before boundary start -> outside boundary.
  if (range.compareBoundaryPoints(Range.END_TO_START, bRange) >= 0) return false;
  if (range.compareBoundaryPoints(Range.START_TO_END, bRange) <= 0) return false;
  if (range.compareBoundaryPoints(Range.START_TO_START, bRange) < 0) {
    range.setStart(bRange.startContainer, bRange.startOffset);
  }
  if (range.compareBoundaryPoints(Range.END_TO_END, bRange) > 0) {
    range.setEnd(bRange.endContainer, bRange.endOffset);
  }
  return !range.collapsed;
}

/** Walk meaningful text nodes inside `range` to trim leading/trailing boundary artifacts (e.g. offset 0 of next block). */
function trimRangeEndpoints(range: Range): void {
  const root = range.commonAncestorContainer;
  const doc = root.ownerDocument ?? document;
  const walker = doc.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
    acceptNode(node) {
      const parent = node.parentElement;
      if (parent?.closest(NON_CONTENT_SELECTOR)) return NodeFilter.FILTER_REJECT;
      return NodeFilter.FILTER_ACCEPT;
    },
  });

  // Collect text nodes that intersect `range` with non-empty text inside `range`.
  let firstNode: Text | null = null;
  let firstStart = 0;
  let lastNode: Text | null = null;
  let lastEnd = 0;

  const inspect = (text: Text) => {
    const len = text.data.length;
    if (len === 0) return;
    if (typeof range.intersectsNode === "function" && !range.intersectsNode(text)) return;
    let s = 0;
    let e = len;
    if (text === range.startContainer) s = range.startOffset;
    if (text === range.endContainer) e = range.endOffset;
    if (e <= s) return;
    const slice = text.data.slice(s, e);
    if (!slice.trim()) return;
    const leadWs = slice.length - slice.trimStart().length;
    const trailWs = slice.length - slice.trimEnd().length;
    if (!firstNode) {
      firstNode = text;
      firstStart = s + leadWs;
    }
    lastNode = text;
    lastEnd = e - trailWs;
  };

  if (root.nodeType === Node.TEXT_NODE) {
    inspect(root as Text);
  } else {
    for (let n = walker.nextNode(); n; n = walker.nextNode()) {
      inspect(n as Text);
    }
  }

  // Only tighten to text nodes when we aren't dropping selected media/math elements outside those text nodes.
  if (firstNode && lastNode) {
    const probe = doc.createRange();
    probe.setStart(firstNode, firstStart);
    probe.setEnd(lastNode, lastEnd);
    const hasEdgeMedia = (side: "start" | "end") => {
      const edge = doc.createRange();
      if (side === "start") {
        edge.setStart(range.startContainer, range.startOffset);
        edge.setEnd(firstNode!, firstStart);
      } else {
        edge.setStart(lastNode!, lastEnd);
        edge.setEnd(range.endContainer, range.endOffset);
      }
      if (edge.collapsed) return false;
      const frag = edge.cloneContents();
      return Boolean(frag.querySelector("img, svg, .katex, .katex-display, hr"));
    };
    if (!hasEdgeMedia("start")) range.setStart(firstNode, firstStart);
    if (!hasEdgeMedia("end")) range.setEnd(lastNode, lastEnd);
  }
}

/** Snap atomic inline nodes (.katex, inline <code>) and multi-cell/multi-row table edges to clean boundaries. */
function snapComplexBoundaries(range: Range, boundary: Element | null): void {
  const startAtom = enclosingAtom(range.startContainer, boundary);
  if (startAtom && isWithin(startAtom, boundary)) range.setStartBefore(startAtom);

  const endAtom = enclosingAtom(range.endContainer, boundary);
  if (endAtom && isWithin(endAtom, boundary)) range.setEndAfter(endAtom);

  // Table snapping: if selection spans outside a single cell, snap start/end rows to complete <tr> boundaries.
  const startCell = closestWithin(range.startContainer, boundary, (el) => el.tagName === "TD" || el.tagName === "TH");
  const endCell = closestWithin(range.endContainer, boundary, (el) => el.tagName === "TD" || el.tagName === "TH");
  const sameSingleCell = Boolean(startCell && startCell === endCell);

  if (!sameSingleCell) {
    const startRow = closestWithin(range.startContainer, boundary, (el) => el.tagName === "TR");
    if (startRow && isWithin(startRow, boundary)) range.setStartBefore(startRow);
    const endRow = closestWithin(range.endContainer, boundary, (el) => el.tagName === "TR");
    if (endRow && isWithin(endRow, boundary)) range.setEndAfter(endRow);
  }
}

/** Compute the 1-based ordinal of `li` within its parent `<ol>`, honoring `<ol start>` and `<li value>`. */
function olStartIndexFor(ol: HTMLOListElement, li: Element): number {
  const explicitVal = li.getAttribute("value");
  if (explicitVal !== null) {
    const parsed = Number.parseInt(explicitVal, 10);
    if (Number.isFinite(parsed)) return parsed;
  }
  const startAttr = ol.getAttribute("start");
  const base = startAttr !== null ? Number.parseInt(startAttr, 10) : 1;
  const startBase = Number.isFinite(base) ? base : 1;
  let index = startBase;
  for (const child of Array.from(ol.children)) {
    if (child === li) return index;
    if (child.tagName === "LI") {
      const childVal = child.getAttribute("value");
      if (childVal !== null) {
        const parsed = Number.parseInt(childVal, 10);
        if (Number.isFinite(parsed)) {
          index = parsed + 1;
          continue;
        }
      }
      index++;
    }
  }
  return startBase;
}

/** Resolve the first <li> inside `ol` that contains or starts at `(startContainer, startOffset)`. */
function firstSelectedLiInOl(ol: HTMLOListElement, range: Range): Element | null {
  if (range.startContainer === ol) {
    for (let i = range.startOffset; i < ol.childNodes.length; i++) {
      const n = ol.childNodes[i];
      if (n instanceof Element && n.tagName === "LI") return n;
    }
    return null;
  }
  let cur = asElement(range.startContainer);
  while (cur && cur.parentElement !== ol) cur = cur.parentElement;
  return cur && cur.tagName === "LI" ? cur : null;
}

/** Returns true if a sub-range contains non-whitespace content (excluding UI chrome like buttons/pins). */
function hasVisibleContent(range: Range): boolean {
  if (range.collapsed) return false;
  const frag = range.cloneContents();
  frag.querySelectorAll(NON_CONTENT_SELECTOR).forEach((el) => el.remove());
  if ((frag.textContent ?? "").trim().length > 0) return true;
  return Boolean(frag.querySelector("img, svg, .katex"));
}

/** Find the innermost text-bearing block enclosing `node` within `boundary`, falling back to `boundary` when it is a plain-text bubble. */
function nearestTextBlock(node: Node, boundary: Element | null): Element | null {
  const block = closestWithin(node, boundary, (el) => TEXT_BLOCK_TAGS.has(el.tagName));
  if (block) return block;
  if (boundary && !boundary.querySelector(NESTED_BLOCK_SELECTOR)) return boundary;
  return null;
}

/** Detect whether the selection starts or ends mid-block with visible content outside the selected portion. */
function detectPartialEdges(
  range: Range,
  boundary: Element | null,
): {
  hasLeading: boolean;
  hasTrailing: boolean;
  startBlock: Element | null;
  endBlock: Element | null;
} {
  const doc = range.startContainer.ownerDocument ?? document;
  const startBlock = nearestTextBlock(range.startContainer, boundary);
  const endBlock = nearestTextBlock(range.endContainer, boundary);

  let hasLeading = false;
  if (startBlock && startBlock.tagName !== "TD" && startBlock.tagName !== "TH") {
    const before = doc.createRange();
    before.selectNodeContents(startBlock);
    if (before.compareBoundaryPoints(Range.START_TO_START, range) < 0) {
      before.setEnd(range.startContainer, range.startOffset);
      hasLeading = hasVisibleContent(before);
    }
  } else if (startBlock && (startBlock.tagName === "TD" || startBlock.tagName === "TH")) {
    // Only mark cell-internal partial edges when staying inside that single cell.
    if (startBlock === endBlock) {
      const before = doc.createRange();
      before.selectNodeContents(startBlock);
      before.setEnd(range.startContainer, range.startOffset);
      hasLeading = hasVisibleContent(before);
    }
  }

  let hasTrailing = false;
  if (endBlock && endBlock.tagName !== "TD" && endBlock.tagName !== "TH") {
    const after = doc.createRange();
    after.selectNodeContents(endBlock);
    if (range.compareBoundaryPoints(Range.END_TO_END, after) < 0) {
      after.setStart(range.endContainer, range.endOffset);
      hasTrailing = hasVisibleContent(after);
    }
  } else if (endBlock && (endBlock.tagName === "TD" || endBlock.tagName === "TH")) {
    if (startBlock === endBlock) {
      const after = doc.createRange();
      after.selectNodeContents(endBlock);
      after.setStart(range.endContainer, range.endOffset);
      hasTrailing = hasVisibleContent(after);
    }
  }

  return { hasLeading, hasTrailing, startBlock, endBlock };
}

/** Checks if `range` lies strictly inside a single non-code block (<li>, <p>, <blockquote>, heading, or single cell)
 *  with no nested block elements in the cloned fragment. */
function isSingleBlockSelection(range: Range, boundary: Element | null, cloned: DocumentFragment): boolean {
  // Never strip a code block into a paragraph.
  if (closestWithin(range.startContainer, boundary, (el) => el.tagName === "PRE")) return false;
  if (closestWithin(range.endContainer, boundary, (el) => el.tagName === "PRE")) return false;

  const startSingle = closestWithin(range.startContainer, boundary, (el) => SINGLE_BLOCK_TAGS.has(el.tagName));
  const endSingle = closestWithin(range.endContainer, boundary, (el) => SINGLE_BLOCK_TAGS.has(el.tagName));

  if (startSingle && startSingle === endSingle) {
    // Make sure the selection didn't grab nested lists/code/tables inside an <li> or <blockquote>.
    return !cloned.querySelector(NESTED_BLOCK_SELECTOR);
  }

  // Handle triple-click / element-level selection where the range wraps exactly one single block child (e.g. one <li>).
  const elements = Array.from(cloned.children);
  const nonEmptyTexts = Array.from(cloned.childNodes).filter(
    (n) => n.nodeType === Node.TEXT_NODE && (n.nodeValue ?? "").trim().length > 0,
  );
  if (nonEmptyTexts.length === 0 && elements.length === 1) {
    let sole: Element = elements[0];
    while ((sole.tagName === "OL" || sole.tagName === "UL") && sole.children.length === 1 && sole.children[0].tagName === "LI") {
      sole = sole.children[0];
    }
    if (SINGLE_BLOCK_TAGS.has(sole.tagName) && !sole.querySelector(NESTED_BLOCK_SELECTOR)) {
      return true;
    }
  }

  return false;
}

/** Unwrap isolated single-block shells (<li>, <ol><li>, <p>, <blockquote>, heading) into flat inline children. */
function unwrapSingleBlockChildren(frag: DocumentFragment): DocumentFragment {
  const doc = frag.ownerDocument ?? document;
  const out = doc.createDocumentFragment();
  const elements = Array.from(frag.children);
  const nonEmptyTexts = Array.from(frag.childNodes).filter(
    (n) => n.nodeType === Node.TEXT_NODE && (n.nodeValue ?? "").trim().length > 0,
  );
  if (nonEmptyTexts.length === 0 && elements.length === 1) {
    let cur: Element = elements[0];
    while (
      (cur.tagName === "OL" || cur.tagName === "UL" || SINGLE_BLOCK_TAGS.has(cur.tagName)) &&
      cur.children.length === 1 &&
      (cur.children[0].tagName === "LI" || cur.children[0].tagName === "P") &&
      !cur.querySelector("pre, table")
    ) {
      // Only unwrap if there is no sibling text outside the single child.
      const ownText = Array.from(cur.childNodes).some(
        (n) => n.nodeType === Node.TEXT_NODE && (n.nodeValue ?? "").trim().length > 0,
      );
      if (ownText) break;
      cur = cur.children[0];
    }
    if (SINGLE_BLOCK_TAGS.has(cur.tagName)) {
      while (cur.firstChild) out.appendChild(cur.firstChild);
      return out;
    }
  }
  while (frag.firstChild) out.appendChild(frag.firstChild);
  return out;
}

/** Build a clean code-block header carrying only the language label (buttons and notices omitted). */
function buildCleanCodeHead(sourceCodeBlock: Element, doc: Document): HTMLElement | null {
  const sourceBar = sourceCodeBlock.querySelector("[data-code-bar]");
  if (!sourceBar) return null;
  const clone = sourceBar.cloneNode(true) as HTMLElement;
  clone.querySelectorAll(NON_CONTENT_SELECTOR).forEach((el) => el.remove());
  // Remove empty action containers left behind after stripping buttons.
  clone.querySelectorAll("div").forEach((div) => {
    if (!div.textContent?.trim() && div.children.length === 0) div.remove();
  });
  if (!clone.textContent?.trim()) return null;
  const head = doc.createElement("div");
  head.setAttribute("data-code-head", "");
  head.appendChild(clone);
  return head;
}

/** Collect ancestor elements from `node` up to `stop` (exclusive), innermost to outermost. */
function ancestorChain(node: Node, stop: Node | null): Element[] {
  const out: Element[] = [];
  let cur = asElement(node);
  while (cur && cur !== stop) {
    out.push(cur);
    cur = cur.parentElement;
  }
  return out;
}

function containsOnlyLists(el: Element): boolean {
  return el.childElementCount > 0 && Array.from(el.childNodes).every((child) => {
    if (child instanceof Element) return child.matches("ul, ol");
    return child.nodeType !== Node.TEXT_NODE || !child.nodeValue?.trim();
  });
}

function restoreListStart(list: HTMLOListElement, copy: Element, range: Range): void {
  const first = firstSelectedLiInOl(list, range);
  if (!first) return;
  const number = olStartIndexFor(list, first);
  if (number !== 1 || copy.hasAttribute("start")) copy.setAttribute("start", String(number));
}

/** A range can start after the first list item. Its partially cloned lists need the original number. */
function restoreLeadingListStarts(container: Element, inner: readonly Element[], range: Range): void {
  const lists = inner.filter((el): el is HTMLOListElement => el instanceof HTMLOListElement).reverse();
  let child = firstMeaningfulElement(container);
  for (const list of lists) {
    while (child && child.tagName !== "OL") child = firstMeaningfulElement(child);
    if (!child) break;
    restoreListStart(list, child, range);
    child = firstMeaningfulElement(child);
  }
}

/** Copy the exact range, keeping the semantic elements omitted by Range.cloneContents(). */
export function copySelection(text: string, range?: Range): Promise<boolean> {
  if (!range || range.collapsed || !range.commonAncestorContainer.isConnected) return copyText(text);
  const common = asElement(range.commonAncestorContainer);
  const scope = common?.closest(".prose-j, [data-bubble-text], [data-answer], [data-user-bubble]") ?? null;
  const contents = document.createElement("div");
  contents.append(range.cloneContents());
  restoreLeadingListStarts(contents, ancestorChain(range.startContainer, common), range);

  let wrapped: Element = contents;
  for (const ancestor of ancestorChain(range.commonAncestorContainer, scope)) {
    if (!ancestor.matches("a, b, blockquote, code, del, em, h1, h2, h3, h4, h5, h6, i, li, ol, p, pre, s, strong, sub, sup, table, tbody, td, th, thead, tr, u, ul")) continue;
    const shell = ancestor.cloneNode(false) as Element;
    if (ancestor instanceof HTMLOListElement) restoreListStart(ancestor, shell, range);
    shell.append(wrapped);
    wrapped = shell;
  }
  return copyRichClipboard({ text, html: clipboardHtml(wrapped) });
}

/** Rebuild structural wrappers above `commonAncestorContainer` (e.g. <ol start>, <ul>, <table> + <thead>, .code-block, <blockquote>)
 *  and repair leading partial structures that `cloneContents()` clipped inside `commonAncestorContainer`. */
function normalizeClonedStructure(
  range: Range,
  boundary: Element | null,
  rawFrag: DocumentFragment,
): HTMLDivElement {
  const doc = range.startContainer.ownerDocument ?? document;
  const container = doc.createElement("div");

  // 1. Single-block shell stripping -> clean left-aligned <p>
  if (isSingleBlockSelection(range, boundary, rawFrag)) {
    const p = doc.createElement("p");
    p.appendChild(unwrapSingleBlockChildren(rawFrag));
    container.appendChild(p);
    return container;
  }

  const commonEl = asElement(range.commonAncestorContainer);
  const startInsideCommon = ancestorChain(range.startContainer, commonEl);

  // Check if startContainer started inside a [data-code-block] or <table> strictly below commonAncestorContainer.
  const leadingCodeBlock = startInsideCommon.find((el) => el.hasAttribute("data-code-block") || el.classList.contains("code-block")) ?? null;
  const leadingTable = startInsideCommon.find((el) => el.tagName === "TABLE") as HTMLTableElement | undefined;

  container.appendChild(rawFrag);
  restoreLeadingListStarts(container, startInsideCommon, range);

  // Repair leading clipped code block head (when selection started inside <pre>, losing [data-code-head]).
  if (leadingCodeBlock) {
    const firstEl = firstMeaningfulElement(container);
    if (firstEl && (firstEl.hasAttribute("data-code-block") || firstEl.classList.contains("code-block"))) {
      if (!firstEl.querySelector("[data-code-bar]")) {
        const head = buildCleanCodeHead(leadingCodeBlock, doc);
        if (head) firstEl.prepend(head);
      }
    } else if (firstEl?.tagName === "PRE") {
      const wrap = doc.createElement("div");
      wrap.className = "code-block";
      wrap.setAttribute("data-code-block", "");
      const head = buildCleanCodeHead(leadingCodeBlock, doc);
      if (head) wrap.appendChild(head);
      firstEl.replaceWith(wrap);
      wrap.appendChild(firstEl);
    }
  }

  // Repair leading clipped <table> missing its <thead>.
  if (leadingTable) {
    const origThead = leadingTable.querySelector(":scope > thead");
    const firstTable = container.querySelector("table");
    if (origThead && firstTable && !firstTable.querySelector(":scope > thead")) {
      firstTable.prepend(origThead.cloneNode(true));
    }
  }

  // 2. Rebuild structural wrappers from `commonAncestorContainer` (inclusive) up to `boundary` (exclusive).
  //    Range.cloneContents() never includes commonAncestorContainer itself.
  const outerChain = commonEl ? ancestorChain(commonEl, boundary) : [];
  let wrapped: Node = container;
  let wrappedList = container.childElementCount === 1 && containsOnlyLists(container);

  const wrapContentsIn = (el: HTMLElement) => {
    if (wrapped === container) {
      while (container.firstChild) el.appendChild(container.firstChild);
    } else {
      el.appendChild(wrapped);
    }
    wrapped = el;
  };

  for (const anc of outerChain) {
    const tag = anc.tagName;
    // Once a list encloses the entire selection, higher list ancestors would add empty items.
    if (wrappedList && (tag === "LI" || tag === "OL" || tag === "UL")) continue;
    if (tag === "CODE" && anc.closest("pre")) {
      const code = doc.createElement("code");
      if (anc.className) code.className = anc.className;
      wrapContentsIn(code);
    } else if (tag === "PRE") {
      const pre = doc.createElement("pre");
      wrapContentsIn(pre);
    } else if (anc.hasAttribute("data-code-block") || anc.classList.contains("code-block")) {
      const block = doc.createElement("div");
      block.className = "code-block";
      block.setAttribute("data-code-block", "");
      const hasCodeBar = wrapped instanceof Element && Boolean(wrapped.querySelector("[data-code-bar]"));
      if (!hasCodeBar) {
        const head = buildCleanCodeHead(anc, doc);
        if (head) block.appendChild(head);
      }
      wrapContentsIn(block);
    } else if (tag === "TBODY") {
      const tbody = doc.createElement("tbody");
      wrapContentsIn(tbody);
    } else if (tag === "THEAD") {
      const thead = doc.createElement("thead");
      wrapContentsIn(thead);
    } else if (tag === "TABLE") {
      const table = doc.createElement("table");
      wrapContentsIn(table);
      const origThead = anc.querySelector(":scope > thead");
      if (origThead && !table.querySelector(":scope > thead")) {
        table.prepend(origThead.cloneNode(true));
      }
      // Ensure rows live in <tbody> if directly under <table>.
      const directRows = Array.from(table.children).filter((c) => c.tagName === "TR");
      if (directRows.length > 0) {
        const tbody = doc.createElement("tbody");
        for (const tr of directRows) tbody.appendChild(tr);
        table.appendChild(tbody);
      }
    } else if (tag === "LI") {
      const li = doc.createElement("li");
      wrapContentsIn(li);
    } else if (tag === "OL" || tag === "UL") {
      const list = doc.createElement(tag.toLowerCase());
      if (tag === "OL") {
        const li = firstSelectedLiInOl(anc as HTMLOListElement, range);
        const startIndex = li ? olStartIndexFor(anc as HTMLOListElement, li) : 1;
        if (startIndex !== 1) list.setAttribute("start", String(startIndex));
      }
      wrapContentsIn(list);
      wrappedList = true;
    } else if (tag === "BLOCKQUOTE") {
      const bq = doc.createElement("blockquote");
      wrapContentsIn(bq);
    }
  }

  if (wrapped !== container) {
    container.innerHTML = "";
    container.appendChild(wrapped);
  } else if (!container.querySelector(NESTED_BLOCK_SELECTOR) && !container.querySelector(".katex-display")) {
    const p = doc.createElement("p");
    while (container.firstChild) p.appendChild(container.firstChild);
    container.appendChild(p);
  }

  return container;
}

function firstMeaningfulElement(parent: Element): Element | null {
  for (const child of Array.from(parent.childNodes)) {
    if (child.nodeType === Node.TEXT_NODE && (child.nodeValue ?? "").trim().length > 0) return null;
    if (child.nodeType === Node.ELEMENT_NODE) return child as Element;
  }
  return null;
}

function lastMeaningfulElement(parent: Element): Element | null {
  for (let i = parent.childNodes.length - 1; i >= 0; i--) {
    const child = parent.childNodes[i];
    if (child.nodeType === Node.TEXT_NODE && (child.nodeValue ?? "").trim().length > 0) return null;
    if (child.nodeType === Node.ELEMENT_NODE) return child as Element;
  }
  return null;
}

/** Check whether a URL attribute value is safe for exported local HTML. */
function isSafeUrl(raw: string): boolean {
  const trimmed = raw.trim();
  if (!trimmed || /[\u0000-\u001f\u007f]/.test(trimmed)) return false;
  const cleaned = trimmed.replace(/\s+/g, "");
  const schemeMatch = URL_SCHEME_PREFIX.exec(cleaned);
  if (!schemeMatch) {
    return !cleaned.startsWith("//");
  }
  const scheme = schemeMatch[1].toLowerCase();
  if (scheme === "http" || scheme === "https" || scheme === "mailto" || scheme === "blob") {
    return true;
  }
  if (scheme === "data") {
    return SAFE_DATA_IMAGE_URL.test(cleaned);
  }
  return false;
}

/** Filter a responsive image srcset down to safe URL candidates only. */
function sanitizeSrcset(raw: string): string | null {
  const candidates: string[] = [];
  let rest = raw.trim();
  while (rest.length > 0) {
    const match = /^(data:[^\s,]*,[^\s,]+|[^\s,]+)(?:\s+([^,]+))?(?:\s*,\s*|$)/i.exec(rest);
    if (!match) return null;
    const url = match[1];
    const descriptor = match[2]?.trim();
    if (isSafeUrl(url) && (!descriptor || SRCSET_DESCRIPTOR.test(descriptor))) {
      candidates.push(descriptor ? `${url} ${descriptor}` : url);
    }
    rest = rest.slice(match[0].length);
  }
  return candidates.length > 0 ? candidates.join(", ") : null;
}

/** Filter inline style strings to safe presentation properties only (needed for KaTeX layout & table alignment). */
function sanitizeStyle(raw: string, allowKatexOrSvg: boolean, allowTextAlign: boolean): string | null {
  if (!raw.trim()) return null;
  if (allowKatexOrSvg) return hasUnsafeSvgCss(raw) ? null : raw;
  const normalized = normalizeCssForSafety(raw);
  if (UNSAFE_CSS_PATTERN.test(raw) || UNSAFE_CSS_PATTERN.test(normalized)) return null;
  if (allowTextAlign) {
    const match = /(?:^|;)\s*text-align\s*:\s*(left|right|center|justify)\b/i.exec(raw);
    return match ? `text-align: ${match[1].toLowerCase()}` : null;
  }
  return null;
}

/** Sanitize cloned DOM in place: remove non-content chrome, unwrap <mark>, strip unsafe attributes/URLs, prune empties. */
function sanitizeTree(root: HTMLElement): void {
  // 1. Remove interactive / unsafe / comment chrome nodes, preserving safe SVG-namespace <style> blocks (e.g. Mermaid).
  root.querySelectorAll(NON_CONTENT_SELECTOR).forEach((el) => {
    if (
      el.tagName.toUpperCase() === "STYLE" &&
      el.namespaceURI === SVG_NAMESPACE &&
      el.closest("svg") &&
      !hasUnsafeSvgCss(el.textContent ?? "")
    ) {
      return;
    }
    el.remove();
  });

  // 2. Unwrap <mark> comment/search highlights while preserving their inner content.
  root.querySelectorAll("mark").forEach((mark) => {
    const parent = mark.parentNode;
    if (!parent) return;
    while (mark.firstChild) parent.insertBefore(mark.firstChild, mark);
    mark.remove();
  });

  // 3. Remove empty [data-code-bar] / [data-code-head] (when a code block had no language label).
  root.querySelectorAll("[data-code-bar]").forEach((bar) => {
    bar.querySelectorAll("div").forEach((div) => {
      if (!div.textContent?.trim() && div.children.length === 0) div.remove();
    });
    if (!bar.textContent?.trim()) {
      const head = bar.closest("[data-code-head]");
      (head ?? bar).remove();
    }
  });

  // 4. Sanitize attributes on all remaining elements.
  const elements = Array.from(root.querySelectorAll("*"));
  for (const el of elements) {
    const tag = el.tagName.toUpperCase();
    const inKatexOrSvg = Boolean(el.closest(".katex, .katex-display, svg"));
    const isTableCell = tag === "TD" || tag === "TH";

    for (const attr of Array.from(el.attributes)) {
      const name = attr.name.toLowerCase();
      const val = attr.value;

      if (
        name.startsWith("on") ||
        name === "srcdoc" ||
        name === "formaction" ||
        name === "action" ||
        name === "ping" ||
        name === "dynsrc" ||
        name === "lowsrc" ||
        name === "tabindex" ||
        name === "contenteditable" ||
        name === "draggable" ||
        name === "data-copy-code"
      ) {
        el.removeAttribute(attr.name);
        continue;
      }

      if (name === "role" && val.toLowerCase() === "button") {
        el.removeAttribute(attr.name);
        continue;
      }

      if (name === "href" || name === "src" || name === "xlink:href" || name === "poster" || name === "background") {
        if (!isSafeUrl(val)) el.removeAttribute(attr.name);
        continue;
      }

      if (name === "srcset") {
        const safeSrcset = sanitizeSrcset(val);
        if (safeSrcset) el.setAttribute(attr.name, safeSrcset);
        else el.removeAttribute(attr.name);
        continue;
      }

      if (name === "style") {
        const safe = sanitizeStyle(val, inKatexOrSvg, isTableCell);
        if (safe) el.setAttribute("style", safe);
        else el.removeAttribute("style");
      }
    }

    if (tag === "INPUT" && (el as HTMLInputElement).type === "checkbox") {
      el.setAttribute("disabled", "");
    }
  }

  // 5. Prune empty blocks from the leaves up so list items are classified by their remaining content.
  for (const el of Array.from(root.querySelectorAll("p, li, ul, ol, blockquote, h1, h2, h3, h4, h5, h6, div")).reverse()) {
    if (el.hasAttribute("data-code-bar") || el.hasAttribute("data-code-head") || el.closest(".katex, svg")) continue;
    if (!el.textContent?.trim() && !el.querySelector("img, svg, .katex, hr, input[type='checkbox']")) {
      el.remove();
    } else if (el.tagName === "LI") {
      el.classList.toggle("share-list-shell", containsOnlyLists(el));
    }
  }
}

/** Insert a restrained muted ellipsis at the leading/trailing text edge (skipping code blocks, tables, and display math). */
function insertEllipsis(root: HTMLElement, side: "start" | "end"): void {
  const doc = root.ownerDocument ?? document;
  let target: Element = root;

  for (;;) {
    const next = side === "start" ? firstMeaningfulElement(target) : lastMeaningfulElement(target);
    if (!next) break;
    if (
      ELLIPSIS_SKIP_TAGS.has(next.tagName) ||
      next.hasAttribute("data-code-block") ||
      next.hasAttribute("data-mermaid") ||
      next.classList.contains("code-block") ||
      next.classList.contains("md-table") ||
      next.classList.contains("katex-display")
    ) {
      return;
    }
    if (BLOCK_WRAP_TAGS.has(next.tagName)) {
      target = next;
      continue;
    }
    break;
  }

  if (target === root && target.children.length === 0 && !target.textContent?.trim()) return;
  const span = doc.createElement("span");
  span.className = "share-ellipsis";
  span.setAttribute("aria-hidden", "true");
  span.textContent = "…";
  if (side === "start") target.prepend(span);
  else target.append(span);
}

/** Extract clean plain text from a sanitized root (ignoring synthetic ellipses and SVG styles). */
function extractPlainText(root: HTMLElement): string {
  const clone = root.cloneNode(true) as HTMLElement;
  clone.querySelectorAll(".share-ellipsis, .katex-html, style").forEach((el) => el.remove());
  return (clone.textContent ?? "").replace(/\u00a0/g, " ").replace(/[ \t]+\n/g, "\n").trim();
}

/** Run the full clone -> normalize -> sanitize pipeline on a prepared Range. */
function renderRangeToHtml(
  range: Range,
  boundary: Element | null,
  ellipsis: { leading: boolean; trailing: boolean },
): { html: string; plainText: string } | null {
  const rawFrag = range.cloneContents();
  const root = normalizeClonedStructure(range, boundary, rawFrag);
  sanitizeTree(root);

  const plainText = extractPlainText(root);
  const hasVisual = Boolean(plainText || root.querySelector("img, svg, .katex"));
  if (!hasVisual) return null;

  if (ellipsis.leading) insertEllipsis(root, "start");
  if (ellipsis.trailing) insertEllipsis(root, "end");

  return { html: root.innerHTML, plainText };
}

/** Build an expanded Range that aligns clipped start/end blocks to complete block boundaries. */
function buildExpandedRange(
  range: Range,
  boundary: Element | null,
  edges: { hasLeading: boolean; hasTrailing: boolean; startBlock: Element | null; endBlock: Element | null },
): Range {
  const expanded = range.cloneRange();
  if (edges.hasLeading && edges.startBlock && isWithin(edges.startBlock, boundary)) {
    const codeBlock =
      edges.startBlock.tagName === "PRE"
        ? closestWithin(edges.startBlock, boundary, (el) => el.hasAttribute("data-code-block") || el.classList.contains("code-block"))
        : null;
    if (codeBlock && isWithin(codeBlock, boundary)) {
      expanded.setStartBefore(codeBlock);
    } else {
      expanded.setStart(edges.startBlock, 0);
    }
  }
  if (edges.hasTrailing && edges.endBlock && isWithin(edges.endBlock, boundary)) {
    const codeBlock =
      edges.endBlock.tagName === "PRE"
        ? closestWithin(edges.endBlock, boundary, (el) => el.hasAttribute("data-code-block") || el.classList.contains("code-block"))
        : null;
    if (codeBlock && isWithin(codeBlock, boundary)) {
      expanded.setEndAfter(codeBlock);
    } else {
      expanded.setEnd(edges.endBlock, edges.endBlock.childNodes.length);
    }
  }
  return expanded;
}

/** Captures and normalizes a DOM Range into a sanitized SelectionSnapshot ready for local share-image export. */
export function captureSelectionSnapshot(range: Range, options?: CaptureSelectionOptions): SelectionSnapshot | null {
  if (!range || range.collapsed) return null;

  const working = range.cloneRange();
  const boundary = options?.boundary ?? null;
  if (boundary && !clampToBoundary(working, boundary)) return null;

  const atomicBlock = singleSelectedBlock(working);
  if (!atomicBlock) {
    trimRangeEndpoints(working);
    if (working.collapsed) return null;

    snapComplexBoundaries(working, boundary);
    if (working.collapsed) return null;
  }

  const effectiveBoundary = atomicBlock && working.startContainer instanceof Element ? working.startContainer : boundary;
  const edges = atomicBlock
    ? { hasLeading: false, hasTrailing: false, startBlock: null, endBlock: null }
    : detectPartialEdges(working, effectiveBoundary);
  const exact = renderRangeToHtml(working, effectiveBoundary, {
    leading: edges.hasLeading,
    trailing: edges.hasTrailing,
  });
  if (!exact) return null;

  let hasPartialEdges = edges.hasLeading || edges.hasTrailing;
  let expandedHtml: string | undefined;

  if (hasPartialEdges) {
    const expandedRange = buildExpandedRange(working, effectiveBoundary, edges);
    const expanded = renderRangeToHtml(expandedRange, effectiveBoundary, { leading: false, trailing: false });
    if (expanded && expanded.html !== exact.html) {
      expandedHtml = expanded.html;
    } else {
      hasPartialEdges = false;
    }
  }

  return {
    html: exact.html,
    ...(expandedHtml ? { expandedHtml } : {}),
    hasPartialEdges,
    plainText: exact.plainText,
  };
}
