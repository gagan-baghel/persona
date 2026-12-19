// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { cachedMermaid, renderMermaid } from "../lib/mermaid";
import { MermaidBlock } from "./Mermaid";

const engine = vi.hoisted(() => ({
  parse: vi.fn(async (_code: string) => {}),
  render: vi.fn(async (_id: string, code: string) => ({ svg: `<svg><title>${code}</title></svg>` })),
}));
vi.mock("../lib/mermaid-frame", () => ({
  openMermaidFrame: () => ({
    ready: Promise.resolve(async (id: string, code: string) => {
      await engine.parse(code);
      return (await engine.render(id, code)).svg;
    }),
    dispose: vi.fn(),
  }),
}));

it("skips an unmounted queued diagram and still draws for the remaining callers", async () => {
  vi.useFakeTimers();
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const root = createRoot(document.createElement("div"));
  const first = "graph TD; A-->B";
  const removed = "graph TD; C-->D";
  const shared = "graph TD; E-->F";
  let finish!: () => void;
  const held = new Promise<void>(resolve => { finish = resolve; });
  engine.parse.mockImplementationOnce(() => held);
  const active = renderMermaid(first, false);
  try {
    act(() => root.render(<><MermaidBlock code={removed} /><MermaidBlock code={shared} /></>));
    await act(async () => vi.advanceTimersByTimeAsync(350));
    expect(engine.parse.mock.calls).toEqual([[first]]);
    act(() => root.render(null));
    const remaining = renderMermaid(shared, false);
    finish();
    await Promise.all([active, remaining]);
    expect(engine.parse.mock.calls).toEqual([[first], [shared]]);
    expect(engine.render.mock.calls.map(([, code]) => code)).toEqual([first, shared]);
    expect(cachedMermaid(removed, false)).toBeUndefined();
    expect(await remaining).toBe(`<svg><title>${shared}</title></svg>`);
    expect(cachedMermaid(shared, false)).toBe(await remaining);
  } finally {
    finish();
    act(() => root.unmount());
    vi.useRealTimers();
    vi.unstubAllGlobals();
  }
});
