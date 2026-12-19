import type { ReviewAssetMeta } from "./api";

export interface RenderedSection {
  sectionKey: string;
  element: HTMLElement;
  label: string;
  indentLevel?: number;
}

export interface RenderOptions {
  token: string;
  assets: ReviewAssetMeta[];
  blockedImageText: (alt: string) => string;
}

const SVG_NS = "http://www.w3.org/2000/svg";

const ALLOWED_SVG_TAGS = new Set([
  "svg", "g", "path", "rect", "circle", "ellipse", "line", "polyline", "polygon",
  "text", "tspan", "defs", "lineargradient", "radialgradient", "stop",
  "clippath", "mask", "pattern", "marker", "title", "desc", "symbol", "use",
]);

const ALLOWED_SVG_ATTRS = new Set([
  "viewbox", "width", "height", "x", "y", "x1", "y1", "x2", "y2",
  "cx", "cy", "r", "rx", "ry", "d", "points", "transform",
  "fill", "fill-opacity", "fill-rule", "stroke", "stroke-width", "stroke-opacity",
  "stroke-linecap", "stroke-linejoin", "stroke-dasharray", "opacity", "id",
  "preserveaspectratio", "offset", "stop-color", "stop-opacity",
  "gradientunits", "gradienttransform", "patternunits",
  "clip-path", "mask", "marker-start", "marker-mid", "marker-end",
  "markerwidth", "markerheight", "refx", "refy", "orient",
  "font-family", "font-size", "font-weight", "text-anchor",
  "dominant-baseline", "dx", "dy", "textlength",
  "href", "xlink:href", "role", "aria-label",
]);

function isSafeSvgValue(attr: string, val: string): boolean {
  const lower = val.trim().toLowerCase();
  if (lower.includes("javascript:") || lower.includes("vbscript:") || lower.includes("data:")) {
    return false;
  }
  if (attr === "href" || attr === "xlink:href") {
    return val.trim().startsWith("#");
  }
  if (lower.includes("url(") && !lower.includes("url(#")) {
    return false;
  }
  return true;
}

function cloneSafeSvgNode(src: Element): Element | null {
  const tag = src.localName.toLowerCase();
  if (!ALLOWED_SVG_TAGS.has(tag)) return null;
  const el = document.createElementNS(SVG_NS, tag);
  for (const attr of Array.from(src.attributes)) {
    const name = attr.name.toLowerCase();
    if (name.startsWith("on") || name === "style" || !ALLOWED_SVG_ATTRS.has(name)) continue;
    if (!isSafeSvgValue(name, attr.value)) continue;
    el.setAttribute(attr.name, attr.value);
  }
  for (const child of Array.from(src.childNodes)) {
    if (child.nodeType === Node.TEXT_NODE) {
      el.appendChild(document.createTextNode(child.textContent ?? ""));
    } else if (child.nodeType === Node.ELEMENT_NODE) {
      const cloned = cloneSafeSvgNode(child as Element);
      if (cloned) el.appendChild(cloned);
    }
  }
  return el;
}

/** Parses and sanitizes an untrusted SVG string using XML parsing and an element/attribute allowlist. */
export function sanitizeSvgToElement(rawSvg: string): SVGSVGElement | null {
  if (typeof DOMParser === "undefined") return null;
  try {
    const doc = new DOMParser().parseFromString(rawSvg, "image/svg+xml");
    if (doc.querySelector("parsererror")) return null;
    const root = doc.documentElement;
    if (!root || root.localName.toLowerCase() !== "svg") return null;
    const safe = cloneSafeSvgNode(root);
    return safe as SVGSVGElement | null;
  } catch {
    return null;
  }
}

export function sanitizeLinkHref(raw: string): string | null {
  const trimmed = raw.trim().replace(/^<|>$/g, "");
  if (!trimmed) return null;
  if (trimmed.startsWith("#")) return trimmed;
  try {
    const u = new URL(trimmed);
    if (u.protocol === "http:" || u.protocol === "https:") {
      return u.toString();
    }
    return null;
  } catch {
    return null;
  }
}

function normalizeRefKey(ref: string): string {
  const trimmed = ref.trim().replace(/^<|>$/g, "");
  if (trimmed.startsWith("./")) return trimmed.slice(2);
  return trimmed;
}

function resolveFrozenAsset(src: string, assets: ReviewAssetMeta[]): ReviewAssetMeta | undefined {
  const raw = src.trim().replace(/^<|>$/g, "");
  const norm = normalizeRefKey(raw);
  return assets.find((a) => a.original_ref === raw || normalizeRefKey(a.original_ref) === norm || a.filename === raw);
}

function appendInline(parent: HTMLElement, text: string, opts: RenderOptions): void {
  let i = 0;
  while (i < text.length) {
    // Escaped character
    if (text[i] === "\\" && i + 1 < text.length) {
      parent.appendChild(document.createTextNode(text[i + 1]));
      i += 2;
      continue;
    }
    // Inline code
    if (text[i] === "`") {
      const end = text.indexOf("`", i + 1);
      if (end > i + 1) {
        const code = document.createElement("code");
        code.textContent = text.slice(i + 1, end);
        parent.appendChild(code);
        i = end + 1;
        continue;
      }
    }
    // Image: ![alt](src)
    if (text[i] === "!" && text[i + 1] === "[") {
      const m = /^!\[([^\]]*)\]\(\s*(?:<([^>\n]+)>|([^\s)]+))(?:\s+["'][^"'\n]*["'])?\s*\)/.exec(text.slice(i));
      if (m) {
        const alt = m[1] ?? "";
        const src = (m[2] ?? m[3] ?? "").trim();
        const asset = resolveFrozenAsset(src, opts.assets);
        if (asset) {
          const img = document.createElement("img");
          img.src = `/api/public/reviews/${encodeURIComponent(opts.token)}/assets/${encodeURIComponent(asset.id)}`;
          img.alt = alt || asset.filename;
          img.loading = "lazy";
          parent.appendChild(img);
        } else {
          const span = document.createElement("span");
          span.className = "review-blocked-img";
          span.textContent = opts.blockedImageText(alt);
          parent.appendChild(span);
        }
        i += m[0].length;
        continue;
      }
    }
    // Link: [label](href)
    if (text[i] === "[") {
      const m = /^\[([^\]]+)\]\(\s*(?:<([^>\n]+)>|([^\s)]+))(?:\s+["'][^"'\n]*["'])?\s*\)/.exec(text.slice(i));
      if (m) {
        const label = m[1];
        const rawHref = (m[2] ?? m[3] ?? "").trim();
        const asset = resolveFrozenAsset(rawHref, opts.assets);
        const safeHref = asset
          ? `/api/public/reviews/${encodeURIComponent(opts.token)}/assets/${encodeURIComponent(asset.id)}`
          : sanitizeLinkHref(rawHref);
        if (safeHref) {
          const a = document.createElement("a");
          a.href = safeHref;
          a.textContent = label;
          if (!safeHref.startsWith("#")) {
            a.target = "_blank";
            a.rel = "noopener noreferrer nofollow";
          }
          parent.appendChild(a);
        } else {
          parent.appendChild(document.createTextNode(label));
        }
        i += m[0].length;
        continue;
      }
    }
    // Strong: **...** or __...__
    if (text.startsWith("**", i) || text.startsWith("__", i)) {
      const delim = text.slice(i, i + 2);
      const end = text.indexOf(delim, i + 2);
      if (end > i + 2) {
        const strong = document.createElement("strong");
        appendInline(strong, text.slice(i + 2, end), opts);
        parent.appendChild(strong);
        i = end + 2;
        continue;
      }
    }
    // Strikethrough: ~~...~~
    if (text.startsWith("~~", i)) {
      const end = text.indexOf("~~", i + 2);
      if (end > i + 2) {
        const del = document.createElement("del");
        appendInline(del, text.slice(i + 2, end), opts);
        parent.appendChild(del);
        i = end + 2;
        continue;
      }
    }
    // Emphasis: *...* or _..._
    if ((text[i] === "*" || text[i] === "_") && text[i + 1] !== text[i]) {
      const delim = text[i];
      const end = text.indexOf(delim, i + 1);
      if (end > i + 1) {
        const em = document.createElement("em");
        appendInline(em, text.slice(i + 1, end), opts);
        parent.appendChild(em);
        i = end + 1;
        continue;
      }
    }
    // Plain character run up to next special token
    let next = i + 1;
    while (next < text.length && !"`!*_~[\\".includes(text[next])) next++;
    parent.appendChild(document.createTextNode(text.slice(i, next)));
    i = next;
  }
}

function splitTableRow(line: string): string[] {
  const trimmed = line.trim().replace(/^\|/, "").replace(/\|$/, "");
  return trimmed.split("|").map((c) => c.trim());
}

function isTableSeparator(line: string): boolean {
  const cells = splitTableRow(line);
  return cells.length > 0 && cells.every((c) => /^:?-{3,}:?$/.test(c));
}

function leadingIndentCols(line: string): number {
  let cols = 0;
  for (let i = 0; i < line.length; i++) {
    if (line[i] === " ") cols++;
    else if (line[i] === "\t") cols += 4;
    else break;
  }
  return cols;
}

function indentLevelFromCols(cols: number): number {
  if (cols >= 4) return 2;
  if (cols >= 2) return 1;
  return 0;
}

function formatSectionLabel(el: HTMLElement, fallback: string): string {
  // a table reads as its cells with a separator, not as its words run together
  const text = el.tagName === "TABLE"
    ? Array.from(el.querySelectorAll("th, td"), (cell) => (cell.textContent ?? "").trim()).filter(Boolean).join(" · ")
    : el.textContent ?? "";
  const raw = text.replace(/\s+/g, " ").trim() || fallback.replace(/\s+/g, " ").trim();
  const chars = Array.from(raw);
  if (chars.length <= 72) return raw;
  return `${chars.slice(0, 71).join("").trimEnd()}…`;
}

export function renderReviewMarkdown(markdown: string, opts: RenderOptions): RenderedSection[] {
  const lines = markdown.replace(/\r\n?/g, "\n").split("\n");
  const sections: RenderedSection[] = [];
  let idx = 0;

  const pushSection = (el: HTMLElement, label: string, indentLevel = 0) => {
    const key = `sec-${sections.length + 1}`;
    sections.push({
      sectionKey: key,
      element: el,
      label: formatSectionLabel(el, label),
      ...(indentLevel > 0 ? { indentLevel } : {}),
    });
  };

  while (idx < lines.length) {
    const line = lines[idx];
    const trimmed = line.trim();
    if (!trimmed) {
      idx++;
      continue;
    }

    // Fenced code block
    const blockIndent = indentLevelFromCols(leadingIndentCols(line));
    const fenceMatch = /^(`{3,}|~{3,})\s*([^\s`]*)/.exec(trimmed);
    if (fenceMatch) {
      const fence = fenceMatch[1];
      const lang = fenceMatch[2];
      idx++;
      const buf: string[] = [];
      while (idx < lines.length) {
        const cur = lines[idx].trim();
        if (cur.startsWith(fence[0].repeat(fence.length)) && cur.slice(fence.length).replace(new RegExp(`^${fence[0]}+`), "").trim() === "") {
          idx++;
          break;
        }
        buf.push(lines[idx]);
        idx++;
      }
      const pre = document.createElement("pre");
      const code = document.createElement("code");
      if (lang) code.dataset.lang = lang;
      code.textContent = buf.join("\n");
      pre.appendChild(code);
      pushSection(pre, lang ? `code (${lang})` : "code", blockIndent);
      continue;
    }

    // Inline <svg>...</svg> block (strictly sanitized via XML DOMParser + allowlist)
    if (/^<svg\b/i.test(trimmed)) {
      const svgLines = [line];
      let closed = /<\/svg>\s*$/i.test(trimmed);
      idx++;
      while (!closed && idx < lines.length) {
        svgLines.push(lines[idx]);
        if (/<\/svg>\s*$/i.test(lines[idx].trim())) closed = true;
        idx++;
      }
      const safeSvg = sanitizeSvgToElement(svgLines.join("\n"));
      if (safeSvg) {
        const fig = document.createElement("figure");
        fig.appendChild(safeSvg);
        pushSection(fig, "diagram");
      } else {
        const p = document.createElement("p");
        p.textContent = svgLines.join("\n");
        pushSection(p, "svg");
      }
      continue;
    }

    // Horizontal rule
    if (/^(?:-{3,}|\*{3,}|_{3,})$/.test(trimmed)) {
      const hr = document.createElement("hr");
      pushSection(hr, "---");
      idx++;
      continue;
    }

    // Heading
    const headingMatch = /^(#{1,6})\s+(.+?)\s*#*$/.exec(trimmed);
    if (headingMatch) {
      const level = headingMatch[1].length;
      const h = document.createElement(`h${level}`);
      appendInline(h, headingMatch[2], opts);
      pushSection(h, headingMatch[2]);
      idx++;
      continue;
    }

    // GFM Table
    if (line.includes("|") && idx + 1 < lines.length && isTableSeparator(lines[idx + 1])) {
      const headers = splitTableRow(line);
      idx += 2;
      const table = document.createElement("table");
      const thead = document.createElement("thead");
      const hrow = document.createElement("tr");
      for (const htext of headers) {
        const th = document.createElement("th");
        appendInline(th, htext, opts);
        hrow.appendChild(th);
      }
      thead.appendChild(hrow);
      table.appendChild(thead);
      const tbody = document.createElement("tbody");
      while (idx < lines.length && lines[idx].includes("|") && lines[idx].trim() !== "") {
        const cells = splitTableRow(lines[idx]);
        const tr = document.createElement("tr");
        for (let c = 0; c < headers.length; c++) {
          const td = document.createElement("td");
          appendInline(td, cells[c] ?? "", opts);
          tr.appendChild(td);
        }
        tbody.appendChild(tr);
        idx++;
      }
      table.appendChild(tbody);
      pushSection(table, headers.join(" | "), blockIndent);
      continue;
    }

    // Blockquote
    if (/^\s*>/.test(line)) {
      const qLines: string[] = [];
      while (idx < lines.length && /^\s*>/.test(lines[idx])) {
        qLines.push(lines[idx].replace(/^\s*>\s?/, ""));
        idx++;
      }
      const bq = document.createElement("blockquote");
      const p = document.createElement("p");
      appendInline(p, qLines.join("\n"), opts);
      bq.appendChild(p);
      pushSection(bq, qLines[0] ?? "quote", blockIndent);
      continue;
    }

    // Unordered or ordered list (nested list lines stay in the same section block to preserve sec-N keys)
    const ulMatch = /^\s*[-*+]\s+(.*)$/.exec(line);
    const olMatch = /^\s*\d{1,9}[.)]\s+(.*)$/.exec(line);
    if (ulMatch || olMatch) {
      const ordered = Boolean(olMatch);
      const list = document.createElement(ordered ? "ol" : "ul");
      const stack: { indent: number; list: HTMLElement; lastLi: HTMLLIElement | null }[] = [
        { indent: leadingIndentCols(line), list, lastLi: null },
      ];
      let firstText = "";
      while (idx < lines.length) {
        const curLine = lines[idx];
        const mUl = /^\s*[-*+]\s+(.*)$/.exec(curLine);
        const mOl = /^\s*\d{1,9}[.)]\s+(.*)$/.exec(curLine);
        const curOrdered = Boolean(mOl);
        const m = ordered ? (mOl || mUl) : (mUl || mOl);
        if (!m) break;
        const cols = leadingIndentCols(curLine);
        if (stack.length === 1 && cols <= stack[0].indent && curOrdered !== ordered) break;
        if (!firstText) firstText = m[1];
        while (stack.length > 1 && cols < stack[stack.length - 1].indent) {
          stack.pop();
        }
        let frame = stack[stack.length - 1];
        if (cols >= frame.indent + 2 && frame.lastLi) {
          const nested = document.createElement(curOrdered ? "ol" : "ul");
          frame.lastLi.appendChild(nested);
          frame = { indent: cols, list: nested, lastLi: null };
          stack.push(frame);
        }
        const li = document.createElement("li");
        appendInline(li, m[1], opts);
        frame.list.appendChild(li);
        frame.lastLi = li;
        idx++;
      }
      pushSection(list, firstText || "list", blockIndent);
      continue;
    }

    // Paragraph (stop at blank line or next block opener)
    const pLines: string[] = [];
    while (idx < lines.length) {
      const cur = lines[idx];
      const curTrim = cur.trim();
      if (!curTrim) break;
      if (
        pLines.length > 0 &&
        (/^(#{1,6})\s+/.test(curTrim) ||
          /^(`{3,}|~{3,})/.test(curTrim) ||
          /^\s*>/.test(cur) ||
          /^\s*[-*+]\s+/.test(cur) ||
          /^\s*\d{1,9}[.)]\s+/.test(cur) ||
          /^(?:-{3,}|\*{3,}|_{3,})$/.test(curTrim) ||
          /^<svg\b/i.test(curTrim))
      ) {
        break;
      }
      pLines.push(cur);
      idx++;
    }
    const p = document.createElement("p");
    appendInline(p, pLines.join(" "), opts);
    pushSection(p, pLines.join(" "), blockIndent);
  }

  return sections;
}

export interface QuoteAnchor {
  text: string;
  prefix: string;
  suffix: string;
  start: number;
  end: number;
}

export interface SelectionQuote extends QuoteAnchor {
  sectionKey: string;
}

export interface QuoteHighlightInput {
  commentId: string;
  quoteText: string;
  quoteStart?: number | null;
  quoteEnd?: number | null;
  active?: boolean;
}

interface TextSliceNode {
  node: Text;
  start: number;
  end: number;
}

function isSvgElementNode(node: Node): boolean {
  return node.nodeType === Node.ELEMENT_NODE && (
    (node as Element).namespaceURI === SVG_NS ||
    (node as Element).localName.toLowerCase() === "svg"
  );
}

function isInsideSvg(root: Node, target: Node): boolean {
  let cur: Node | null = target;
  while (cur && cur !== root) {
    if (isSvgElementNode(cur)) return true;
    cur = cur.parentNode;
  }
  return false;
}

function collectTextNodes(root: HTMLElement): { fullText: string; slices: TextSliceNode[] } {
  const slices: TextSliceNode[] = [];
  let cursor = 0;
  let fullText = "";

  const walk = (node: Node) => {
    if (isSvgElementNode(node)) return;
    if (node.nodeType === Node.TEXT_NODE) {
      const textNode = node as Text;
      const val = textNode.nodeValue ?? "";
      if (val.length > 0) {
        slices.push({ node: textNode, start: cursor, end: cursor + val.length });
        fullText += val;
        cursor += val.length;
      }
      return;
    }
    if (node.nodeType === Node.ELEMENT_NODE) {
      const tag = (node as Element).tagName.toLowerCase();
      if (tag === "script" || tag === "style") return;
      for (const child of Array.from(node.childNodes)) {
        walk(child);
      }
    }
  };

  walk(root);
  return { fullText, slices };
}

/** Removes previously injected quote <mark> wrappers while restoring contiguous text nodes. */
export function clearQuoteHighlights(bodyEl: HTMLElement): void {
  const marks = Array.from(bodyEl.querySelectorAll("mark.review-quote-mark"));
  const parents = new Set<Node>();
  for (const mark of marks) {
    if (isInsideSvg(bodyEl, mark)) continue;
    const parent = mark.parentNode;
    if (!parent) continue;
    parents.add(parent);
    while (mark.firstChild) {
      parent.insertBefore(mark.firstChild, mark);
    }
    parent.removeChild(mark);
  }
  for (const parent of parents) {
    if (parent instanceof Element || parent instanceof DocumentFragment) {
      parent.normalize();
    }
  }
}

/** Computes character offsets and prefix/suffix context inside a `.review-block-body` element for a DOM Range. */
export function computeQuoteFromRange(
  bodyEl: HTMLElement,
  range: Range,
  maxLen = 500,
  contextLen = 32,
): QuoteAnchor | null {
  if (!bodyEl.contains(range.startContainer) || !bodyEl.contains(range.endContainer)) {
    return null;
  }
  if (isInsideSvg(bodyEl, range.startContainer) || isInsideSvg(bodyEl, range.endContainer)) {
    return null;
  }

  let cursor = 0;
  let fullText = "";
  let startPos: number | null = null;
  let endPos: number | null = null;

  const walk = (node: Node) => {
    if (isSvgElementNode(node)) return;
    if (node.nodeType === Node.TEXT_NODE) {
      const val = node.nodeValue ?? "";
      if (node === range.startContainer) {
        startPos = cursor + Math.max(0, Math.min(range.startOffset, val.length));
      }
      if (node === range.endContainer) {
        endPos = cursor + Math.max(0, Math.min(range.endOffset, val.length));
      }
      fullText += val;
      cursor += val.length;
      return;
    }
    if (node.nodeType === Node.ELEMENT_NODE) {
      const tag = (node as Element).tagName.toLowerCase();
      if (tag === "script" || tag === "style") return;
      const children = Array.from(node.childNodes);
      for (let i = 0; i < children.length; i++) {
        if (node === range.startContainer && range.startOffset === i) startPos = cursor;
        if (node === range.endContainer && range.endOffset === i) endPos = cursor;
        walk(children[i]);
      }
      if (node === range.startContainer && range.startOffset >= children.length) startPos = cursor;
      if (node === range.endContainer && range.endOffset >= children.length) endPos = cursor;
    }
  };

  walk(bodyEl);
  if (startPos === null || endPos === null || endPos <= startPos) {
    return null;
  }

  const rawSelected = fullText.slice(startPos, endPos);
  const leadingWs = rawSelected.length - rawSelected.trimStart().length;
  const trailingWs = rawSelected.length - rawSelected.trimEnd().length;
  const start = startPos + leadingWs;
  const end = endPos - trailingWs;
  if (end <= start) return null;

  const text = fullText.slice(start, end);
  if (!text || text.length > maxLen) return null;

  return {
    text,
    prefix: fullText.slice(Math.max(0, start - contextLen), start),
    suffix: fullText.slice(end, end + contextLen),
    start,
    end,
  };
}

/** Computes character offsets and prefix/suffix context for a quote substring inside a body element. */
export function computeQuoteAnchor(
  bodyEl: HTMLElement,
  quoteText: string,
  startHint?: number,
  contextLen = 32,
): QuoteAnchor | null {
  const clean = quoteText.trim();
  if (!clean) return null;
  const { fullText } = collectTextNodes(bodyEl);
  let start = -1;
  if (typeof startHint === "number" && startHint >= 0 && fullText.slice(startHint, startHint + clean.length) === clean) {
    start = startHint;
  } else {
    start = fullText.indexOf(clean);
  }
  if (start < 0) return null;
  const end = start + clean.length;
  return {
    text: clean,
    prefix: fullText.slice(Math.max(0, start - contextLen), start),
    suffix: fullText.slice(end, end + contextLen),
    start,
    end,
  };
}

/** Extracts a section-scoped quote anchor from the current DOM Selection inside `.review-doc`. */
export function extractSelectionQuote(
  docEl: HTMLElement,
  selection: Selection | null,
  maxLen = 500,
  contextLen = 32,
): SelectionQuote | null {
  if (!selection || selection.rangeCount === 0 || selection.isCollapsed) return null;
  const range = selection.getRangeAt(0);
  const findBlock = (node: Node | null): HTMLElement | null => {
    const el = node?.nodeType === Node.TEXT_NODE ? node.parentElement : (node as Element | null);
    const block = el?.closest?.("[data-section-key]") as HTMLElement | null;
    return block && docEl.contains(block) ? block : null;
  };
  const startBlock = findBlock(range.startContainer);
  const endBlock = findBlock(range.endContainer);
  if (!startBlock || startBlock !== endBlock) return null;
  const sectionKey = startBlock.dataset.sectionKey ?? "";
  if (!sectionKey) return null;
  const bodyEl = startBlock.querySelector<HTMLElement>(".review-block-body");
  if (!bodyEl) return null;
  const anchor = computeQuoteFromRange(bodyEl, range, maxLen, contextLen);
  if (!anchor) return null;
  return { sectionKey, ...anchor };
}

interface HighlightSegment {
  commentId: string;
  start: number;
  end: number;
  active: boolean;
}

function subtractInterval(
  target: HighlightSegment,
  occupied: HighlightSegment[],
): HighlightSegment[] {
  let parts: HighlightSegment[] = [target];
  for (const occ of occupied) {
    const next: HighlightSegment[] = [];
    for (const p of parts) {
      if (occ.end <= p.start || occ.start >= p.end) {
        next.push(p);
      } else {
        if (p.start < occ.start) {
          next.push({ ...p, end: occ.start });
        }
        if (occ.end < p.end) {
          next.push({ ...p, start: occ.end });
        }
      }
    }
    parts = next;
    if (!parts.length) break;
  }
  return parts;
}

/** Deterministically highlights quoted text spans inside `bodyEl` by splitting text nodes at range boundaries. */
export function applyQuoteHighlights(
  bodyEl: HTMLElement,
  quotes: QuoteHighlightInput[],
  onClickComment?: (commentId: string) => void,
): number {
  clearQuoteHighlights(bodyEl);
  if (!quotes.length) return 0;

  const { fullText, slices } = collectTextNodes(bodyEl);
  if (!fullText || !slices.length) return 0;

  const resolved: HighlightSegment[] = [];
  for (const q of quotes) {
    if (!q.quoteText) continue;
    let start = -1;
    let end = -1;
    if (
      typeof q.quoteStart === "number" &&
      typeof q.quoteEnd === "number" &&
      q.quoteStart >= 0 &&
      q.quoteEnd > q.quoteStart &&
      q.quoteEnd <= fullText.length &&
      fullText.slice(q.quoteStart, q.quoteEnd) === q.quoteText
    ) {
      start = q.quoteStart;
      end = q.quoteEnd;
    } else {
      const idx = fullText.indexOf(q.quoteText);
      if (idx >= 0) {
        start = idx;
        end = idx + q.quoteText.length;
      }
    }
    if (start >= 0 && end > start) {
      resolved.push({
        commentId: q.commentId,
        start,
        end,
        active: Boolean(q.active),
      });
    }
  }

  if (!resolved.length) return 0;

  // Active highlights take priority if multiple comments overlap the same text.
  const ordered = [
    ...resolved.filter((r) => r.active),
    ...resolved.filter((r) => !r.active),
  ];
  const segments: HighlightSegment[] = [];
  for (const cand of ordered) {
    for (const part of subtractInterval(cand, segments)) {
      segments.push(part);
    }
  }

  // Apply from highest offset to lowest so earlier text node offsets remain valid during splitting.
  segments.sort((a, b) => b.start - a.start);
  let highlightedCount = 0;

  for (const seg of segments) {
    const overlapping = slices.filter((s) => s.end > seg.start && s.start < seg.end);
    for (let i = overlapping.length - 1; i >= 0; i--) {
      const slice = overlapping[i];
      const localStart = Math.max(0, seg.start - slice.start);
      const localEnd = Math.min(slice.node.length, seg.end - slice.start);
      if (localStart >= localEnd) continue;

      let target = slice.node;
      if (localEnd < target.length) {
        target.splitText(localEnd);
      }
      if (localStart > 0) {
        target = target.splitText(localStart);
      }
      const parent = target.parentNode;
      if (!parent) continue;

      const mark = document.createElement("mark");
      mark.className = seg.active ? "review-quote-mark review-quote-mark-active" : "review-quote-mark";
      mark.dataset.commentId = seg.commentId;
      if (onClickComment) {
        mark.addEventListener("click", (e) => {
          e.stopPropagation();
          onClickComment(seg.commentId);
        });
      }
      parent.insertBefore(mark, target);
      mark.appendChild(target);
      highlightedCount++;
    }
  }

  return highlightedCount;
}
