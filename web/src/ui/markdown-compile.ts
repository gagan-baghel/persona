// Markdown compilation off the main thread (ui/markdown.worker.ts) and its synchronous fallback (tests, SSR, a
// browser without Worker): micromark/remark (GFM, CJK-friendly emphasis, math, optional reply breaks), rehype (KaTeX,
// reply images, path links, table breaks, linked code, optional rehype-highlight) and bare-link/path detection. The
// worker returns the compact render IR (ui/markdown-ir.ts); compiling only touches the tree, never the DOM or React.
import { unified, type Pluggable, type PluggableList } from "unified";
import remarkParse from "remark-parse";
import remarkRehype from "remark-rehype";
import remarkMath from "remark-math";
import remarkGfm from "./remark-gfm-parse";
import remarkCjkFriendly from "remark-cjk-friendly/parseOnly";
import { replyBreaks, remarkSoftBreaks } from "./reply-breaks";
import { compactHast, type RenderRoot } from "./markdown-ir";
import { hasMath, linkify, normalizeMath, textPaths } from "./markdown-syntax";
import { rehypeAgentEmbeds, rehypeLinkedCode, rehypePathLinks, rehypeTableBreaks } from "./markdown-rehype";

export type MarkdownCompileRequest = {
  /** The message's Markdown text as written (before math/link normalization). */
  source: string;
  /** A reply read line by line (`lineBreaks`): single breaks are breaks and numbered steps continue a list. */
  lineBreaks: boolean;
  /** Safe read-only preview (`sharePreview`): links stay http/https, no math rewriting or path links. */
  sharePreview: boolean;
  /** Run rehype-katex when the text has math (the worker loads it on demand). */
  katex: boolean;
  /** Run rehype-highlight over the whole tree (`codeHighlight.inBlock = false` rollback switch). */
  highlight: boolean;
  /** Lift pictures into runs: "web" for absolute web pictures, "local" with a machine context, "" for none. */
  images: "" | "web" | "local";
  /** Convert standalone `<agent-embed src="file:///…html">` tags into elements. */
  agentEmbeds: boolean;
  /** Paths the machine reports present: they become links (rehypePathLinks). */
  linkable: string[];
  /** Paths whose labels shorten to a unique suffix when linked (an authored machine file link). */
  shorten: string[];
};

export type MarkdownCompileResult = {
  /** The compact, serializable tree after the rehype plugins (override plugins run later on the main thread). */
  tree: RenderRoot;
  /** Paths the text names, for the machine presence lookup (ui/PathLinks.tsx). */
  paths: string[];
  /** Whether the preprocessed text has a formula (KaTeX pending/loading). */
  hasMath: boolean;
};

export type PreparedMarkdown = { md: string; paths: string[]; hasMath: boolean };

/** The cache key of the preprocessing step: the text and the two flags that change what it writes. */
export function markdownPrepKey(source: string, lineBreaks: boolean, sharePreview: boolean): string {
  return `${sharePreview ? "S" : ""}${lineBreaks ? "L" : ""}\0${source}`;
}

/** Bare-link/path/math preprocessing: the single source both the worker and the synchronous fallback use. */
export function prepareMarkdown(source: string, opts: { lineBreaks: boolean; sharePreview: boolean }): PreparedMarkdown {
  if (opts.sharePreview) return { md: linkify(source, { math: false }), paths: [], hasMath: false };
  const lines = opts.lineBreaks ? replyBreaks(source) : source;
  const md = linkify(normalizeMath(lines), { math: true });
  return { md, paths: textPaths(source), hasMath: hasMath(md) };
}

/** The remark plugin list of a compile request. */
function remarkPluginsFor(request: Pick<MarkdownCompileRequest, "lineBreaks" | "sharePreview">): PluggableList {
  if (request.sharePreview) return [remarkGfm, remarkCjkFriendly];
  return request.lineBreaks ? [remarkGfm, remarkMath, remarkCjkFriendly, remarkSoftBreaks] : [remarkGfm, remarkMath, remarkCjkFriendly];
}

type SyncPlugins = {
  katex?: Pluggable | null;
  highlight?: Pluggable | null;
  images?: Pluggable | null;
};

function rehypePluginsFor(request: MarkdownCompileRequest, plugins: SyncPlugins): PluggableList {
  const list: PluggableList = [];
  // Share previews run only the optional rehype-highlight rollback, as before (#2465).
  if (request.sharePreview) {
    if (plugins.highlight) list.push(plugins.highlight);
    return list;
  }
  if (request.agentEmbeds) list.push(rehypeAgentEmbeds);
  if (plugins.images) list.push([plugins.images, { local: request.images === "local" }] as unknown as PluggableList[number]);
  if (plugins.katex) list.push(plugins.katex);
  if (plugins.highlight) list.push(plugins.highlight);
  if (request.linkable.length > 0) {
    const linkable = new Set(request.linkable);
    const shorten = new Set(request.shorten);
    list.push(rehypePathLinks((path) => linkable.has(path), (path) => shorten.has(path)));
  }
  list.push(rehypeTableBreaks, rehypeLinkedCode);
  return list;
}

function runPipeline(md: string, remarkPlugins: PluggableList, rehypePlugins: PluggableList): RenderRoot {
  const processor = unified()
    .use(remarkParse)
    .use(remarkPlugins)
    .use(remarkRehype, { allowDangerousHtml: true })
    .use(rehypePlugins);
  const tree = processor.runSync(processor.parse(md), { value: md });
  return compactHast(tree as unknown as Parameters<typeof compactHast>[0]);
}

/**
 * The synchronous compile path: the browser fallback without Worker, SSR and the tests. `plugins` are the already
 * loaded plugin functions (KaTeX, rehype-highlight, reply images); a plugin that is not loaded yet is left out, as
 * before, and the block recompiles when it arrives. Synchronous on purpose: renderToStaticMarkup cannot await.
 */
export function compileMarkdownSync(request: MarkdownCompileRequest, plugins: SyncPlugins = {}, prepared: PreparedMarkdown = prepareMarkdown(request.source, request)): MarkdownCompileResult {
  const rehype = rehypePluginsFor(request, {
    ...plugins,
    katex: prepared.hasMath ? plugins.katex : null,
  });
  return { tree: runPipeline(prepared.md, remarkPluginsFor(request), rehype), paths: prepared.paths, hasMath: prepared.hasMath };
}

export class MarkdownCompileAborted extends Error {
  constructor() {
    super("Markdown compile aborted");
    this.name = "AbortError";
  }
}

/**
 * The asynchronous compile path: the worker service, and the main-thread fallback when the worker cannot start or
 * fails. Loads only the plugins the request needs (KaTeX and rehype-highlight on demand), then runs the same
 * synchronous pipeline. `cancelled` is checked between awaits and before the result is returned.
 */
export async function compileMarkdownAsync(request: MarkdownCompileRequest, cancelled: () => boolean = () => false): Promise<MarkdownCompileResult> {
  const prepared = prepareMarkdown(request.source, request);
  const plugins: SyncPlugins = {};
  const loads: Promise<void>[] = [];
  if (request.images) {
    loads.push(import("./reply-images-plugin").then((m) => {
      plugins.images = m.rehypeReplyImages as unknown as Pluggable;
    }));
  }
  if (request.katex && prepared.hasMath) {
    loads.push((async () => {
      // Registers \ce / \pu on the katex instance rehype-katex loads.
      await import("katex/contrib/mhchem");
      const m = await import("rehype-katex");
      plugins.katex = m.default as unknown as Pluggable;
    })());
  }
  if (request.highlight) {
    loads.push(import("rehype-highlight").then((m) => {
      plugins.highlight = m.default as unknown as Pluggable;
    }));
  }
  await Promise.all(loads);
  if (cancelled()) throw new MarkdownCompileAborted();
  const rehype = rehypePluginsFor(request, plugins);
  const tree = runPipeline(prepared.md, remarkPluginsFor(request), rehype);
  if (cancelled()) throw new MarkdownCompileAborted();
  return { tree, paths: prepared.paths, hasMath: prepared.hasMath };
}

/** Runs a block's override rehype plugins (MarkdownOverride: bilingual slots, plan sections) on a compiled tree. These
 *  are live functions of the page's own chunks, so they stay on the main thread; they only transform HAST, no parse. */
export function applyOverrideRehype(tree: RenderRoot, rehype: PluggableList, source: string): RenderRoot {
  if (!rehype.length) return tree;
  const processor = unified().use(rehype);
  const out = processor.runSync(tree as unknown as Parameters<typeof processor.runSync>[0], { value: source });
  return compactHast(out as unknown as Parameters<typeof compactHast>[0]);
}
