import { storedValue, storeValue } from "./compatibility";
import { isHubApiURL } from "./url-sign";

export type RedactMode = "off" | "redact" | "mask-solid" | "mask-mosaic";
export type RedactCategory = "secrets" | "pii" | "networkPaths" | "custom";
export type RedactCategories = Record<RedactCategory, boolean>;
export type RedactKind =
  | "apiKey" | "bearer" | "jwt" | "secretPair"
  | "email" | "phone" | "card" | "id"
  | "ip" | "homePath" | "urlSecret" | "custom";

type Labels = Partial<Record<RedactCategory | "email" | "phone" | "card" | "id" | "ip", string>>;

export interface RedactOptions {
  mode: RedactMode;
  categories: RedactCategories;
  customTerms: readonly string[];
  /** Literal selections for the current preview. Only custom terms are eligible for persistence. */
  manualTerms?: readonly string[];
  exemptIds?: ReadonlySet<string>;
  /** Trusted display labels supplied by the caller's locale. */
  labels?: Labels;
}

export interface RedactMatch {
  /** Identifies an occurrence in the original snapshot. */
  id: string;
  category: RedactCategory;
  kind: RedactKind;
  /** UTF-16 offsets in the input text or in the DOM's text runs, separated by one position per boundary. */
  start: number;
  end: number;
  length: number;
  replacement: string;
  exempt: boolean;
}

export interface RedactSummary {
  total: number;
  active: number;
  exempt: number;
  /** Counts all text occurrences, including exempt ones. */
  byCategory: Record<RedactCategory, number>;
}

type Candidate = Omit<RedactMatch, "id" | "length" | "exempt">;
type RedactResult = { matches: RedactMatch[]; summary: RedactSummary };
type ActiveMode = Exclude<RedactMode, "off">;

const CATEGORY_PRIORITY: Record<RedactCategory, number> = { custom: 3, secrets: 2, pii: 1, networkPaths: 0 };
const MASK_LABELS: Record<RedactCategory, string> = {
  secrets: "Redacted credential",
  pii: "Redacted personal information",
  networkPaths: "Redacted address or path",
  custom: "Redacted text",
};
const HIDDEN_VALUE = "••••";
const SECRET_PAIR = /(?<![\w./#&?%-])["']?(?<key>(?:[a-z][a-z\d]*_)*(?:api[_-]?key|(?:(?:access|refresh|id|session)[_-])?token|(?:client[_-])?secret|password|passwd|pwd|(?:set-)?cookie|authorization))["']?[ \t]*[:=][ \t]*(?:"(?<double>(?:\\[^\r\n]|[^"\\\r\n])+)"|'(?<single>(?:\\[^\r\n]|[^'\\\r\n])+)'|(?<bare>(?:(?:bearer|basic|token)[ \t]+)?[^\s"'\x60<>(){}\[\],;&]+))/dgi;
const URL_PATTERN = /(?:\b(?:(?:https?|ftp|ssh|file):\/\/|www\.)|(?<![\w/])\/[\w.~%-][^\s<>"'\x60()?#]*\?)[^\s<>"'\x60()]+/gi;
const PRIVATE_QUERY_KEY = /^(?:api[_-]?key|(?:(?:access|refresh|id)[_-])?token|key|secret|sig(?:nature)?|auth|password|ticket)$/i;

function foldAscii(text: string): string {
  return text.replace(/[A-Z]/g, (letter) => letter.toLowerCase());
}

function isOpaqueToken(value: string): boolean {
  // Require mixed case and digits within the word. This leaves prose and ordinary identifiers with numeric suffixes intact.
  const digit = value.search(/\d/);
  if (digit === -1 || !/[a-z]/.test(value) || !/[A-Z]/.test(value) || !/[a-z]/i.test(value.slice(digit + 1))) return false;
  const counts = new Map<string, number>();
  for (const char of value) counts.set(char, (counts.get(char) ?? 0) + 1);
  let entropy = 0;
  for (const count of counts.values()) {
    const frequency = count / value.length;
    entropy -= frequency * Math.log2(frequency);
  }
  return entropy >= 3.6;
}

function isCardNumber(value: string): boolean {
  const digits = value.replace(/[ -]/g, "");
  if (digits.length < 13 || /^(\d)\1+$/.test(digits)) return false;
  let sum = 0;
  for (let i = digits.length - 1; i >= 0; i--) {
    const digit = Number(digits[i]);
    const doubled = (digits.length - i) % 2 === 0 ? digit * 2 : digit;
    sum += doubled > 9 ? doubled - 9 : doubled;
  }
  return sum % 10 === 0;
}

function collectCandidates(text: string, options: RedactOptions): Candidate[] {
  const { categories, labels } = options;
  const candidates: Candidate[] = [];
  function add(category: RedactCategory, kind: RedactKind, start: number, end: number, replacement: string) {
    candidates.push({ category, kind, start, end, replacement });
  }
  function scan(
    category: RedactCategory,
    kind: RedactKind,
    pattern: RegExp,
    replacement: string | ((value: string) => string),
    accept?: (value: string) => boolean,
  ) {
    for (const hit of text.matchAll(pattern)) {
      const [start, end] = hit.indices![1] ?? hit.indices![0];
      const value = text.slice(start, end);
      if (accept && !accept(value)) continue;
      add(category, kind, start, end, typeof replacement === "string" ? replacement : replacement(value));
    }
  }

  const urls = categories.secrets || categories.networkPaths ? Array.from(text.matchAll(URL_PATTERN)) : [];
  if (categories.secrets) {
    const tokenLabel = labels?.secrets ?? "<token>";
    // An unquoted Cookie header can have multiple semicolon-separated values on one line.
    scan("secrets", "secretPair", /(?<![\w-])(?:set-)?cookie:[ \t]*([\w-]+=[^\r\n"'<>()\x60]+)/dgi, HIDDEN_VALUE);
    for (const hit of text.matchAll(SECRET_PAIR)) {
      const spans = hit.indices!.groups!;
      const valueSpan = spans.double ?? spans.single ?? spans.bare;
      if (valueSpan === undefined) continue;
      const [valueStart, end] = valueSpan;
      const authorization = hit.groups!.key.toLowerCase() === "authorization";
      const scheme = authorization ? /^(?:bearer|basic|token)[ \t]+(?=\S)/i.exec(text.slice(valueStart, end)) : null;
      add("secrets", scheme ? "bearer" : "secretPair", valueStart + (scheme?.[0].length ?? 0), end, HIDDEN_VALUE);
    }
    scan("secrets", "bearer", /\b(?:bearer|basic|token)[ \t]+([\w~+/-][\w.~+/-]{4,}[\w~+/-]={0,2})(?![\w+/=-]|\.[\w.])/dgi,
      HIDDEN_VALUE, (value) => /[\d_.~+/=-]|[a-z][A-Z]/.test(value));
    scan("secrets", "apiKey",
      /(?<![\w-])(?:sk-[\w-]{12,}|gh[pours]_[a-zA-Z\d]{20,}|github_pat_\w{20,}|(?:AKIA|ASIA)[A-Z\d]{16}|xox[baprs]-[a-zA-Z\d-]{10,}|AIza[\w-]{35})(?![\w-])/dg,
      (value) => value.startsWith("sk-") ? "sk-••••" : tokenLabel);
    scan("secrets", "jwt", /(?<![\w-])eyJ[\w-]+\.[\w-]+\.[\w-]+(?![\w-])/dg, HIDDEN_VALUE);
    let urlIndex = 0;
    for (const hit of text.matchAll(/(?<![\w+/-])[\w+-]{28,}={0,2}(?![\w+/=-])/g)) {
      const start = hit.index;
      const end = start + hit[0].length;
      while (urlIndex < urls.length && urls[urlIndex].index + urls[urlIndex][0].length <= start) urlIndex++;
      if (urls[urlIndex] && urls[urlIndex].index < end) continue;
      if (isOpaqueToken(hit[0])) add("secrets", "apiKey", start, end, tokenLabel);
    }
  }

  if (categories.pii) {
    const phoneLabel = labels?.phone ?? labels?.pii ?? "[phone]";
    const idLabel = labels?.id ?? labels?.pii ?? "[ID]";
    scan("pii", "email", /(?<![\w.+%-])[\w+%-]+(?:\.[\w+%-]+)*@[a-z\d-]+(?:\.[a-z\d-]+)*\.[a-z]{2,63}(?![\w-])/dgi,
      labels?.email ?? labels?.pii ?? "[email]");
    scan("pii", "phone", /(?<![\w+])(?:\+86[ -]?)?1[3-9]\d(?:\d{8}|[ -]\d{4}[ -]\d{4})(?!\w|[.-]\d)/dg, phoneLabel);
    scan("pii", "phone", /(?<!\w)\+[1-9](?:\d{7,14}|\d{0,2}[ -]?(?:\(\d{1,4}\)|\d{1,4})(?:[ -]\d{2,4}){1,3})(?!\w|[.-]\d)/dg,
      phoneLabel, (value) => {
        const size = value.replace(/\D/g, "").length;
        return size >= 8 && size <= 15;
      });
    scan("pii", "phone", /(?<![\w+-])(?:\([2-9]\d{2}\)[ -]?|[2-9]\d{2}[ -])[2-9]\d{2}[ -]\d{4}(?!\w|[.-]\d)/dg, phoneLabel);
    scan("pii", "card", /(?<![\w-])[2-6](?:\d{12,18}|\d{3}[ -]\d{6}[ -]\d{5}|\d{3}(?:[ -]\d{4}){2,3}(?:[ -]\d{1,3})?)(?![\w-])/dg,
      labels?.card ?? labels?.pii ?? "[card]", isCardNumber);
    // Mainland China resident ID (region and birth date), and the US SSN's explicit dashed form.
    scan("pii", "id", /\b[1-9]\d{5}(?:19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dx]\b/dgi, idLabel);
    scan("pii", "id", /(?<![\w-])(?!000|666|9\d{2})\d{3}-(?!00)\d{2}-(?!0000)\d{4}(?![\w-])/dg, idLabel);
  }

  if (categories.networkPaths) {
    const ipLabel = labels?.ip ?? labels?.networkPaths ?? "[IP]";
    scan("networkPaths", "ip", /(?<![\w.])(?:\d{1,3}\.){3}\d{1,3}(?!\w|\.[\w.])/dg,
      ipLabel, (value) => value.split(".").every((part) => Number(part) <= 255));
    for (const hit of text.matchAll(/(?<![\w:.])(?:[\da-f]{0,4}:){2,8}(?:\d{1,3}(?:\.\d{1,3}){3}|[\da-f]{0,4})(?:%[\w-]+)?(?![\w:]|\.[\w.])/gi)) {
      const end = hit.index + hit[0].length;
      const bracketed = text[hit.index - 1] === "[" && text[end] === "]";
      const [address] = hit[0].split("%");
      if ((address === "::" && !bracketed) || !URL.canParse("http://[" + address + "]/")) continue;
      add("networkPaths", "ip", bracketed ? hit.index - 1 : hit.index, bracketed ? end + 1 : end, ipLabel);
    }
    scan("networkPaths", "homePath",
      /(?<![\w/.-])(?:\/(?:Users|(?:data00\/)?home)\/[^/\s\\"'\x60<>()\[\],;:?#&]+\/?|[a-z]:\\Users\\(?:[^\\/\r\n"'\x60<>()\[\],;:]+(?:\\|(?=["'\x60]))|[^\\/\s"'\x60<>()\[\],;:]+))/dgi,
      (path) => /[/\\]$/.test(path) ? "~/" : "~");
    for (const hit of urls) {
      const question = hit[0].indexOf("?");
      const fragment = hit[0].indexOf("#");
      if (question === -1 || (fragment !== -1 && fragment < question)) continue;
      const query = hit[0].slice(question + 1, fragment === -1 ? undefined : fragment);
      const queryStart = hit.index + question + 1;
      for (const param of query.matchAll(/(?:^|&)([^=&]+)=([^&]+)/gd)) {
        const key = new URLSearchParams(param[1] + "=").keys().next().value;
        if (key === undefined || !PRIVATE_QUERY_KEY.test(key)) continue;
        const [start, end] = param.indices![2];
        add("networkPaths", "urlSecret", queryStart + start, queryStart + end, HIDDEN_VALUE);
      }
    }
  }

  if (categories.custom) {
    const terms = [...normalizeTerms(options.customTerms), ...normalizeTerms(options.manualTerms ?? [], Infinity)];
    if (terms.length > 0) {
      const source = foldAscii(text);
      for (const term of new Set(terms.map(foldAscii))) {
        // Advance by one so the overlap resolver can also see a term that starts inside another.
        for (let start = source.indexOf(term); start !== -1; start = source.indexOf(term, start + 1)) {
          add("custom", "custom", start, start + term.length, labels?.custom ?? "[redacted]");
        }
      }
    }
  }
  return candidates;
}

function preference(a: Candidate, b: Candidate): number {
  return CATEGORY_PRIORITY[b.category] - CATEGORY_PRIORITY[a.category]
    || (b.end - b.start) - (a.end - a.start)
    || a.start - b.start;
}

function findMatches(text: string, options: RedactOptions, offset: number): RedactMatch[] {
  if (options.mode === "off") return [];
  const candidates = collectCandidates(text, options).sort((a, b) => a.start - b.start);
  const matches: RedactMatch[] = [];
  for (let i = 0; i < candidates.length;) {
    let winner = candidates[i++];
    const start = winner.start;
    let end = winner.end;
    // Keep the entire covered interval private even when a higher-priority match covers only part of it.
    while (i < candidates.length && candidates[i].start < end) {
      const candidate = candidates[i++];
      end = Math.max(end, candidate.end);
      if (preference(candidate, winner) < 0) winner = candidate;
    }
    // Source coordinates distinguish repeats and expose no fingerprint of the original value.
    const id = winner.category + "-" + (offset + start) + "-" + (offset + end);
    matches.push({
      ...winner, start: offset + start, end: offset + end, length: end - start,
      id, exempt: options.exemptIds?.has(id) ?? false,
    });
  }
  return matches;
}

export function findSensitiveMatches(text: string, options: RedactOptions): RedactMatch[] {
  return findMatches(text, options, 0);
}

function summarize(matches: RedactMatch[]): RedactResult {
  const byCategory: RedactSummary["byCategory"] = { secrets: 0, pii: 0, networkPaths: 0, custom: 0 };
  let exempt = 0;
  for (const match of matches) {
    byCategory[match.category]++;
    if (match.exempt) exempt++;
  }
  return { matches, summary: { total: matches.length, active: matches.length - exempt, exempt, byCategory } };
}

export function redactPlainText(text: string, options: RedactOptions): RedactResult & { text: string } {
  const matches = findSensitiveMatches(text, options);
  const parts: string[] = [];
  let cursor = 0;
  for (const match of matches) {
    if (match.exempt) continue;
    parts.push(text.slice(cursor, match.start), match.replacement);
    cursor = match.end;
  }
  parts.push(text.slice(cursor));
  return { text: parts.join(""), ...summarize(matches) };
}

const SKIP = "script, style, noscript, [data-redact-id]";
const TEXT_BLOCK = "address, article, aside, blockquote, caption, dd, div, dl, dt, figure, figcaption, "
  + "h1, h2, h3, h4, h5, h6, li, main, p, pre, section, td, th, math, svg, annotation, .katex-html";
const RUN_BOUNDARY = SKIP + ", br, hr, " + TEXT_BLOCK;
const TEXT_ATTRIBUTES = new Set(["href", "src", "srcset", "xlink:href", "title", "alt", "aria-label", "data-copy-code"]);
const HTML_NAMESPACE = "http://www.w3.org/1999/xhtml";

/**
 * What of an attribute is scanned. A picture address the app made itself copies nothing from the card: an in-memory
 * `blob:` URL holds only this page's own origin (an IP when the page was opened by one), and a Persona server file URL
 * carries a short-lived `sig` of its own. Scanning those removed the assistant's face and attached pictures from the
 * card (#31897); the rest of a server URL is still scanned.
 */
function scannedText(name: string, value: string): string {
  if (name !== "src") return value;
  if (value.startsWith("blob:")) return "";
  return isHubApiURL(value) ? value.replace(/([?&]sig=)[^&#]*/g, "$1") : value;
}

function removeSensitiveAttributes(element: Element, options: RedactOptions) {
  if (!element.hasAttributes() || element.closest(SKIP)) return;
  // Rendered Markdown can carry a second copy of sensitive text in link targets, titles, or image attributes.
  for (const { name, value } of Array.from(element.attributes)) {
    if (TEXT_ATTRIBUTES.has(name) && findSensitiveMatches(scannedText(name, value), options).length > 0) element.removeAttribute(name);
  }
}

function makeMarker(doc: Document, match: RedactMatch, mode: ActiveMode, labels?: Labels, visibleText?: string) {
  const span = doc.createElement("span");
  span.dataset.redactId = match.id;
  span.dataset.redactCategory = match.category;
  span.dataset.redactMode = mode;
  span.dataset.redactExempt = String(match.exempt);
  if (visibleText !== undefined || mode === "redact") {
    span.textContent = visibleText ?? match.replacement;
  } else {
    span.setAttribute("role", "img");
    span.setAttribute("aria-label", labels?.[match.category] ?? MASK_LABELS[match.category]);
    span.style.setProperty("--redact-ch", String(Math.min(18, Math.max(3, match.length))));
    span.style.display = "inline-block";
    span.style.width = "calc(var(--redact-ch) * 1ch)";
    span.style.height = "0.85em";
    span.style.verticalAlign = "-0.08em";
    if (mode === "mask-solid") {
      span.style.backgroundColor = "currentColor";
    } else {
      span.style.setProperty("--redact-mosaic", "conic-gradient(currentColor 25%, transparent 0 50%, currentColor 0 75%, transparent 0)");
      span.style.backgroundImage = "var(--redact-mosaic)";
      span.style.backgroundSize = "0.5em 0.5em";
    }
  }
  return span;
}

function applyRun(nodes: Text[], matches: RedactMatch[], offset: number, mode: ActiveMode, labels?: Labels) {
  let matchIndex = 0;
  let nodeStart = offset;
  for (const node of nodes) {
    const start = nodeStart;
    const end = start + node.length;
    nodeStart = end;
    let match = matches[matchIndex];
    if (!match || match.start >= end) continue;

    const doc = node.ownerDocument;
    const fragment = doc.createDocumentFragment();
    const html = !node.parentElement || node.parentElement.namespaceURI === HTML_NAMESPACE;
    let cursor = 0;
    while (match && match.start < end) {
      const from = Math.max(start, match.start) - start;
      const to = Math.min(end, match.end) - start;
      fragment.append(node.data.slice(cursor, from));
      if (match.exempt || match.start >= start) {
        const kept = match.exempt ? node.data.slice(from, to) : undefined;
        // Keep MathML and SVG valid when the range includes native text content.
        fragment.append(html ? makeMarker(doc, match, mode, labels, kept) : kept ?? (mode === "redact" ? match.replacement : ""));
      }
      cursor = to;
      if (match.end > end) break;
      match = matches[++matchIndex];
    }
    fragment.append(node.data.slice(cursor));
    node.replaceWith(fragment);
  }
}

/** Transform a render snapshot in place. Reapply to a fresh snapshot when toggling exemptions or modes. */
export function applyRedactionToElement(root: Element | DocumentFragment, options: RedactOptions): RedactResult {
  if (options.mode === "off") return summarize([]);
  const runs: Text[][] = [];
  let run: Text[] = [];
  let block: Element | null = null;
  const finishRun = () => {
    if (run.length > 0) runs.push(run);
    run = [];
  };
  if (root.nodeType === Node.ELEMENT_NODE) removeSensitiveAttributes(root as Element, options);
  // Include element boundaries so empty breaks and existing masks cannot join adjacent text into a match.
  const walker = root.ownerDocument.createTreeWalker(root, NodeFilter.SHOW_TEXT | NodeFilter.SHOW_ELEMENT);
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    if (node.nodeType === Node.ELEMENT_NODE) {
      const element = node as Element;
      if (element.matches(RUN_BOUNDARY)) finishRun();
      removeSensitiveAttributes(element, options);
    } else {
      const text = node as Text;
      if (!text.length || text.parentElement?.closest(SKIP)) continue;
      const nextBlock = text.parentElement?.closest(TEXT_BLOCK) ?? null;
      if (nextBlock !== block) finishRun();
      run.push(text);
      block = nextBlock;
    }
  }
  finishRun();

  const matches: RedactMatch[] = [];
  let offset = 0;
  for (const nodes of runs) {
    const text = nodes.map((node) => node.data).join("");
    const found = findMatches(text, options, offset);
    if (found.length > 0) {
      applyRun(nodes, found, offset, options.mode, options.labels);
      for (const match of found) matches.push(match);
    }
    offset += text.length + 1;
  }
  return summarize(matches);
}

/** Redact rendered HTML in a detached template. The input follows the caller's rendering and sanitization contract. */
export function redactHtmlString(html: string, options: RedactOptions): RedactResult & { html: string } {
  if (options.mode === "off") return { html, ...summarize([]) };
  const template = document.createElement("template");
  template.innerHTML = html;
  const result = applyRedactionToElement(template.content, options);
  return { html: template.innerHTML, ...result };
}

export function anonymizeSpeaker(input: {
  role: "user" | "assistant";
  name?: string | null;
  anonymous: boolean;
  labels?: Partial<Record<"user" | "assistant", string>>;
}): string {
  const fallback = input.labels?.[input.role] ?? (input.role === "assistant" ? "Persona" : "User");
  return input.anonymous ? fallback : input.name?.trim() || fallback;
}

export const SHARE_REDACT_TERMS_KEY = "persona.shareImage.redactTerms";
const MAX_TERMS = 50;
const MAX_TERM_LENGTH = 100;

function normalizeTerms(terms: readonly string[], maxLength = MAX_TERM_LENGTH): string[] {
  const seen = new Set<string>();
  const normalized: string[] = [];
  for (const value of terms) {
    const term = Array.from(value.trim()).slice(0, maxLength).join("").trimEnd();
    const key = foldAscii(term);
    if (Array.from(term).length < 2 || seen.has(key)) continue;
    seen.add(key);
    normalized.push(term);
    if (normalized.length === MAX_TERMS) break;
  }
  return normalized;
}

export function parseRedactTermsInput(raw: string): string[] {
  return normalizeTerms(raw.split(/[,，、;；\r\n]+/));
}

export function loadSavedRedactTerms(): string[] {
  const saved = storedValue(SHARE_REDACT_TERMS_KEY);
  if (!saved) return [];
  try {
    const terms: unknown = JSON.parse(saved);
    return Array.isArray(terms) ? normalizeTerms(terms.filter((term): term is string => typeof term === "string")) : [];
  } catch {
    return [];
  }
}

export function saveRedactTerms(terms: readonly string[]): void {
  try {
    storeValue(SHARE_REDACT_TERMS_KEY, JSON.stringify(normalizeTerms(terms)));
  } catch {
    // The current preview can still use the terms when browser storage is blocked or full.
  }
}
