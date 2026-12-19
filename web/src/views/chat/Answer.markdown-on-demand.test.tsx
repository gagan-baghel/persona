// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { loadMarkdown } from "../../ui/MarkdownOnDemand";
import { Answer } from "./SegmentView";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

it("keeps streaming text readable through a failed load and upgrades the same answer once its selection is released", async () => {
  let refuse!: (reason: Error) => void;
  const request = new Promise<void>((_, reject) => { refuse = reject; });
  const importer = vi.fn(async () => { await request; });
  vi.doMock("../../ui/Markdown", importer);
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  const text = '# Heading\n\n- First\n- Second\n\n[Link](https://example.com)\n\n```text\ncode\n```';
  const card = '\n\n```PERSONA-VIEW\n{"fallback":"Card summary","sections":[]}\n```';
  const broken = '\n\n```persona-view\n{"invalid":\n```';
  const source = text + card + broken;
  const expected = text + "\n\nCard summary\n\n无法显示此卡片。";
  const plain = () => host.querySelector(".whitespace-pre-wrap");
  try {
    await act(async () => root.render(<Answer streaming={source} />));
    await vi.waitFor(() => expect(importer).toHaveBeenCalledOnce());
    const answer = host.querySelector('[data-answer="streaming"]');
    expect(plain()?.textContent).toBe(expected);
    expect(plain()?.classList.contains("select-text")).toBe(true);
    expect(answer?.querySelector("h1")).toBeNull();

    await act(async () => {
      const pending = loadMarkdown();
      refuse(new Error("Renderer unavailable"));
      await expect(pending).rejects.toMatchObject({ cause: expect.objectContaining({ message: "Renderer unavailable" }) });
    });
    expect(plain()?.textContent).toBe(expected);

    let release!: () => void;
    const arrived = new Promise<void>((resolve) => { release = resolve; });
    const retry = vi.fn(async (original: () => Promise<typeof import("../../ui/Markdown")>) => {
      await arrived;
      return original();
    });
    vi.doMock("../../ui/Markdown", retry);
    await act(async () => root.render(<Answer streaming={source + "\nMore text"} />));
    await vi.waitFor(() => expect(retry).toHaveBeenCalledOnce());
    const selected = document.getSelection()!;
    selected.selectAllChildren(plain()!);
    await act(async () => {
      release();
      await loadMarkdown();
    });
    expect(answer?.querySelector("h1")).toBeNull();

    await act(async () => {
      selected.removeAllRanges();
      document.dispatchEvent(new Event("selectionchange"));
    });
    expect(host.querySelector('[data-answer="streaming"]')).toBe(answer);
    expect(answer?.querySelector("h1")?.textContent).toBe("Heading");
    expect(answer?.querySelectorAll("li")).toHaveLength(2);
    expect(answer?.querySelector("a")?.textContent).toBe("Link");
    expect(answer?.querySelector("pre")?.textContent).toContain("code");
    expect(answer?.textContent).toContain("More text");
    expect(answer?.textContent).not.toContain('"sections"');
    expect(answer?.querySelector(".stream-word")).toBeNull();
  } finally {
    vi.doUnmock("../../ui/Markdown");
    await act(async () => root.unmount());
    host.remove();
  }
});
