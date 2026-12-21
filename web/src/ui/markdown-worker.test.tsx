// @vitest-environment jsdom
// The page side of the lazy Markdown worker: it spawns only when a finished block (or highlight) needs it, compiles
// off the main thread, keeps the compiled tree and preprocessing answer in markdown-cache.ts so a remount draws at
// once, and falls back to the main-thread compiler when the Worker fails. Tests without a worker (the rest of the
// suite) take the synchronous fallback in Markdown.test.ts and markdown-stream.test.tsx.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Markdown } from "./Markdown";
import { forgetMarkdown } from "./markdown-cache";
import { compileMarkdownSync } from "./markdown-compile";
import { markdownWorkerSupported, resetMarkdownWorkerForTests } from "./markdown-worker";
import { forgetShown } from "./stream/wordFade";
import type { MarkdownWorkerReply, MarkdownWorkerRequest } from "./markdown-worker-protocol";

const api = vi.hoisted(() => vi.fn(async (url: string) => {
  const paths = new URL(url, "http://x").searchParams.get("paths") ?? "";
  return { stats: paths.split("\n").filter(Boolean).map((path) => ({ path, kind: "file" as const })) };
}));
vi.mock("../lib/api", async (orig) => ({ ...(await orig<typeof import("../lib/api")>()), api: (url: string) => api(url) }));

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

const compileRequests = (worker: FakeWorker) =>
  worker.posted.filter((message): message is Extract<MarkdownWorkerRequest, { kind: "compile" }> => message.kind === "compile");

const compileInProcess = () => {
  FakeWorker.handler = (worker, message) => {
    if (message.kind !== "compile") return;
    queueMicrotask(() => {
      if (worker.terminated) return;
      worker.reply({ kind: "compile-result", id: message.id, result: compileMarkdownSync(message.request) });
    });
  };
};

function mount() {
  const host = document.createElement("div");
  document.body.append(host);
  const root: Root = createRoot(host);
  return { host, root, unmount: () => { act(() => root.unmount()); host.remove(); } };
}

beforeEach(() => {
  vi.stubGlobal("Worker", FakeWorker);
  FakeWorker.instances = [];
  FakeWorker.handler = null;
  compileInProcess();
  resetMarkdownWorkerForTests();
  forgetMarkdown();
  forgetShown();
});

afterEach(() => {
  resetMarkdownWorkerForTests();
  forgetMarkdown();
  forgetShown();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("the lazy Markdown worker", () => {
  it("is not spawned until a finished block or highlight needs it; streaming stays synchronous", async () => {
    expect(FakeWorker.instances).toHaveLength(0);
    const { host, root, unmount } = mount();
    await act(async () => root.render(<Markdown text="**hi**" streaming />));
    expect(FakeWorker.instances).toHaveLength(0);
    expect(host.querySelector("strong")?.textContent).toBe("hi");
    unmount();
  });

  it("compiles a finished block in the worker, shows readable text meanwhile, then redraws from cache on remount without flicker", async () => {
    FakeWorker.handler = null; // hold the reply until the test releases it
    const { host, root, unmount } = mount();
    await act(async () => root.render(<Markdown text={"## Title\n\n**bold**"} />));
    expect(FakeWorker.instances).toHaveLength(1);
    const worker = FakeWorker.instances[0];
    expect(worker.options).toMatchObject({ type: "module", name: "persona-markdown" });
    const [compile] = compileRequests(worker);
    expect(compile.request).toMatchObject({
      source: "## Title\n\n**bold**",
      lineBreaks: false,
      sharePreview: false,
      katex: true,
      highlight: false,
      images: "",
      agentEmbeds: false,
      linkable: [],
      shorten: [],
    });
    // while the worker compiles, the block shows readable text, not blank
    expect(host.querySelector("h2")).toBeNull();
    expect(host.textContent).toContain("Title");
    await act(async () => {
      worker.reply({ kind: "compile-result", id: compile.id, result: compileMarkdownSync(compile.request) });
    });
    expect(host.querySelector("h2")?.textContent).toBe("Title");
    expect(host.querySelector("strong")?.textContent).toBe("bold");
    expect(host.textContent).not.toContain("## Title");
    unmount();

    // remount: the prepared answer and compiled tree are in markdown-cache.ts, so the first render is already rich
    const again = mount();
    act(() => again.root.render(<Markdown text={"## Title\n\n**bold**"} />));
    expect(again.host.querySelector("h2")?.textContent).toBe("Title");
    expect(again.host.querySelector("strong")?.textContent).toBe("bold");
    expect(again.host.querySelector(".whitespace-pre-wrap")).toBeNull();
    expect(compileRequests(worker)).toHaveLength(1);
    expect(FakeWorker.instances).toHaveLength(1);
    again.unmount();
  });

  it("feeds path presence into the worker compile and recompiles when the path-link set arrives", async () => {
    const { resetPathPresence } = await import("../lib/path-presence");
    resetPathPresence();
    const { host, root, unmount } = mount();
    await act(async () => root.render(<Markdown text={"见 src/a.ts:12 和 **加粗**"} mid="mac" cwd="/repo" />));
    const worker = FakeWorker.instances[0];
    expect(compileRequests(worker)).toHaveLength(1);
    expect(compileRequests(worker)[0].request.linkable).toEqual([]);
    await act(async () => { await Promise.resolve(); });
    expect(host.querySelector("strong")?.textContent).toBe("加粗");
    expect(host.querySelector("a")).toBeNull();
    // the path lookup answers; the next compile carries the linkable path and draws the link
    await vi.waitFor(() => {
      expect(compileRequests(worker).length).toBeGreaterThanOrEqual(2);
    }, { timeout: 2000 });
    const latest = compileRequests(worker).at(-1)!;
    expect(latest.request.linkable).toEqual(["src/a.ts"]);
    expect(latest.request.shorten).toEqual(["src/a.ts"]);
    await act(async () => { await Promise.resolve(); });
    await vi.waitFor(() => {
      expect(host.querySelector("a")?.getAttribute("href")).toContain("path=%2Frepo%2Fsrc%2Fa.ts");
    }, { timeout: 2000 });
    resetPathPresence();
    unmount();
  });

  it("keeps the rendered rich tree while a path-link compile-key change recompiles in the worker", async () => {
    const { resetPathPresence } = await import("../lib/path-presence");
    resetPathPresence();
    FakeWorker.handler = null;
    const text = "见 src/a.ts:12 和 **加粗**";
    const { host, root, unmount } = mount();
    await act(async () => root.render(<Markdown text={text} mid="mac" cwd="/repo" />));
    const worker = FakeWorker.instances[0];
    const first = compileRequests(worker)[0];
    expect(first.request.linkable).toEqual([]);
    await act(async () => {
      worker.reply({ kind: "compile-result", id: first.id, result: compileMarkdownSync(first.request) });
    });
    expect(host.querySelector("strong")?.textContent).toBe("加粗");
    expect(host.querySelector(".whitespace-pre-wrap")).toBeNull();
    // The path lookup answers: the compile key changes and the second worker request goes out, unanswered for now.
    await vi.waitFor(() => {
      expect(compileRequests(worker).length).toBeGreaterThanOrEqual(2);
    }, { timeout: 2000 });
    const second = compileRequests(worker).at(-1)!;
    expect(second.request.linkable).toEqual(["src/a.ts"]);
    expect(host.querySelector("strong")?.textContent).toBe("加粗");
    expect(host.querySelector(".whitespace-pre-wrap")).toBeNull();
    expect(host.textContent).not.toContain("**加粗**");
    await act(async () => {
      worker.reply({ kind: "compile-result", id: second.id, result: compileMarkdownSync(second.request) });
    });
    await vi.waitFor(() => {
      expect(host.querySelector("a")?.getAttribute("href")).toContain("path=%2Frepo%2Fsrc%2Fa.ts");
    }, { timeout: 2000 });
    expect(host.querySelector("strong")?.textContent).toBe("加粗");
    resetPathPresence();
    unmount();
  });

  it("does not flash raw Markdown when a whole-block fade hands off to the compiled block", async () => {
    FakeWorker.handler = null;
    const text = "**整块淡入** 到达";
    const { host, root, unmount } = mount();
    await act(async () => root.render(<Markdown text={text} fade />));
    expect(host.querySelector("strong")?.textContent).toBe("整块淡入");
    await vi.waitFor(() => {
      expect(FakeWorker.instances[0] && compileRequests(FakeWorker.instances[0]).length).toBe(1);
    }, { timeout: 3000 });
    await act(async () => {});
    const worker = FakeWorker.instances[0];
    const compile = compileRequests(worker)[0];
    // The fade has ended and FinishedMarkdown waits for the worker: the rich text stays, with no raw placeholder.
    expect(host.querySelector("strong")?.textContent).toBe("整块淡入");
    expect(host.querySelector(".whitespace-pre-wrap")).toBeNull();
    expect(host.textContent).not.toContain("**整块淡入**");
    await act(async () => {
      worker.reply({ kind: "compile-result", id: compile.id, result: compileMarkdownSync(compile.request) });
    });
    expect(host.querySelector("strong")?.textContent).toBe("整块淡入");
    expect(host.querySelector(".whitespace-pre-wrap")).toBeNull();
    expect(host.textContent).not.toContain("**整块淡入**");
    unmount();
    // The compiled tree is cached: a remount is rich at once without another worker compile.
    const again = mount();
    act(() => again.root.render(<Markdown text={text} fade />));
    expect(again.host.querySelector("strong")?.textContent).toBe("整块淡入");
    expect(again.host.querySelector(".whitespace-pre-wrap")).toBeNull();
    expect(compileRequests(worker)).toHaveLength(1);
    expect(FakeWorker.instances).toHaveLength(1);
    again.unmount();
  });

  it("falls back to the main-thread compiler when the worker errors, without leaving the block plain", async () => {
    FakeWorker.handler = (worker, message) => {
      if (message.kind === "compile") queueMicrotask(() => worker.fail());
    };
    const { host, root, unmount } = mount();
    await act(async () => root.render(<Markdown text={"### Fallback\n\n**works**"} />));
    await act(async () => {
      await vi.waitFor(() => expect(host.querySelector("h3")?.textContent).toBe("Fallback"), { timeout: 2000 });
    });
    expect(host.querySelector("strong")?.textContent).toBe("works");
    expect(markdownWorkerSupported()).toBe(false);
    unmount();
  });
});
