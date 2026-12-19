// Queue Mermaid work at the browser boundary. Each result is shared by source and theme.
import { t } from "../i18n";
import { readMermaidSvg, writeMermaidSvg } from "./mermaid-cache";
import { openMermaidFrame } from "./mermaid-frame";

export type MermaidRenderPriority = { current: "visible" | "near" | "offscreen" };

type Subscriber = {
  priority?: MermaidRenderPriority;
  resolve: (svg: string) => void;
  reject: (error: unknown) => void;
  unsubscribe: () => void;
};

type Job = {
  code: string;
  dark: boolean;
  key: string;
  subscribers: Set<Subscriber>;
  state: "checking" | "queued" | "running";
};

const CACHE_MAX = 60;
const DISK_LOOKUP_MS = 250;
const RENDER_TIMEOUT_MS = 15_000;
const ranks = { visible: 2, near: 1, offscreen: 0 };
const diagramKey = (code: string, dark: boolean) => `${dark ? 1 : 0}\n${code}`;

// Keep Persona's chart colors for pies, legible in both Mermaid themes.
const PIE = {
  pie1: "#1f6feb", pie2: "#ed7d31", pie3: "#2da44e", pie4: "#bf8700", pie5: "#8250df", pie6: "#cf222e", pie7: "#1b7c83", pie8: "#9a6700",
  pieSectionTextColor: "#ffffff", pieStrokeColor: "#ffffff", pieOuterStrokeColor: "transparent", pieStrokeWidth: "1.5px", pieOpacity: "1",
};

class MermaidTimeout extends Error {
  constructor() { super("Mermaid rendering timed out"); }
}

function readDisk(code: string, dark: boolean): Promise<string | undefined> {
  return new Promise((resolve) => {
    const timer = setTimeout(resolve, DISK_LOOKUP_MS);
    void readMermaidSvg(code, dark).then(
      (svg) => { clearTimeout(timer); resolve(svg); },
      () => { clearTimeout(timer); resolve(undefined); },
    );
  });
}

export function createMermaidScheduler({ timeoutMs = RENDER_TIMEOUT_MS } = {}) {
  const jobs = new Map<string, Job>();
  const cache = new Map<string, string>();
  // Cached SVGs survive navigation and can sit alongside fresh SVGs. Their CSS and marker IDs must stay distinct.
  const namespace = crypto.randomUUID?.() ?? [...crypto.getRandomValues(new Uint32Array(3))].join("-");
  let sequence = 0;
  let frame: ReturnType<typeof openMermaidFrame> | undefined;
  let running = false;
  let wakePending = false;

  function cachedMermaid(code: string, dark: boolean): string | undefined {
    const key = diagramKey(code, dark);
    const svg = cache.get(key);
    if (svg) {
      cache.delete(key);
      cache.set(key, svg);
    }
    return svg;
  }

  function remember(key: string, svg: string) {
    if (cache.size >= CACHE_MAX) {
      const oldest = cache.keys().next();
      if (!oldest.done) cache.delete(oldest.value);
    }
    cache.set(key, svg);
  }

  function settle(job: Job, complete: (subscriber: Subscriber) => void) {
    jobs.delete(job.key);
    for (const subscriber of job.subscribers) {
      subscriber.unsubscribe();
      complete(subscriber);
    }
    job.subscribers.clear();
  }

  async function draw(job: Job): Promise<string> {
    const controller = new AbortController();
    const deadline = performance.now() + timeoutMs;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const timeout = new Promise<never>((_resolve, reject) => {
      timer = setTimeout(() => reject(new MermaidTimeout()), timeoutMs);
    });
    const attempt = async () => {
      frame ??= openMermaidFrame();
      const render = await frame.ready;
      controller.signal.throwIfAborted();
      return render(`persona-mermaid-${namespace}-${++sequence}`, job.code, job.dark, controller.signal, PIE);
    };
    try {
      const svg = await Promise.race([timeout, attempt()]);
      if (performance.now() >= deadline) throw new MermaidTimeout();
      return svg;
    } catch (error) {
      const problem = performance.now() >= deadline ? new MermaidTimeout() : error;
      if (!isSyntaxError(problem)) {
        controller.abort(problem);
        frame?.dispose();
        frame = undefined;
      }
      throw problem;
    } finally {
      clearTimeout(timer);
    }
  }

  async function run(job: Job) {
    running = true;
    job.state = "running";
    try {
      const svg = await draw(job);
      remember(job.key, svg);
      settle(job, (subscriber) => subscriber.resolve(svg));
      void writeMermaidSvg(job.code, job.dark, svg);
    } catch (error) {
      settle(job, (subscriber) => subscriber.reject(error));
    } finally {
      running = false;
      notifyMermaidPriorityChanged();
    }
  }

  function notifyMermaidPriorityChanged() {
    if (running || wakePending) return;
    wakePending = true;
    queueMicrotask(() => {
      wakePending = false;
      let next: Job | undefined;
      let rank = 0;
      for (const job of jobs.values()) {
        if (job.state !== "queued") continue;
        for (const { priority } of job.subscribers) {
          const candidate = ranks[priority?.current ?? "visible"];
          if (candidate <= rank) continue;
          next = job;
          rank = candidate;
        }
        if (rank === ranks.visible) break;
      }
      if (next) void run(next);
    });
  }

  function renderMermaid(code: string, dark: boolean, signal?: AbortSignal, priority?: MermaidRenderPriority): Promise<string> {
    if (signal?.aborted) return Promise.reject(signal.reason);
    const hit = cachedMermaid(code, dark);
    if (hit) return Promise.resolve(hit);
    const key = diagramKey(code, dark);
    let job = jobs.get(key);
    if (!job) {
      const created: Job = { code, dark, key, subscribers: new Set(), state: "checking" };
      jobs.set(key, created);
      job = created;
      // Look for persisted results outside the serial lane so a cache hit can return during another diagram's render.
      void readDisk(code, dark).then((svg) => {
        if (jobs.get(key) !== created) return;
        if (svg) {
          remember(key, svg);
          settle(created, (subscriber) => subscriber.resolve(svg));
        } else {
          created.state = "queued";
          notifyMermaidPriorityChanged();
        }
      });
    }
    const pending = job;
    return new Promise((resolve, reject) => {
      const abort = () => {
        subscriber.unsubscribe();
        pending.subscribers.delete(subscriber);
        if (pending.state !== "running" && !pending.subscribers.size) jobs.delete(key);
        reject(signal?.reason);
      };
      const subscriber: Subscriber = { priority, resolve, reject, unsubscribe: () => signal?.removeEventListener("abort", abort) };
      pending.subscribers.add(subscriber);
      signal?.addEventListener("abort", abort, { once: true });
      if (pending.state === "queued") notifyMermaidPriorityChanged();
    });
  }

  return { cachedMermaid, renderMermaid, notifyMermaidPriorityChanged };
}

export const { cachedMermaid, renderMermaid, notifyMermaidPriorityChanged } = createMermaidScheduler();

function errorMessage(error: unknown): string {
  // Errors thrown by Mermaid can come from the iframe's Error prototype.
  if (error && typeof error === "object" && "message" in error && typeof error.message === "string") {
    return error.message.trim();
  }
  return String(error).trim();
}

function isSyntaxError(error: unknown): boolean {
  return !!error && typeof error === "object" && "name" in error && error.name === "MermaidSyntaxError";
}

/** A plain-language summary, with Mermaid's original message available under disclosure. */
export function mermaidProblem(error: unknown): { summary: string; detail: string; retryable: boolean } {
  const raw = errorMessage(error);
  if (error instanceof MermaidTimeout) {
    const summary = t("lib-mermaid.render_timed_out");
    return { summary, detail: summary, retryable: true };
  }
  const line = /\bline (\d+)/i.exec(raw)?.[1];
  const syntax = isSyntaxError(error);
  const summary = syntax ? (line ? t("lib-mermaid.syntax_error_line", { line }) : t("lib-mermaid.syntax_error")) : t("lib-mermaid.render_failed");
  return { summary, detail: raw || summary, retryable: !syntax };
}
