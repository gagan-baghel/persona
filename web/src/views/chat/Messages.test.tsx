// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import * as api from "../../lib/api";
import type { UserMessage } from "../../lib/turns";
import { loadMarkdown } from "../../ui/MarkdownOnDemand";
import { MergedBubble, PeerMessage, keepLineBreaks } from "../shell/chat/Messages";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

beforeAll(() => loadMarkdown());

afterEach(() => {
  vi.restoreAllMocks();
});

describe("PeerMessage", () => {
  it("draws the sender and its words as Markdown", () => {
    const text = "**web branch rebased onto master**\n\nChecks pass.\n\n- **Why:** master changed the mock file";
    const msg = { id: "p1", text, images: [], contexts: [], from: "worker-1" } as unknown as UserMessage;
    const html = renderToStaticMarkup(<PeerMessage msg={msg} />);
    expect(html).toContain("来自 worker-1");
    expect(html).toContain("<strong>web branch rebased onto master</strong>");
    expect(html).toMatch(/<li[^>]*>.*<strong>Why:<\/strong>/s);
    expect(html).not.toContain("**");
  });

  it("keeps a single line break as a break", () => {
    expect(keepLineBreaks("Report is in /tmp/r.md\nAll checks pass.\n\n- a\n- b")).toBe("Report is in /tmp/r.md  \nAll checks pass.\n\n- a  \n- b");
    const msg = { id: "p2", text: "Report is in /tmp/r.md\nAll checks pass.", images: [], contexts: [], from: "docs" } as unknown as UserMessage;
    expect(renderToStaticMarkup(<PeerMessage msg={msg} />)).toMatch(/r\.md<br\/?>/);
  });

  it("loads full text on cut PeerMessage and MergedBubble items", async () => {
    const spy = vi.spyOn(api, "fullItem").mockResolvedValue({
      id: "p3#0", seq: 1, role: "user", kind: "text", text: "Peer prefix\nComplete peer text",
    });
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    try {
      const peerMsg = {
        id: "p3#0",
        text: "Peer prefix\n…（已截断，共 90000 字节）",
        images: [],
        contexts: [],
        from: "worker-1",
        rawInput: [{ id: "p3#0", seq: 1, role: "user", kind: "text", text: "Peer prefix\n…（已截断，共 90000 字节）", full_size: 90_000 }],
      } as UserMessage;
      act(() => root.render(<PeerMessage msg={peerMsg} mid="m" sid="s" />));
      expect(host.textContent).not.toContain("共 90000 字节");
      await act(async () => { host.querySelector<HTMLButtonElement>("[data-full-text]")!.click(); });
      expect(spy).toHaveBeenCalledWith("m", "s", "p3#0");
      expect(host.textContent).toContain("Complete peer text");

      spy.mockResolvedValueOnce({ id: "m2#0", seq: 2, role: "user", kind: "text", text: "Second complete" });
      const mergedMsg = {
        id: "m1#0",
        text: "First",
        parts: ["First", "Second prefix\n…（已截断，共 90000 字节）"],
        images: [],
        contexts: [],
        rawInput: [
          { id: "m1#0", seq: 1, role: "user", kind: "text", text: "First" },
          { id: "m2#0", seq: 2, role: "user", kind: "text", text: "Second prefix\n…（已截断，共 90000 字节）", full_size: 90_000 },
        ],
      } as UserMessage;
      act(() => root.render(<MergedBubble msg={mergedMsg} mid="m" sid="s" />));
      expect(host.textContent).not.toContain("共 90000 字节");
      await act(async () => { host.querySelector<HTMLButtonElement>("[data-full-text]")!.click(); });
      expect(spy).toHaveBeenCalledWith("m", "s", "m2#0");
      expect(host.textContent).toContain("Second complete");
    } finally {
      act(() => root.unmount());
      host.remove();
    }
  });
});
