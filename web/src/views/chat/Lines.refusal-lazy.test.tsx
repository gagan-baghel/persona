// @vitest-environment jsdom
// The refusal notice is a lazy chunk: the ordinary Lines path must still draw it once that chunk arrives.
import { act } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it } from "vitest";
import { chatLines, type ChatLine } from "../../lib/turns";
import type { Item } from "../../lib/types";
import { ChatLineView, RefusalNotice as RefusalNoticePage } from "./Lines";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

describe("the lazy refusal notice", () => {
  const item = {
    id: "r1", seq: 1, role: "system", kind: "notice", text: "Upstream refused",
    model_refusal: { subtype: "model_refusal_fallback", original_model: "primary-x", fallback_model: "fallback-y", scope: "session" },
  } as Item;
  it("loads through an ordinary transcript notice line", async () => {
    const line = chatLines([item]).find((l) => l.kind === "notice")!;
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () => {
      root.render(<ChatLineView line={line} mid="m" sid="s" expandFold={async () => {}} />);
      await RefusalNoticePage.preload();
    });
    expect(host.textContent).toContain("Primary X → Fallback Y");
    expect(host.textContent).toContain("被拒绝");
    await act(async () => root.unmount());
    host.remove();
  });
  it("draws nothing in an Agents chat when the exchange's own divider already says the switch (#24276)", async () => {
    const line = { ...chatLines([item]).find((l) => l.kind === "notice")!, onDivider: true } as ChatLine;
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () => {
      root.render(<ChatLineView line={line} mid="m" sid="s" expandFold={async () => {}} />);
      await RefusalNoticePage.preload();
    });
    expect(host.textContent).toBe("");
    await act(async () => root.unmount());
    host.remove();
  });
});
