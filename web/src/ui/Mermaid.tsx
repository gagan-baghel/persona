// A ```mermaid block drawn as its diagram (lib/mermaid.ts), with the source a click away. While a reply is still
// streaming the code changes: it is drawn once it has been still for a moment, with the current source available.
import { useEffect, useRef, useState } from "react";
import { cachedMermaid, mermaidProblem, notifyMermaidPriorityChanged, renderMermaid, type MermaidRenderPriority } from "../lib/mermaid";
import { Button, copyText, cx } from "./atoms";
import { useBlockShare } from "./block-share";
import { Disclosure } from "./Disclosure";
import { t } from "../i18n";
import { Icon } from "./icons";
import { useDark } from "./use-dark";
import { lazyOverlay } from "../views/LazyOverlay";

const SETTLE_MS = 350;

type Observers = Map<Element | null, {
  observer: IntersectionObserver;
  listeners: Map<Element, (intersecting: boolean) => void>;
}>;

const visibleObservers: Observers = new Map();
const nearObservers: Observers = new Map();

function observeBlock(pool: Observers, target: Element, options: { root?: Element | null; rootMargin?: string; scrollMargin?: string }, onIntersect: (intersecting: boolean) => void) {
  const root = options.root ?? null;
  let group = pool.get(root);
  if (!group) {
    const listeners = new Map<Element, (intersecting: boolean) => void>();
    const observer = new IntersectionObserver((entries) => {
      for (const entry of entries) listeners.get(entry.target)?.(entry.isIntersecting);
    }, options);
    pool.set(root, group = { observer, listeners });
  }
  const { observer, listeners } = group;
  listeners.set(target, onIntersect);
  observer.observe(target);
  return () => {
    if (!listeners.delete(target)) return;
    observer.unobserve(target);
    if (listeners.size === 0) {
      observer.disconnect();
      pool.delete(root);
    }
  };
}

function watchPriority(target: Element, update: (priority: MermaidRenderPriority["current"]) => void) {
  if (typeof IntersectionObserver === "undefined") {
    update("visible");
    return () => {};
  }
  let visible = false;
  let near = false;
  const report = () => update(visible ? "visible" : near ? "near" : "offscreen");
  const unwatchVisible = observeBlock(visibleObservers, target, {}, (inside) => { visible = inside; report(); });
  // Scroll margin expands nested scrollports too. Use the same marked roots as code highlighting on older browsers.
  const root = target.closest("[data-chat-scroll],[data-fold-scroll],[data-scroll-box]");
  const margin = "100% 0px";
  const options = "scrollMargin" in IntersectionObserver.prototype ? { scrollMargin: margin } : { root, rootMargin: margin };
  const unwatchNear = observeBlock(nearObservers, target, options, (inside) => { near = inside; report(); });
  return () => { unwatchVisible(); unwatchNear(); };
}

// The zoomed view keeps its pan and pinch code in a separate chunk (LazyOverlay.tsx).
export const MermaidViewer = lazyOverlay(() => import("./MermaidViewer").then((m) => m.MermaidViewer));
// Hovering the diagram or reaching "Enlarge" starts the chunk before activation.
const preloadViewer = () => void MermaidViewer.preload().catch(() => {});

export function MermaidBlock({ code }: { code: string }) {
  const dark = useDark();
  const blockRef = useRef<HTMLDivElement>(null);
  const retryRef = useRef<() => void>(null);
  const zoomRef = useRef<HTMLButtonElement>(null);
  const shareBlock = useBlockShare();
  const [diagram, setDiagram] = useState(() => {
    const svg = typeof document === "undefined" ? undefined : cachedMermaid(code, dark);
    return svg ? { svg, code, dark } : undefined;
  });
  const [failure, setFailure] = useState<{ code: string; dark: boolean; problem: ReturnType<typeof mermaidProblem> }>();
  const [source, setSource] = useState(false);
  const [big, setBig] = useState(false);

  useEffect(() => {
    setFailure(undefined);
    const hit = cachedMermaid(code, dark);
    if (hit) {
      setDiagram((current) => current?.svg === hit && current.code === code && current.dark === dark ? current : { svg: hit, code, dark });
      return;
    }
    const block = blockRef.current;
    if (!block) return;
    const controller = new AbortController();
    const priority: MermaidRenderPriority = { current: "offscreen" };
    const settleBy = performance.now() + SETTLE_MS;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let started = false;
    const start = (immediate = false) => {
      if (started || priority.current === "offscreen") return;
      const delay = settleBy - performance.now();
      if (!immediate && delay > 0) {
        timer ??= setTimeout(() => {
          timer = undefined;
          start(true);
        }, delay);
        return;
      }
      started = true;
      void renderMermaid(code, dark, controller.signal, priority).then(
        (s) => {
          if (controller.signal.aborted) return;
          unwatch();
          retryRef.current = null;
          setDiagram({ svg: s, code, dark });
        },
        (error) => {
          if (controller.signal.aborted) return;
          const problem = mermaidProblem(error);
          if (problem.retryable) retryRef.current = retry;
          else unwatch();
          setFailure({ code, dark, problem });
        },
      );
    };
    const unwatch = watchPriority(block, (next) => {
      if (priority.current === next) return;
      priority.current = next;
      if (!started) start();
      else if (!retryRef.current) notifyMermaidPriorityChanged();
    });
    function retry() {
      retryRef.current = null;
      setFailure(undefined);
      priority.current = "visible";
      started = false;
      start(true);
    }
    return () => {
      retryRef.current = null;
      unwatch();
      controller.abort();
      clearTimeout(timer);
    };
  }, [code, dark]);

  const error = failure?.code === code && failure.dark === dark ? failure.problem : undefined;
  const svg = diagram?.code === code && diagram.dark === dark ? diagram.svg : undefined;
  const pending = !source && !error && !svg;
  const showSource = source || !!error;
  // The source <pre> is the body whenever the diagram is not drawn (the user opened Source, or it is still pending /
  // failed); otherwise the SVG diagram is.
  const sourceView = showSource || !svg;
  const tool = "flex size-6 touch-hit items-center justify-center rounded-[6px] bg-surface text-ink-3 shadow-btn hover:text-ink";
  const stripClass =
    "absolute top-1.5 right-1.5 flex gap-1 opacity-0 transition-opacity duration-150 group-hover/code:opacity-100 focus-within:opacity-100 [@media(hover:none)]:opacity-100";
  const stripButtons = (
    <>
      {svg && (
        <button type="button" aria-label={showSource ? t("ui-mermaid.show_diagram") : t("ui-mermaid.show_source")} title={showSource ? t("ui-mermaid.show_diagram") : t("ui-mermaid.show_source")} onClick={() => setSource(!source)} className={tool}>
          <Icon name={showSource ? "image" : "code"} size={13} />
        </button>
      )}
      {svg && !showSource && (
        <button ref={zoomRef} type="button" aria-label={t("ui-mermaid.zoom")} title={t("ui-mermaid.zoom")} onClick={() => setBig(true)} onPointerEnter={preloadViewer} onFocus={preloadViewer} className={tool}>
          <Icon name="expand" size={13} />
        </button>
      )}
      {shareBlock && (
        <button
          type="button"
          data-mermaid-share=""
          aria-label={t("ui-mermaid.share_image")}
          title={t("ui-mermaid.share_image")}
          onClick={(e) => {
            e.stopPropagation();
            if (blockRef.current) shareBlock(blockRef.current);
          }}
          className={tool}
        >
          <Icon name="share" size={13} />
        </button>
      )}
      <button type="button" aria-label={t("ui-mermaid.copy_code")} title={t("ui-mermaid.copy")} onClick={() => copyText(code)} className={tool}>
        <Icon name="copy" size={13} />
      </button>
    </>
  );
  return (
    <div ref={blockRef} className="group/code relative my-3" data-mermaid="">
      {/* #25169: on the long source view the same chip strip rides a zero-height sticky anchor: the chips stay
          absolutely placed over the pre's top-right at rest, and the anchor pins them to the outer scroller while
          this block is in view. The drawn diagram keeps the plain absolute hover overlay. */}
      {sourceView ? (
        <div className="code-sticky-head h-0" data-mermaid-source-head="">
          <div data-mermaid-actions="" className={stripClass}>{stripButtons}</div>
        </div>
      ) : (
        <div data-mermaid-actions="" className={stripClass}>{stripButtons}</div>
      )}
      {sourceView ? (
        <pre className={cx(pending && "opacity-60")}>
          <code>{code}</code>
        </pre>
      ) : (
        <div
          onPointerEnter={(event) => {
            if (event.pointerType !== "touch") preloadViewer();
          }}
          onClick={(event) => {
            if (event.defaultPrevented || window.getSelection()?.toString()) return;
            if (!(event.target instanceof Element) || event.target.closest('a, button, input, select, textarea, summary, [role="button"], [role="link"]')) return;
            // The viewer restores focus to the native Enlarge button when it closes.
            zoomRef.current?.focus({ preventScroll: true });
            setBig(true);
          }}
          data-mermaid-diagram=""
          // Keep the touch cursor rule: removing it increases the size of the shared Brotli stylesheet.
          className="overflow-x-auto rounded-[10px] border border-line bg-surface p-3 cursor-zoom-in [@media(hover:none)]:cursor-zoom-in [&_svg]:mx-auto [&_svg]:h-auto [&_svg]:max-h-[460px] [&_svg]:max-w-full"
          // Mermaid's strict mode has already sanitized this markup (DOMPurify)
          dangerouslySetInnerHTML={{ __html: svg }}
        />
      )}
      {(pending || error) && (
        <div className="mt-1 text-label">
          <div className="flex flex-wrap items-center gap-2">
            <p className={error ? "text-red" : "text-ink-2"} role="status">{error?.summary ?? t("ui-mermaid.rendering")}</p>
            {error?.retryable && <Button tone="quiet" className="touch-hit" onClick={() => retryRef.current?.()}>{t("ui-mermaid.retry")}</Button>}
          </div>
          {/* The parser's original wording stays under Original (3.10.1). */}
          {error && error.detail !== error.summary && (
            <Disclosure kind="raw">
              <pre className="overflow-x-auto rounded-[6px] bg-inset px-2 py-1.5 font-mono text-submeta whitespace-pre text-ink-2">{error.detail}</pre>
            </Disclosure>
          )}
        </div>
      )}
      {big && diagram && <MermaidViewer svg={diagram.svg} onClose={() => setBig(false)} />}
    </div>
  );
}
