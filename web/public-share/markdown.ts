// Safe GFM Markdown renderer built from a parsed mdast tree directly into DOM nodes.
// Security invariants:
// - Never parses or injects raw HTML (html nodes render as literal text).
// - Links allow http: and https: schemes only, opening in a new tab with rel="noopener noreferrer nofollow ugc".
// - Images are never loaded as <img>; valid http/https images render as safe links, others as plain text.
// - Zero inline styles (fully compatible with shareCSP style-src 'self').
import { fromMarkdown } from "mdast-util-from-markdown";
import { gfmFromMarkdown } from "mdast-util-gfm";
import { gfm } from "micromark-extension-gfm";
import { cjkFriendlyExtension } from "micromark-extension-cjk-friendly";
import type {
  Blockquote,
  Code,
  Definition,
  Delete,
  Emphasis,
  FootnoteDefinition,
  FootnoteReference,
  Heading,
  Html,
  Image,
  ImageReference,
  InlineCode,
  Link,
  LinkReference,
  List,
  ListItem,
  Nodes,
  Paragraph,
  Root,
  Strong,
  Table,
  TableCell,
  TableRow,
  Text as MdastText,
} from "mdast";
import { scheduleHighlight } from "./highlight";
import type { Translator } from "./i18n";
import { checkIcon, copyIcon, imageLinkIcon } from "./icons";

const MAX_AST_DEPTH = 48;
const SAFE_REL = "noopener noreferrer nofollow ugc";

type DefinitionEntry = { url: string; title?: string | null };

interface RenderContext {
  t: Translator;
  defs: Map<string, DefinitionEntry>;
  footnotes: Map<string, FootnoteDefinition>;
  usedFootnotes: string[];
  enableHighlight: boolean;
}

export interface MarkdownOptions {
  /** Disable async syntax highlighting when synchronous deterministic DOM output is desired in a test. */
  highlight?: boolean;
}

/** Validates a URL for safe public-share linking: http and https only, rejecting control characters and other schemes. */
export function safeHttpUrl(raw: string | null | undefined): string | null {
  if (!raw || typeof raw !== "string") return null;
  const trimmed = raw.trim();
  if (!trimmed || /[\u0000-\u001F\u007F]/.test(trimmed)) return null;
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return null;
    return parsed.href;
  } catch {
    return null;
  }
}

export function parseMarkdown(source: string): Root {
  return fromMarkdown(source, {
    extensions: [gfm({ singleTilde: false }), cjkFriendlyExtension()],
    mdastExtensions: [gfmFromMarkdown()],
  });
}

function collectDefinitions(node: Nodes, defs: Map<string, DefinitionEntry>, footnotes: Map<string, FootnoteDefinition>, depth = 0): void {
  if (depth > MAX_AST_DEPTH) return;
  if (node.type === "definition") {
    const def = node as Definition;
    const key = def.identifier.toLowerCase();
    if (!defs.has(key)) defs.set(key, { url: def.url, title: def.title });
    return;
  }
  if (node.type === "footnoteDefinition") {
    const fn = node as FootnoteDefinition;
    const key = fn.identifier.toLowerCase();
    if (!footnotes.has(key)) footnotes.set(key, fn);
  }
  if ("children" in node && Array.isArray(node.children)) {
    for (const child of node.children) {
      collectDefinitions(child as Nodes, defs, footnotes, depth + 1);
    }
  }
}

function writeClipboard(text: string): Promise<boolean> {
  if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
    return navigator.clipboard.writeText(text).then(() => true, () => false);
  }
  return Promise.resolve(false);
}

function makeExternalLink(href: string, title?: string | null): HTMLAnchorElement {
  const a = document.createElement("a");
  a.href = href;
  a.target = "_blank";
  a.rel = SAFE_REL;
  if (title) a.title = title;
  return a;
}

function renderImageAsLink(url: string | null | undefined, alt: string | null | undefined, title: string | null | undefined, ctx: RenderContext): HTMLElement | Text {
  const safe = safeHttpUrl(url);
  const label = alt?.trim() || ctx.t("public-share.image_link");
  if (!safe) {
    return document.createTextNode(label);
  }
  const a = makeExternalLink(safe, title);
  a.className = "md-image-link";
  a.append(imageLinkIcon(), document.createTextNode(label));
  return a;
}

function renderCodeBlock(node: Code, ctx: RenderContext): HTMLElement {
  const wrap = document.createElement("div");
  wrap.className = "md-code-block";

  const head = document.createElement("div");
  head.className = "md-code-head";

  const langRaw = node.lang?.trim() ?? "";
  const langLabel = document.createElement("span");
  langLabel.className = "md-code-lang";
  langLabel.textContent = langRaw || ctx.t("public-share.plain_text");

  const copyBtn = document.createElement("button");
  copyBtn.type = "button";
  copyBtn.className = "md-code-copy";
  copyBtn.setAttribute("aria-label", ctx.t("public-share.copy_code"));

  const copyText = document.createElement("span");
  copyText.textContent = ctx.t("public-share.copy");
  copyBtn.append(copyIcon(), copyText);

  let resetTimer: ReturnType<typeof setTimeout> | undefined;
  copyBtn.addEventListener("click", () => {
    void writeClipboard(node.value).then((ok) => {
      if (!ok) return;
      clearTimeout(resetTimer);
      copyBtn.classList.add("is-copied");
      copyBtn.replaceChildren(checkIcon(), (() => {
        const s = document.createElement("span");
        s.textContent = ctx.t("public-share.copied");
        return s;
      })());
      resetTimer = setTimeout(() => {
        copyBtn.classList.remove("is-copied");
        const s = document.createElement("span");
        s.textContent = ctx.t("public-share.copy");
        copyBtn.replaceChildren(copyIcon(), s);
      }, 1800);
    });
  });

  head.append(langLabel, copyBtn);

  const pre = document.createElement("pre");
  pre.className = "md-code-pre";
  const code = document.createElement("code");
  code.className = langRaw ? `md-code language-${langRaw.toLowerCase().replace(/[^a-z0-9_+-]/g, "")}` : "md-code";
  code.textContent = node.value;
  pre.append(code);

  wrap.append(head, pre);

  if (ctx.enableHighlight && langRaw) {
    scheduleHighlight(code, langRaw, node.value);
  }
  return wrap;
}

function alignClass(align: string | null | undefined): string | null {
  if (align === "center") return "md-align-center";
  if (align === "right") return "md-align-right";
  if (align === "left") return "md-align-left";
  return null;
}

function collectNodeText(nodes: readonly Nodes[]): string {
  let out = "";
  for (const node of nodes) {
    if ("value" in node && typeof node.value === "string") {
      out += node.value;
    } else if ("children" in node && Array.isArray(node.children)) {
      out += collectNodeText(node.children as Nodes[]);
    }
  }
  return out;
}

function displayWidth(text: string): number {
  let width = 0;
  for (const ch of text) {
    const cp = ch.codePointAt(0) ?? 0;
    width += cp >= 0x1100 ? 2 : 1;
  }
  return width;
}

function detectTextColumns(rows: readonly TableRow[]): boolean[] {
  const colCount = rows.reduce((max, row) => Math.max(max, row.children.length), 0);
  const maxWidths = Array.from({ length: colCount }, () => 0);
  for (let r = 1; r < rows.length; r++) {
    const cells = rows[r].children as TableCell[];
    for (let i = 0; i < cells.length; i++) {
      const w = displayWidth(collectNodeText(cells[i].children).trim());
      if (w > maxWidths[i]) maxWidths[i] = w;
    }
  }
  return maxWidths.map((w) => w >= 30);
}

function renderTable(node: Table, ctx: RenderContext, depth: number): HTMLElement {
  const wrap = document.createElement("div");
  wrap.className = "md-table-wrap";
  const table = document.createElement("table");
  table.className = "md-table";
  const aligns = node.align ?? [];

  const rows = node.children as TableRow[];
  const textCols = detectTextColumns(rows);
  if (rows.length > 0) {
    const thead = document.createElement("thead");
    const tr = document.createElement("tr");
    for (let i = 0; i < rows[0].children.length; i++) {
      const cell = rows[0].children[i] as TableCell;
      const th = document.createElement("th");
      th.scope = "col";
      const cls = alignClass(aligns[i]);
      if (cls) th.classList.add(cls);
      if (textCols[i]) th.classList.add("md-col-text");
      renderChildren(th, cell.children, ctx, depth + 1);
      tr.append(th);
    }
    thead.append(tr);
    table.append(thead);
  }

  if (rows.length > 1) {
    const tbody = document.createElement("tbody");
    for (let r = 1; r < rows.length; r++) {
      const tr = document.createElement("tr");
      const cells = rows[r].children as TableCell[];
      for (let i = 0; i < cells.length; i++) {
        const td = document.createElement("td");
        const cls = alignClass(aligns[i]);
        if (cls) td.classList.add(cls);
        if (textCols[i]) td.classList.add("md-col-text");
        renderChildren(td, cells[i].children, ctx, depth + 1);
        tr.append(td);
      }
      tbody.append(tr);
    }
    table.append(tbody);
  }

  wrap.append(table);
  return wrap;
}

function renderList(node: List, ctx: RenderContext, depth: number): HTMLElement {
  let listEl: HTMLOListElement | HTMLUListElement;
  if (node.ordered) {
    const ol = document.createElement("ol");
    const start = typeof node.start === "number" ? node.start : 1;
    if (start !== 1) {
      ol.start = start;
    }
    if (start + Math.max(0, node.children.length - 1) >= 100) {
      ol.classList.add("md-ol-wide");
    }
    listEl = ol;
  } else {
    listEl = document.createElement("ul");
  }
  let hasTask = false;
  for (const rawItem of node.children) {
    const item = rawItem as ListItem;
    const li = document.createElement("li");
    const isTask = typeof item.checked === "boolean";
    if (isTask) {
      hasTask = true;
      li.className = "md-task-item";
      const checkbox = document.createElement("input");
      checkbox.type = "checkbox";
      checkbox.disabled = true;
      checkbox.checked = Boolean(item.checked);
      checkbox.setAttribute("aria-hidden", "true");
      checkbox.tabIndex = -1;
      li.append(checkbox);
    }

    const contentHost = isTask ? document.createElement("div") : li;
    if (isTask) contentHost.className = "md-task-content";

    // Unwrap a single tight paragraph in list items so tight lists stay compact.
    if (!node.spread && item.children.length === 1 && item.children[0].type === "paragraph") {
      renderChildren(contentHost, (item.children[0] as Paragraph).children, ctx, depth + 1);
    } else if (!node.spread && item.children.length > 1 && item.children[0].type === "paragraph") {
      const lead = document.createElement("span");
      renderChildren(lead, (item.children[0] as Paragraph).children, ctx, depth + 1);
      contentHost.append(lead);
      renderChildren(contentHost, item.children.slice(1), ctx, depth + 1);
    } else {
      renderChildren(contentHost, item.children, ctx, depth + 1);
    }

    if (isTask) li.append(contentHost);
    listEl.append(li);
  }
  if (hasTask) listEl.classList.add("md-task-list");
  return listEl;
}

function renderNode(node: Nodes, ctx: RenderContext, depth: number): globalThis.Node | null {
  if (depth > MAX_AST_DEPTH) {
    if ("value" in node && typeof node.value === "string") {
      return document.createTextNode(node.value);
    }
    return null;
  }

  switch (node.type) {
    case "text":
      return document.createTextNode((node as MdastText).value);

    case "html":
      // Security: never parse or inject raw HTML; keep literal text visible and inert.
      return document.createTextNode((node as Html).value);

    case "break":
      return document.createElement("br");

    case "thematicBreak":
      return document.createElement("hr");

    case "paragraph": {
      const p = document.createElement("p");
      renderChildren(p, (node as Paragraph).children, ctx, depth + 1);
      return p;
    }

    case "heading": {
      const h = node as Heading;
      const level = Math.min(6, Math.max(1, h.depth)) as 1 | 2 | 3 | 4 | 5 | 6;
      const el = document.createElement(`h${level}`);
      renderChildren(el, h.children, ctx, depth + 1);
      return el;
    }

    case "strong": {
      const el = document.createElement("strong");
      renderChildren(el, (node as Strong).children, ctx, depth + 1);
      return el;
    }

    case "emphasis": {
      const el = document.createElement("em");
      renderChildren(el, (node as Emphasis).children, ctx, depth + 1);
      return el;
    }

    case "delete": {
      const el = document.createElement("del");
      renderChildren(el, (node as Delete).children, ctx, depth + 1);
      return el;
    }

    case "inlineCode": {
      const el = document.createElement("code");
      el.className = "md-inline-code";
      el.textContent = (node as InlineCode).value;
      return el;
    }

    case "code":
      return renderCodeBlock(node as Code, ctx);

    case "blockquote": {
      const bq = document.createElement("blockquote");
      renderChildren(bq, (node as Blockquote).children, ctx, depth + 1);
      return bq;
    }

    case "list":
      return renderList(node as List, ctx, depth + 1);

    case "table":
      return renderTable(node as Table, ctx, depth + 1);

    case "link": {
      const link = node as Link;
      const safe = safeHttpUrl(link.url);
      if (!safe) {
        const frag = document.createDocumentFragment();
        renderChildren(frag, link.children, ctx, depth + 1);
        return frag;
      }
      const a = makeExternalLink(safe, link.title);
      renderChildren(a, link.children, ctx, depth + 1);
      return a;
    }

    case "linkReference": {
      const ref = node as LinkReference;
      const def = ctx.defs.get(ref.identifier.toLowerCase());
      const safe = safeHttpUrl(def?.url);
      if (!safe) {
        const frag = document.createDocumentFragment();
        renderChildren(frag, ref.children, ctx, depth + 1);
        return frag;
      }
      const a = makeExternalLink(safe, def?.title);
      renderChildren(a, ref.children, ctx, depth + 1);
      return a;
    }

    case "image": {
      const img = node as Image;
      return renderImageAsLink(img.url, img.alt, img.title, ctx);
    }

    case "imageReference": {
      const ref = node as ImageReference;
      const def = ctx.defs.get(ref.identifier.toLowerCase());
      return renderImageAsLink(def?.url, ref.alt, def?.title, ctx);
    }

    case "footnoteReference": {
      const fn = node as FootnoteReference;
      const key = fn.identifier.toLowerCase();
      if (ctx.footnotes.has(key) && !ctx.usedFootnotes.includes(key)) {
        ctx.usedFootnotes.push(key);
      }
      const sup = document.createElement("sup");
      sup.className = "md-footnote-ref";
      sup.textContent = `[${fn.label || fn.identifier}]`;
      return sup;
    }

    case "definition":
    case "footnoteDefinition":
      return null;

    default: {
      if ("children" in node && Array.isArray((node as { children?: Nodes[] }).children)) {
        const frag = document.createDocumentFragment();
        renderChildren(frag, (node as { children: Nodes[] }).children, ctx, depth + 1);
        return frag;
      }
      if ("value" in node && typeof (node as { value?: unknown }).value === "string") {
        return document.createTextNode((node as { value: string }).value);
      }
      return null;
    }
  }
}

function renderChildren(parent: globalThis.Node, children: readonly Nodes[], ctx: RenderContext, depth: number): void {
  for (const child of children) {
    const dom = renderNode(child, ctx, depth);
    if (dom) parent.appendChild(dom);
  }
}

/** Parses GFM Markdown with CJK-friendly emphasis and builds safe DOM nodes into a DocumentFragment. */
export function renderMarkdown(source: string, t: Translator, options: MarkdownOptions = {}): DocumentFragment {
  const frag = document.createDocumentFragment();
  if (!source) return frag;

  const tree = parseMarkdown(source);
  const defs = new Map<string, DefinitionEntry>();
  const footnotes = new Map<string, FootnoteDefinition>();
  collectDefinitions(tree, defs, footnotes);

  const ctx: RenderContext = {
    t,
    defs,
    footnotes,
    usedFootnotes: [],
    enableHighlight: options.highlight !== false,
  };

  renderChildren(frag, tree.children, ctx, 0);

  if (ctx.usedFootnotes.length > 0) {
    const section = document.createElement("section");
    section.className = "md-footnotes";
    const list = document.createElement("ol");
    for (const key of ctx.usedFootnotes) {
      const def = footnotes.get(key);
      if (!def) continue;
      const li = document.createElement("li");
      renderChildren(li, def.children, ctx, 0);
      list.append(li);
    }
    section.append(list);
    frag.append(section);
  }

  return frag;
}
