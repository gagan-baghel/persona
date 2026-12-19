// @vitest-environment jsdom
// Direct block-to-image share triggers (#27075): Mermaid blocks (diagram & source), fenced code blocks, and Markdown
// tables show a restrained Share as image button only when a chat message view provides BlockShareContext, and hide it
// everywhere else (including Share-Image Studio and public share pages).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const mermaidSvg =
  '<svg id="persona-mermaid-1" viewBox="0 0 240 80"><style>#persona-mermaid-1 .messageLine0{stroke:#333;}</style><line class="messageLine0" style="marker-start: url(#sequencenumber); marker-end: url(#arrowhead);"></line><text>Ping</text></svg>';

vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

vi.mock("../lib/mermaid", () => ({
  cachedMermaid: () => mermaidSvg,
  renderMermaid: () => Promise.resolve(mermaidSvg),
  mermaidProblem: () => ({ summary: "", detail: "" }),
}));

import { t } from "../i18n";
import type { ShareSelectionInput } from "../lib/share-image";
import type { Item } from "../lib/types";
import { BlockShareContext } from "./block-share";
import { Markdown } from "./Markdown";
import { loadMarkdown } from "./MarkdownOnDemand";
import { MermaidBlock } from "./Mermaid";
import { ChatActionsContext, type ChatActions } from "../views/chat/chat-actions";
import { Answer } from "../views/chat/SegmentView";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await loadMarkdown();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.clearAllMocks();
});

const RICH_MD = [
  "```ts",
  "const value = 42;",
  "```",
  "",
  "| Key | Value |",
  "| --- | --- |",
  "| A | 1 |",
].join("\n");

describe("BlockShareContext across Mermaid, code blocks, and Markdown tables (#27075)", () => {
  it("hides share buttons when no BlockShareContext is provided", () => {
    act(() => {
      root.render(
        <div>
          <MermaidBlock code="sequenceDiagram\n  A->>B: Hi" />
          <Markdown text={RICH_MD} />
        </div>,
      );
    });
    expect(host.querySelector("[data-mermaid-share]")).toBeNull();
    expect(host.querySelector("[data-code-share]")).toBeNull();
    expect(host.querySelector("[data-table-share]")).toBeNull();
  });

  it("renders and triggers direct block share buttons when BlockShareContext is provided", () => {
    const shared: HTMLElement[] = [];
    act(() => {
      root.render(
        <BlockShareContext.Provider value={(el) => shared.push(el)}>
          <MermaidBlock code="sequenceDiagram\n  A->>B: Hi" />
          <Markdown text={RICH_MD} />
        </BlockShareContext.Provider>,
      );
    });

    const mermaidShare = host.querySelector<HTMLButtonElement>("[data-mermaid-share]");
    const codeShare = host.querySelector<HTMLButtonElement>("[data-code-share]");
    const tableShare = host.querySelector<HTMLButtonElement>("[data-table-share]");
    expect(mermaidShare?.getAttribute("aria-label")).toBe(t("ui-mermaid.share_image"));
    expect(codeShare?.getAttribute("aria-label")).toBe(t("ui-markdown.share_image"));
    expect(tableShare?.getAttribute("aria-label")).toBe(t("ui-markdown.share_image"));

    act(() => {
      mermaidShare!.click();
      codeShare!.click();
      tableShare!.click();
    });
    expect(shared).toHaveLength(3);
    expect(shared[0]?.hasAttribute("data-mermaid")).toBe(true);
    expect(shared[1]?.hasAttribute("data-code-block")).toBe(true);
    expect(shared[2]?.classList.contains("md-table")).toBe(true);

    // Switch Mermaid to source view and verify share button remains available there too.
    const toggleSource = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("ui-mermaid.show_source")}"]`)!;
    act(() => toggleSource.click());
    const sourceShare = host.querySelector<HTMLButtonElement>("[data-mermaid-share]");
    expect(sourceShare).not.toBeNull();
    act(() => sourceShare!.click());
    expect(shared).toHaveLength(4);
    expect(shared[3]?.querySelector("pre code")?.textContent).toContain("sequenceDiagram");
  });

  it("wires SegmentView Answer blocks to chat.shareSelection with clean snapshots", async () => {
    const shareSelection = vi.fn<(input: ShareSelectionInput) => void>();
    const chatActions: ChatActions = {
      draftKey: "m:s",
      title: "Architecture",
      canCompose: true,
      speaker: "Persona",
      images: () => [],
      shareSelection,
    };
    const item = {
      id: "a1#0",
      seq: 2,
      role: "assistant",
      kind: "text",
      ts: "2026-12-09T10:00:00Z",
      text: ["```mermaid", "sequenceDiagram", "  autonumber", "  A->>B: Ping", "```", "", RICH_MD].join("\n"),
    } as Item;

    act(() => {
      root.render(
        <ChatActionsContext.Provider value={chatActions}>
          <Answer item={item} mid="m" sid="s" />
        </ChatActionsContext.Provider>,
      );
    });

    await vi.waitFor(async () => {
      await act(async () => {});
      expect(host.querySelector("[data-mermaid-share]")).not.toBeNull();
    });

    const triggers = [
      host.querySelector<HTMLButtonElement>("[data-mermaid-share]")!,
      host.querySelector<HTMLButtonElement>("[data-code-share]")!,
      host.querySelector<HTMLButtonElement>("[data-table-share]")!,
    ];

    for (const btn of triggers) {
      await act(async () => {
        btn.click();
        await vi.dynamicImportSettled();
      });
    }

    await vi.waitFor(() => expect(shareSelection).toHaveBeenCalledTimes(3));

    const [mermaidReq, codeReq, tableReq] = shareSelection.mock.calls.map((c) => c[0]);
    for (const req of [mermaidReq, codeReq, tableReq]) {
      expect(req).toMatchObject({ role: "assistant", itemId: "a1#0", speaker: "Persona", ts: "2026-12-09T10:00:00Z" });
      expect(req.snapshot.hasPartialEdges).toBe(false);
      expect(req.snapshot.html).not.toContain("<button");
    }
    expect(mermaidReq.snapshot.html).toContain("data-mermaid-diagram");
    expect(mermaidReq.snapshot.html).toContain(".messageLine0");
    expect(mermaidReq.snapshot.html).toContain("url(#sequencenumber)");
    expect(codeReq.snapshot.html).toContain("data-code-block");
    expect(codeReq.snapshot.html).toContain("ts");
    expect(tableReq.snapshot.html).toContain("<thead>");
    expect(tableReq.snapshot.html).not.toContain("data-table-copy");
  });

  it("hides block share buttons in SegmentView Answer while streaming", () => {
    const chatActions: ChatActions = {
      draftKey: "m:s",
      title: "Streaming",
      canCompose: true,
      speaker: "Persona",
      images: () => [],
      shareSelection: vi.fn(),
    };

    act(() => {
      root.render(
        <ChatActionsContext.Provider value={chatActions}>
          <Answer streaming={RICH_MD} mid="m" sid="s" />
        </ChatActionsContext.Provider>,
      );
    });
    expect(host.querySelector("[data-code-share]")).toBeNull();
    expect(host.querySelector("[data-table-share]")).toBeNull();
  });
});
