// Lazy syntax highlighter backed by lowlight's common grammars.
// Loaded on demand in a separate chunk only when a page contains a fenced code block with a language.
// Builds DOM spans directly from the HAST tree — never uses innerHTML or inline styles.
import type { ElementContent, Root } from "hast";
import type { createLowlight } from "lowlight";

type Lowlight = ReturnType<typeof createLowlight>;

const MAX_HIGHLIGHT_CHARS = 200_000;

const LANG_ALIASES: Record<string, string> = {
  js: "javascript",
  mjs: "javascript",
  cjs: "javascript",
  jsx: "javascript",
  ts: "typescript",
  mts: "typescript",
  cts: "typescript",
  tsx: "typescript",
  py: "python",
  rb: "ruby",
  rs: "rust",
  sh: "bash",
  shell: "bash",
  zsh: "bash",
  yml: "yaml",
  md: "markdown",
  golang: "go",
  cs: "csharp",
  "c++": "cpp",
  cc: "cpp",
  cxx: "cpp",
  htm: "xml",
  html: "xml",
  svg: "xml",
  dockerfile: "dockerfile",
};

let sharedPromise: Promise<Lowlight> | null = null;
let loadedLowlight: Lowlight | null = null;

export function normalizeLanguage(raw: string | null | undefined): string {
  if (!raw) return "";
  const token = raw.trim().toLowerCase().split(/\s+/)[0] ?? "";
  const clean = token.replace(/^language-|^lang-/, "");
  if (!clean || clean === "plaintext" || clean === "text" || clean === "txt" || clean === "nohighlight" || clean === "no-highlight") {
    return "";
  }
  return LANG_ALIASES[clean] ?? clean;
}

export function loadHighlighter(): Promise<Lowlight> {
  if (loadedLowlight) return Promise.resolve(loadedLowlight);
  // Destructured so Vite/Rolldown keeps only `common` grammars and drops `all`.
  sharedPromise ??= import("lowlight")
    .then(({ createLowlight, common }) => {
      const instance = createLowlight(common);
      loadedLowlight = instance;
      return instance;
    })
    .catch((err: unknown) => {
      sharedPromise = null;
      throw err;
    });
  return sharedPromise;
}

function appendHastNodes(parent: Node, nodes: readonly ElementContent[]): void {
  for (const node of nodes) {
    if (node.type === "text") {
      parent.appendChild(document.createTextNode(node.value));
      continue;
    }
    if (node.type !== "element") continue;
    // lowlight produces only <span> tokens with hljs* classes; guard tag and classes defensively.
    const span = document.createElement("span");
    const rawClass = node.properties?.className;
    const classes = Array.isArray(rawClass)
      ? rawClass.filter((c): c is string => typeof c === "string" && /^hljs(?:-[\w-]+)?$/.test(c))
      : typeof rawClass === "string" && /^hljs(?:-[\w-]+)?$/.test(rawClass)
        ? [rawClass]
        : [];
    if (classes.length) span.className = classes.join(" ");
    appendHastNodes(span, node.children as ElementContent[]);
    parent.appendChild(span);
  }
}

export function applyHighlight(codeEl: HTMLElement, lowlight: Lowlight, lang: string, source: string): boolean {
  const normalized = normalizeLanguage(lang);
  if (!normalized || source.length > MAX_HIGHLIGHT_CHARS || !lowlight.registered(normalized)) {
    return false;
  }
  let tree: Root;
  try {
    tree = lowlight.highlight(normalized, source);
  } catch {
    return false;
  }
  if (!tree.children.length) return false;
  const frag = document.createDocumentFragment();
  appendHastNodes(frag, tree.children as ElementContent[]);
  codeEl.classList.add("hljs");
  codeEl.replaceChildren(frag);
  return true;
}

interface PendingBlock {
  codeEl: HTMLElement;
  lang: string;
  source: string;
}

const pending = new WeakMap<Element, PendingBlock>();
const queuedTargets = new Set<Element>();
let observer: IntersectionObserver | null = null;

function flushQueued(lowlight: Lowlight): void {
  const targets = [...queuedTargets];
  queuedTargets.clear();
  for (const target of targets) {
    observer?.unobserve(target);
    const block = pending.get(target);
    pending.delete(target);
    if (block && block.codeEl.isConnected) {
      applyHighlight(block.codeEl, lowlight, block.lang, block.source);
    }
  }
}

function highlightBlock(block: PendingBlock): void {
  if (!block.codeEl.isConnected && typeof IntersectionObserver !== "undefined") return;
  const run = (lowlight: Lowlight) => {
    applyHighlight(block.codeEl, lowlight, block.lang, block.source);
    if (queuedTargets.size > 0) {
      setTimeout(() => flushQueued(lowlight), 0);
    }
  };
  if (loadedLowlight) {
    run(loadedLowlight);
  } else {
    void loadHighlighter().then(run).catch(() => {});
  }
}

function ensureObserver(): IntersectionObserver | null {
  if (typeof IntersectionObserver === "undefined") return null;
  if (!observer) {
    observer = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) {
          if (!entry.isIntersecting) continue;
          const block = pending.get(entry.target);
          observer?.unobserve(entry.target);
          pending.delete(entry.target);
          queuedTargets.delete(entry.target);
          if (block) highlightBlock(block);
        }
      },
      { rootMargin: "600px 0px" },
    );
  }
  return observer;
}

/** Schedules lazy syntax highlighting for a fenced code element once it nears the viewport. */
export function scheduleHighlight(codeEl: HTMLElement, lang: string | null | undefined, source: string): void {
  const normalized = normalizeLanguage(lang);
  if (!normalized || source.length > MAX_HIGHLIGHT_CHARS) return;
  if (loadedLowlight) {
    applyHighlight(codeEl, loadedLowlight, normalized, source);
    return;
  }
  const io = ensureObserver();
  if (!io) {
    void loadHighlighter()
      .then((lowlight) => applyHighlight(codeEl, lowlight, normalized, source))
      .catch(() => {});
    return;
  }
  const target = codeEl.parentElement ?? codeEl;
  pending.set(target, { codeEl, lang: normalized, source });
  queuedTargets.add(target);
  io.observe(target);
}

export function disconnectHighlighter(): void {
  observer?.disconnect();
  observer = null;
  queuedTargets.clear();
}
