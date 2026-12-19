// The Markdown worker's message handler, kept apart from the worker entry so it can be tested without a Worker:
// compiled Markdown jobs run one at a time off the main thread, and code highlighting runs through a viewport-priority
// queue in budgeted slices, delivering large results in chunks and honoring cancellation between steps.
import { highlightTree, splitHighlightIr, type HighlightIr, type HighlightPriority, type Lowlight } from "../lib/markdown-highlight";
import { compileMarkdownAsync, MarkdownCompileAborted, type MarkdownCompileRequest } from "./markdown-compile";
import type { MarkdownWorkerReply, MarkdownWorkerRequest } from "./markdown-worker-protocol";

export const HIGHLIGHT_SLICE_BUDGET_MS = 8;
export const HIGHLIGHT_CHUNK_CHARS = 12_000;

const RANKS: Record<HighlightPriority, number> = { visible: 2, near: 1, offscreen: 0 };

export interface MarkdownWorkerServiceOptions {
  now?: () => number;
  yieldTask?: () => Promise<void>;
  scheduleTask?: (run: () => void) => unknown;
  loadLowlight?: () => Promise<Lowlight>;
  sliceBudgetMs?: number;
  chunkChars?: number;
}

type CompileJob = { id: number; request: MarkdownCompileRequest };
type HighlightJob = { id: number; order: number; className: string; text: string; priority: HighlightPriority };

const defaultYield = () => new Promise<void>((resolve) => setTimeout(resolve, 0));
const defaultSchedule = (run: () => void) => setTimeout(run, 0);
const defaultLoadLowlight = () => import("../lib/lowlight").then((m) => m.commonLowlight());

export function createMarkdownWorkerService(post: (reply: MarkdownWorkerReply) => void, options: MarkdownWorkerServiceOptions = {}) {
  const now = options.now ?? (() => performance.now());
  const yieldTask = options.yieldTask ?? defaultYield;
  const scheduleTask = options.scheduleTask ?? defaultSchedule;
  const loadLowlight = options.loadLowlight ?? defaultLoadLowlight;
  const sliceBudgetMs = options.sliceBudgetMs ?? HIGHLIGHT_SLICE_BUDGET_MS;
  const chunkChars = options.chunkChars ?? HIGHLIGHT_CHUNK_CHARS;

  const cancelled = new Set<number>();
  const compiles: CompileJob[] = [];
  let compiling = false;
  let runningCompile: CompileJob | null = null;
  let compilesOutstanding = 0;

  const highlights = new Map<number, HighlightJob>();
  let highlightOrder = 0;
  let pumping = false;
  let pumpScheduled = false;
  let running: HighlightJob | null = null;
  let warmups = 0;

  let lowlight: Lowlight | null = null;
  let lowlightPending: Promise<Lowlight> | null = null;
  function ensureLowlight(): Promise<Lowlight> {
    if (lowlight) return Promise.resolve(lowlight);
    lowlightPending ??= loadLowlight().then(
      (instance) => {
        lowlight = instance;
        return instance;
      },
      (error) => {
        lowlightPending = null;
        throw error;
      },
    );
    return lowlightPending;
  }

  function notifyIdle() {
    // whenIdle polls; nothing to wake.
  }

  async function pumpCompiles() {
    if (compiling) return;
    compiling = true;
    try {
      while (compiles.length) {
        const job = compiles.shift()!;
        if (cancelled.delete(job.id)) {
          compilesOutstanding--;
          continue;
        }
        runningCompile = job;
        try {
          const result = await compileMarkdownAsync(job.request, () => cancelled.has(job.id));
          if (!cancelled.delete(job.id)) post({ kind: "compile-result", id: job.id, result });
        } catch (error) {
          const wasCancelled = cancelled.delete(job.id);
          if (!wasCancelled && !(error instanceof MarkdownCompileAborted)) {
            post({ kind: "compile-error", id: job.id, message: error instanceof Error ? error.message : String(error) });
          }
        } finally {
          runningCompile = null;
          compilesOutstanding--;
        }
      }
    } finally {
      compiling = false;
      if (compiles.length) void pumpCompiles();
      notifyIdle();
    }
  }

  function nextHighlight(): HighlightJob | null {
    let best: HighlightJob | null = null;
    for (const job of highlights.values()) {
      if (!best || RANKS[job.priority] > RANKS[best.priority] || (RANKS[job.priority] === RANKS[best.priority] && job.order < best.order)) {
        best = job;
      }
    }
    return best;
  }

  function schedulePump() {
    if (pumping || pumpScheduled || highlights.size === 0) return;
    pumpScheduled = true;
    scheduleTask(() => {
      pumpScheduled = false;
      void pumpHighlights();
    });
  }

  async function pumpHighlights() {
    if (pumping) return;
    pumping = true;
    let sliceStart = now();
    try {
      while (highlights.size) {
        const job = nextHighlight();
        if (!job) break;
        highlights.delete(job.id);
        running = job;
        if (cancelled.delete(job.id)) {
          running = null;
          continue;
        }
        let ir: HighlightIr | null;
        try {
          const instance = await ensureLowlight();
          if (cancelled.delete(job.id)) {
            running = null;
            continue;
          }
          ir = highlightTree(instance, job.className, job.text);
        } catch (error) {
          running = null;
          if (!cancelled.delete(job.id)) {
            post({ kind: "highlight-error", id: job.id, message: error instanceof Error ? error.message : String(error) });
          }
          if (now() - sliceStart >= sliceBudgetMs) {
            await yieldTask();
            sliceStart = now();
          }
          continue;
        }
        if (cancelled.delete(job.id)) {
          running = null;
          continue;
        }
        try {
          if (!ir) {
            post({ kind: "highlight-result", id: job.id, result: null });
          } else {
            const chunks = splitHighlightIr(ir, chunkChars);
            if (chunks.length <= 1) {
              post({ kind: "highlight-result", id: job.id, result: ir });
            } else {
              for (let i = 0; i < chunks.length; i++) {
                if (cancelled.has(job.id)) break;
                const chunk = chunks[i];
                post({ kind: "highlight-chunk", id: job.id, index: i, total: chunks.length, className: chunk.className, tokens: chunk.children ?? [] });
                // Yield between chunks so a cancel (unmount / scroll away) is seen and a huge result never arrives all at once.
                if (i < chunks.length - 1) await yieldTask();
              }
            }
          }
        } finally {
          cancelled.delete(job.id);
          running = null;
        }
        if (highlights.size && now() - sliceStart >= sliceBudgetMs) {
          await yieldTask();
          sliceStart = now();
        }
      }
    } finally {
      pumping = false;
      if (highlights.size) schedulePump();
      notifyIdle();
    }
  }

  function handle(message: MarkdownWorkerRequest): void {
    switch (message.kind) {
      case "compile":
        compilesOutstanding++;
        compiles.push({ id: message.id, request: message.request });
        void pumpCompiles();
        return;
      case "cancel":
        if (highlights.delete(message.id)) return;
        if (running?.id === message.id || runningCompile?.id === message.id || compiles.some((job) => job.id === message.id)) {
          cancelled.add(message.id);
        }
        return;
      case "priority": {
        const job = highlights.get(message.id);
        if (job) job.priority = message.priority;
        return;
      }
      case "highlight": {
        if (cancelled.delete(message.id)) return;
        highlights.set(message.id, {
          id: message.id,
          order: ++highlightOrder,
          className: message.className,
          text: message.text,
          priority: message.priority,
        });
        schedulePump();
        return;
      }
      case "warmup": {
        warmups++;
        void ensureLowlight().then(
          () => post({ kind: "warmup-done", id: message.id }),
          (error) => post({ kind: "warmup-done", id: message.id, error: error instanceof Error ? error.message : String(error) }),
        ).finally(() => {
          warmups--;
          notifyIdle();
        });
        return;
      }
    }
  }

  /** Resolves once every queued compile, highlight and warmup has finished (tests). */
  function whenIdle(): Promise<void> {
    return new Promise((resolve) => {
      const check = () => {
        if (!compiles.length && !compiling && !highlights.size && !pumping && !pumpScheduled && !running && !warmups && !compilesOutstanding) resolve();
        else setTimeout(check, 0);
      };
      check();
    });
  }

  return { handle, whenIdle };
}
