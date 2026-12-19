// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../i18n";
import { createMermaidScheduler, mermaidProblem, type MermaidRenderPriority } from "./mermaid";
import type { MermaidFrameRender, MermaidFrameWindow } from "./mermaid-frame";
import { readMermaidSvg, writeMermaidSvg } from "./mermaid-cache";

vi.mock("./mermaid-cache", () => ({
  readMermaidSvg: vi.fn(async () => undefined),
  writeMermaidSvg: vi.fn(async () => {}),
}));

const svgFor = (code: string) => `<svg id="result"><title>${code}</title></svg>`;
const draw: MermaidFrameRender = async (_id, code) => svgFor(code);

function renderFrames(...renderers: MermaidFrameRender[]): HTMLIFrameElement[] {
  const frames: HTMLIFrameElement[] = [];
  const append = document.body.append.bind(document.body);
  vi.spyOn(document.body, "append").mockImplementation((...nodes) => {
    for (const node of nodes) {
      append(node);
      if (!(node instanceof HTMLIFrameElement)) continue;
      const render = renderers[frames.length];
      frames.push(node);
      if (!render) continue;
      (node.contentWindow as MermaidFrameWindow).personaMermaidRender = render;
      vi.spyOn(node.contentDocument!.head, "append").mockImplementation((script) => {
        if (typeof script !== "string") script.dispatchEvent(new Event("load"));
      });
    }
  });
  return frames;
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.mocked(readMermaidSvg).mockReset().mockResolvedValue(undefined);
  vi.mocked(writeMermaidSvg).mockClear();
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  document.querySelectorAll("iframe").forEach((frame) => frame.remove());
});

describe("Mermaid scheduler", () => {
  it("runs one diagram at a time and promotes visible work over older queued work", async () => {
    const called: string[] = [];
    let finish!: () => void;
    const wait = new Promise<void>((resolve) => { finish = resolve; });
    renderFrames(async (_id, code) => {
      called.push(code);
      if (code === "running") await wait;
      return svgFor(code);
    });
    const scheduler = createMermaidScheduler();
    const running = scheduler.renderMermaid("running", false);
    await vi.advanceTimersByTimeAsync(0);

    const offscreen: MermaidRenderPriority = { current: "offscreen" };
    const elsewhere = scheduler.renderMermaid("offscreen", false, undefined, offscreen);
    const nearby = scheduler.renderMermaid("nearby", false, undefined, { current: "near" });
    const visible = scheduler.renderMermaid("visible", false, undefined, { current: "visible" });
    await vi.advanceTimersByTimeAsync(0);
    expect(called).toEqual(["running"]);

    finish();
    await Promise.all([running, visible, nearby]);
    expect(called).toEqual(["running", "visible", "nearby"]);
    offscreen.current = "visible";
    scheduler.notifyMermaidPriorityChanged();
    await elsewhere;
    expect(called).toEqual(["running", "visible", "nearby", "offscreen"]);
  });

  it("combines subscriber priority and keeps matching work when another subscriber cancels", async () => {
    const render = vi.fn(draw);
    renderFrames(render);
    const scheduler = createMermaidScheduler();
    const controller = new AbortController();
    const offscreen = scheduler.renderMermaid("shared", false, controller.signal, { current: "offscreen" });
    const canceled = expect(offscreen).rejects.toMatchObject({ name: "AbortError" });
    const remaining = scheduler.renderMermaid("shared", false);
    controller.abort();
    await canceled;
    expect(await remaining).toEqual(svgFor("shared"));
    expect(render).toHaveBeenCalledOnce();
  });

  it("wakes an idle queue when a visible subscriber joins an offscreen job", async () => {
    const render = vi.fn(draw);
    renderFrames(render);
    const scheduler = createMermaidScheduler();
    const offscreen = scheduler.renderMermaid("shared", false, undefined, { current: "offscreen" });
    await vi.advanceTimersByTimeAsync(0);
    expect(readMermaidSvg).toHaveBeenCalledExactlyOnceWith("shared", false);
    expect(render).not.toHaveBeenCalled();

    const visible = scheduler.renderMermaid("shared", false, undefined, { current: "visible" });
    await vi.advanceTimersByTimeAsync(0);
    expect(render).toHaveBeenCalledOnce();
    await expect(Promise.all([visible, offscreen])).resolves.toEqual([svgFor("shared"), svgFor("shared")]);
  });

  it("releases the queue at the deadline, removes the old document and ignores a late SVG", async () => {
    let finish!: (svg: string) => void;
    let renderSignal!: AbortSignal;
    const frames = renderFrames(
      async (id, _code, _dark, signal) => {
        renderSignal = signal;
        const scratch = frames[0].contentDocument!.createElement("div");
        scratch.id = `d${id}`;
        frames[0].contentDocument!.body.append(scratch);
        return new Promise<string>((resolve) => { finish = resolve; });
      },
      draw,
    );
    const scheduler = createMermaidScheduler({ timeoutMs: 50 });
    const timedOut = scheduler.renderMermaid("stalled", false).catch(mermaidProblem);
    await vi.advanceTimersByTimeAsync(0);
    const queued = scheduler.renderMermaid("next", false);
    expect(frames[0].contentDocument?.querySelector("[id^=dpersona-mermaid-]")).not.toBeNull();

    await vi.advanceTimersByTimeAsync(50);
    expect(await timedOut).toMatchObject({ summary: t("lib-mermaid.render_timed_out"), retryable: true });
    expect(await queued).toBe(svgFor("next"));
    expect(renderSignal.aborted).toBe(true);
    expect(frames[0].isConnected).toBe(false);
    expect(frames[1].isConnected).toBe(true);

    finish(svgFor("late"));
    expect(scheduler.cachedMermaid("stalled", false)).toBeUndefined();
    expect(await scheduler.renderMermaid("stalled", false)).toBe(svgFor("stalled"));
    expect(vi.mocked(writeMermaidSvg).mock.calls.map(([, , svg]) => svg)).not.toContain(svgFor("late"));
  });

  it("resets a frame whose Mermaid import is stalled", async () => {
    const frames = renderFrames(() => new Promise(() => {}), draw);
    const scheduler = createMermaidScheduler({ timeoutMs: 50 });
    const first = scheduler.renderMermaid("stalled frame", false).catch(mermaidProblem);
    await vi.advanceTimersByTimeAsync(50);
    expect(await first).toMatchObject({ summary: t("lib-mermaid.render_timed_out"), retryable: true });
    expect(frames[0].isConnected).toBe(false);
    expect(await scheduler.renderMermaid("stalled frame", false)).toBe(svgFor("stalled frame"));
  });

  it("starts a fresh document after a module import rejects, including a module syntax error", async () => {
    const frames = renderFrames(async () => { throw new SyntaxError("module failed to load"); }, draw);
    const scheduler = createMermaidScheduler();
    const failed = await scheduler.renderMermaid("retry", true).catch(mermaidProblem);
    expect(failed).toMatchObject({ summary: t("lib-mermaid.render_failed"), retryable: true });
    expect(await scheduler.renderMermaid("retry", true)).toBe(svgFor("retry"));
    expect(frames).toHaveLength(2);
    expect(frames[0].isConnected).toBe(false);
  });

  it("returns persistent hits without waiting for a stalled render and fills the memory cache", async () => {
    const never = new Promise<string>(() => {});
    const render = vi.fn(() => never);
    renderFrames(render);
    const scheduler = createMermaidScheduler({ timeoutMs: 50 });
    const active = scheduler.renderMermaid("stalled", false).catch(mermaidProblem);
    await vi.advanceTimersByTimeAsync(0);
    vi.mocked(readMermaidSvg).mockResolvedValueOnce(svgFor("persisted"));

    expect(await scheduler.renderMermaid("cached", true)).toBe(svgFor("persisted"));
    expect(scheduler.cachedMermaid("cached", true)).toBe(svgFor("persisted"));
    expect(render).toHaveBeenCalledOnce();
    await vi.advanceTimersByTimeAsync(50);
    await active;
  });

  it("falls back to drawing and memory caching when disk access stalls", async () => {
    vi.mocked(readMermaidSvg).mockReturnValueOnce(new Promise(() => {}));
    const render = vi.fn(draw);
    renderFrames(render);
    const scheduler = createMermaidScheduler();
    const result = scheduler.renderMermaid("blocked", false);
    await vi.advanceTimersByTimeAsync(250);
    expect(await result).toBe(svgFor("blocked"));
    expect(await scheduler.renderMermaid("blocked", false)).toBe(svgFor("blocked"));
    expect(render).toHaveBeenCalledOnce();
  });
});
