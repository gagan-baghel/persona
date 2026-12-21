// Pure rehype plugins used while compiling Markdown (ui/markdown-compile.ts, ui/markdown.worker.ts): table breaks,
// inline agent-embed tags, code inside links/table cells and path links. They only touch the HAST tree, so the
// Markdown worker runs them off the main thread; the DOM-free parts live in lib/.
import { parseStandaloneAgentEmbedTag } from "../lib/agent-embed";
import { isMachineRef } from "../lib/files";
import { codePathRef, findPathRefs, splitAtRefs, type PathRef } from "../lib/path-refs";
import { optionValue, pathNames } from "../lib/path-labels";

// The little of hast these plugins need.
type HNode = { type: string; tagName?: string; value?: string; properties?: Record<string, unknown>; children?: HNode[] };

/**
 * A rehype plugin: text naming a path `linkable` says yes to becomes a link (href the path, data-line its line), and
 * so does a code span that is one. Links, code blocks and formulas are left alone.
 */
export function rehypePathLinks(linkable: (path: string) => boolean, file: (path: string) => boolean) {
  return () => (tree: HNode) => {
    const links: { path: string; text: HNode }[] = [];
    walk(tree, linkable, (ref, title, code, keepLabel) => {
      const child = code?.children?.[0] ?? { type: "text", value: title };
      if (!keepLabel && isMachineRef(ref.path) && file(ref.path)) links.push({ path: ref.path, text: child });
      const properties: Record<string, unknown> = { href: ref.path, dataLine: ref.line, dataPathLink: true };
      properties.title = title;
      return { type: "element", tagName: "a", properties, children: [code ?? child] };
    });
    const names = pathNames(links.map((link) => link.path));
    for (const { path, text } of links) {
      text.value = names.get(path) + text.value!.slice(path.length);
    }
  };
}

function walk(node: HNode, linkable: (path: string) => boolean, anchor: (ref: PathRef, title: string, code?: HNode, keepLabel?: boolean) => HNode) {
  if (!node.children) return;
  const nodes: HNode[] = [];
  for (const [i, c] of node.children.entries()) {
    if (c.type === "text" && c.value) {
      const parts = splitAtRefs(c.value, findPathRefs(c.value), linkable);
      if (parts.length === 1) nodes.push(c);
      else for (const p of parts) if (typeof p === "string") p && nodes.push({ type: "text", value: p });
      else nodes.push(anchor(p, c.value.slice(p.start, p.end), undefined, optionValue(c.value.slice(0, p.start))));
      continue;
    }
    if (c.type !== "element" || c.tagName === "a" || c.tagName === "pre" || isMath(c)) {
      nodes.push(c);
      continue;
    }
    if (c.tagName === "code") {
      const text = c.children?.[0]?.value ?? "";
      const ref = codePathRef(text);
      if (!ref || !linkable(ref.path)) {
        nodes.push(c);
        continue;
      }
      // Parentheses and surrounding space belong to the sentence, outside the code link.
      const { start, end } = ref;
      if (start) nodes.push({ type: "text", value: text.slice(0, start) });
      const label = text.slice(start, end);
      const code = { ...c, children: [{ type: "text", value: label }] };
      nodes.push(anchor(ref, label, code, optionValue(node.children[i - 1]?.value ?? "")));
      if (end < text.length) nodes.push({ type: "text", value: text.slice(end) });
      continue;
    }
    walk(c, linkable, anchor);
    nodes.push(c);
  }
  node.children = nodes;
}

function isMath(n: HNode) {
  const cls = n.properties?.className;
  return Array.isArray(cls) && cls.some((c) => typeof c === "string" && /katex|math/.test(c));
}

// Convert only parsed break tags in cells before ReactMarkdown escapes its remaining raw nodes.
export function rehypeTableBreaks() {
  const walk = (node: HNode, inCell: boolean) => {
    const cell = inCell || node.tagName === "td" || node.tagName === "th";
    node.children?.forEach((child, i, children) => {
      if (cell && child.type === "raw" && /^<br(?: ?\/)?>$/.test(child.value ?? "")) {
        children[i] = { type: "element", tagName: "br", properties: {}, children: [] };
      } else {
        walk(child, cell);
      }
    });
  };
  return (tree: HNode) => walk(tree, false);
}

// Convert standalone `<agent-embed src="file:///...html">` blocks into `<agent-embed>` elements before ReactMarkdown
// escapes raw HTML. Code blocks and inline code are never touched; invalid paths stay literal text.
export function rehypeAgentEmbeds() {
  const embedElement = (raw: string): HNode | null => {
    const parsed = parseStandaloneAgentEmbedTag(raw);
    if (!parsed) return null;
    return {
      type: "element",
      tagName: "agent-embed",
      properties: { dataPath: parsed.path, dataSrc: parsed.rawSrc },
      children: [],
    };
  };
  const standaloneParagraphEmbed = (node: HNode): HNode | null => {
    if (node.type !== "element" || node.tagName !== "p" || !node.children?.length) return null;
    let hasRaw = false;
    let combined = "";
    for (const child of node.children) {
      if (child.type === "raw") {
        hasRaw = true;
        combined += child.value ?? "";
      } else if (child.type === "text" && !(child.value ?? "").trim()) {
        combined += child.value ?? "";
      } else {
        return null;
      }
    }
    return hasRaw ? embedElement(combined) : null;
  };
  const walk = (node: HNode) => {
    if (!node.children) return;
    if (node.type === "element" && (node.tagName === "pre" || node.tagName === "code")) return;
    for (let i = 0; i < node.children.length; i++) {
      const child = node.children[i];
      if (child.type === "raw") {
        const el = embedElement(child.value ?? "");
        if (el) {
          node.children[i] = el;
          continue;
        }
      } else if (child.type === "element") {
        const el = standaloneParagraphEmbed(child);
        if (el) {
          node.children[i] = el;
          continue;
        }
        walk(child);
      }
    }
  };
  return (tree: HNode) => walk(tree);
}

/** A rehype plugin, last: inline code inside a link (a path that opens, a written link) is marked `data-linked`, so
 *  it stays the link's and is not a copy button of its own inside it (Markdown's `code`). Inline code in a table cell
 *  of at most 24 characters is marked `data-chip`: styles.css keeps it whole on one line (#9146). A side of inline code
 *  whose words beside it end or start with a CJK letter is marked in `data-gap` (`s` before it, `e` after it), and
 *  styles.css leaves a little room there (#9477): with no background, code written straight against Chinese words ran into them. Not beside
 *  a space or CJK punctuation, which have room of their own. Only plain words count (the first screen's bytes): code
 *  after bold words or alone in a link gets none. */
// Pure copy of ui/ReplyBlocks.tsx's rehypeLinkedCode for the worker/fallback compile: ReplyBlocks.tsx imports React
// and UI modules for its streaming components, so the worker cannot import it. Keep the two rule sets in sync.
export function rehypeLinkedCode() {
  return (tree: HNode) => mark(tree, false, false);
}

/** Words that end, or start, with a kana or Han letter, about (iOS reads Hangul and bopomofo too, PersonaKit
 *  `CJKEmphasis.isCJKLetter`; one range here for the first screen's bytes). CJK punctuation (U+3000–303F, the
 *  full-width forms) is outside it. Read from an element or nothing, `undefined` is no letter. */
const CJK_END = /[\u3041-\u9fff]$/, CJK_START = /^[\u3041-\u9fff]/;

function mark(node: HNode, inLink: boolean, inCell: boolean) {
  const kids = node.children ?? [];
  kids.forEach((c, i) => {
    if (c.type !== "element") return;
    if (c.tagName === "code") {
      const gap = (CJK_END.test(kids[i - 1]?.value!) ? "s" : "") + (CJK_START.test(kids[i + 1]?.value!) ? "e" : "");
      const label = c.children?.length === 1 ? c.children[0].value : undefined;
      const short = label !== undefined && label.length <= 24;
      c.properties = { ...c.properties, ...(inLink && { dataLinked: true }), ...(inCell && short && !node.properties?.dataPathLink && { dataChip: true }), ...(gap && { dataGap: gap }) };
      if (inLink && label) {
        if (inCell && !short) c.properties.dataWrapCode = true;
        // A file or URL label can wrap at a separator before it has to break a word.
        const parts = label.split(/(?<=[^/][/_,])(?=[^/\s])/);
        if (parts.length > 1) c.children = parts.flatMap((value, i): HNode[] => [
          ...(i ? [{ type: "element", tagName: "wbr", properties: {}, children: [] }] : []),
          { type: "text", value },
        ]);
      }
    }
    mark(c, inLink || c.tagName === "a", inCell || c.tagName === "td");
  });
}
