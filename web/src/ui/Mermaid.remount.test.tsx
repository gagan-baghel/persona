// @vitest-environment jsdom
// Mermaid keeps its isolated frame + SVG cache (lib/mermaid-frame.ts, lib/mermaid-cache.ts): a rendered diagram reused
// after the component unmounts and mounts again draws from the cache synchronously, without another render or flicker.
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const engine = vi.hoisted(() => ({ render: vi.fn(async (_id: string, code: string) => `<svg id="drawn"><title>${code}</title></svg>`) }));
vi.mock("../lib/mermaid-frame", () => ({
  openMermaidFrame: () => ({
    ready: Promise.resolve(async (id: string, code: string) => engine.render(id, code)),
    dispose: vi.fn(),
  }),
}));
vi.mock("../lib/mermaid-cache", () => ({
  readMermaidSvg: vi.fn(async () => undefined),
  writeMermaidSvg: vi.fn(async () => {}),
}));

import { cachedMermaid } from "../lib/mermaid";
import { MermaidBlock } from "./Mermaid";

beforeEach(() => {
  vi.useFakeTimers();
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("matchMedia", ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as unknown as typeof window.matchMedia);
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

describe("Mermaid cache across unmount and remount", () => {
  it("reuses the cached SVG on remount without rendering again", async () => {
    const code = "flowchart TD; Cache-->Reuse";
    const host = document.createElement("div");
    host.dataset.chatScroll = "";
    document.body.append(host);
    const root = createRoot(host);
    act(() => root.render(<MermaidBlock code={code} />));
    expect(host.querySelector("[data-mermaid-diagram] svg")).toBeNull(); // drawing is deferred a moment
    await act(async () => {
      await vi.advanceTimersByTimeAsync(350);
      await Promise.resolve();
    });
    await vi.waitFor(() => expect(host.querySelector("[data-mermaid-diagram] svg")).not.toBeNull());
    expect(engine.render).toHaveBeenCalledTimes(1);
    expect(cachedMermaid(code, false)).toBe(`<svg id="drawn"><title>${code}</title></svg>`);
    act(() => root.unmount());

    // remount: the first render already has the diagram from the memory cache; no spinner/source flash, no new render
    const again = createRoot(host);
    act(() => again.render(<MermaidBlock code={code} />));
    expect(host.querySelector("[data-mermaid-diagram] svg")).not.toBeNull();
    expect(host.querySelector("pre.opacity-60")).toBeNull();
    expect(engine.render).toHaveBeenCalledTimes(1);
    act(() => again.unmount());
    host.remove();
  });
});
