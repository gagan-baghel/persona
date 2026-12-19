// 50–100 ms throttled `morphdom` streaming HTML diff engine (RFC 5.2, Phase 3).
// Incrementally diffs `<style>` and static DOM nodes while preserving focus, scroll position,
// input values, and CSS animations; strictly defers `<script>` execution until HTML stream close.

export const MORPH_MIN_MS = 50;
export const MORPH_MAX_MS = 100;
export const MORPH_DEFAULT_MS = 75;

export interface StreamingHtmlParts {
  /** Extracted `<style>` text contents (applied incrementally). */
  styles: string[];
  /** Static HTML markup with `<script>` blocks stripped until close. */
  bodyHtml: string;
  /** Deferred `<script>` blocks extracted in document order (never executed until close). */
  scripts: string[];
  /** Whether an unclosed `<script` tag was trimmed from the tail of the partial stream. */
  hasOpenScript: boolean;
}

const JS_SCRIPT_TYPES: ReadonlySet<string> = new Set([
  "",
  "module",
  "text/javascript",
  "application/javascript",
  "text/ecmascript",
  "application/ecmascript",
  "text/javascript1.0",
  "text/javascript1.1",
  "text/javascript1.2",
  "text/javascript1.3",
  "text/javascript1.4",
  "text/javascript1.5",
  "text/jscript",
  "text/livescript",
  "text/x-ecmascript",
  "text/x-javascript",
  "application/x-ecmascript",
  "application/x-javascript",
]);

function isExecutableScriptAttrs(attrs: string): boolean {
  const match = /(?:^|\s)type\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>`]+))/i.exec(attrs);
  if (!match) return true;
  const rawType = (match[1] ?? match[2] ?? match[3] ?? "").trim().toLowerCase();
  const essence = rawType.split(";")[0]?.trim() ?? "";
  return JS_SCRIPT_TYPES.has(essence);
}

function findOpeningTagEnd(html: string, start: number): number {
  let quote: string | null = null;
  for (let i = start; i < html.length; i++) {
    const ch = html[i];
    if (quote) {
      if (ch === quote) quote = null;
    } else if (ch === '"' || ch === "'") {
      quote = ch;
    } else if (ch === ">") {
      return i;
    }
  }
  return -1;
}

function stripDocumentWrappers(chunk: string): string {
  return chunk
    .replace(/<!doctype[^>]*>/gi, "")
    .replace(/<\/?(?:html|head|body)\b[^>]*>/gi, "")
    .replace(/<meta\b[^>]*>/gi, "")
    .replace(/<title\b[^>]*>[\s\S]*?<\/title\s*>/gi, "");
}

/**
 * Splits a partial or complete HTML string into safe `<style>` blocks, static body markup,
 * and deferred executable `<script>` bodies. Complete non-JS `<script>` data blocks
 * (such as `type="application/json"`) stay intact in `bodyHtml`; any trailing unclosed
 * `<script` or `<style` tag is trimmed so half-generated code never renders as text.
 */
export function extractStreamingHtmlParts(rawHtml: string): StreamingHtmlParts {
  const styles: string[] = [];
  const scripts: string[] = [];
  let hasOpenScript = false;

  const out: string[] = [];
  const tagRe = /<(script|style)(?=[\s/>]|$)/gi;
  let cursor = 0;

  while (cursor < rawHtml.length) {
    tagRe.lastIndex = cursor;
    const openMatch = tagRe.exec(rawHtml);
    if (!openMatch) {
      out.push(stripDocumentWrappers(rawHtml.slice(cursor)));
      break;
    }
    const tagStart = openMatch.index;
    const tagName = openMatch[1].toLowerCase();
    out.push(stripDocumentWrappers(rawHtml.slice(cursor, tagStart)));

    const openEnd = findOpeningTagEnd(rawHtml, tagStart + openMatch[0].length);
    if (openEnd < 0) {
      if (tagName === "script") hasOpenScript = true;
      break;
    }

    const closeRe = tagName === "script" ? /<\/script\s*>/gi : /<\/style\s*>/gi;
    closeRe.lastIndex = openEnd + 1;
    const closeMatch = closeRe.exec(rawHtml);
    if (!closeMatch) {
      if (tagName === "script") hasOpenScript = true;
      break;
    }

    const attrs = rawHtml.slice(tagStart + openMatch[0].length, openEnd);
    const body = rawHtml.slice(openEnd + 1, closeMatch.index);
    const closeEnd = closeMatch.index + closeMatch[0].length;

    if (tagName === "style") {
      styles.push(body);
    } else if (isExecutableScriptAttrs(attrs)) {
      const trimmed = body.trim();
      if (trimmed) scripts.push(trimmed);
    } else {
      out.push(rawHtml.slice(tagStart, closeEnd));
    }

    cursor = closeEnd;
  }

  return { styles, bodyHtml: out.join(""), scripts, hasOpenScript };
}

function nodeKey(node: Node): string | null {
  if (node.nodeType !== 1) return null;
  const el = node as Element;
  return el.getAttribute("id") || el.getAttribute("data-key") || null;
}

function sameNodeKind(a: Node, b: Node): boolean {
  if (a.nodeType !== b.nodeType) return false;
  if (a.nodeType === 1) {
    const ea = a as Element;
    const eb = b as Element;
    return ea.tagName === eb.tagName && ea.namespaceURI === eb.namespaceURI;
  }
  return true;
}

function syncAttributes(fromEl: Element, toEl: Element): void {
  const fromAttrs = fromEl.attributes;
  for (let i = fromAttrs.length - 1; i >= 0; i--) {
    const name = fromAttrs[i].name;
    if (!toEl.hasAttribute(name)) {
      fromEl.removeAttribute(name);
    }
  }
  const toAttrs = toEl.attributes;
  for (let i = 0; i < toAttrs.length; i++) {
    const { name, value } = toAttrs[i];
    if (fromEl.getAttribute(name) !== value) {
      fromEl.setAttribute(name, value);
    }
  }
}

function isFocusedFormControl(el: Element): boolean {
  const active = el.ownerDocument?.activeElement;
  if (!active) return false;
  if (active === el) return true;
  return el.tagName === "OPTION" && el.closest("select") === active;
}

function syncFormControlState(fromEl: Element, toEl: Element): void {
  const isFocused = isFocusedFormControl(fromEl);
  if (fromEl.tagName === "INPUT" && toEl.tagName === "INPUT") {
    const a = fromEl as HTMLInputElement;
    const b = toEl as HTMLInputElement;
    if (!isFocused) {
      if (a.type !== "file" && a.value !== b.value) a.value = b.value;
      if (a.checked !== b.checked) a.checked = b.checked;
    }
  } else if (fromEl.tagName === "TEXTAREA" && toEl.tagName === "TEXTAREA") {
    const a = fromEl as HTMLTextAreaElement;
    const b = toEl as HTMLTextAreaElement;
    if (!isFocused && a.value !== b.value) a.value = b.value;
  } else if (fromEl.tagName === "OPTION" && toEl.tagName === "OPTION") {
    const a = fromEl as HTMLOptionElement;
    const b = toEl as HTMLOptionElement;
    if (!isFocused && a.selected !== b.selected) a.selected = b.selected;
  }
}

/**
 * Minimal in-place DOM diff (`morphdom`-compatible) that mutates `fromNode` to match `toNode`
 * while preserving element identity, active focus, scroll offsets, and user-typed input state.
 */
export function morphNode(fromNode: Node, toNode: Node): Node {
  if (fromNode === toNode) return fromNode;

  if (!sameNodeKind(fromNode, toNode)) {
    const clone = toNode.cloneNode(true);
    fromNode.parentNode?.replaceChild(clone, fromNode);
    return clone;
  }

  if (fromNode.nodeType === 3 || fromNode.nodeType === 8) {
    if (fromNode.nodeValue !== toNode.nodeValue) {
      fromNode.nodeValue = toNode.nodeValue;
    }
    return fromNode;
  }

  if (fromNode.nodeType === 1) {
    const fromEl = fromNode as Element;
    const toEl = toNode as Element;
    syncAttributes(fromEl, toEl);
    syncFormControlState(fromEl, toEl);
    if (!(fromEl.tagName === "TEXTAREA" && isFocusedFormControl(fromEl))) {
      morphChildren(fromEl, toEl);
    }
  }
  return fromNode;
}

/** Morphs the child list of `fromParent` to match `toParent` with keyed reuse. */
export function morphChildren(fromParent: Element, toParent: Element): void {
  const toChildren = Array.from(toParent.childNodes);
  const targetKeys = new Set<string>();
  for (const child of toChildren) {
    const k = nodeKey(child);
    if (k) targetKeys.add(k);
  }

  const keyed = new Map<string, Element>();
  for (let i = 0; i < fromParent.childNodes.length; i++) {
    const child = fromParent.childNodes[i];
    const k = nodeKey(child);
    if (k && child.nodeType === 1 && targetKeys.has(k) && !keyed.has(k)) {
      keyed.set(k, child as Element);
    }
  }

  let curFrom = fromParent.firstChild;

  for (let i = 0; i < toChildren.length; i++) {
    const target = toChildren[i];
    const k = nodeKey(target);

    if (k && keyed.has(k)) {
      const matched = keyed.get(k)!;
      keyed.delete(k);
      if (matched !== curFrom) {
        fromParent.insertBefore(matched, curFrom);
      } else {
        curFrom = curFrom.nextSibling;
      }
      morphNode(matched, target);
      continue;
    }

    if (!curFrom) {
      fromParent.appendChild(target.cloneNode(true));
      continue;
    }

    // Preserve keyed nodes still needed later in the target list by inserting before them.
    const curKey = nodeKey(curFrom);
    if (curKey && keyed.get(curKey) === curFrom) {
      fromParent.insertBefore(target.cloneNode(true), curFrom);
      continue;
    }

    const next = curFrom.nextSibling;
    if (!curKey && !k && sameNodeKind(curFrom, target)) {
      morphNode(curFrom, target);
    } else {
      fromParent.replaceChild(target.cloneNode(true), curFrom);
    }
    curFrom = next;
  }

  // Remove any leftover trailing nodes from `curFrom` onward.
  while (curFrom) {
    const next = curFrom.nextSibling;
    fromParent.removeChild(curFrom);
    curFrom = next;
  }
}

export interface ThrottledMorpherOptions {
  /** Target container element whose children are morphed incrementally. */
  targetRoot: Element;
  /** Optional `<style>` element updated incrementally with extracted styles. */
  styleElement?: HTMLStyleElement | null;
  /** Throttle interval clamped to 50–100 ms (RFC 5.2). Default: 75 ms. */
  intervalMs?: number;
  /** Invoked once on `commit()` with the deferred `<script>` bodies (never called mid-stream). */
  onCommitScripts?: (scripts: readonly string[]) => void;
  /** Optional callback after each applied DOM morph pass (useful for height reporting / telemetry). */
  onApplied?: (stats: { morphCount: number; styleCount: number; deferredScripts: number }) => void;
}

export interface ThrottledHtmlMorpher {
  /** Queue a new cumulative partial HTML snapshot; coalesced on the 50–100 ms throttle window. */
  push(partialHtml: string): void;
  /** Flush any pending DOM diff immediately and release deferred `<script>` blocks for hydration. */
  commit(finalHtml?: string): readonly string[];
  /** Cancel pending timers and discard queued diffs. */
  dispose(): void;
  /** Current applied morph count (telemetry / tests). */
  readonly appliedCount: number;
  /** Effective clamped throttle window in milliseconds (50..100). */
  readonly intervalMs: number;
}

/**
 * Creates a 50–100 ms throttled streaming HTML `morphdom` controller.
 * Ensures `<style>` and static DOM nodes diff smoothly while `<script>` execution is strictly
 * deferred until `commit()` is called upon stream close.
 */
export function createThrottledHtmlMorpher(opts: ThrottledMorpherOptions): ThrottledHtmlMorpher {
  const rawInterval = typeof opts.intervalMs === "number" && Number.isFinite(opts.intervalMs) ? opts.intervalMs : MORPH_DEFAULT_MS;
  const intervalMs = Math.min(MORPH_MAX_MS, Math.max(MORPH_MIN_MS, Math.round(rawInterval)));
  let latestHtml: string | null = null;
  let lastAppliedAt = 0;
  let timer: ReturnType<typeof setTimeout> | null = null;
  let disposed = false;
  let committed = false;
  let appliedCount = 0;
  let lastScripts: string[] = [];

  const applyNow = (rawHtml: string) => {
    if (disposed) return;
    const parts = extractStreamingHtmlParts(rawHtml);
    lastScripts = parts.scripts;
    if (opts.styleElement) {
      const nextCss = parts.styles.join("\n");
      if (opts.styleElement.textContent !== nextCss) {
        opts.styleElement.textContent = nextCss;
      }
    }
    const doc = opts.targetRoot.ownerDocument;
    if (doc) {
      const template = doc.createElement("template");
      template.innerHTML = parts.bodyHtml;
      const wrapper = doc.createElement("div");
      wrapper.appendChild(template.content);
      morphChildren(opts.targetRoot, wrapper);
    }
    appliedCount += 1;
    lastAppliedAt = Date.now();
    opts.onApplied?.({
      morphCount: appliedCount,
      styleCount: parts.styles.length,
      deferredScripts: parts.scripts.length,
    });
  };

  const flushScheduled = () => {
    timer = null;
    if (disposed || latestHtml === null) return;
    const html = latestHtml;
    latestHtml = null;
    applyNow(html);
  };

  return {
    get appliedCount() {
      return appliedCount;
    },
    get intervalMs() {
      return intervalMs;
    },
    push(partialHtml: string) {
      if (disposed || committed) return;
      latestHtml = partialHtml;
      const elapsed = Date.now() - lastAppliedAt;
      if (lastAppliedAt === 0 || elapsed >= intervalMs) {
        if (timer !== null) {
          clearTimeout(timer);
          timer = null;
        }
        flushScheduled();
      } else if (timer === null) {
        timer = setTimeout(flushScheduled, Math.max(1, intervalMs - elapsed));
      }
    },
    commit(finalHtml?: string) {
      if (disposed || committed) return [];
      if (timer !== null) {
        clearTimeout(timer);
        timer = null;
      }
      if (typeof finalHtml === "string") {
        latestHtml = null;
        applyNow(finalHtml);
      } else if (latestHtml !== null) {
        const html = latestHtml;
        latestHtml = null;
        applyNow(html);
      }
      committed = true;
      const scripts = [...lastScripts];
      if (scripts.length > 0) {
        opts.onCommitScripts?.(scripts);
      }
      return scripts;
    },
    dispose() {
      disposed = true;
      latestHtml = null;
      if (timer !== null) {
        clearTimeout(timer);
        timer = null;
      }
    },
  };
}
