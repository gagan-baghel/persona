// Tailwind v4 writes its group-has variants as `.u:is(:where(.group\/n):has(…) *)`. With that shape Chrome cannot tell
// which elements a `:has()` change can reach, so every node added or removed anywhere on the page restyled everything
// under the root: about 2,000 elements for each streamed word and each row a scrolled chat mounts in a long chat
// (#35633). `:where(.group\/n):has(…) .u` matches the same elements with the same specificity,
// and Chrome then restyles only under elements of that group. The build rewrites the CSS (vite.config.ts) rather than
// each view, as text-scale.ts does.

/** `selector` cut where `split` says outside brackets and parentheses, and how many of those are left open at its end. */
function topLevel(selector: string, split: (ch: string) => boolean): { parts: string[]; depth: number } {
  const parts: string[] = [];
  let depth = 0;
  let start = 0;
  for (let i = 0; i < selector.length; i++) {
    const ch = selector[i];
    if (ch === "\\") { i++; continue; }
    if (ch === "(" || ch === "[") depth++;
    else if (ch === ")" || ch === "]") depth--;
    else if (depth === 0 && split(ch)) { parts.push(selector.slice(start, i)); start = i + 1; }
  }
  parts.push(selector.slice(start));
  return { parts, depth };
}

/** Where the parenthesis opened at `open` closes, or -1. */
function closing(selector: string, open: number): number {
  let depth = 0;
  for (let i = open; i < selector.length; i++) {
    const ch = selector[i];
    if (ch === "\\") { i++; continue; }
    if (ch === "(" || ch === "[") depth++;
    else if (ch === ")" || ch === "]") { depth--; if (depth === 0) return i; }
  }
  return -1;
}

const COMBINATOR = (ch: string) => ch === " " || ch === ">" || ch === "+" || ch === "~";

/** One complex selector in the descendant form, or null when it is not `<compound>:is(:where(…):has(…) *)<compound>`. */
function descendantForm(part: string): string | null {
  const selector = part.trim();
  const at = selector.indexOf(":is(:where(");
  if (at <= 0) return null;
  const end = closing(selector, at + 3);
  if (end < 0) return null;
  const before = selector.slice(0, at);
  const after = selector.slice(end + 1);
  const inner = selector.slice(at + 4, end);
  if (!inner.endsWith(" *")) return null;
  const anchor = inner.slice(0, -2);
  if (!anchor.startsWith(":where(") || !anchor.includes(":has(")) return null;
  // one compound on each side: no combinator outside brackets and parentheses
  for (const piece of [before, after, anchor]) if (topLevel(piece, COMBINATOR).parts.length !== 1) return null;
  return `${anchor} ${before}${after}`;
}

/** The selector list with each group-has part in the descendant form, or null to leave it. */
export function descendantHas(selector: string): string | null {
  if (!selector.includes(":has(") || !selector.includes(" *)")) return null;
  const { parts, depth } = topLevel(selector, (ch) => ch === ",");
  if (depth !== 0) return null;
  let changed = false;
  const out = parts.map((part) => {
    const next = descendantForm(part);
    if (next === null) return part.trim();
    changed = true;
    return next;
  });
  return changed ? out.join(", ") : null;
}

interface Rule { selector: string }

/** The PostCSS plugin (vite.config.ts `css.postcss`); runs after Tailwind has written its utilities. */
export function hasSelectors() {
  return {
    postcssPlugin: "persona-has-selectors",
    Rule(rule: Rule) {
      const next = descendantHas(rule.selector);
      if (next) rule.selector = next;
    },
  };
}
hasSelectors.postcss = true;
