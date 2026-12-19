// @vitest-environment jsdom
// Worker-mode code highlighting: the worker is asked with viewport priority, large blocks are no longer refused,
// chunks apply progressively, scroll-away/unmount abort the request (AbortSignal -> cancel message), remounts reuse the
// cache without flicker, and a failed worker falls back to the main-thread grammars.
import { act, useRef } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { resetMarkdownWorkerForTests } from "../markdown-worker";
import type { MarkdownWorkerReply, MarkdownWorkerRequest } from "../markdown-worker-protocol";
import { forgetHighlightCache, HighlightWanted, useBlockHighlight } from "./highlight";
// load lowlight while collecting so the fallback's dynamic import is already resolved
import "lowlight";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

class FakeWorker {
  static instances: FakeWorker[] = [];
  static handler: ((worker: FakeWorker, message: MarkdownWorkerRequest) => void) | null = null;
  onmessage: ((event: MessageEvent<MarkdownWorkerReply>) => void) | null = null;
  onerror: ((event: ErrorEvent) => void) | null = null;
  onmessageerror: (() => void) | null = null;
  posted: MarkdownWorkerRequest[] = [];
  terminated = false;
  constructor(readonly url: URL, readonly options?: WorkerOptions) {
    FakeWorker.instances.push(this);
  }
  postMessage(message: MarkdownWorkerRequest) {
    this.posted.push(message);
    FakeWorker.handler?.(this, message);
  }
  terminate() {
    this.terminated = true;
  }
  reply(reply: MarkdownWorkerReply) {
    if (!this.terminated) this.onmessage?.({ data: reply } as MessageEvent<MarkdownWorkerReply>);
  }
  fail() {
    this.onerror?.({ preventDefault() {} } as ErrorEvent);
  }
}

type Observer = { cb: IntersectionObserverCallback; root: Element | null; margin?: string; seen: Set<Element>; off: boolean };
let observers: Observer[] = [];
let frames: FrameRequestCallback[] = [];
let tops = new Map<Element, number>();

function flushFrames() {
  const run = frames;
  frames = [];
  act(() => run.forEach((f) => f(0)));
}

function report(kind: "near" | "visible", el: Element, intersecting: boolean) {
  const margin = kind === "near" ? "100% 0px" : "0px";
  const o = observers.find((x) => x.margin === margin && x.seen.has(el));
  if (!o) throw new Error(`no ${kind} observer for element`);
  o.cb([{ target: el, isIntersecting: intersecting } as IntersectionObserverEntry], {} as IntersectionObserver);
}

function Block({ className, text }: { className: string; text: string }) {
  const pre = useRef<HTMLPreElement>(null);
  const lit = useBlockHighlight(pre, className, text);
  return (
    <pre ref={pre}>
      <code className={lit?.className ?? className}>{lit?.children ?? text}</code>
    </pre>
  );
}

function mount() {
  const host = document.createElement("div");
  host.dataset.chatScroll = "";
  document.body.append(host);
  const root: Root = createRoot(host);
  return {
    host,
    root,
    render: (nodes: React.ReactNode) => act(() => root.render(nodes)),
    unmount: () => { act(() => root.unmount()); host.remove(); },
  };
}

const highlights = (worker: FakeWorker) => worker.posted.filter((m): m is Extract<MarkdownWorkerRequest, { kind: "highlight" }> => m.kind === "highlight");
const cancels = (worker: FakeWorker) => worker.posted.filter((m): m is Extract<MarkdownWorkerRequest, { kind: "cancel" }> => m.kind === "cancel");

beforeEach(() => {
  vi.stubGlobal("Worker", FakeWorker);
  FakeWorker.instances = [];
  FakeWorker.handler = null;
  resetMarkdownWorkerForTests();
  forgetHighlightCache();
  observers = [];
  frames = [];
  tops = new Map();
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      o: Observer;
      constructor(cb: IntersectionObserverCallback, opts: IntersectionObserverInit) {
        this.o = { cb, root: (opts.root as Element) ?? null, margin: opts.rootMargin, seen: new Set(), off: false };
        observers.push(this.o);
      }
      observe = (el: Element) => this.o.seen.add(el);
      unobserve = (el: Element) => this.o.seen.delete(el);
      disconnect = () => { this.o.off = true; };
    },
  );
  vi.stubGlobal("requestAnimationFrame", (run: FrameRequestCallback) => frames.push(run));
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (this: Element) {
    const top = tops.get(this);
    if (top !== undefined) return new DOMRect(0, top, 100, 50);
    if (this.hasAttribute("data-chat-scroll")) return new DOMRect(0, 0, 100, 500);
    return new DOMRect();
  });
});

afterEach(() => {
  resetMarkdownWorkerForTests();
  forgetHighlightCache();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("code highlighting in the worker", () => {
  it("asks the worker with viewport priority and updates it when a block becomes visible", () => {
    FakeWorker.handler = () => {};
    const { host, render, unmount } = mount();
    render(
      <HighlightWanted.Provider value={true}>
        <Block className="language-ts" text="const visible = 1" />
        <Block className="language-ts" text="const near = 2" />
        <Block className="language-ts" text="const far = 3" />
      </HighlightWanted.Provider>,
    );
    const pres = [...host.querySelectorAll("pre")];
    tops.set(pres[0], 50); // in view
    tops.set(pres[1], 600); // within one screen below (near, not visible)
    tops.set(pres[2], 3000); // far
    flushFrames();
    const worker = FakeWorker.instances[0];
    const requests = highlights(worker);
    expect(requests.map((r) => [r.text, r.priority])).toEqual([
      ["const visible = 1", "visible"],
      ["const near = 2", "near"],
    ]);
    // the far block waits for the observer: no request yet
    expect(requests.some((r) => r.text === "const far = 3")).toBe(false);
    // the near block scrolls into view: its queued request is promoted
    report("visible", pres[1], true);
    expect(worker.posted.filter((m) => m.kind === "priority")).toEqual([{ kind: "priority", id: requests[1].id, priority: "visible" }]);
    // the far block comes near: it gets a request only now
    report("near", pres[2], true);
    expect(highlights(worker).map((r) => r.text)).toContain("const far = 3");
    unmount();
  });

  it("applies chunks progressively and draws a remount from the highlight cache without a new request", async () => {
    FakeWorker.handler = () => {};
    const first = mount();
    first.render(
      <HighlightWanted.Provider value={true}>
        <Block className="language-ts" text="const cached = 42" />
      </HighlightWanted.Provider>,
    );
    const pre = first.host.querySelector("pre")!;
    tops.set(pre, 50);
    flushFrames();
    const worker = FakeWorker.instances[0];
    const [request] = highlights(worker);
    const code = () => first.host.querySelector("code")!;
    await act(async () => {
      worker.reply({
        kind: "highlight-chunk",
        id: request.id,
        index: 0,
        total: 2,
        className: "hljs language-ts",
        tokens: [{ tag: "span", className: "hljs-keyword", children: ["const"] }, " "],
      });
    });
    expect(code().className).toBe("hljs language-ts");
    expect(code().querySelector(".hljs-keyword")?.textContent).toBe("const");
    expect(code().textContent).toBe("const ");
    await act(async () => {
      worker.reply({ kind: "highlight-chunk", id: request.id, index: 1, total: 2, className: "hljs language-ts", tokens: ["cached = 42"] });
    });
    expect(code().textContent).toBe("const cached = 42");
    await act(async () => { await Promise.resolve(); });
    first.unmount();

    // remount the same block: the cached result draws in the first render, before any observer frame
    const again = mount();
    act(() => again.root.render(
      <HighlightWanted.Provider value={true}>
        <Block className="language-ts" text="const cached = 42" />
      </HighlightWanted.Provider>,
    ));
    expect(again.host.querySelector("code")?.className).toBe("hljs language-ts");
    expect(again.host.querySelector(".hljs-keyword")?.textContent).toBe("const");
    expect(highlights(worker)).toHaveLength(1);
    again.unmount();
  });

  it("aborts the request (AbortSignal) when the block scrolls away or unmounts and ignores a late result", async () => {
    FakeWorker.handler = () => {};
    const first = mount();
    first.render(
      <HighlightWanted.Provider value={true}>
        <Block className="language-ts" text="const scrolled = 1" />
      </HighlightWanted.Provider>,
    );
    const pre = first.host.querySelector("pre")!;
    tops.set(pre, 50);
    flushFrames();
    const worker = FakeWorker.instances[0];
    const [request] = highlights(worker);
    report("near", pre, false);
    expect(cancels(worker).map((m) => m.id)).toEqual([request.id]);
    act(() => worker.reply({ kind: "highlight-result", id: request.id, result: { className: "hljs language-ts", children: ["late"] } }));
    expect(first.host.querySelector("code")?.textContent).toBe("const scrolled = 1");
    expect(first.host.querySelector(".hljs")).toBeNull();
    // coming near again requests afresh (the aborted work did not stick)
    report("near", pre, true);
    expect(highlights(worker)).toHaveLength(2);
    first.unmount();

    // unmounting a pending block aborts it too
    const second = mount();
    second.render(
      <HighlightWanted.Provider value={true}>
        <Block className="language-ts" text="const unmounted = 2" />
      </HighlightWanted.Provider>,
    );
    const pre2 = second.host.querySelector("pre")!;
    tops.set(pre2, 50);
    flushFrames();
    const pending = highlights(worker).at(-1)!;
    second.unmount();
    expect(cancels(worker).at(-1)).toEqual({ kind: "cancel", id: pending.id });
  });

  it("sends a block over the old 60 KB cliff to the worker instead of refusing it", () => {
    FakeWorker.handler = () => {};
    const { host, render, unmount } = mount();
    const big = "const payload = 1;\n".repeat(4000); // ~76 KB
    render(
      <HighlightWanted.Provider value={true}>
        <Block className="language-js" text={big} />
      </HighlightWanted.Provider>,
    );
    tops.set(host.querySelector("pre")!, 50);
    flushFrames();
    const worker = FakeWorker.instances[0];
    expect(highlights(worker)).toHaveLength(1);
    expect(highlights(worker)[0].text).toBe(big);
    expect(cancels(worker)).toEqual([]);
    unmount();
  });

  it("uses the main-thread grammars when the worker fails", async () => {
    FakeWorker.handler = (worker, message) => {
      if (message.kind === "highlight") queueMicrotask(() => worker.fail());
    };
    const { host, render, unmount } = mount();
    render(
      <HighlightWanted.Provider value={true}>
        <Block className="language-ts" text="const fallback = 3" />
      </HighlightWanted.Provider>,
    );
    tops.set(host.querySelector("pre")!, 50);
    flushFrames();
    await vi.waitFor(() => {
      expect(host.querySelector(".hljs-keyword")?.textContent).toBe("const");
    }, { timeout: 10_000 });
    expect(host.querySelector("code")?.textContent).toBe("const fallback = 3");
    unmount();
  }, 20_000);
});
