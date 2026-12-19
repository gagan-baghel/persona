// @vitest-environment jsdom
import { act, useEffect, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import {
  captureReturnTarget,
  ExtensionConversation,
  readConversation,
  type ConversationBinding,
} from "../../lib/extension-conversation";
import { closePanel, openPanel, useSidePanelHost } from "../../lib/panel";
import { SidePanel } from "../shell/overlays/SidePanel";
import ExtensionConversationPanel from "./ExtensionConversationPanel";

const chatSpies = vi.hoisted(() => ({
  mounts: 0,
  lastProps: null as Record<string, unknown> | null,
}));

vi.mock("../shell/chat/ChatView", () => ({
  ChatView: (props: Record<string, unknown>) => {
    useEffect(() => {
      chatSpies.mounts += 1;
    }, []);
    chatSpies.lastProps = props;
    return (
      <div
        data-testid="mock-embedded-chat"
        data-mid={String(props.mid ?? "")}
        data-sid={String(props.sid ?? "")}
        data-embedded={String(Boolean(props.embedded))}
        data-embedded-panel={String(props.embeddedPanel ?? "")}
        data-assistant={String(Boolean(props.assistant))}
      >
        Embedded chat {String(props.mid)}/{String(props.sid)}
      </div>
    );
  },
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const intent = readConversation({
  conversation: { scope: "checklist", object_ref: "obj_7f2a", context_ref: "ctx_91bd" },
})!;
const origin = { manager: "mgr-main", extension: "example", ui: "workspace" };

let host: HTMLDivElement;
let root: Root;

const until = async (ok: () => boolean) => {
  for (let i = 0; i < 200 && !ok(); i++) {
    await act(async () => {
      await new Promise((r) => setTimeout(r, 10));
    });
  }
};

beforeEach(() => {
  chatSpies.mounts = 0;
  chatSpies.lastProps = null;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => closePanel());
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
});

describe("ExtensionConversationPanel C14 + C15", () => {
  it("embeds native ChatView side-by-side without losing page or chat state on panel resize", async () => {
    const conversation = new ExtensionConversation(origin, intent, undefined, {
      binding: { status: "active", mid: "hub-1", sid: "conv-42", title: "Weekend checklist" },
      context: { title: "Weekend checklist", focus: "Packing items" },
    });

    function Shell() {
      useSidePanelHost();
      const [pageCounter, setPageCounter] = useState(0);
      return (
        <div className="flex">
          <main data-testid="ext-page">
            <button type="button" data-testid="page-counter" onClick={() => setPageCounter((n) => n + 1)}>
              Count {pageCounter}
            </button>
          </main>
          <SidePanel deps={{ narrow: false, room: 1440 }} />
        </div>
      );
    }

    act(() => root.render(<Shell />));
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="page-counter"]')!.click());
    expect(host.querySelector('[data-testid="page-counter"]')?.textContent).toBe("Count 1");

    act(() => openPanel({ kind: "extension-conversation", conversation }, { push: false }));
    await until(() => Boolean(host.querySelector('[data-testid="mock-embedded-chat"]')));

    const chat = host.querySelector<HTMLElement>('[data-testid="mock-embedded-chat"]')!;
    expect(chat.dataset.mid).toBe("hub-1");
    expect(chat.dataset.sid).toBe("conv-42");
    expect(chat.dataset.embedded).toBe("true");
    // Must stay independent from parent-child side-question semantics.
    expect(chat.dataset.embeddedPanel).toBe("");
    expect(chat.dataset.assistant).toBe("true");
    expect(chatSpies.mounts).toBe(1);

    // Resize the side panel via keyboard on the ResizeHandle: neither the extension page nor ChatView remounts.
    const handle = host.querySelector<HTMLElement>('[role="separator"]')!;
    expect(handle).not.toBeNull();
    act(() => {
      handle.focus();
      handle.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowLeft", bubbles: true, cancelable: true }));
    });
    expect(chatSpies.mounts).toBe(1);
    expect(host.querySelector('[data-testid="page-counter"]')?.textContent).toBe("Count 1");
  });

  it.each(["close", "escape", "back"] as const)(
    "restores focus and reading scroll position on narrow sheet %s",
    async (dismissBy) => {
      let onBack: (() => void) | undefined;
      const scroller = document.createElement("main");
      scroller.style.overflowY = "auto";
      const opener = document.createElement("button");
      opener.type = "button";
      opener.textContent = "Discuss";
      scroller.append(opener);
      document.body.append(scroller);

      try {
        scroller.scrollTop = 260;
        opener.focus();
        expect(document.activeElement).toBe(opener);

        // Simulate an async HTTP action capturing the return target before disabling/blurring the trigger button.
        const returnTarget = captureReturnTarget();
        opener.disabled = true;
        opener.blur();

        const conversation = new ExtensionConversation(origin, intent, undefined, {
          binding: { status: "unbound" },
          context: { title: "Reading notes" },
          returnTarget,
        });

        act(() =>
          root.render(
            <SidePanel
              deps={{
                narrow: true,
                isPhone: true,
                registerBackOverlay: (cb) => {
                  onBack = cb;
                  return () => {
                    onBack = undefined;
                  };
                },
              }}
            />,
          ),
        );

        act(() => openPanel({ kind: "extension-conversation", conversation }, { push: false }));
        await until(() => Boolean(host.querySelector("[data-extension-conversation-panel]")));

        // Action finished and button is enabled again behind the sheet; meanwhile scroll drifted under the sheet.
        opener.disabled = false;
        scroller.scrollTop = 0;

        const aside = host.querySelector<HTMLElement>("[data-side-panel]")!;
        expect(aside.dataset.panelKind).toBe("extension-conversation");
        // Focus moved into the sheet shell (not the textarea, so a phone keyboard is not raised unexpectedly).
        expect(document.activeElement).toBe(aside);

        if (dismissBy === "close") {
          const closeBtn = aside.querySelector<HTMLButtonElement>('button[aria-label="关闭面板"]')!;
          closeBtn.focus();
          act(() => closeBtn.click());
        } else if (dismissBy === "escape") {
          act(() => {
            aside.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
          });
        } else {
          expect(onBack).toBeTypeOf("function");
          act(() => onBack!());
        }

        expect(host.querySelector("[data-side-panel]")).toBeNull();
        expect(document.activeElement).toBe(opener);
        expect(scroller.scrollTop).toBe(260);
      } finally {
        scroller.remove();
      }
    },
  );
});

describe("ExtensionConversationPanel C18 everyday-user states & context scope", () => {
  const FORBIDDEN_JARGON = [
    "manager",
    "scope",
    "object_ref",
    "context_ref",
    "RPC",
    "memory_sources",
    "obj_7f2a",
    "ctx_91bd",
    "mgr-main",
    "hub-1",
    "conv-42",
  ];

  const renderPanel = (conversation: ExtensionConversation) => {
    act(() =>
      root.render(
        <ExtensionConversationPanel
          conversation={conversation}
          onClose={() => {}}
          renderChat={({ mid, sid }) => <div data-testid="rendered-chat">{`${mid}/${sid}`}</div>}
        />,
      ),
    );
  };

  it("renders collapsible context scope summary bar with included/excluded items", () => {
    const conversation = new ExtensionConversation(origin, intent, undefined, {
      binding: { status: "unbound" },
      context: {
        title: "Weekend reading list",
        focus: "Chapter notes",
        included: ["Current reading list", "Chapter notes"],
        excluded: ["Other lists", "Private journal"],
      },
    });

    renderPanel(conversation);

    const toggle = host.querySelector<HTMLButtonElement>("[data-ext-collab-scope] button")!;
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(toggle.textContent).toContain(t("sidepanel.ext_scope_selected_only"));

    act(() => toggle.click());
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    const details = host.querySelector("[data-ext-collab-scope-details]")!;
    expect(details.textContent).toContain("Current reading list");
    expect(details.textContent).toContain("Private journal");
    expect(details.textContent).toContain(t("sidepanel.ext_scope_reassurance"));
  });

  it("handles unbound draft state honestly when send callback is absent or connected", async () => {
    const conversation = new ExtensionConversation(origin, intent, undefined, {
      binding: { status: "unbound", suggestedPrompt: "Summarize the top priorities for this week." },
      context: { title: "Weekly plan" },
    });

    renderPanel(conversation);
    expect(host.querySelector('[data-ext-collab-state="unbound"]')).not.toBeNull();

    // Clicking the suggested starter fills the draft; typing first preserves existing text when appending.
    act(() => conversation.setDraft("My note:"));
    act(() => host.querySelector<HTMLButtonElement>("[data-ext-collab-suggestion]")!.click());
    expect(conversation.getSnapshot().draft).toBe("My note:\nSummarize the top priorities for this week.");

    // Without a wired send callback, clicking Send gives honest feedback and preserves the draft.
    const sendBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes(t("sidepanel.ext_send")))!;
    act(() => sendBtn.click());
    expect(host.querySelector("[data-ext-collab-feedback]")?.textContent).toContain(t("sidepanel.ext_send_not_connected"));
    expect(conversation.getSnapshot().draft).toBe("My note:\nSummarize the top priorities for this week.");
    expect(conversation.getSnapshot().binding.status).toBe("unbound");

    // When a send callback fails, the draft is preserved and an alert is shown.
    act(() =>
      conversation.setActions({
        sendDraft: async () => {
          throw new Error("network");
        },
      }),
    );
    await act(async () => {
      sendBtn.click();
      await Promise.resolve();
    });
    expect(host.querySelector('[data-ext-collab-feedback][role="alert"]')?.textContent).toContain(t("sidepanel.ext_action_failed"));
    expect(conversation.getSnapshot().draft).toBe("My note:\nSummarize the top priorities for this week.");

    // When a send callback returns an active binding, the panel transitions to embedded chat and clears the sent draft.
    const sendSpy = vi.fn(async (): Promise<ConversationBinding> => ({ status: "active", mid: "hub-1", sid: "conv-42" }));
    act(() => conversation.setActions({ sendDraft: sendSpy }));
    await act(async () => {
      sendBtn.click();
      await Promise.resolve();
    });
    expect(sendSpy).toHaveBeenCalledTimes(1);
    expect(host.querySelector('[data-testid="rendered-chat"]')).not.toBeNull();
    expect(conversation.getSnapshot().draft).toBe("");
  });

  it("shows soft archived banner above embedded history and supports starting a new discussion", async () => {
    const startNew = vi.fn(async (): Promise<ConversationBinding> => ({ status: "unbound" }));
    const conversation = new ExtensionConversation(origin, intent, undefined, {
      binding: { status: "archived", mid: "hub-1", sid: "conv-42" },
      context: { title: "Archived plan" },
    });

    renderPanel(conversation);
    expect(host.querySelector('[data-ext-collab-state="archived"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="rendered-chat"]')).not.toBeNull();

    const startBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes(t("sidepanel.ext_start_new")))!;
    act(() => startBtn.click());
    expect(host.querySelector("[data-ext-collab-feedback]")?.textContent).toContain(t("sidepanel.ext_action_unavailable"));

    act(() => conversation.setActions({ startNew }));
    await act(async () => {
      startBtn.click();
      await Promise.resolve();
    });
    expect(startNew).toHaveBeenCalledTimes(1);
    expect(host.querySelector('[data-ext-collab-state="unbound"]')).not.toBeNull();
  });

  it("preserves user draft in invalidated and unsupported states and invokes reconnect/retry callbacks", async () => {
    const reconnect = vi.fn(async (): Promise<ConversationBinding> => ({ status: "active", mid: "hub-1", sid: "conv-42" }));
    const retry = vi.fn(async (): Promise<ConversationBinding> => ({ status: "unbound" }));

    const conversation = new ExtensionConversation(origin, intent, undefined, {
      binding: { status: "invalidated" },
      actions: { reconnect, retry },
    });
    conversation.setDraft("Keep this exact draft");

    renderPanel(conversation);
    expect(host.querySelector('[data-ext-collab-state="invalidated"]')).not.toBeNull();
    expect(host.querySelector("textarea")?.value).toBe("Keep this exact draft");

    // Unsupported state also keeps draft and invokes retry.
    act(() => conversation.applyBinding({ status: "unsupported", reason: "Service temporarily unavailable." }));
    expect(host.querySelector('[data-ext-collab-state="unsupported"]')).not.toBeNull();
    expect(host.querySelector("textarea")?.value).toBe("Keep this exact draft");
    const retryBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes(t("sidepanel.ext_retry")))!;
    await act(async () => {
      retryBtn.click();
      await Promise.resolve();
    });
    expect(retry).toHaveBeenCalledTimes(1);
    expect(conversation.getSnapshot().binding.status).toBe("unbound");
    expect(conversation.getSnapshot().draft).toBe("Keep this exact draft");

    // Reconnect from invalidated transitions to active.
    act(() => conversation.applyBinding({ status: "invalidated" }));
    const reconnectBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes(t("sidepanel.ext_reconnect")))!;
    await act(async () => {
      reconnectBtn.click();
      await Promise.resolve();
    });
    expect(reconnect).toHaveBeenCalledTimes(1);
    expect(conversation.getSnapshot().binding.status).toBe("active");
  });

  it.each(["en", "zh-Hans", "ja"] as const)(
    "never exposes internal jargon across all five states in %s",
    async (lang) => {
      await initI18n(lang);
      const states: ConversationBinding[] = [
        { status: "active", mid: "hub-1", sid: "conv-42" },
        { status: "unbound" },
        { status: "archived", mid: "hub-1", sid: "conv-42" },
        { status: "invalidated" },
        { status: "unsupported" },
      ];
      try {
        for (const binding of states) {
          const conversation = new ExtensionConversation(origin, intent, undefined, {
            binding,
            context: { title: "Project overview", focus: "Summary section" },
          });
          act(() =>
            root.render(
              <ExtensionConversationPanel
                conversation={conversation}
                onClose={() => {}}
                renderChat={() => <div data-testid="safe-chat">Chat messages</div>}
              />,
            ),
          );
          const toggle = host.querySelector<HTMLButtonElement>("[data-ext-collab-scope] button")!;
          if (toggle.getAttribute("aria-expanded") === "false") act(() => toggle.click());
          const visibleText = host.textContent ?? "";
          for (const term of FORBIDDEN_JARGON) {
            expect(visibleText.toLowerCase()).not.toContain(term.toLowerCase());
          }
        }
      } finally {
        await initI18n("zh-Hans");
      }
    },
  );
});
