// Pure Markdown text preprocessing shared by the main-thread fallback and the off-main-thread Markdown worker
// (ui/markdown-compile.ts, ui/markdown.worker.ts): math normalization, bare-link detection, path scanning and the
// language-fence check. Nothing here touches the DOM or React, so it runs in a worker as it is.
import { findPathRefs, uniquePaths } from "../lib/path-refs";

// A link ends at whitespace or any non-ASCII character (Chinese text, full-width punctuation), without trailing
// .,;:!? or an unbalanced ) ] (docs/lessons/ios.md: where a link ends). GFM's autolinks only end at whitespace, so
// bare URLs are written as <url> before markdown sees them. Code is left alone.
const BARE = /(^|[^\x21-\x7e]|[\s(])(https?:\/\/[\x21-\x7e]+)/g;

export function trimURL(url: string): string {
  let u = url.replace(/[.,;:!?'"*_~]+$/, "");
  for (const [open, close] of [
    ["(", ")"],
    ["[", "]"],
  ]) {
    while (u.endsWith(close) && u.split(open).length < u.split(close).length) u = u.slice(0, -1).replace(/[.,;:!?]+$/, "");
  }
  return u;
}

// Fenced code (``` or ~~~, also inside lists and quotes and on a list item's first line; an unclosed one runs to the
// end of its quote or list item, or of the text while streaming), indented code (4 spaces after a blank line, outside
// lists) and code spans (a run of n backticks up to the next run of n). Returns text and code alternately, so odd
// indices are code: left alone by normalizeMath and linkify.
// Quote markers are each taken with the spaces before them, then one space after the last. Written as
// (?:[ \t]*>[ \t]?)*, a space between two markers fits either way, and a deeply quoted line that is no fence tried every
// split before failing (24 markers took half a second, each one more doubled it; #9795).
const QUOTES = /^(?:[ \t]*>)*(?:(?<=>)[ \t])?/;
const FENCE = /^((?:[ \t]*>)*(?:(?<=>)[ \t])?)([ \t]*(?:(?:[-*+]|\d{1,9}[.)])[ \t]+)?[ \t]*)(`{3,}|~{3,})/;
const LIST_ITEM = /^(?:[ \t]*>)*[ \t]*(?:[-*+]|\d{1,9}[.)])[ \t]/;
const INDENTED = /^( {4}|\t)/;

const quoteDepth = (line: string) => (QUOTES.exec(line)![0].match(/>/g) ?? []).length;

// A line without its first `depth` quote markers.
function unquote(line: string, depth: number): string {
  for (let k = 0; k < depth; k++) {
    const m = /^[ \t]*>[ \t]?/.exec(line);
    if (!m) break;
    line = line.slice(m[0].length);
  }
  return line;
}

export function splitCode(md: string): string[] {
  const parts = [""];
  const add = (s: string, code: boolean) => {
    if (parts.length % 2 === 0 === code) parts[parts.length - 1] += s;
    else parts.push(s);
  };
  let text = "";
  const flush = () => {
    for (let i = 0; i < text.length; ) {
      const j = text.indexOf("`", i);
      if (j !== i) {
        const end = j < 0 ? text.length : j;
        add(text.slice(i, end), false);
        i = end;
        continue;
      }
      const n = /^`+/.exec(text.slice(i))![0].length;
      const close = new RegExp(`(?<!\`)\`{${n}}(?!\`)`, "g");
      close.lastIndex = i + n;
      const m = close.exec(text);
      add(text.slice(i, m ? m.index + n : i + n), !!m);
      i = m ? m.index + n : i + n;
    }
    text = "";
  };
  const lines = md.split(/(?<=\n)/);
  let blank = true;
  let inList = false;
  for (let i = 0; i < lines.length; ) {
    const line = lines[i];
    if (line.trim() && !/^[ \t]/.test(line)) inList = LIST_ITEM.test(line) || (inList && !blank);
    const fence = FENCE.exec(line);
    if (fence && !(fence[3][0] === "`" && line.slice(fence[0].length).includes("`"))) {
      // The fence ends at a closing fence, or where its container does: a line with fewer quote markers, or (in a
      // list item) a line indented less than the item's content.
      const depth = quoteDepth(fence[1]);
      const indent = inList || LIST_ITEM.test(line) ? fence[2].length : 0;
      const end = new RegExp(`^[ \\t]*\\${fence[3][0]}{${fence[3].length},}[ \\t]*$`);
      let j = i + 1;
      let closed = false;
      for (; j < lines.length; j++) {
        const l = lines[j].replace(/\n$/, "");
        if (quoteDepth(l) < depth) break;
        const rest = unquote(l, depth);
        if (indent && rest.trim() && /^[ \t]*/.exec(rest)![0].length < indent) break;
        if (end.test(rest)) {
          closed = true;
          break;
        }
      }
      const stop = closed ? j + 1 : j;
      flush();
      add(lines.slice(i, stop).join(""), true);
      i = stop;
      blank = false;
      continue;
    }
    // A whitespace-only line is blank, not code: every block of indented code starts with a line that has text.
    if (blank && !inList && INDENTED.test(line) && line.trim()) {
      let j = i;
      while (j < lines.length && (INDENTED.test(lines[j]) || !lines[j].trim())) j++;
      while (j > i && !lines[j - 1].trim()) j--;
      flush();
      add(lines.slice(i, j).join(""), true);
      i = j;
      continue;
    }
    blank = !line.trim();
    text += line;
    i++;
  }
  flush();
  return parts;
}

// What starts a line inside a quote or list item, and what a new line needs to stay in it: quote markers are kept,
// a list marker becomes spaces.
const PREFIX = /^(?:[ \t]*>)*[ \t]*(?:(?:[-*+]|\d{1,9}[.)])[ \t]+)?/;
const continuation = (prefix: string) => prefix.replace(/[-*+]|\d{1,9}[.)]/, (m) => " ".repeat(m.length));

// Bare URLs and <autolinks>: a $ in them (https://…/odata/$metadata) is part of the address, not math.
const URL_TEXT = /<https?:\/\/[^\s<>]*>|(^|[^\x21-\x7e]|[\s(])(https?:\/\/[\x21-\x7e]+)/g;
// What normalizeMath holds out of the $ rules while it works: formulas written with \( \) / \[ \] (explicit, so "the
// \(n\)th term" stays math) and URLs with a $.
const HELD = /\uE000(\d+)\uE001/g;
// Stands in for code and held URLs when looking for table rows and their math.
const MASK = "\uE002";

// remark-math only knows $…$ / $$…$$, and CommonMark turns \( \) \[ \] into plain brackets, so the LaTeX
// delimiters models often use are rewritten to dollars first. remark-math renders $$…$$ on one line as inline
// math, so a line holding only that is split into a display block. Code is left alone.
export function normalizeMath(md: string): string {
  let done = "";
  let mask = "";
  const held: { s: string; url?: boolean }[] = [];
  const hold = (s: string, url?: boolean) => `\uE000${held.push({ s, url }) - 1}\uE001`;
  const restore = (s: string, masked = false): string =>
    s.replace(HELD, (_, n: string) => {
      const h = held[+n];
      return masked && h.url ? MASK.repeat(h.s.length) : restore(h.s, masked);
    });
  splitCode(md).forEach((part, i) => {
    if (i % 2) {
      done += part;
      mask += part.replace(/[^\n]/g, MASK);
      return;
    }
    const midLine = done !== "" && !done.endsWith("\n");
    part = part
      .replace(URL_TEXT, (m, pre: string | undefined, url: string | undefined) => {
        if (url === undefined) return m.includes("$") ? hold(m, true) : m;
        const u = trimURL(url).replace(/[$}]+$/, "");
        return u.includes("$") ? `${pre}${hold(u, true)}${url.slice(u.length)}` : m;
      })
      .replace(
        /^((?:[ \t]*>)*[ \t]*(?:(?:[-*+]|\d{1,9}[.)])[ \t]+)?)\$\$([^$\n]+)\$\$[ \t]*$/gm, // quote markers as in QUOTES
        (m, pre: string, tex: string, off: number) =>
          off === 0 && midLine ? m : `${pre}$$\n${continuation(pre)}${tex.trim()}\n${continuation(pre)}$$`,
      )
      .replace(/(?<!\\)\\\[([\s\S]+?)\\\]/g, (m, tex: string, off: number, all: string) => {
        const before = done + all.slice(0, off);
        const line = before.slice(before.lastIndexOf("\n") + 1);
        const pre = PREFIX.exec(line)![0];
        const c = continuation(pre);
        // Lines after the first carry the quote / list prefix already: each output line gets it exactly once.
        const depth = (pre.match(/>/g) ?? []).length;
        const body = tex
          .split("\n")
          .map((l) => unquote(l, depth).trim())
          .filter(Boolean)
          .join(`\n${c}`);
        if (!body) return m;
        const head = pre.length === line.length ? "" : `\n${c}`;
        const next = all[off + m.length];
        const tail = next === undefined || next === "\n" ? "" : `\n${c}`;
        return hold(`${head}$$\n${c}${body}\n${c}$$${tail}`);
      })
      .replace(/(?<!\\)\\\(([\s\S]+?)\\\)/g, (m, tex: string) => (tex.trim() ? hold(`$${dollarsInMath(tex.trim())}$`) : m));
    const out = escapeLoneDollars(part);
    done += restore(out);
    mask += restore(out, true);
  });
  return pipesInTableMath(done, mask);
}

// remark-math ends $…$ at a \$ too, so KaTeX's \$ is written as a character code.
const dollarsInMath = (tex: string) => tex.replace(/\\([\s\S])/g, (m, c: string) => (c === "$" ? '{\\char"24}' : m));

// Pandoc's rule for single dollars, plus no letter or digit right outside: $…$ is math only when the opening $
// follows no letter/digit and is followed by a non-space, and the closing $ follows a non-space and is followed by no
// letter/digit. Any other $ is escaped, so "$5 and $10", "US$5" and "$HOME/$USER" stay text and an unclosed $ doesn't
// pair with the next formula's $.
const DISPLAY = /(\$\$[\s\S]*?\$\$)/g;
const ALNUM = /[A-Za-z0-9]/;

function escapeLoneDollars(md: string): string {
  return md
    .split(DISPLAY)
    .map((part, n) => {
      if (n % 2) return part;
      let out = "";
      for (let i = 0; i < part.length; ) {
        if (part[i] === "\\") {
          out += part.slice(i, i + 2);
          i += 2;
          continue;
        }
        if (part[i] !== "$") {
          out += part[i++];
          continue;
        }
        const close = closingDollar(part, i + 1);
        if (
          close > i + 1 &&
          /\S/.test(part[i + 1]) &&
          /\S/.test(part[close - 1]) &&
          !ALNUM.test(part[i - 1] ?? "") &&
          !ALNUM.test(part[close + 1] ?? "")
        ) {
          out += `$${dollarsInMath(part.slice(i + 1, close))}$`;
          i = close + 1;
        } else {
          out += "\\$";
          i++;
        }
      }
      return out;
    })
    .join("");
}

// The $ ending a formula that starts before `from`: on the same line, skipping \-escaped characters (LaTeX's \$).
function closingDollar(s: string, from: number): number {
  for (let i = from; i < s.length && s[i] !== "\n"; i++) {
    if (s[i] === "\\") i++;
    else if (s[i] === "$") return i;
  }
  return -1;
}

// GFM splits table cells on every |, even inside $…$, so | in math on a table row is written as \vert. A table is a
// line with a | followed by a delimiter row (outer pipes optional), and runs to a blank line; a line starting with |
// counts too (a table still streaming in). `mask` is `md` with code and URLs blanked out, so neither a code span
// splitting the row nor a $ in code or a URL changes what is math.
const DELIMITER_ROW = /^[ \t]*\|?[ \t]*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*$/;

function pipesInTableMath(md: string, mask: string): string {
  const masked = mask.split("\n");
  const row = (k: number) => masked[k].replace(QUOTES, "");
  let table = false;
  return md
    .split("\n")
    .map((line, k) => {
      const r = row(k);
      if (!r.trim()) table = false;
      else if (!table && r.includes("|") && k + 1 < masked.length && row(k + 1).includes("|") && DELIMITER_ROW.test(row(k + 1)))
        table = true;
      return table || /^[ \t]*\|/.test(r) ? pipesInMath(line, masked[k]) : line;
    })
    .join("\n");
}

function pipesInMath(line: string, mask: string): string {
  let out = "";
  for (let i = 0; i < line.length; ) {
    if (mask[i] === "\\") {
      out += line.slice(i, i + 2);
      i += 2;
      continue;
    }
    const close = mask[i] === "$" ? closingDollar(mask, i + 1) : -1;
    if (close < 0) {
      out += line[i++];
      continue;
    }
    out += `$${line.slice(i + 1, close).replace(/\\\|/g, "\\Vert{}").replace(/\|/g, "\\vert{}")}$`;
    i = close + 1;
  }
  return out;
}

// With `math` (text normalizeMath wrote, where every $ left unescaped delimits a formula) URLs inside formulas are
// left alone; a URL that starts before a $ is matched first, so https://…/$metadata stays whole. Without it (renderers
// that don't parse math) a $ is plain text.
const URL_OR_MATH = /(?<!\\)\$\$[\s\S]*?\$\$|(?<!\\)\$(?:\\[\s\S]|[^\\$])+?\$|(^|[^\x21-\x7e]|[\s(])(https?:\/\/[\x21-\x7e]+)/g;

export function linkify(md: string, { math = false }: { math?: boolean } = {}): string {
  return splitCode(md)
    .map((part, i) => {
      if (i % 2) return part;
      return part.replace(math ? URL_OR_MATH : BARE, (m, pre: string | undefined, url: string | undefined, off: number, all: string) => {
        if (url === undefined) return m; // a formula
        if (pre === "(" && all.slice(Math.max(0, off - 1), off + 1) === "](") return m; // [text](url)
        const u = trimURL(url);
        return `${pre}<${u}>${url.slice(u.length)}`;
      });
    })
    .join("");
}

/** Whether text normalizeMath wrote has a formula: a $ it left unescaped outside code (lone ones it wrote as \$). */
export function hasMath(md: string): boolean {
  return md.includes("$") && splitCode(md).some((part, i) => i % 2 === 0 && /(?<!\\)\$/.test(part));
}

/** A fenced block naming a language (```ts): only those are highlighted (no guessing). */
export const hasLanguageFence = (md: string) => /^[ \t>]*(?:`{3,}|~{3,})[ \t]*[\w+#.-]/m.test(md);

/** The paths to ask about for a text (a message, as written: Markdown's code spans are its backticks). */
export function textPaths(text: string): string[] {
  return uniquePaths(findPathRefs(text));
}
