// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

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
  Object.assign(globalThis, {
    ResizeObserver: globalThis.ResizeObserver ?? class { observe() {} unobserve() {} disconnect() {} },
    IntersectionObserver: globalThis.IntersectionObserver ?? class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } },
  });
});

type ApiCall = { path: string; method?: string; json?: Record<string, unknown>; headers?: Record<string, string>; signal?: AbortSignal };

const apiMock = vi.hoisted(() => {
  const calls: ApiCall[] = [];
  let responder: ((path: string, init?: { method?: string; json?: Record<string, unknown>; headers?: Record<string, string>; signal?: AbortSignal }) => Promise<unknown>) | null = null;
  const fn = vi.fn(async (path: string, init?: { method?: string; json?: Record<string, unknown>; headers?: Record<string, string>; signal?: AbortSignal }) => {
    calls.push({ path, method: init?.method, json: init?.json, headers: init?.headers, signal: init?.signal });
    if (responder) return responder(path, init);
    return {};
  });
  return {
    calls,
    fn,
    setResponder(r: typeof responder) {
      responder = r;
    },
  };
});

vi.mock("../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../lib/api")>()),
  api: apiMock.fn,
}));
vi.mock("../../ui/atoms", async (orig) => ({
  ...(await orig<typeof import("../../ui/atoms")>()),
  toast: vi.fn(),
}));
vi.mock("../../lib/store", async (orig) => {
  const m = await orig<typeof import("../../lib/store")>();
  return { ...m, useStore: <T,>(sel: (s: ReturnType<typeof m.getState>) => T) => m.useStore((s) => sel({ ...s, loaded: true })) };
});
vi.mock("../../lib/extension-slots", () => ({ useInboxItemPlace: () => undefined }));
vi.mock("../../lib/translate", () => ({
  useTranslatePrefs: () => ({ enabled: false }),
  hubTranslation: () => undefined,
  translatesChat: () => false,
  translatesMail: () => false,
  languageName: () => "",
}));

import { t } from "../../i18n";
import { getFeedState, type FeedItem } from "../../lib/feed";
import { reloadInbox, resetInboxForTests, unsentReplies, type InboxItem } from "../../lib/inbox";
import { resetManagerChoice, settleRosterDefault } from "../../lib/manager-choice";
import type { SenderOption } from "../../lib/types";
import { HandoffCard } from "../assistant/HandoffCard";
import MessageDraft, { type DraftTaskHelpers } from "../assistant/MessageDraft";
import { DraftDialog } from "./InboxDialogs";
import { SuggestionCard } from "./InboxEvent";
import { resetInboxSendersCacheForTests } from "./outbound-senders";

settleRosterDefault();
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const botOpt: SenderOption = {
  key: "larkcli:bot",
  label: "Bot",
  detail: "Group: Example Team",
  connector: "larkcli",
  identity: "bot",
  chat_scope: "group",
};

const userOpt: SenderOption = {
  key: "lark:acct:1:user",
  label: "Personal (Example User)",
  detail: "Group: Example Team",
  connector: "lark",
  identity: "user",
  chat_scope: "group",
};

const imItem = (patch: Partial<InboxItem> = {}): InboxItem => ({
  id: "lark:7001:100",
  source: "lark",
  kind: "group",
  account: "feishu",
  account_name: "Lark",
  title: "Example Team",
  preview: "Can we ship today?",
  count: 1,
  tier: "action",
  status: "action",
  lark: { feed_id: "7001", is_group: true, account_id: 1 },
  suggestion: { version: 2, kind: "reply", text: "I am ready to ship today." },
  agent: { state: "drafted", draft: "I am ready to ship today." },
  ...patch,
});

const stubTasks: DraftTaskHelpers = {
  useTodo: () => undefined,
  useTaskNow: () => undefined,
  progressOf: () => null,
  TaskMark: () => null,
  openTask: () => {},
};

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  apiMock.calls.length = 0;
  apiMock.setResponder(null);
  apiMock.fn.mockClear();
  resetInboxSendersCacheForTests();
  resetInboxForTests();
  resetManagerChoice();
  settleRosterDefault();
  unsentReplies.clear();
  Object.assign(getFeedState(), { feeds: {}, busy: {}, later: {} });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};

const radioByKey = (key: string, scope: ParentNode = document) =>
  scope.querySelector<HTMLButtonElement>(`[role="radio"][data-sender-key="${key}"]`)!;

describe("Wave 2 drafted surfaces cross-identity tone adaptation", () => {
  it("Inbox AI Suggestion Card opens edit textarea on convert and preserves Restore original across preview->edit transition", async () => {
    const item = imItem();
    apiMock.setResponder(async (path) => {
      if (path.includes("/senders")) return { options: [userOpt, botOpt], default_sender: userOpt.key };
      if (path === "/assistant/outbound/adapt-tone") return { text: "Example Owner is ready to ship today." };
      return {};
    });

    act(() => root.render(<SuggestionCard item={item} suggestion={item.suggestion!} />));
    await flush();

    // Switch user -> bot in preview mode.
    act(() => radioByKey(botOpt.key, host).click());
    const convertBtn = host.querySelector<HTMLButtonElement>('[data-testid="outbound-tone-convert"]')!;
    expect(convertBtn).not.toBeNull();

    // Click Convert -> opens editor textarea with adapted text AND keeps Restore original button mounted!
    act(() => convertBtn.click());
    await flush();

    const editor = host.querySelector<HTMLTextAreaElement>("[data-suggestion-editor]");
    expect(editor?.value).toBe("Example Owner is ready to ship today.");
    const restoreBtn = host.querySelector<HTMLButtonElement>('[data-testid="outbound-tone-restore"]')!;
    expect(restoreBtn).not.toBeNull();

    // Restore original reverts textarea text back to s.text.
    act(() => restoreBtn.click());
    expect(host.querySelector<HTMLTextAreaElement>("[data-suggestion-editor]")?.value).toBe("I am ready to ship today.");
  });

  it("Inbox Reply/Draft Dialog converts, syncs unsentReplies, and restores original text", async () => {
    const item = imItem();
    apiMock.setResponder(async (path) => {
      if (path.includes("/senders")) return { options: [userOpt, botOpt], default_sender: userOpt.key };
      if (path === "/assistant/outbound/adapt-tone") return { text: "Example Owner is ready to ship today." };
      return {};
    });

    act(() => root.render(<DraftDialog item={item} onClose={() => {}} />));
    await flush();

    act(() => radioByKey(botOpt.key, document).click());
    const convertBtn = document.querySelector<HTMLButtonElement>('[data-testid="outbound-tone-convert"]')!;
    expect(convertBtn).not.toBeNull();

    act(() => convertBtn.click());
    await flush();

    const box = document.querySelector<HTMLTextAreaElement>("textarea")!;
    expect(box.value).toBe("Example Owner is ready to ship today.");

    const restoreBtn = document.querySelector<HTMLButtonElement>('[data-testid="outbound-tone-restore"]')!;
    expect(restoreBtn).not.toBeNull();
    act(() => restoreBtn.click());
    expect(document.querySelector<HTMLTextAreaElement>("textarea")?.value).toBe("I am ready to ship today.");
  });

  it("Chat Handoff Card converts and restores draft text in its editable textarea", async () => {
    const item = imItem({
      suggestion: { version: 2, kind: "reply", text: "I am ready to ship today.", conversation: { machine_id: "m1", session_id: "c1" } },
      handoffs: [{ machine_id: "m1", session_id: "c1", at: "2026-12-02T10:00:00Z" }],
    });
    apiMock.setResponder(async (path) => {
      if (path.startsWith("/inbox?")) return { items: [item] };
      if (path.includes("/senders")) return { options: [userOpt, botOpt], default_sender: userOpt.key };
      if (path === "/assistant/outbound/adapt-tone") return { text: "Example Owner is ready to ship today." };
      return {};
    });
    await reloadInbox();
    const feed: FeedItem = {
      id: "f_1",
      kind: "inbox_suggestion",
      conversation: "c1",
      ref: item.id,
      at: "2026-12-02T10:00:00Z",
      body: {
        version: 2,
        kind: "reply",
        source: "lark",
        title: "Example Team",
        text: "I am ready to ship today.",
      },
    };

    act(() => root.render(<HandoffCard item={feed} />));
    await flush();

    act(() => radioByKey(botOpt.key, host).click());
    const convertBtn = host.querySelector<HTMLButtonElement>('[data-testid="outbound-tone-convert"]')!;
    expect(convertBtn).not.toBeNull();

    act(() => convertBtn.click());
    await flush();

    expect(host.querySelector<HTMLTextAreaElement>("textarea")?.value).toBe("Example Owner is ready to ship today.");
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="outbound-tone-restore"]')!.click());
    expect(host.querySelector<HTMLTextAreaElement>("textarea")?.value).toBe("I am ready to ship today.");
  });

  it("Task Draft Message Card converts and restores draft text in its editable textarea", async () => {
    const item = imItem();
    apiMock.setResponder(async (path) => {
      if (path.startsWith("/inbox?")) return { items: [item] };
      if (path.includes("/senders")) return { options: [userOpt, botOpt], default_sender: userOpt.key };
      if (path === "/assistant/outbound/adapt-tone") return { text: "Example Owner is ready to ship today." };
      return {};
    });
    await reloadInbox();
    const feed: FeedItem = {
      id: "f_draft_1",
      kind: "message",
      conversation: "c1",
      ref: item.id,
      at: "2026-12-02T10:00:00Z",
      body: {
        source: "lark",
        sender: "Colleague",
        chat: "Example Team",
        text: "Can we ship today?",
        draft: "I am ready to ship today.",
      },
    };

    act(() => root.render(<MessageDraft item={feed} tasks={stubTasks} />));
    await flush();

    act(() => radioByKey(botOpt.key, host).click());
    const convertBtn = host.querySelector<HTMLButtonElement>('[data-testid="outbound-tone-convert"]')!;
    expect(convertBtn).not.toBeNull();

    act(() => convertBtn.click());
    await flush();

    expect(host.querySelector<HTMLTextAreaElement>("textarea")?.value).toBe("Example Owner is ready to ship today.");
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="outbound-tone-restore"]')!.click());
    expect(host.querySelector<HTMLTextAreaElement>("textarea")?.value).toBe("I am ready to ship today.");
  });

  it("blocks send/confirm while tone conversion is in flight and aborts on manual edits across Wave 2 surfaces", async () => {
    const typeInto = (el: HTMLTextAreaElement, value: string) => act(() => {
      Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value")!.set!.call(el, value);
      el.dispatchEvent(new Event("input", { bubbles: true }));
    });

    // 1. Inbox AI Suggestion Card
    {
      let resolveAdapt!: (value: { text: string }) => void;
      const item = imItem();
      apiMock.setResponder((path) => {
        if (path.includes("/senders")) return Promise.resolve({ options: [userOpt, botOpt], default_sender: userOpt.key });
        if (path === "/assistant/outbound/adapt-tone") return new Promise<{ text: string }>((r) => { resolveAdapt = r; });
        return Promise.resolve({});
      });
      act(() => root.render(<SuggestionCard item={item} suggestion={item.suggestion!} />));
      await flush();

      // Open editor, switch sender, start conversion.
      const editBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes(t("inbox-inboxevent.edit")))!;
      act(() => editBtn.click());
      act(() => radioByKey(botOpt.key, host).click());
      act(() => host.querySelector<HTMLButtonElement>('[data-testid="outbound-tone-convert"]')!.click());

      const adaptCall = apiMock.calls.findLast((c) => c.path === "/assistant/outbound/adapt-tone")!;
      const sendBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes(t("lib-inbox-events.send")))!;
      expect(sendBtn.disabled).toBe(true);

      const editor = host.querySelector<HTMLTextAreaElement>("[data-suggestion-editor]")!;
      typeInto(editor, "Manual suggestion edit.");
      expect(adaptCall.signal?.aborted).toBe(true);
      await act(async () => resolveAdapt({ text: "Stale suggestion" }));
      await flush();
      expect(host.querySelector<HTMLTextAreaElement>("[data-suggestion-editor]")?.value).toBe("Manual suggestion edit.");
      expect(sendBtn.disabled).toBe(false);
      act(() => root.unmount());
      root = createRoot(host);
    }

    // 2. Inbox Reply/Draft Dialog
    {
      resetInboxSendersCacheForTests();
      let resolveAdapt!: (value: { text: string }) => void;
      const item = imItem();
      apiMock.setResponder((path) => {
        if (path.includes("/senders")) return Promise.resolve({ options: [userOpt, botOpt], default_sender: userOpt.key });
        if (path === "/assistant/outbound/adapt-tone") return new Promise<{ text: string }>((r) => { resolveAdapt = r; });
        return Promise.resolve({});
      });
      act(() => root.render(<DraftDialog item={item} onClose={() => {}} />));
      await flush();

      act(() => radioByKey(botOpt.key, document).click());
      act(() => document.querySelector<HTMLButtonElement>('[data-testid="outbound-tone-convert"]')!.click());

      const adaptCall = apiMock.calls.findLast((c) => c.path === "/assistant/outbound/adapt-tone")!;
      const dialogSendBtn = [...document.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')].find((b) => b.textContent === t("inbox-inboxdialogs.send"))!;
      expect(dialogSendBtn.disabled).toBe(true);

      typeInto(document.querySelector<HTMLTextAreaElement>('[role="dialog"] textarea')!, "Manual dialog edit.");
      expect(adaptCall.signal?.aborted).toBe(true);
      await act(async () => resolveAdapt({ text: "Stale dialog" }));
      await flush();
      expect(document.querySelector<HTMLTextAreaElement>('[role="dialog"] textarea')?.value).toBe("Manual dialog edit.");
      expect(dialogSendBtn.disabled).toBe(false);
      act(() => root.unmount());
      root = createRoot(host);
    }

    // 3. Chat Handoff Card
    {
      resetInboxSendersCacheForTests();
      resetInboxForTests();
      let resolveAdapt!: (value: { text: string }) => void;
      const item = imItem({
        suggestion: { version: 2, kind: "reply", text: "I am ready to ship today.", conversation: { machine_id: "m1", session_id: "c1" } },
        handoffs: [{ machine_id: "m1", session_id: "c1", at: "2026-12-02T10:00:00Z" }],
      });
      apiMock.setResponder((path) => {
        if (path.startsWith("/inbox?")) return Promise.resolve({ items: [item] });
        if (path.includes("/senders")) return Promise.resolve({ options: [userOpt, botOpt], default_sender: userOpt.key });
        if (path === "/assistant/outbound/adapt-tone") return new Promise<{ text: string }>((r) => { resolveAdapt = r; });
        return Promise.resolve({});
      });
      await reloadInbox();
      const feed: FeedItem = {
        id: "f_handoff_inflight",
        kind: "inbox_suggestion",
        conversation: "c1",
        ref: item.id,
        at: "2026-12-02T10:00:00Z",
        body: { version: 2, kind: "reply", source: "lark", title: "Example Team", text: "I am ready to ship today." },
      };
      act(() => root.render(<HandoffCard item={feed} />));
      await flush();

      act(() => radioByKey(botOpt.key, host).click());
      act(() => host.querySelector<HTMLButtonElement>('[data-testid="outbound-tone-convert"]')!.click());

      const adaptCall = apiMock.calls.findLast((c) => c.path === "/assistant/outbound/adapt-tone")!;
      const confirmBtn = host.querySelector<HTMLButtonElement>('[data-testid="handoff-card-confirm"]')!;
      expect(confirmBtn.disabled).toBe(true);

      typeInto(host.querySelector<HTMLTextAreaElement>("textarea")!, "Manual handoff edit.");
      expect(adaptCall.signal?.aborted).toBe(true);
      await act(async () => resolveAdapt({ text: "Stale handoff" }));
      await flush();
      expect(host.querySelector<HTMLTextAreaElement>("textarea")?.value).toBe("Manual handoff edit.");
      expect(confirmBtn.disabled).toBe(false);
      act(() => root.unmount());
      root = createRoot(host);
    }

    // 4. Task Draft Message Card
    {
      resetInboxSendersCacheForTests();
      resetInboxForTests();
      let resolveAdapt!: (value: { text: string }) => void;
      const item = imItem();
      apiMock.setResponder((path) => {
        if (path.startsWith("/inbox?")) return Promise.resolve({ items: [item] });
        if (path.includes("/senders")) return Promise.resolve({ options: [userOpt, botOpt], default_sender: userOpt.key });
        if (path === "/assistant/outbound/adapt-tone") return new Promise<{ text: string }>((r) => { resolveAdapt = r; });
        return Promise.resolve({});
      });
      await reloadInbox();
      const feed: FeedItem = {
        id: "f_draft_inflight",
        kind: "message",
        conversation: "c1",
        ref: item.id,
        at: "2026-12-02T10:00:00Z",
        body: { source: "lark", sender: "Colleague", chat: "Example Team", text: "Can we ship today?", draft: "I am ready to ship today." },
      };
      act(() => root.render(<MessageDraft item={feed} tasks={stubTasks} />));
      await flush();

      act(() => radioByKey(botOpt.key, host).click());
      act(() => host.querySelector<HTMLButtonElement>('[data-testid="outbound-tone-convert"]')!.click());

      const adaptCall = apiMock.calls.findLast((c) => c.path === "/assistant/outbound/adapt-tone")!;
      const sendBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("assistant-task-actions.send"))!;
      expect(sendBtn.disabled).toBe(true);

      typeInto(host.querySelector<HTMLTextAreaElement>("textarea")!, "Manual draft edit.");
      expect(adaptCall.signal?.aborted).toBe(true);
      await act(async () => resolveAdapt({ text: "Stale draft" }));
      await flush();
      expect(host.querySelector<HTMLTextAreaElement>("textarea")?.value).toBe("Manual draft edit.");
      expect(sendBtn.disabled).toBe(false);
    }
  });
});
