/**
 * A decision's prose, shaped for the card: the owner's earlier position and what changed come out
 * of the detail into their own high-priority lines, and the rest stays review evidence behind one fold. The hub
 * appends the context to `evidence_detail` in the owner's language (server `decisionbrief.WithContext`), so an older
 * record without it keeps every line as evidence. A model that double-escaped its JSON leaves literal `\n`/`\r\n`
 * in the text; they become real line breaks here too, outside Markdown fences and inline code, because the card
 * renders Markdown and a run-on line would hide the structure the writer meant.
 */

export interface DecisionBody {
  /** What changed, without the localized label. Always shown, never folded. */
  newContext: string;
  /** The earlier decision or position, without its label and internal card ids. Shown as one quiet line. */
  priorDecision: string;
  /** The review detail / explanation: everything that is neither of the two context blocks. */
  evidence: string;
  /** The evidence's first Markdown heading, without its #'s; "" when it has none. */
  title: string;
  /** Top-level list items in the evidence (0 when none). */
  items: number;
  /** Whether the evidence is structured: it has a heading, or at least three top-level list items. */
  structured: boolean;
  /** The evidence's length in characters and lines, for the progressive-disclosure rules. */
  chars: number;
  lines: number;
}

const LABELS: { key: "changed" | "prior"; pattern: RegExp }[] = [
  // The same three prefixes server `assistant-decision_brief.json` renders; bold markers around the label are
  // tolerated, and both ASCII and full-width colons count.
  { key: "changed", pattern: /^\*{0,2}(?:新情况|what\s+changed|変わったこと)\*{0,2}\s*[:：]\s*/i },
  { key: "prior", pattern: /^\*{0,2}(?:此前决定|earlier\s+decision|以前の判断)\*{0,2}\s*[:：]\s*/i },
];

/** Internal card ids a model sometimes repeats in prose (`选择卡 ix_492c8349db5b`): never owner-facing. */
const INTERNAL_ID = /[（(]\s*(?:(?:选择卡|card)\s*)?ix_[A-Za-z0-9]+\s*[)）]/gi;

/** Removes an internal card/interaction id and the empty brackets or double spaces it leaves behind. */
export function stripInternalCardIDs(text: string): string {
  return text
    .replace(INTERNAL_ID, "")
    .replace(/[（(]\s*[)）]/g, "")
    .replace(/[ \t]{2,}/g, " ")
    .replace(/[ \t]+([，。；：、,.!?;:])/g, "$1")
    .trim();
}

/**
 * Turns the literal `\n` and `\r\n` left by a double-escaped JSON argument into real line breaks, outside Markdown
 * fences and inline code. A Windows path (`C:\new\test`, `foo\new\bar`) is a path, not an escape, and stays.
 */
export function restoreDecisionNewlines(text: string): string {
  if (!text.includes("\\")) return text;
  let out = "";
  let i = 0;
  let fenceChar: string | null = null;
  let fenceLen = 0;
  let lineStart = true;
  let inlineTicks = 0;
  while (i < text.length) {
    if (fenceChar) {
      if (text[i] === "\n") {
        out += "\n";
        i++;
        lineStart = true;
        continue;
      }
      if (lineStart) {
        const close = fenceCloseAt(text, i, fenceChar, fenceLen);
        if (close) {
          out += text.slice(i, i + close);
          i += close;
          fenceChar = null;
          fenceLen = 0;
          lineStart = false;
          continue;
        }
      }
      const nl = text.indexOf("\n", i);
      if (nl < 0) {
        out += text.slice(i);
        break;
      }
      out += text.slice(i, nl);
      i = nl;
      continue;
    }
    if (lineStart) {
      const open = fenceOpenAt(text, i);
      if (open) {
        out += text.slice(i, i + open.consume);
        i += open.consume;
        fenceChar = open.char;
        fenceLen = open.length;
        lineStart = false;
        continue;
      }
    }
    const ch = text[i];
    if (ch === "\n") {
      out += ch;
      i++;
      lineStart = true;
      inlineTicks = 0;
      continue;
    }
    if (ch === "`") {
      let j = i;
      while (text[j] === "`") j++;
      const run = j - i;
      if (inlineTicks === 0) inlineTicks = run;
      else if (inlineTicks === run) inlineTicks = 0;
      out += text.slice(i, j);
      i = j;
      lineStart = false;
      continue;
    }
    if (ch === "\\" && inlineTicks === 0) {
      if (text[i + 1] === "r" && text[i + 2] === "\\" && text[i + 3] === "n" && !pathBackslash(text, i)) {
        out += "\n";
        i += 4;
        lineStart = true;
        continue;
      }
      if (text[i + 1] === "n" && !looksLikeWindowsPath(text, i)) {
        out += "\n";
        i += 2;
        lineStart = true;
        continue;
      }
      if (text[i + 1] === "\\") {
        out += "\\\\";
        i += 2;
        lineStart = false;
        continue;
      }
      if (text[i + 1] !== undefined) {
        // Any other escape (a path segment, an escaped backtick): content, never a line break.
        out += text.slice(i, i + 2);
        i += 2;
        lineStart = false;
        continue;
      }
    }
    out += ch;
    i++;
    lineStart = false;
  }
  return out;
}

/** A colon marks a drive only after one ASCII letter (`C:\`), not after a word (`Steps:\n` is a sentence). */
function pathBackslash(text: string, i: number): boolean {
  return i > 0 && (text[i - 1] === "\\" || driveBackslash(text, i));
}

function driveBackslash(text: string, i: number): boolean {
  return i >= 2 && text[i - 1] === ":" && drivePrefixAt(text, i - 1);
}

function drivePrefixAt(text: string, colon: number): boolean {
  if (colon < 1 || !/[A-Za-z]/.test(text[colon - 1])) return false;
  if (colon === 1) return true;
  const before = text[colon - 2];
  // The n closing an escaped newline right before the drive is a boundary, not a word character.
  if (before === "n" && colon >= 3 && text[colon - 3] === "\\") return true;
  return !/[A-Za-z0-9_]/.test(before);
}

/**
 * A drive path or a token that continues with another separator is a path, not an escaped newline. A drive prefix
 * (C:\) is always a path. A relative path (foo\new\bar) counts only when the escape follows an ASCII path-segment
 * character, the text after its n is a non-empty ASCII path segment, and the next separator is not another newline
 * escape; a token that already holds a non-escape backslash (foo\bar\new) is a path too. Everything else -- a
 * double-escaped paragraph break (\n\n), alpha\nbeta\ngamma, 甲\n乙 and Read:\nhttps://... -- is a line break.
 */
function looksLikeWindowsPath(text: string, i: number): boolean {
  if (pathBackslash(text, i)) return true;
  if (i === 0 || !isPathSegmentChar(text[i - 1])) return false;
  let j = i + 2;
  while (j < text.length && isPathSegmentChar(text[j])) j++;
  if (j === i + 2) return false; // \n\n: nothing path-like follows the escape
  if (j < text.length && text[j] === "\\") return !isNewlineEscapeAt(text, j);
  if (j < text.length && isSpaceChar(text[j])) {
    // A path token that already has a separator keeps a word-like next segment (C:\new\next, foo\bar\new);
    // a list marker such as "\n- done" is a new line.
    return isPathWordChar(text[i + 2]) && tokenHasPathSeparator(text, i);
  }
  return tokenHasPathSeparator(text, i);
}

function isPathSegmentChar(c: string | undefined): boolean {
  return c !== undefined && /[A-Za-z0-9._-]/.test(c);
}

function isPathWordChar(c: string | undefined): boolean {
  return c !== undefined && /[A-Za-z0-9]/.test(c);
}

function isSpaceChar(c: string): boolean {
  return c === " " || c === "\t" || c === "\n" || c === "\r";
}

/** Whether s[i] starts another literal \n or \r\n escape. */
function isNewlineEscapeAt(text: string, i: number): boolean {
  if (i < 0 || i + 1 >= text.length || text[i] !== "\\") return false;
  if (text[i + 1] === "n") return true;
  return text[i + 1] === "r" && i + 3 < text.length && text[i + 2] === "\\" && text[i + 3] === "n";
}

/** Whether the path token before the escape already holds a backslash that is not another newline escape. */
function tokenHasPathSeparator(text: string, i: number): boolean {
  for (let k = i - 1; k >= 0; k--) {
    const c = text[k];
    if (isSpaceChar(c) || c === '"' || c === "'" || c === "`") return false;
    if (c === "\\" && (driveBackslash(text, k) || !isNewlineEscapeAt(text, k))) return true;
  }
  return false;
}

function fenceOpenAt(text: string, i: number): { char: string; length: number; consume: number } | undefined {
  let j = i;
  while (j < text.length && j - i < 3 && text[j] === " ") j++;
  const char = text[j];
  if (char !== "`" && char !== "~") return undefined;
  let k = j;
  while (text[k] === char) k++;
  const length = k - j;
  if (length < 3) return undefined;
  if (char === "`") {
    for (let m = k; m < text.length && text[m] !== "\n"; m++) if (text[m] === "`") return undefined;
  }
  const end = text.indexOf("\n", k);
  return { char, length, consume: (end < 0 ? text.length : end) - i };
}

function fenceCloseAt(text: string, i: number, char: string, minLength: number): number {
  let j = i;
  while (j < text.length && j - i < 3 && text[j] === " ") j++;
  let k = j;
  while (text[k] === char) k++;
  if (k - j < minLength) return 0;
  let m = k;
  while (m < text.length && (text[m] === " " || text[m] === "\t" || text[m] === "\r")) m++;
  if (m < text.length && text[m] !== "\n") return 0;
  return m - i;
}

/** Counts the top-level list items and finds the first heading outside fenced code. */
function outline(evidence: string): { title: string; items: number } {
  let title = "";
  let items = 0;
  let fenceChar: string | null = null;
  let fenceLen = 0;
  for (const line of evidence.split("\n")) {
    if (fenceChar) {
      const close = fenceCloseAt(line, 0, fenceChar, fenceLen);
      if (close > 0) {
        fenceChar = null;
        fenceLen = 0;
      }
      continue;
    }
    const open = fenceOpenAt(line, 0);
    if (open) {
      fenceChar = open.char;
      fenceLen = open.length;
      continue;
    }
    if (!title) {
      const heading = /^#{1,6}[ \t]+(.+?)[ \t]*#*[ \t]*$/.exec(line);
      if (heading) title = cleanInline(heading[1]);
    }
    if (/^(?:[-*+]|\d+[.)、])[ \t]+\S/.test(line)) items++;
  }
  return { title, items };
}

function cleanInline(text: string): string {
  return text
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/(\*\*|__|~~|`)/g, "")
    .trim();
}

/**
 * Splits a decision's detail (or an older hub's whole question) into the two context blocks and the evidence.
 * Labels only count at the start of a line, where `decisionbrief.ContextText` puts them.
 */
export function parseDecisionBody(text: string): DecisionBody {
  const restored = restoreDecisionNewlines(text ?? "");
  const found: { key: "changed" | "prior"; content: string[] }[] = [];
  const evidence: string[] = [];
  let fenceChar: string | null = null;
  let fenceLen = 0;
  for (const line of restored.split("\n")) {
    let matched: { key: "changed" | "prior"; rest: string } | undefined;
    if (fenceChar) {
      if (fenceCloseAt(line, 0, fenceChar, fenceLen) > 0) {
        fenceChar = null;
        fenceLen = 0;
      }
    } else {
      const open = fenceOpenAt(line, 0);
      if (open) {
        fenceChar = open.char;
        fenceLen = open.length;
      } else {
        for (const label of LABELS) {
          const match = label.pattern.exec(line);
          if (match) {
            matched = { key: label.key, rest: line.slice(match[0].length) };
            break;
          }
        }
      }
    }
    if (matched) found.push({ key: matched.key, content: [matched.rest] });
    else if (found.length === 0) evidence.push(line);
    else found[found.length - 1].content.push(line);
  }
  const collect = (key: "changed" | "prior") =>
    found.filter((part) => part.key === key).map((part) => part.content.join("\n").trim()).filter(Boolean).join("\n\n");
  const evidenceText = evidence.join("\n").trim();
  const { title, items } = outline(evidenceText);
  const lines = evidenceText ? evidenceText.split("\n").length : 0;
  return {
    newContext: stripInternalCardIDs(collect("changed")),
    priorDecision: stripInternalCardIDs(collect("prior")),
    evidence: evidenceText,
    title,
    items,
    structured: Boolean(title) || items >= 3,
    chars: Array.from(evidenceText).length,
    lines,
  };
}
