// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { chatLines } from "../../lib/turns";
import type { Item } from "../../lib/types";
import { forgetExpanded } from "./expanded";
import { ChatLineView } from "./Lines";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const notice: Item = {
  id: "notice#0", seq: 1, role: "user", kind: "text",
  text: [
    "Inbox auto-forward fallback for the release check",
    "<persona-untrusted-inbox-event>",
    "A review update is ready for the release check.",
    "The task is waiting for a decision from its supervisor.",
    "Review the update when you return to this task.",
    "</persona-untrusted-inbox-event>",
  ].join("\n"),
  source: { kind: "notice", title: "Task Release check" },
};
const owner: Item = {
  id: "owner#0", seq: 2, role: "user", kind: "text", text: "Show me the schedule", client_msg_id: "owner-send", queued: true,
};

function mount() {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  return {
    host,
    render: async (items: Item[], main: boolean) => {
      await act(async () => {
        root.render(chatLines(items, { main, background: main }).map((line) => (
          <ChatLineView key={line.id} line={line} mid="demo" sid="chat" expandFold={async () => {}} />
        )));
      });
      // The source block loads lazily (SegmentView, #29142).
      await act(async () => vi.dynamicImportSettled());
    },
    close: () => { act(() => root.unmount()); host.remove(); forgetExpanded(); },
  };
}

it.each([false, true])("folds an Inbox relay without disguising it as an owner message (main: %s)", async (main) => {
  const { host, render, close } = mount();
  try {
    await render([notice, owner], main);
    const ownerBubbles = () => [...host.querySelectorAll("[data-user-bubble]")].map((bubble) => bubble.getAttribute("data-items"));
    expect(ownerBubbles()).toEqual([owner.id]);
    if (main) {
      const round = host.querySelector('[data-background-round="notice"]')!;
      const toggle = round.querySelector("button")!;
      expect(toggle.getAttribute("aria-expanded")).toBe("false");
      // A notice's title drops the "Task " prefix older hubs add (displaySourceTitle, #29142).
      expect(round.textContent).toContain("Release check");
      expect(round.textContent).not.toContain("Task Release check");
      expect(round.textContent).not.toContain("@Release check");
      expect(host.querySelector("[data-message-source]")).toBeNull();
      await act(async () => toggle.click());
      await act(async () => vi.dynamicImportSettled());
    }
    const card = host.querySelector('[data-message-source="notice"]')!;
    const toggle = card.querySelector("button")!;
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(card.querySelector("[data-source-folded]")).not.toBeNull();
    expect(card.textContent).toContain("Release check");
    expect(card.textContent).not.toContain("Task Release check");
    expect(card.textContent).not.toContain("@Release check");
    expect(card.querySelector("persona-untrusted-inbox-event")).toBeNull();
    await act(async () => toggle.click());
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    expect(card.querySelector("[data-source-folded]")).toBeNull();
    expect(card.textContent).toContain("Review the update when you return to this task.");
    expect(ownerBubbles()).toEqual([owner.id]);
    await act(async () => toggle.click());
    expect(card.querySelector("[data-source-folded]")).not.toBeNull();
  } finally { close(); }
});

it("keeps the existing task notice hint in the main chat when the hub adds a notice source", async () => {
  const { host, render, close } = mount();
  try {
    await render([{ ...notice, injected: { kind: "task_notice", state: "needs", title: "Release check", line: "Release check is waiting for you" } }], true);
    expect(host.querySelector('[data-injected="task_notice"]')?.textContent).toContain("Release check is waiting for you");
    expect(host.querySelector("[data-user-bubble], [data-background-round]")).toBeNull();
  } finally { close(); }
});
