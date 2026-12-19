// @vitest-environment jsdom
// #23779: a relayed message's ContextGroup stays left-aligned folded and open (the row was written for a
// right-aligned user bubble and jumped right on open), and the @<conversation> source title is a button that opens the
// relay's originating conversation with the documented lookup order: a store session row with that id on any
// computer, else the assistant's own main conversation, else the plain Persona page of that id.
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { segments } from "../../lib/turns";
import type { Item } from "../../lib/types";
import { getState, reset } from "../../lib/store";
import { navigate } from "../../lib/router";
import { SegmentView } from "./SegmentView";

vi.mock("../../lib/router", async (orig) => {
  const actual = await orig<typeof import("../../lib/router")>();
  return { ...actual, navigate: vi.fn(actual.navigate) };
});

const navigateMock = vi.mocked(navigate);

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const mounted: { root: ReturnType<typeof createRoot>; host: HTMLDivElement }[] = [];
afterEach(() => {
  for (const { root, host } of mounted.splice(0)) {
    act(() => root.unmount());
    host.remove();
  }
  reset();
  navigateMock.mockClear();
});
beforeEach(() => {
  navigateMock.mockClear();
});

const relayItem = (conversationId = "source-conv-1", title = "Build review"): Item => ({
  id: "1#0", seq: 1, role: "user", kind: "text", text: "Checks passed",
  source: { kind: "conversation", title, conversation_id: conversationId },
});

const renderTranscript = async (items: Item[]) => {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  mounted.push({ root, host });
  act(() => root.render(<>{segments(items).map((seg) => <SegmentView key={seg.id} seg={seg} live={false} mid="test-mid" sid="test-sid" expandFold={async () => {}} />)}</>));
  // SegmentView loads SourceMessage lazily, and SourceMessage loads some of its parts lazily too (#29142): wait for both.
  for (let i = 0; i < 2; i++) await act(async () => vi.dynamicImportSettled());
  return host;
};

describe("#23779 relay source block", () => {
  it("renders the neutral conversation title as a button with the open-conversation label", async () => {
    const host = await renderTranscript([relayItem()]);
    const label = host.querySelector<HTMLButtonElement>("[data-source-conversation-open]");
    expect(label).not.toBeNull();
    expect(label?.textContent).toBe("Build review");
    expect(label?.getAttribute("aria-label")).toContain("打开来源对话");
  });

  it("opens the store row's computer page when the source id matches a session on another machine", async () => {
    getState().sessions = {
      "box-9": [{ session_id: "source-conv-1", machine_id: "box-9", assistant: true, title: "Build review" } as never],
    };
    const host = await renderTranscript([relayItem()]);
    act(() => host.querySelector<HTMLButtonElement>("[data-source-conversation-open]")!.click());
    expect(navigateMock).toHaveBeenCalledTimes(1);
    const route = navigateMock.mock.calls[0][0];
    expect(route).toMatchObject({ name: "persona", sid: "source-conv-1", mid: "box-9" });
  });

  it("falls back to the assistant's own main conversation when no store row has the id", async () => {
    getState().assistant = { machine_id: "hub-mac", main: "main-conv", conversations: [] } as never;
    const host = await renderTranscript([relayItem("main-conv")]);
    act(() => host.querySelector<HTMLButtonElement>("[data-source-conversation-open]")!.click());
    expect(navigateMock).toHaveBeenCalledTimes(1);
    expect(navigateMock.mock.calls[0][0]).toEqual({ name: "persona", sid: "main-conv" });
  });

  it("falls back to the plain Persona page of the source id when nothing is known", async () => {
    const host = await renderTranscript([relayItem("unknown-conv")]);
    act(() => host.querySelector<HTMLButtonElement>("[data-source-conversation-open]")!.click());
    expect(navigateMock).toHaveBeenCalledTimes(1);
    expect(navigateMock.mock.calls[0][0]).toEqual({ name: "persona", sid: "unknown-conv" });
  });

  it("keeps the relay ContextGroup left-aligned both folded and open", async () => {
    const withContext: Item = {
      ...relayItem(),
      text: `<persona-context kind="doc" title="Selected excerpt" url="">Quoted requirement</persona-context>\nChecks passed`,
    };
    const host = await renderTranscript([withContext]);
    const group = host.querySelector<HTMLElement>("[data-context-group]");
    expect(group).not.toBeNull();
    expect(group?.className).toContain("items-start");
    expect(group?.className).not.toContain("items-end");
    const header = group!.querySelector<HTMLButtonElement>("button[aria-expanded]")!;
    expect(header.getAttribute("aria-expanded")).toBe("false");
    await act(async () => { header.click(); });
    expect(header.getAttribute("aria-expanded")).toBe("true");
    // The alignment class is on the stable outer box and does not switch with the open state.
    expect(group?.className).toContain("items-start");
    expect(group?.className).not.toContain("items-end");
  });
});
