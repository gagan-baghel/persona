// DOM redaction, decoupled scanning, cross-tag quote highlighting, and redacted plain-text assembly for Share-Image Studio.
import type { ExportMessage } from "../../lib/pick-export";
import {
  anonymizeSpeaker,
  applyRedactionToElement,
  findSensitiveMatches,
  redactPlainText,
  type RedactCategory,
  type RedactMatch,
  type RedactMode,
  type RedactOptions,
} from "../../lib/share-redact";
import type { ShareHighlight, ShareRedactToggleCategories } from "./share-image-prefs";

export interface ShareDomStats {
  counts: Record<RedactCategory, number>;
  total: number;
  active: number;
  exempt: number;
  appliedMatches: RedactMatch[];
}

export interface ShareRemovedTextOp {
  /** Stable structural path (`data-share-block-id`) of the owning semantic block. */
  blockId: string;
  /** Start UTF-16 offset in the block's pre-redaction own text at the time this op runs. */
  start: number;
  /** End UTF-16 offset (exclusive) in the block's pre-redaction own text. */
  end: number;
  /** Selected text snapshot for defensive fallback if async DOM shifted offsets. */
  text: string;
}

export interface ShareTokenTooltips {
  exempt: string;
  redact: string;
  solid: string;
  mosaic: string;
  highlight: string;
}

const HIGHLIGHT_BLOCKS = "p, li, td, th, blockquote, h1, h2, h3, h4, h5, h6, [data-share-user-bubble]";
const HIGHLIGHT_SKIP = "[data-redact-id], pre, .code-block, [data-code-block], .share-ellipsis, [data-export-brand-footer], .quote-hl, .katex, svg";
const PLACEHOLDER_SPLIT_RE = /\[(?:redacted|email|phone|card|ID|IP|已隐藏|已遮盖|邮箱|手机号|银行卡|证件号|メール|電話|カード|秘匿)\]|<token>|~\/?|••••/gi;

const DELETE_SKIP_SELECTOR = "[data-share-speaker], [data-code-bar], [data-table-copy], [data-quote-copy], [data-html-card-actions], [data-export-brand-footer], .share-live-brush-overlay, .share-delete-hover-overlay, [data-share-page-break]";
const ATOMIC_BLOCK_SELECTOR = '[data-export-block-key="heading"], .code-block, [data-code-block], [data-mermaid], .katex-display, [data-html-card], [data-assistant-card], [data-viz-card], figure, h1, h2, h3, h4, h5, h6, p, tr, hr';
const BLOCK_DESCENDANT_SELECTOR = "p, h1, h2, h3, h4, h5, h6, ul, ol, li, blockquote, pre, table, .md-table, .code-block, [data-code-block], [data-mermaid], .katex-display, figure, hr";
const VISIBLE_MEDIA_SELECTOR = "img, svg, canvas, video, audio, iframe, math, .katex, [data-mermaid], .code-block, [data-code-block], [data-html-card], [data-assistant-card], [data-viz-card], hr";
const INLINE_PRUNE_SELECTOR = "strong, em, b, i, u, s, del, code, span, a, mark, small, sub, sup";

function classifyRemovableBlock(el: HTMLElement): "atomic" | "container" | "skip" | "pass" {
  if (el.matches(DELETE_SKIP_SELECTOR)) return "skip";
  if (el.matches(ATOMIC_BLOCK_SELECTOR)) return "atomic";
  const tag = el.tagName.toLowerCase();
  if (tag === "pre") return "atomic";
  if (tag === "img") return el.closest("[data-share-speaker]") ? "skip" : "atomic";
  if (el.hasAttribute("data-share-user-bubble")) {
    return el.querySelector(BLOCK_DESCENDANT_SELECTOR) ? "container" : "atomic";
  }
  if (el.hasAttribute("data-export-block") || tag === "blockquote" || el.classList.contains("md-table") || tag === "li") {
    return "container";
  }
  if (tag === "table") {
    return el.parentElement?.classList.contains("md-table") ? "pass" : "container";
  }
  return "pass";
}

/** Stamps deterministic structural `data-share-block-id` paths on every removable semantic block inside `root`. */
export function annotateShareBlocks(root: HTMLElement): void {
  const walk = (el: HTMLElement, path: string) => {
    const kind = classifyRemovableBlock(el);
    if (kind === "skip") return;
    if (kind === "atomic") {
      el.dataset.shareBlockId = path;
      return;
    }
    if (kind === "container") {
      el.dataset.shareBlockId = path;
    }
    let idx = 0;
    for (const child of Array.from(el.children)) {
      if (!(child instanceof HTMLElement)) continue;
      const childPath = child.hasAttribute("data-share-body-root")
        ? `${path}/body`
        : `${path}/${idx}`;
      walk(child, childPath);
      idx++;
    }
  };

  let topIdx = 0;
  for (const child of Array.from(root.children)) {
    if (!(child instanceof HTMLElement)) continue;
    const key = child.dataset.exportBlockKey;
    const prefix = key ? `b:${key}` : `b:${topIdx}`;
    walk(child, prefix);
    topIdx++;
  }
}

function findBlockById(root: HTMLElement, blockId: string): HTMLElement | null {
  for (const el of Array.from(root.querySelectorAll<HTMLElement>("[data-share-block-id]"))) {
    if (el.dataset.shareBlockId === blockId) return el;
  }
  return null;
}

function collectPreRedactionTextNodes(block: HTMLElement): Text[] {
  const doc = block.ownerDocument ?? document;
  const walker = doc.createTreeWalker(block, NodeFilter.SHOW_TEXT);
  const out: Text[] = [];
  for (let n = walker.nextNode(); n; n = walker.nextNode()) {
    const t = n as Text;
    if (!t.nodeValue || t.nodeValue.length === 0) continue;
    const parent = t.parentElement;
    if (!parent) continue;
    if (parent.closest(DELETE_SKIP_SELECTOR)) continue;
    if (parent.closest("[data-share-block-id]") !== block) continue;
    out.push(t);
  }
  return out;
}

function hasNodeVisibleContent(el: HTMLElement, ignoreSpeaker = false): boolean {
  const doc = el.ownerDocument ?? document;
  const walker = doc.createTreeWalker(el, NodeFilter.SHOW_TEXT);
  for (let n = walker.nextNode(); n; n = walker.nextNode()) {
    const parent = (n as Text).parentElement;
    if (parent?.closest(DELETE_SKIP_SELECTOR)) continue;
    if (parent?.closest(".share-ellipsis")) continue;
    if (ignoreSpeaker && parent?.closest("[data-share-speaker]")) continue;
    if ((n.nodeValue ?? "").trim().length > 0) return true;
  }
  const media = el.querySelectorAll<HTMLElement>(VISIBLE_MEDIA_SELECTOR);
  for (const m of Array.from(media)) {
    if (m.closest(DELETE_SKIP_SELECTOR)) continue;
    if (ignoreSpeaker && m.closest("[data-share-speaker]")) continue;
    if (m.closest("[data-code-bar] button, [data-table-copy], [data-html-card-actions]")) continue;
    return true;
  }
  return false;
}

/** Checks whether `root` still retains at least one visible piece of card body content (text, image, SVG, formula, or code). */
export function hasVisibleShareContent(root: HTMLElement): boolean {
  const exportBlocks = Array.from(root.querySelectorAll<HTMLElement>(":scope > [data-export-block]"));
  if (exportBlocks.length > 0) {
    const contentBlocks = exportBlocks.filter((b) => b.dataset.exportBlockKey !== "heading");
    if (contentBlocks.length > 0) {
      return contentBlocks.some((b) => hasNodeVisibleContent(b, true));
    }
    return false;
  }
  return hasNodeVisibleContent(root, true);
}

/** Removes empty inline shells, empty list/table/quote wrappers, and emptied message blocks left behind by deletions. */
export function pruneEmptyContainers(root: HTMLElement): void {
  // 1. Prune emptied inline elements (never touching redacted spans or media wrappers).
  let changed = true;
  while (changed) {
    changed = false;
    for (const inline of Array.from(root.querySelectorAll<HTMLElement>(INLINE_PRUNE_SELECTOR))) {
      if (!root.contains(inline)) continue;
      if (inline.closest(DELETE_SKIP_SELECTOR) || inline.hasAttribute("data-redact-id")) continue;
      if (inline.classList.contains("share-ellipsis")) continue;
      if (inline.querySelector(VISIBLE_MEDIA_SELECTOR)) continue;
      if ((inline.textContent ?? "").trim().length === 0) {
        inline.remove();
        changed = true;
      }
    }
  }

  // 2. Iteratively prune empty blocks and structural shells bottom-up until fixpoint.
  changed = true;
  while (changed) {
    changed = false;

    // Remove empty leaf text blocks.
    for (const el of Array.from(root.querySelectorAll<HTMLElement>("p, h1, h2, h3, h4, h5, h6, [data-share-user-bubble]"))) {
      if (!root.contains(el) || el.closest(DELETE_SKIP_SELECTOR)) continue;
      if (!hasNodeVisibleContent(el, false)) {
        el.remove();
        changed = true;
      }
    }

    // Remove table rows whose cells are all empty.
    for (const tr of Array.from(root.querySelectorAll<HTMLElement>("tr"))) {
      if (!root.contains(tr)) continue;
      if (!hasNodeVisibleContent(tr, false)) {
        tr.remove();
        changed = true;
      }
    }

    // Remove empty table sections, tables, and .md-table wrappers.
    for (const sec of Array.from(root.querySelectorAll<HTMLElement>("tbody, thead, tfoot"))) {
      if (!root.contains(sec)) continue;
      if (!sec.querySelector("tr")) {
        sec.remove();
        changed = true;
      }
    }
    for (const table of Array.from(root.querySelectorAll<HTMLElement>("table"))) {
      if (!root.contains(table)) continue;
      if (!table.querySelector("tr")) {
        table.remove();
        changed = true;
      }
    }
    for (const wrap of Array.from(root.querySelectorAll<HTMLElement>(".md-table"))) {
      if (!root.contains(wrap)) continue;
      if (!wrap.querySelector("table")) {
        wrap.remove();
        changed = true;
      }
    }

    // Remove empty list items and lists.
    for (const li of Array.from(root.querySelectorAll<HTMLElement>("li"))) {
      if (!root.contains(li)) continue;
      if (!hasNodeVisibleContent(li, false)) {
        li.remove();
        changed = true;
      }
    }
    for (const list of Array.from(root.querySelectorAll<HTMLElement>("ul, ol"))) {
      if (!root.contains(list)) continue;
      if (!list.querySelector("li")) {
        list.remove();
        changed = true;
      }
    }

    // Remove empty blockquotes.
    for (const bq of Array.from(root.querySelectorAll<HTMLElement>("blockquote"))) {
      if (!root.contains(bq)) continue;
      if (!hasNodeVisibleContent(bq, false)) {
        bq.remove();
        changed = true;
      }
    }

    // Remove emptied message / heading / selection blocks so no orphan speaker headers remain.
    for (const blk of Array.from(root.querySelectorAll<HTMLElement>(":scope > [data-export-block]"))) {
      if (!root.contains(blk)) continue;
      const isHeading = blk.dataset.exportBlockKey === "heading";
      if (!hasNodeVisibleContent(blk, !isHeading)) {
        blk.remove();
        changed = true;
      }
    }
  }
}

function applyTextRemovalOp(root: HTMLElement, op: ShareRemovedTextOp): boolean {
  const block = findBlockById(root, op.blockId);
  if (!block) return false;
  const nodes = collectPreRedactionTextNodes(block);
  if (nodes.length === 0) return false;

  const fullText = nodes.map((n) => n.nodeValue ?? "").join("");
  let start = Math.max(0, Math.min(op.start, fullText.length));
  let end = Math.max(start, Math.min(op.end, fullText.length));

  if (start >= end && op.text) {
    const idx = fullText.indexOf(op.text);
    if (idx >= 0) {
      start = idx;
      end = idx + op.text.length;
    }
  }
  if (start >= end) return false;

  // When removing a middle word between two plain ASCII spaces outside code, trim one redundant space.
  let collapseTrailingSpace = false;
  if (start > 0 && end < fullText.length && fullText[start - 1] === " " && fullText[end] === " ") {
    if (!block.matches("pre, .code-block, [data-code-block]")) {
      collapseTrailingSpace = true;
    }
  }
  const effectiveEnd = collapseTrailingSpace ? end + 1 : end;

  let pos = 0;
  let mutated = false;
  for (const node of nodes) {
    const val = node.nodeValue ?? "";
    const len = val.length;
    const cutStart = Math.max(start, pos) - pos;
    const cutEnd = Math.min(effectiveEnd, pos + len) - pos;
    pos += len;
    if (cutStart < cutEnd) {
      const next = val.slice(0, cutStart) + val.slice(cutEnd);
      if (next.length === 0) node.remove();
      else node.nodeValue = next;
      mutated = true;
    }
  }
  return mutated;
}

/** Deterministically replays inline text deletions and block removals on an annotated pre-redaction DOM tree. */
export function applyCanvasDeletions(
  root: HTMLElement,
  removedBlockIds: readonly string[],
  removedTextOps: readonly ShareRemovedTextOp[],
): void {
  if (removedBlockIds.length === 0 && removedTextOps.length === 0) return;
  const removedSet = new Set(removedBlockIds);

  for (const op of removedTextOps) {
    if (removedSet.has(op.blockId)) continue;
    applyTextRemovalOp(root, op);
  }

  for (const id of removedSet) {
    const el = findBlockById(root, id);
    if (el && root.contains(el)) el.remove();
  }

  pruneEmptyContainers(root);
}

/** Simulates applying candidate deletions to a detached clone of `staging` and checks if visible content remains. */
export function canApplyCanvasDeletion(
  staging: HTMLElement,
  nextRemovedBlockIds: readonly string[],
  nextRemovedTextOps: readonly ShareRemovedTextOp[],
): boolean {
  const clone = document.createElement("div");
  for (const child of Array.from(staging.children)) {
    clone.appendChild(child.cloneNode(true));
  }
  annotateShareBlocks(clone);
  applyCanvasDeletions(clone, nextRemovedBlockIds, nextRemovedTextOps);
  return hasVisibleShareContent(clone);
}

interface LiveSegment {
  kind: "text" | "redact";
  node?: Text;
  el?: HTMLElement;
  origLen: number;
  liveText: string;
}

function collectLiveBlockSegments(block: HTMLElement, matchLengths: ReadonlyMap<string, number>): LiveSegment[] {
  const out: LiveSegment[] = [];
  const visit = (node: Node) => {
    if (node.nodeType === Node.ELEMENT_NODE) {
      const el = node as HTMLElement;
      if (el.matches(DELETE_SKIP_SELECTOR)) return;
      if (el !== block && el.hasAttribute("data-share-block-id")) return;
      if (el.hasAttribute("data-redact-id") && el.dataset.redactExempt !== "true") {
        const id = el.dataset.redactId ?? "";
        const liveText = el.textContent ?? "";
        const origLen = matchLengths.get(id) ?? liveText.length;
        out.push({ kind: "redact", el, origLen, liveText });
        return;
      }
      for (const child of Array.from(el.childNodes)) {
        visit(child);
      }
    } else if (node.nodeType === Node.TEXT_NODE) {
      const textNode = node as Text;
      const v = textNode.nodeValue ?? "";
      if (v.length > 0) {
        out.push({ kind: "text", node: textNode, origLen: v.length, liveText: v });
      }
    }
  };
  visit(block);
  return out;
}

function makePointRange(doc: Document, container: Node, offset: number): Range {
  const r = doc.createRange();
  r.setStart(container, offset);
  r.collapse(true);
  return r;
}

/** Maps a live browser selection Range inside the preview body into deterministic pre-redaction `ShareRemovedTextOp`s. */
export function extractTextRemovalOpsFromRange(
  previewBody: HTMLElement,
  range: Range,
  matchLengths: ReadonlyMap<string, number>,
): ShareRemovedTextOp[] {
  if (range.collapsed) return [];
  const doc = previewBody.ownerDocument ?? document;
  const selStart = makePointRange(doc, range.startContainer, range.startOffset);
  const selEnd = makePointRange(doc, range.endContainer, range.endOffset);
  const ops: ShareRemovedTextOp[] = [];

  const blocks = Array.from(previewBody.querySelectorAll<HTMLElement>("[data-share-block-id]"));
  for (const block of blocks) {
    const blockId = block.dataset.shareBlockId;
    if (!blockId) continue;
    const segs = collectLiveBlockSegments(block, matchLengths);
    if (segs.length === 0) continue;

    let cursor = 0;
    let opStart = -1;
    let opEnd = -1;
    const livePieces: string[] = [];

    for (const seg of segs) {
      const segStart = cursor;
      const segEnd = cursor + seg.origLen;
      cursor = segEnd;

      if (seg.kind === "redact" && seg.el) {
        const before = doc.createRange();
        before.setStartBefore(seg.el);
        before.collapse(true);
        const after = doc.createRange();
        after.setStartAfter(seg.el);
        after.collapse(true);
        const overlaps =
          selEnd.compareBoundaryPoints(Range.START_TO_START, before) > 0 &&
          selStart.compareBoundaryPoints(Range.START_TO_START, after) < 0;
        if (overlaps) {
          if (opStart === -1) opStart = segStart;
          opEnd = segEnd;
          if (seg.liveText) livePieces.push(seg.liveText);
        }
      } else if (seg.kind === "text" && seg.node) {
        const len = seg.origLen;
        const nodeStart = makePointRange(doc, seg.node, 0);
        const nodeEnd = makePointRange(doc, seg.node, len);
        if (selEnd.compareBoundaryPoints(Range.START_TO_START, nodeStart) <= 0) continue;
        if (selStart.compareBoundaryPoints(Range.START_TO_START, nodeEnd) >= 0) continue;

        const localStart = range.startContainer === seg.node
          ? Math.max(0, Math.min(len, range.startOffset))
          : selStart.compareBoundaryPoints(Range.START_TO_START, nodeStart) <= 0
            ? 0
            : len;
        const localEnd = range.endContainer === seg.node
          ? Math.max(0, Math.min(len, range.endOffset))
          : selEnd.compareBoundaryPoints(Range.START_TO_START, nodeEnd) >= 0
            ? len
            : 0;
        if (localStart < localEnd) {
          if (opStart === -1) opStart = segStart + localStart;
          opEnd = segStart + localEnd;
          livePieces.push(seg.liveText.slice(localStart, localEnd));
        }
      }
    }

    if (opStart >= 0 && opEnd > opStart) {
      ops.push({
        blockId,
        start: opStart,
        end: opEnd,
        text: livePieces.join(""),
      });
    }
  }
  return ops;
}

function extractCleanElementText(el: HTMLElement): string {
  const parts: string[] = [];
  const walk = (node: Node) => {
    if (node.nodeType === Node.TEXT_NODE) {
      const val = node.nodeValue ?? "";
      if (val) parts.push(val);
      return;
    }
    if (node.nodeType !== Node.ELEMENT_NODE) return;
    const child = node as HTMLElement;
    if (child.matches(DELETE_SKIP_SELECTOR)) return;
    if (child.classList.contains("share-ellipsis")) return;
    const tag = child.tagName.toLowerCase();
    if (tag === "br") {
      parts.push("\n");
      return;
    }
    if (child.matches(".code-block, [data-code-block]")) {
      const pre = child.querySelector("pre");
      const codeText = (pre?.textContent ?? "").replace(/\s+$/, "");
      if (codeText) parts.push(`\n\n${codeText}\n\n`);
      return;
    }
    if (tag === "table") {
      const rows: string[] = [];
      for (const tr of Array.from(child.querySelectorAll("tr"))) {
        const cells = Array.from(tr.querySelectorAll("th, td")).map((c) => (c.textContent ?? "").trim());
        const line = cells.join("\t").trim();
        if (line) rows.push(line);
      }
      if (rows.length > 0) parts.push(`\n\n${rows.join("\n")}\n\n`);
      return;
    }
    const isBlock = tag === "p" || tag === "div" || tag === "blockquote" || tag === "pre" || /^h[1-6]$/.test(tag) || tag === "ul" || tag === "ol";
    const isLine = tag === "li";
    if (isBlock) parts.push("\n\n");
    else if (isLine) parts.push("\n");
    for (const grand of Array.from(child.childNodes)) {
      walk(grand);
    }
    if (isBlock) parts.push("\n\n");
    else if (isLine) parts.push("\n");
  };
  walk(el);
  return parts
    .join("")
    .replace(/[ \t]+\n/g, "\n")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}

function buildSectionsFromDeletedRoot(
  root: HTMLElement,
  anonSender: boolean,
  speakerLabels: { user: string; assistant: string },
): string[] {
  const sections: string[] = [];
  for (const blk of Array.from(root.querySelectorAll<HTMLElement>(":scope > [data-export-block]"))) {
    if (blk.dataset.exportBlockKey === "heading") {
      const headLines = Array.from(blk.children)
        .map((c) => (c.textContent ?? "").trim())
        .filter(Boolean);
      if (headLines.length > 0) sections.push(headLines.join("\n"));
      continue;
    }
    const role: "user" | "assistant" =
      blk.dataset.exportBlockRole === "user" || Boolean(blk.querySelector("[data-share-user-bubble]"))
        ? "user"
        : "assistant";
    const bodyHost =
      blk.querySelector<HTMLElement>("[data-share-body-root]") ??
      blk.querySelector<HTMLElement>("[data-share-user-bubble]") ??
      blk;
    const body = extractCleanElementText(bodyHost);
    if (!body) continue;
    const speaker = anonymizeSpeaker({
      role,
      name: blk.dataset.exportBlockAuthor ?? "",
      anonymous: anonSender,
      labels: speakerLabels,
    });
    sections.push(`${speaker}:\n${body}`);
  }
  return sections;
}

/** Rewrites SVG element IDs and internal url(#…)/href="#…" references inside a cloned subtree so they never collide
 *  with the offscreen staging tree (fixes <PersonaAvatar>, <SessionMark>, and Mermaid SVGs in live preview). */
function dedupeSvgIds(root: HTMLElement): void {
  root.querySelectorAll("svg").forEach((svg, svgIdx) => {
    const map = new Map<string, string>();
    svg.querySelectorAll("[id]").forEach((el) => {
      const oldId = el.getAttribute("id");
      if (!oldId) return;
      const newId = `${oldId}-pv${svgIdx}`;
      map.set(oldId, newId);
      el.setAttribute("id", newId);
    });
    if (map.size === 0) return;
    const rewrite = (val: string) => val.replace(/url\(\s*#([^)\s'"]+)\s*\)/g, (m, id: string) => {
      const next = map.get(id);
      return next ? `url(#${next})` : m;
    });
    for (const el of [svg, ...Array.from(svg.querySelectorAll("*"))]) {
      for (const attr of Array.from(el.attributes)) {
        if ((attr.name === "href" || attr.name === "xlink:href") && attr.value.startsWith("#")) {
          const next = map.get(attr.value.slice(1));
          if (next) el.setAttribute(attr.name, `#${next}`);
        } else if (attr.value.includes("url(#")) {
          const next = rewrite(attr.value);
          if (next !== attr.value) el.setAttribute(attr.name, next);
        }
      }
    }
  });
}

/** Annotates removable blocks, replays any canvas deletions before scanning, runs a full-category scan (decoupled from
 *  active switches/mode), applies the user's redaction mode to `root`, decorates `[data-redact-id]` spans with Studio
 *  styles/tooltips, and wraps quote highlights across inline tags. */
export function processShareCardDom(
  root: HTMLElement,
  opts: {
    mode: RedactMode;
    categories: ShareRedactToggleCategories;
    customTerms: readonly string[];
    manualTerms: readonly string[];
    exemptIds: ReadonlySet<string>;
    labels?: RedactOptions["labels"];
    tooltips: ShareTokenTooltips;
    highlights: readonly ShareHighlight[];
    removedBlockIds?: readonly string[];
    removedTextOps?: readonly ShareRemovedTextOp[];
  },
): ShareDomStats {
  dedupeSvgIds(root);
  annotateShareBlocks(root);
  if ((opts.removedBlockIds && opts.removedBlockIds.length > 0) || (opts.removedTextOps && opts.removedTextOps.length > 0)) {
    applyCanvasDeletions(root, opts.removedBlockIds ?? [], opts.removedTextOps ?? []);
  }
  // 1. Always scan all categories on a detached clone so chip counts and the header warning badge stay honest even
  //    when mode === "off" or individual categories are switched off.
  const scanClone = root.cloneNode(true) as HTMLElement;
  const scanResult = applyRedactionToElement(scanClone, {
    mode: "redact",
    categories: { secrets: true, pii: true, networkPaths: true, custom: true },
    customTerms: opts.customTerms,
    manualTerms: opts.manualTerms,
    labels: opts.labels,
  });

  // 2. Apply active redaction to the live preview subtree.
  let active = 0;
  let exempt = 0;
  let appliedMatches: RedactMatch[] = [];
  if (opts.mode !== "off") {
    const applied = applyRedactionToElement(root, {
      mode: opts.mode,
      categories: {
        secrets: opts.categories.secrets,
        pii: opts.categories.pii,
        networkPaths: opts.categories.networkPaths,
        custom: true,
      },
      customTerms: opts.customTerms,
      manualTerms: opts.manualTerms,
      exemptIds: opts.exemptIds,
      labels: opts.labels,
    });
    active = applied.summary.active;
    exempt = applied.summary.exempt;
    appliedMatches = applied.matches;

    root.querySelectorAll<HTMLElement>("[data-redact-id]").forEach((span) => {
      const isExempt = span.dataset.redactExempt === "true";
      const tokenMode = span.dataset.redactMode;
      span.classList.add("r-token");
      if (isExempt) {
        span.classList.add("is-exempt");
        span.title = opts.tooltips.exempt;
      } else if (tokenMode === "redact") {
        span.classList.add("mode-redact");
        span.title = opts.tooltips.redact;
      } else if (tokenMode === "mask-solid") {
        span.classList.add("mode-solid");
        const ch = span.style.getPropertyValue("--redact-ch") || "8";
        span.style.setProperty("--r-ch", ch);
        span.title = opts.tooltips.solid;
      } else if (tokenMode === "mask-mosaic") {
        span.classList.add("mode-mosaic");
        const ch = span.style.getPropertyValue("--redact-ch") || "8";
        span.style.setProperty("--r-ch", ch);
        span.title = opts.tooltips.mosaic;
      }
    });
  }

  // 3. Apply quote highlights (supports selections spanning <strong>, <code>, <em>, etc.).
  if (opts.highlights.length > 0) {
    applyHighlightsToElement(root, opts.highlights, opts.tooltips.highlight);
  }

  return {
    counts: scanResult.summary.byCategory,
    total: scanResult.summary.total,
    active,
    exempt,
    appliedMatches,
  };
}

/** Highlights matching text across inline elements within each text block without disturbing redacted spans or code blocks. */
export function applyHighlightsToElement(
  root: HTMLElement,
  highlights: readonly ShareHighlight[],
  title: string,
): void {
  const doc = root.ownerDocument ?? document;
  const blocks = root.querySelectorAll<HTMLElement>(HIGHLIGHT_BLOCKS);
  for (const block of blocks) {
    for (const hit of highlights) {
      if (!hit.text) continue;
      const walker = doc.createTreeWalker(block, NodeFilter.SHOW_TEXT);
      const segs: { node: Text; start: number; end: number; val: string }[] = [];
      let full = "";
      for (let n = walker.nextNode(); n; n = walker.nextNode()) {
        const textNode = n as Text;
        if (textNode.parentElement?.closest(HIGHLIGHT_SKIP)) continue;
        const v = textNode.nodeValue ?? "";
        if (!v) continue;
        segs.push({ node: textNode, start: full.length, end: full.length + v.length, val: v });
        full += v;
      }
      if (!full) continue;

      let pos = full.indexOf(hit.text);
      let matchLen = hit.text.length;
      if (pos < 0) {
        const normalized = hit.text.replace(/\s+/g, " ").trim();
        if (normalized.length >= 2) {
          const best = normalized
            .split(PLACEHOLDER_SPLIT_RE)
            .map((s) => s.trim())
            .filter((s) => s.length >= 2)
            .sort((a, b) => b.length - a.length)[0];
          if (best) {
            pos = full.indexOf(best);
            matchLen = best.length;
          }
        }
      }
      if (pos < 0) continue;

      const mStart = pos;
      const mEnd = pos + matchLen;
      for (const seg of segs) {
        const oStart = Math.max(mStart, seg.start);
        const oEnd = Math.min(mEnd, seg.end);
        if (oStart >= oEnd) continue;
        const ls = oStart - seg.start;
        const le = oEnd - seg.start;
        const frag = doc.createDocumentFragment();
        if (ls > 0) frag.appendChild(doc.createTextNode(seg.val.slice(0, ls)));
        const mark = doc.createElement("span");
        mark.className = "quote-hl";
        mark.dataset.hl = hit.text;
        mark.dataset.hlColor = hit.color;
        mark.dataset.hlStyle = hit.style;
        mark.title = title;
        mark.textContent = seg.val.slice(ls, le);
        frag.appendChild(mark);
        if (le < seg.val.length) frag.appendChild(doc.createTextNode(seg.val.slice(le)));
        seg.node.replaceWith(frag);
      }
    }
  }
}

/** Extracts unredacted text segments from a live drag Range for single-use manual masking. */
export function extractMaskOnceFragments(range: Range, fallbackText: string): string[] {
  const frag = range.cloneContents();
  const doc = range.startContainer.ownerDocument ?? document;
  const walker = doc.createTreeWalker(frag, NodeFilter.SHOW_TEXT);
  const pieces: string[] = [];
  for (let n = walker.nextNode(); n; n = walker.nextNode()) {
    const parent = (n as Text).parentElement;
    if (parent?.closest("[data-redact-id]")) continue;
    const v = (n.nodeValue ?? "").trim();
    if (v && !/^[\s：:，,。.、；;（）()\[\]]+$/.test(v)) pieces.push(v);
  }
  return pieces.length > 0 ? pieces : [fallbackText];
}

/** Builds clean plain text matching the active Studio settings and passes it through `redactPlainText`. */
export function buildSharePlainText(input: {
  heading: boolean;
  title?: string;
  subtitle?: string;
  messages: readonly ExportMessage[];
  selection?: { role: "user" | "assistant"; author: string; plainText: string };
  anonSender: boolean;
  speakerLabels: { user: string; assistant: string };
  redactOptions: Omit<RedactOptions, "exemptIds">;
  appliedMatches?: readonly RedactMatch[];
  deletedRoot?: HTMLElement;
}): string {
  const sections: string[] = input.deletedRoot
    ? buildSectionsFromDeletedRoot(input.deletedRoot, input.anonSender, input.speakerLabels)
    : [];
  if (!input.deletedRoot) {
    if (input.heading) {
      const headLines = [input.title?.trim(), input.subtitle?.trim()].filter(Boolean);
      if (headLines.length > 0) sections.push(headLines.join("\n"));
    }
    for (const m of input.messages) {
      const role = m.role === "user" ? "user" : "assistant";
      const speaker = anonymizeSpeaker({
        role,
        name: m.author,
        anonymous: input.anonSender,
        labels: input.speakerLabels,
      });
      const body = m.text.trim();
      if (!body) continue;
      sections.push(`${speaker}:\n${body}`);
    }
    if (input.selection) {
      const body = input.selection.plainText.trim();
      if (body) {
        const speaker = anonymizeSpeaker({
          role: input.selection.role,
          name: input.selection.author,
          anonymous: input.anonSender,
          labels: input.speakerLabels,
        });
        sections.push(`${speaker}:\n${body}`);
      }
    }
  }
  const raw = sections.join("\n\n");
  if (!raw) return "";
  if (input.redactOptions.mode === "off") return raw;

  // Map per-category exempted occurrence indices from the live DOM to plain-text match IDs.
  let mappedExemptIds: Set<string> | undefined;
  const applied = input.appliedMatches ?? [];
  if (applied.some((m) => m.exempt)) {
    const exemptOrdinals = new Map<RedactCategory, Set<number>>();
    const seen = new Map<RedactCategory, number>();
    for (const m of applied) {
      const ord = seen.get(m.category) ?? 0;
      seen.set(m.category, ord + 1);
      if (m.exempt) {
        let bucket = exemptOrdinals.get(m.category);
        if (!bucket) {
          bucket = new Set<number>();
          exemptOrdinals.set(m.category, bucket);
        }
        bucket.add(ord);
      }
    }
    const plainMatches = findSensitiveMatches(raw, input.redactOptions);
    const plainSeen = new Map<RedactCategory, number>();
    mappedExemptIds = new Set<string>();
    for (const pm of plainMatches) {
      const ord = plainSeen.get(pm.category) ?? 0;
      plainSeen.set(pm.category, ord + 1);
      if (exemptOrdinals.get(pm.category)?.has(ord)) {
        mappedExemptIds.add(pm.id);
      }
    }
  }

  return redactPlainText(raw, {
    ...input.redactOptions,
    ...(mappedExemptIds && mappedExemptIds.size > 0 ? { exemptIds: mappedExemptIds } : {}),
  }).text;
}
