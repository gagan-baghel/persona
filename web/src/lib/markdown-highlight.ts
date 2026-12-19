// Pure syntax-highlighting logic shared by the Markdown worker (highlighting off the main thread) and the synchronous
// fallback (tests, SSR, browsers without Worker): the language-class rules rehype-highlight 7 follows, lowlight's
// tree as a serializable token IR, and splitting a very large result into budgeted chunks. No React or DOM here.
import type { ElementContent, Root } from "hast";

/** A highlighted token: text or a span with its class and children (lowlight's tree without HAST metadata). */
export type HighlightToken = string | { tag: string; className: string; children: HighlightToken[] };

/** What a highlighted <code> takes: its classes and, unless lowlight had none, its tokens. */
export type HighlightIr = { className: string; children?: HighlightToken[] };

/** Priority of a block waiting for highlighting in the worker (visible first, then near the viewport). */
export type HighlightPriority = "visible" | "near" | "offscreen";

export interface Lowlight {
  highlight: (lang: string, text: string) => Root;
}

// rehype-highlight 7's language(): no-highlight wins, then the first lang- / language- class.
export function languageOf(classes: string[]): string | false | undefined {
  let name: string | undefined;
  for (const value of classes) {
    if (value === "no-highlight" || value === "nohighlight") return false;
    if (!name && value.slice(0, 5) === "lang-") name = value.slice(5);
    if (!name && value.slice(0, 9) === "language-") name = value.slice(9);
  }
  return name;
}

/** Whether a block with these classes is highlighted at all (a named language, not no-highlight). */
export function wantsLanguage(className: string | undefined): boolean {
  return !!className && !!languageOf(className.split(" "));
}

function toTokens(nodes: ElementContent[]): HighlightToken[] {
  const tokens: HighlightToken[] = [];
  for (const node of nodes) {
    if (node.type === "text") tokens.push(node.value);
    else if (node.type === "element") {
      const cls = node.properties?.className;
      tokens.push({
        tag: node.tagName,
        className: Array.isArray(cls) ? cls.map(String).join(" ") : String(cls ?? ""),
        children: toTokens(node.children as ElementContent[]),
      });
    }
  }
  return tokens;
}

/** What rehype-highlight 7 makes of a <code className={className}> holding `text` inside a <pre>. Null: left as it is. */
export function highlightTree(lowlight: Lowlight, className: string | undefined, text: string): HighlightIr | null {
  if (!className) return null;
  const classes = className.split(" ");
  const lang = languageOf(classes);
  if (!lang) return null;
  const highlightClass = (classes.includes("hljs") ? classes : ["hljs", ...classes]).join(" ");
  let tree: Root;
  try {
    tree = lowlight.highlight(lang, text);
  } catch (e) {
    // a language it has no grammar for: the class, the text plain
    if (e instanceof Error && /Unknown language/.test(e.message)) return { className: highlightClass };
    throw e;
  }
  return tree.children.length ? { className: highlightClass, children: toTokens(tree.children as ElementContent[]) } : { className: highlightClass };
}

// ── Chunking a very large result for budgeted delivery ─────

type Run = { text: string; path: { tag: string; className: string }[] };

function flatten(tokens: HighlightToken[], path: Run["path"], runs: Run[]): void {
  for (const token of tokens) {
    if (typeof token === "string") {
      if (!token) continue;
      const last = runs[runs.length - 1];
      if (last && samePath(last.path, path)) last.text += token;
      else runs.push({ text: token, path });
    } else {
      flatten(token.children, [...path, { tag: token.tag, className: token.className }], runs);
    }
  }
}

function samePath(a: Run["path"], b: Run["path"]): boolean {
  return a.length === b.length && a.every((item, i) => item.tag === b[i].tag && item.className === b[i].className);
}

function buildTokens(runs: Run[], depth = 0): HighlightToken[] {
  const tokens: HighlightToken[] = [];
  for (let i = 0; i < runs.length; ) {
    const wrapper = runs[i].path[depth];
    if (!wrapper) {
      tokens.push(runs[i].text);
      i++;
      continue;
    }
    let j = i;
    while (j < runs.length && runs[j].path[depth]?.tag === wrapper.tag && runs[j].path[depth]?.className === wrapper.className) j++;
    tokens.push({ tag: wrapper.tag, className: wrapper.className, children: buildTokens(runs.slice(i, j), depth + 1) });
    i = j;
  }
  return tokens;
}

function textLength(tokens: HighlightToken[]): number {
  let n = 0;
  for (const token of tokens) n += typeof token === "string" ? token.length : textLength(token.children);
  return n;
}

/** Splits a highlighted result into chunks of at most about `maxChars` characters, at line boundaries where possible,
 *  keeping every token's classes and all text in order. Small results are returned untouched as one chunk. */
export function splitHighlightIr(ir: HighlightIr, maxChars: number): HighlightIr[] {
  if (ir.children === undefined || textLength(ir.children) <= maxChars) return [ir];
  const runs: Run[] = [];
  flatten(ir.children, [], runs);
  // Break runs into line pieces (a newline ends a line and stays in the text of the line it ends).
  const lines: Run[][] = [[]];
  for (const run of runs) {
    const parts = run.text.split("\n");
    parts.forEach((part, i) => {
      const text = i < parts.length - 1 ? part + "\n" : part;
      if (text) lines[lines.length - 1].push({ text, path: run.path });
      if (i < parts.length - 1) lines.push([]);
    });
  }
  const chunks: Run[][] = [];
  let current: Run[] = [];
  let chars = 0;
  const flush = () => {
    if (current.length) chunks.push(current);
    current = [];
    chars = 0;
  };
  for (const line of lines) {
    let length = line.reduce((n, run) => n + run.text.length, 0);
    if (chars && chars + length > maxChars) flush();
    for (const run of line) {
      // A single line longer than a chunk is split at character boundaries; its classes stay on each piece.
      let text = run.text;
      while (text.length > maxChars) {
        if (chars) flush();
        const head = text.slice(0, maxChars);
        chunks.push([{ text: head, path: run.path }]);
        text = text.slice(maxChars);
        length -= head.length;
      }
      if (!text) continue;
      if (chars && chars + text.length > maxChars) flush();
      current.push({ text, path: run.path });
      chars += text.length;
    }
  }
  flush();
  return chunks.map((chunk) => ({ className: ir.className, children: buildTokens(chunk) }));
}

/** The text of a token list (tests, and checking a split kept every character). */
export function highlightText(tokens: HighlightToken[] | undefined): string {
  if (!tokens) return "";
  return tokens.map((token) => (typeof token === "string" ? token : highlightText(token.children))).join("");
}
