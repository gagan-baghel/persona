// @vitest-environment jsdom
// Surface 4a integration tests: LarkComposer / LarkThread / ThreadPanel sender picker,
// native vs /outbound dispatch, fail-closed attachment guard, loading & disabled gates,
// cross-channel reply/thread handling, and client_id retry / invalidation discipline.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { InboxItem, LarkMessage } from "../../lib/inbox";
import type { SenderOption } from "../../lib/types";

const hub = vi.hoisted(() => ({ features: ["lark", "lark_attachments", "lark_attachment_reply"] as string[] }));
vi.mock("../../lib/store", async (orig) => {
  const m = await orig<typeof import("../../lib/store")>();
  const state = () => ({ ...m.getState(), features: hub.features });
  return { ...m, getState: state, useStore: <T,>(select: (s: ReturnType<typeof state>) => T) => select(state()) };
});
const toasts = vi.hoisted(() => [] as { text: string; tone?: string }[]);
vi.mock("../../ui/atoms", async (orig) => ({
  ...(await orig<typeof import("../../ui/atoms")>()),
  toast: (text: string, tone?: string) => void toasts.push({ text, tone }),
}));

import { t } from "../../i18n";
import { chatOfItem, LarkThread, type LarkChatRef } from "./LarkThread";
import { resetMessagingSendersCacheForTests } from "./outbound-senders";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

type Reply = { status?: number; body: unknown };
type Route = (path: string, method: string, body: unknown) => Reply | undefined | Promise<Reply | undefined>;

const nativeAcct2: SenderOption = {
  key: "lark:acct:2:user",
  label: "Alice (Work)",
  detail: "Group: Example Team",
  connector: "lark",
  identity: "user",
  chat_scope: "group",
};

const secondaryAcct1: SenderOption = {
  key: "lark:acct:1:user",
  label: "Alice (Personal)",
  detail: "Group: Example Team",
  connector: "lark",
  identity: "user",
  chat_scope: "group",
};

const botSender: SenderOption = {
  key: "larkcli:bot",
  label: "Bot",
  detail: "Group: Example Team",
  connector: "larkcli",
  identity: "bot",
  chat_scope: "group",
};

const sampleMsg = (id: string, extra: Partial<LarkMessage> = {}): LarkMessage => ({
  id,
  position: id.replace(/\D/g, "") || "1",
  sender_name: "Example Peer",
  sender_id: "u_peer",
  created_at: "2026-11-30T09:00:00Z",
  text: `Message ${id}`,
  ...extra,
});

function deferred<T>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((res) => { resolve = res; });
  return { promise, resolve };
}

let host: HTMLDivElement;
let root: Root;
let route: Route;
const calls: { method: string; path: string; body: unknown }[] = [];

const flush = async (n = 8) => {
  for (let i = 0; i < n; i++) await act(async () => { await Promise.resolve(); });
};

const settle = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};

const typeInto = async (el: HTMLTextAreaElement, value: string) => {
  const set = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
  await act(async () => {
    set.call(el, value);
    el.setSelectionRange(value.length, value.length);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
};

const mainBox = () => host.querySelector<HTMLTextAreaElement>("textarea")!;
const sendButtons = () => [...host.querySelectorAll<HTMLButtonElement>("button")].filter((b) => b.textContent?.trim() === t("inbox-larkthread.send"));
const senderChip = (scope: ParentNode = host) => scope.querySelector<HTMLButtonElement>('[data-outbound-sender="chip"]')!;
const radioByKey = (key: string) => document.body.querySelector<HTMLButtonElement>(`[role="radio"][data-sender-key="${key}"]`)!;

const pickFile = async (f: File) => {
  const input = host.querySelector<HTMLInputElement>('input[type="file"]')!;
  Object.defineProperty(input, "files", { value: [f], configurable: true });
  await act(async () => { input.dispatchEvent(new Event("change", { bubbles: true })); });
  await settle();
};

const renderChat = async (chat: LarkChatRef = { feed: "7001", title: "Example Team", account: 2, group: true }) => {
  await act(async () => root.render(<LarkThread chat={chat} />));
  await flush();
};

beforeEach(() => {
  resetMessagingSendersCacheForTests();
  calls.length = 0;
  toasts.length = 0;
  localStorage.clear();
  hub.features = ["lark", "lark_attachments", "lark_attachment_reply"];
  URL.createObjectURL = vi.fn(() => "blob:test/att");
  URL.revokeObjectURL = vi.fn();
  vi.stubGlobal("IntersectionObserver", class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } });
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal("CSS", { escape: (v: string) => v });
  Element.prototype.scrollIntoView = vi.fn();
  route = () => undefined;

  vi.stubGlobal("fetch", vi.fn(async (url: string, init: RequestInit = {}) => {
    const path = url.replace(/^.*\/api\/v1/, "");
    const method = (init.method ?? "GET").toUpperCase();
    let parsedBody: unknown = init.body;
    if (typeof init.body === "string") {
      try { parsedBody = JSON.parse(init.body); } catch { /* keep string */ }
    }
    calls.push({ method, path, body: parsedBody });
    const r = (await route(path, method, parsedBody)) ?? (
      path.includes("/read-states")
        ? { status: 200, body: { states: [] } }
        : path.includes("/read")
          ? { status: 200, body: {} }
          : { status: 404, body: { code: "not_found", error: "not found" } }
    );
    const status = r.status ?? 200;
    return {
      ok: status >= 200 && status < 300,
      status,
      text: async () => JSON.stringify(r.body),
      headers: new Headers(),
    };
  }));

  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  resetMessagingSendersCacheForTests();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("Surface 4a: LarkThread & LarkComposer outbound sender picker", () => {
  it("stays on native send + attachments when default personal sender is kept", async () => {
    route = (path, method) => {
      if (method === "GET" && path.startsWith("/lark/conversations/7001/messages")) {
        return { body: { messages: [sampleMsg("m1")] } };
      }
      if (method === "GET" && path.startsWith("/messaging/lark/conversations/7001/senders")) {
        return { body: { options: [nativeAcct2, botSender], default_sender: nativeAcct2.key } };
      }
      if (method === "POST" && (path.startsWith("/lark/conversations/7001/messages") || path.startsWith("/lark/conversations/7001/files"))) {
        return { body: { message_id: "m_native" } };
      }
      return undefined;
    };

    await renderChat();
    expect(senderChip().textContent).toContain(nativeAcct2.label);
    const file = new File(["pdf"], "notes.pdf", { type: "application/pdf" });
    await pickFile(file);
    await typeInto(mainBox(), "Native hello");
    expect(sendButtons()[0].disabled).toBe(false);

    await act(async () => sendButtons()[0].click());
    await settle();

    expect(calls.some((c) => c.method === "POST" && c.path.startsWith("/lark/conversations/7001/messages"))).toBe(true);
    expect(calls.some((c) => c.method === "POST" && c.path.startsWith("/lark/conversations/7001/files"))).toBe(true);
    expect(calls.some((c) => c.method === "POST" && c.path.includes("/outbound"))).toBe(false);
  });

  it("routes alternate sender through POST /messaging/lark/conversations/{id}/outbound with reply_to, account, and structured mentions", async () => {
    let messageList = [sampleMsg("m1", { text: "Original message" })];
    route = (path, method, body) => {
      if (method === "GET" && path.startsWith("/lark/conversations/7001/messages")) {
        return { body: { messages: messageList } };
      }
      if (method === "GET" && path.startsWith("/lark/conversations/7001/members")) {
        return { body: { members: [{ user_id: "ou_alice", name: "Alice" }] } };
      }
      if (method === "GET" && path.startsWith("/messaging/lark/conversations/7001/senders")) {
        const hasReply = path.includes("reply_to=m1");
        return {
          body: {
            options: [
              nativeAcct2,
              { ...botSender, ...(hasReply ? { hint: "Sent as a new message without quoting." } : {}) },
            ],
            default_sender: nativeAcct2.key,
          },
        };
      }
      if (method === "POST" && path.startsWith("/messaging/lark/conversations/7001/outbound")) {
        const sent = body as { text: string };
        messageList = [...messageList, sampleMsg("m2", { text: sent.text, sender_name: "Bot", sender_type: "bot" })];
        return { body: { outcome: "sent", message_ref: "om_bot_1", connector: "larkcli" } };
      }
      return undefined;
    };

    await renderChat();
    // Quote-reply m1 -> /senders re-fetches with reply_to=m1
    const replyBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.title === t("inbox-larkthread.reply"))!;
    await act(async () => replyBtn.click());
    await flush();
    expect(calls.some((c) => c.method === "GET" && c.path === "/messaging/lark/conversations/7001/senders?account=2&reply_to=m1")).toBe(true);

    // Switch to bot via chip popover -> hint appears
    await act(async () => senderChip().click());
    await flush();
    await act(async () => radioByKey(botSender.key).click());
    await flush();
    expect(host.querySelector("[data-sender-hint]")?.textContent).toBe("Sent as a new message without quoting.");

    // Trigger @mention picker and select Alice
    await act(async () => mainBox().focus());
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    await typeInto(mainBox(), "Hi @Al");
    await act(async () => { await vi.advanceTimersByTimeAsync(200); });
    await flush();
    vi.useRealTimers();
    const aliceOption = [...document.querySelectorAll<HTMLElement>('[role="option"]')].find((el) => el.textContent?.includes("Alice"))!;
    expect(aliceOption).toBeDefined();
    await act(async () => aliceOption.dispatchEvent(new MouseEvent("mousedown", { bubbles: true })));
    await act(async () => aliceOption.click());
    await flush();

    // Send via button
    await act(async () => sendButtons()[0].click());
    await flush();

    const outboundCall = calls.find((c) => c.method === "POST" && c.path === "/messaging/lark/conversations/7001/outbound");
    expect(outboundCall).toBeDefined();
    expect(outboundCall!.body).toMatchObject({
      selected_sender: "larkcli:bot",
      text: "Hi @Alice",
      account: "2",
      reply_to: "m1",
      mentions: [{ ref: "ou_alice", name: "Alice" }],
    });
    expect((outboundCall!.body as Record<string, unknown>).client_id).toBeTruthy();
    expect((outboundCall!.body as Record<string, unknown>).thread).toBeUndefined();
    // Native legacy send routes were NOT called
    expect(calls.some((c) => c.method === "POST" && c.path.startsWith("/lark/"))).toBe(false);
    // Composer text and quote cleared; thread refreshed with new message
    expect(mainBox().value).toBe("");
    expect(host.querySelector(`button[title="${t("inbox-larkthread.cancel_quote")}"]`)).toBeNull();
    expect(host.textContent).toContain("Hi @Alice");
  });

  it("fail-closes staged attachments, attach button, paste, and drop when switched to an alternate sender", async () => {
    route = (path, method) => {
      if (method === "GET" && path.startsWith("/lark/conversations/7001/messages")) {
        return { body: { messages: [sampleMsg("m1")] } };
      }
      if (method === "GET" && path.startsWith("/messaging/lark/conversations/7001/senders")) {
        return { body: { options: [nativeAcct2, botSender], default_sender: nativeAcct2.key } };
      }
      if (method === "POST" && path.startsWith("/messaging/lark/conversations/7001/outbound")) {
        return { body: { outcome: "sent", message_ref: "om_2", connector: "larkcli" } };
      }
      return undefined;
    };

    await renderChat();
    const attachBtn = () => host.querySelector<HTMLButtonElement>(`button[aria-label="${t("inbox-larkcomposer.add")}"]`)!;
    expect(attachBtn().disabled).toBe(false);

    // Stage an attachment while on native sender
    await pickFile(new File(["img"], "photo.png", { type: "image/png" }));
    await typeInto(mainBox(), "With photo");
    expect(sendButtons()[0].disabled).toBe(false);

    // Switch to bot sender -> attach button disables, Send disables, notice renders, Enter & Cmd+Enter blocked
    await act(async () => senderChip().click());
    await flush();
    await act(async () => radioByKey(botSender.key).click());
    await flush();

    expect(attachBtn().disabled).toBe(true);
    expect(sendButtons()[0].disabled).toBe(true);
    const notice = host.querySelector("[data-sender-attachments-blocked]");
    expect(notice?.textContent).toBe(t("inbox-larkcomposer.attachments_native_only"));

    await act(async () => {
      mainBox().dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
      mainBox().dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", metaKey: true, bubbles: true, cancelable: true }));
    });
    await flush();
    expect(calls.filter((c) => c.method === "POST" && !c.path.includes("/read"))).toEqual([]);

    // Pasting another image while on bot is ignored with warning toast
    const paste = new Event("paste", { bubbles: true, cancelable: true }) as Event & { clipboardData: unknown };
    Object.defineProperty(paste, "clipboardData", { value: { files: [new File(["y"], "paste.png", { type: "image/png" })] } });
    await act(async () => { mainBox().dispatchEvent(paste); });
    await settle();
    expect(toasts.some((item) => item.tone === "error" && item.text === t("inbox-larkcomposer.attachments_native_only"))).toBe(true);
    expect(host.textContent).not.toContain("paste.png");

    // Removing the staged attachment unblocks Send via /outbound
    const removeBtn = host.querySelector<HTMLButtonElement>('button[aria-label*="photo.png"]')!;
    await act(async () => removeBtn.click());
    await flush();
    expect(host.querySelector("[data-sender-attachments-blocked]")).toBeNull();
    expect(sendButtons()[0].disabled).toBe(false);

    await act(async () => sendButtons()[0].click());
    await flush();
    expect(calls.some((c) => c.method === "POST" && c.path === "/messaging/lark/conversations/7001/outbound")).toBe(true);
    expect(calls.some((c) => c.method === "POST" && c.path.includes("/files"))).toBe(false);
  });

  it("blocks Send and Enter while /senders is loading, when default_sender is empty, and on cross-channel thread replies", async () => {
    const initialSenders = deferred<Reply>();
    const threadSenders = deferred<Reply>();
    route = (path, method) => {
      if (method === "GET" && path.startsWith("/lark/conversations/7001/messages")) {
        return { body: { messages: [sampleMsg("m1", { thread_reply_count: 1 })] } };
      }
      if (method === "GET" && path.startsWith("/lark/messages/m1/thread")) {
        return { body: { messages: [sampleMsg("m_r1", { text: "Existing thread reply" })] } };
      }
      if (method === "GET" && path === "/messaging/lark/conversations/7001/senders?account=2") {
        return initialSenders.promise;
      }
      if (method === "GET" && path === "/messaging/lark/conversations/7001/senders?account=2&reply_to=m1&thread=1") {
        return threadSenders.promise;
      }
      if (method === "POST" && path === "/messaging/lark/conversations/7001/outbound") {
        return { body: { outcome: "sent", message_ref: "70099", connector: "lark" } };
      }
      return undefined;
    };

    await renderChat();
    await typeInto(mainBox(), "Draft while loading");
    // While initial /senders is pending -> Send button & Enter/Cmd+Enter are blocked
    expect(sendButtons()[0].disabled).toBe(true);
    await act(async () => {
      mainBox().dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
      mainBox().dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", metaKey: true, bubbles: true, cancelable: true }));
    });
    expect(calls.filter((c) => c.method === "POST" && !c.path.includes("/read"))).toEqual([]);

    // Resolve with empty default_sender -> NEVER auto-promotes user, Send stays disabled
    initialSenders.resolve({ body: { options: [nativeAcct2, secondaryAcct1], default_sender: "" } });
    await flush();
    expect(sendButtons()[0].disabled).toBe(true);

    // Open inline thread reply panel on m1 -> requests thread=1 senders
    const threadToggle = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes("1"))!;
    await act(async () => threadToggle.click());
    await flush();
    expect(calls.some((c) => c.method === "GET" && c.path === "/messaging/lark/conversations/7001/senders?account=2&reply_to=m1&thread=1")).toBe(true);

    // Resolve thread senders with cross-channel bot disabled and secondary lark account enabled
    threadSenders.resolve({
      body: {
        options: [
          nativeAcct2,
          secondaryAcct1,
          { ...botSender, disabled: true, unavailable_reason: "Thread replies cannot switch across channels." },
        ],
        default_sender: nativeAcct2.key,
      },
    });
    await flush();

    const textareas = [...host.querySelectorAll<HTMLTextAreaElement>("textarea")];
    expect(textareas).toHaveLength(2);
    const threadBox = textareas[0]; // thread panel is inside the message list above the main composer
    const threadPanel = threadBox.closest(".border-l-2")!;
    const threadSendBtn = () => [...threadPanel.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === t("inbox-larkthread.send"))!;

    await typeInto(threadBox, "In thread");
    // Open thread composer chip and inspect disabled cross-channel bot -> Send & Enter blocked
    await act(async () => senderChip(threadPanel).click());
    await flush();
    await act(async () => radioByKey(botSender.key).click());
    await flush();
    expect(document.body.querySelector("[data-outbound-sender-popover] [data-sender-unavailable-reason]")?.textContent).toBe("Thread replies cannot switch across channels.");
    expect(threadSendBtn().disabled).toBe(true);
    await act(async () => {
      threadBox.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
    });
    expect(calls.some((c) => c.method === "POST" && c.path === "/messaging/lark/conversations/7001/outbound")).toBe(false);

    // Pick enabled secondary account -> sends POST .../outbound with reply_to=m1 and thread=true
    await act(async () => radioByKey(secondaryAcct1.key).click());
    await flush();
    expect(threadSendBtn().disabled).toBe(false);
    await act(async () => threadSendBtn().click());
    await flush();

    const threadOut = calls.find((c) => c.method === "POST" && c.path === "/messaging/lark/conversations/7001/outbound");
    expect(threadOut?.body).toMatchObject({
      selected_sender: secondaryAcct1.key,
      text: "In thread",
      account: "2",
      reply_to: "m1",
      thread: true,
    });
  });

  it("preserves text & refreshes /senders on invalid_sender_selection (fresh client_id) and reuses client_id on ambiguous failure", async () => {
    let sendersCount = 0;
    let outboundAttempt = 0;
    route = (path, method) => {
      if (method === "GET" && path.startsWith("/lark/conversations/7001/messages")) {
        return { body: { messages: [sampleMsg("m1")] } };
      }
      if (method === "GET" && path.startsWith("/messaging/lark/conversations/7001/senders")) {
        sendersCount += 1;
        return { body: { options: [nativeAcct2, botSender], default_sender: nativeAcct2.key } };
      }
      if (method === "POST" && path === "/messaging/lark/conversations/7001/outbound") {
        outboundAttempt += 1;
        if (outboundAttempt === 1) {
          return { status: 502, body: { code: "assistant_in_doubt", error: "Delivery uncertain", delivered: "unknown", retryable: false } };
        }
        if (outboundAttempt === 2) {
          return { status: 400, body: { code: "invalid_sender_selection", error: "Selected sender is no longer available", delivered: "none", retryable: false } };
        }
        return { body: { outcome: "sent", message_ref: "om_ok", connector: "larkcli" } };
      }
      return undefined;
    };

    await renderChat();
    expect(sendersCount).toBe(1);

    // Switch to bot and send
    await act(async () => senderChip().click());
    await flush();
    await act(async () => radioByKey(botSender.key).click());
    await flush();
    await typeInto(mainBox(), "Check idempotency");

    // Attempt 1: ambiguous assistant_in_doubt -> keeps text, does NOT invalidate senders, retains client_id
    await act(async () => sendButtons()[0].click());
    await flush();
    expect(mainBox().value).toBe("Check idempotency");
    expect(toasts.at(-1)?.text).toContain("Delivery uncertain");
    expect(sendersCount).toBe(1);

    // Attempt 2: same text & sender -> MUST reuse exact same client_id; receives 400 invalid_sender_selection -> invalidates /senders & clears client_id
    await act(async () => sendButtons()[0].click());
    await flush();
    expect(mainBox().value).toBe("Check idempotency");
    expect(toasts.at(-1)?.text).toContain("Selected sender is no longer available");
    expect(sendersCount).toBe(2);

    // Re-pick bot after refresh -> Attempt 3 MUST mint a fresh client_id after confirmed delivered=none
    await act(async () => senderChip().click());
    await flush();
    await act(async () => radioByKey(botSender.key).click());
    await flush();
    await act(async () => sendButtons()[0].click());
    await flush();

    const outboundPosts = calls.filter((c) => c.method === "POST" && c.path === "/messaging/lark/conversations/7001/outbound");
    expect(outboundPosts).toHaveLength(3);
    const cid1 = (outboundPosts[0].body as { client_id: string }).client_id;
    const cid2 = (outboundPosts[1].body as { client_id: string }).client_id;
    const cid3 = (outboundPosts[2].body as { client_id: string }).client_id;
    expect(cid2).toBe(cid1);
    expect(cid3).not.toBe(cid1);
    expect(mainBox().value).toBe("");
  });

  it("propagates senderAccount for multi-account hub default accounts without adding ol_account to /lark routes", async () => {
    const defaultAcctItem = {
      id: "lark:7001",
      source: "lark",
      kind: "group",
      account: "1",
      account_name: "Alice (Personal)",
      title: "Example Team",
      preview: "hi",
      count: 1,
      lark: { feed_id: "7001", is_group: true, account_id: 1, ol_account: undefined },
    } satisfies InboxItem;
    const chatFromDefault = chatOfItem(defaultAcctItem);
    expect(chatFromDefault.account).toBeUndefined();
    expect(chatFromDefault.senderAccount).toBe(1);

    const fallbackItem = {
      ...defaultAcctItem,
      lark: { feed_id: "7001", is_group: true, ol_account: 2 },
    } satisfies InboxItem;
    expect(chatOfItem(fallbackItem)).toMatchObject({ account: 2, senderAccount: 2 });

    route = (path, method) => {
      if (method === "GET" && path.startsWith("/lark/conversations/7001/messages")) {
        return { body: { messages: [sampleMsg("m1", { thread_reply_count: 1 })] } };
      }
      if (method === "GET" && path.startsWith("/lark/messages/m1/thread")) {
        return { body: { messages: [sampleMsg("m_r1", { text: "Thread reply" })] } };
      }
      if (method === "GET" && path.startsWith("/messaging/lark/conversations/7001/senders")) {
        const hasAccount1 = path.includes("account=1");
        return {
          body: {
            options: [secondaryAcct1, nativeAcct2, botSender],
            // Mirrors server chooseMessagingDefaultSender: returns "" when account is omitted on multi-account hub.
            default_sender: hasAccount1 ? secondaryAcct1.key : "",
          },
        };
      }
      if (method === "POST" && (path.startsWith("/lark/conversations/7001/messages") || path.startsWith("/lark/conversations/7001/files"))) {
        return { body: { message_id: "m_native_acct1" } };
      }
      return undefined;
    };

    await renderChat(chatFromDefault);

    // /lark routes stay on hub default (no ol_account), while /senders passes ?account=1
    expect(calls.some((c) => c.method === "GET" && c.path.startsWith("/lark/conversations/7001/messages") && !c.path.includes("ol_account="))).toBe(true);
    expect(calls.some((c) => c.method === "GET" && c.path === "/messaging/lark/conversations/7001/senders?account=1")).toBe(true);

    // Default sender resolves cleanly -> native attachments remain enabled and Send stays unlocked
    expect(senderChip().textContent).toContain(secondaryAcct1.label);
    const attachBtn = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("inbox-larkcomposer.add")}"]`)!;
    expect(attachBtn.disabled).toBe(false);
    await pickFile(new File(["doc"], "brief.pdf", { type: "application/pdf" }));
    await typeInto(mainBox(), "Default account native send");
    expect(host.querySelector("[data-sender-attachments-blocked]")).toBeNull();
    expect(sendButtons()[0].disabled).toBe(false);

    await act(async () => sendButtons()[0].click());
    await settle();
    expect(calls.some((c) => c.method === "POST" && c.path.startsWith("/lark/conversations/7001/messages") && !c.path.includes("ol_account="))).toBe(true);
    expect(calls.some((c) => c.method === "POST" && c.path.startsWith("/lark/conversations/7001/files") && !c.path.includes("ol_account="))).toBe(true);
    expect(calls.some((c) => c.method === "POST" && c.path.includes("/outbound"))).toBe(false);

    // Opening ThreadPanel propagates account=1 to thread /senders as well
    const threadToggle = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes("1"))!;
    await act(async () => threadToggle.click());
    await flush();
    expect(calls.some((c) => c.method === "GET" && c.path === "/messaging/lark/conversations/7001/senders?account=1&reply_to=m1&thread=1")).toBe(true);
  });

  it("keeps a newer reply quote when an earlier outbound send settles and skips thread refetch after ThreadPanel unmounts", async () => {
    const mainOutbound = deferred<Reply>();
    const threadOutbound = deferred<Reply>();
    route = (path, method, body) => {
      if (method === "GET" && path.startsWith("/lark/conversations/7001/messages")) {
        return {
          body: {
            messages: [
              sampleMsg("m1", { text: "First message", thread_reply_count: 1 }),
              sampleMsg("m2", { text: "Second message" }),
            ],
          },
        };
      }
      if (method === "GET" && path.startsWith("/lark/messages/m1/thread")) {
        return { body: { messages: [sampleMsg("m_r1", { text: "Existing reply" })] } };
      }
      if (method === "GET" && path.startsWith("/messaging/lark/conversations/7001/senders")) {
        return { body: { options: [nativeAcct2, secondaryAcct1, botSender], default_sender: nativeAcct2.key } };
      }
      if (method === "POST" && path === "/messaging/lark/conversations/7001/outbound") {
        const req = body as { thread?: boolean };
        return req.thread ? threadOutbound.promise : mainOutbound.promise;
      }
      return undefined;
    };

    await renderChat();
    // Quote m1, switch to bot, and start sending
    const replyBtns = () => [...host.querySelectorAll<HTMLButtonElement>("button")].filter((b) => b.title === t("inbox-larkthread.reply"));
    await act(async () => replyBtns()[0].click());
    await flush();
    await act(async () => senderChip().click());
    await flush();
    await act(async () => radioByKey(botSender.key).click());
    await flush();
    await typeInto(mainBox(), "Reply to m1");
    await act(async () => sendButtons()[0].click());

    // While mainOutbound is still in flight, user switches quote to m2
    await act(async () => replyBtns()[1].click());
    await flush();
    expect(host.textContent).toContain("Second message");

    // Resolve mainOutbound -> MUST NOT clear the newly picked m2 quote
    mainOutbound.resolve({ body: { outcome: "sent", message_ref: "om_m1", connector: "larkcli" } });
    await flush();
    expect(host.querySelector(`button[title="${t("inbox-larkthread.cancel_quote")}"]`)).not.toBeNull();
    expect(host.textContent).toContain("Second message");

    // Open ThreadPanel on m1, switch to secondaryAcct1, start sending, then close ThreadPanel before POST resolves
    const threadToggleBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes("1"))!;
    await act(async () => threadToggleBtn.click());
    await flush();
    const threadBox = host.querySelectorAll<HTMLTextAreaElement>("textarea")[0];
    const threadPanel = threadBox.closest(".border-l-2")!;
    const threadSend = [...threadPanel.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === t("inbox-larkthread.send"))!;
    await act(async () => senderChip(threadPanel).click());
    await flush();
    await act(async () => radioByKey(secondaryAcct1.key).click());
    await flush();
    await typeInto(threadBox, "Closing thread mid-send");
    await act(async () => threadSend.click());

    const threadGetsBeforeClose = calls.filter((c) => c.method === "GET" && c.path.startsWith("/lark/messages/m1/thread")).length;
    // Close ThreadPanel (unmount it) before threadOutbound resolves
    await act(async () => threadToggleBtn.click());
    await flush();
    expect(host.querySelector(".border-l-2")).toBeNull();

    threadOutbound.resolve({ body: { outcome: "sent", message_ref: "70088", connector: "lark" } });
    await flush();
    const threadGetsAfterResolve = calls.filter((c) => c.method === "GET" && c.path.startsWith("/lark/messages/m1/thread")).length;
    expect(threadGetsAfterResolve).toBe(threadGetsBeforeClose);
  });

  it("passes numeric user_id mentions cleanly on CJK edits and strips invalid leading-boundary cc@Name edits", async () => {
    const numericMember = { user_id: "7000000000000000001", name: "Alice" };
    route = (path, method) => {
      if (method === "GET" && path.startsWith("/lark/conversations/7001/messages")) {
        return { body: { messages: [sampleMsg("m1", { text: "Sync note" })] } };
      }
      if (method === "GET" && path.startsWith("/lark/conversations/7001/members")) {
        return { body: { members: [numericMember] } };
      }
      if (method === "GET" && path.startsWith("/messaging/lark/conversations/7001/senders")) {
        return {
          body: {
            options: [
              nativeAcct2,
              { ...botSender, hint: "Sent as plain text via lark-cli (no real mention): @Alice." },
            ],
            default_sender: nativeAcct2.key,
          },
        };
      }
      if (method === "POST" && path === "/messaging/lark/conversations/7001/outbound") {
        return { body: { outcome: "sent", message_ref: "om_num_1", connector: "larkcli" } };
      }
      return undefined;
    };

    await renderChat();
    // Switch to alternate sender to verify hint display alongside sender chip.
    await act(async () => senderChip().click());
    await flush();
    await act(async () => radioByKey(botSender.key).click());
    await flush();
    expect(host.querySelector("[data-sender-hint]")?.textContent)
      .toBe("Sent as plain text via lark-cli (no real mention): @Alice.");

    // Pick numeric-ID Alice via @mention picker.
    await act(async () => mainBox().focus());
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    await typeInto(mainBox(), "请@Al");
    await act(async () => { await vi.advanceTimersByTimeAsync(200); });
    await flush();
    vi.useRealTimers();
    const aliceOpt = [...document.querySelectorAll<HTMLElement>('[role="option"]')].find((el) => el.textContent?.includes("Alice"))!;
    expect(aliceOpt).toBeDefined();
    await act(async () => aliceOpt.dispatchEvent(new MouseEvent("mousedown", { bubbles: true })));
    await act(async () => aliceOpt.click());
    await flush();

    // Edit text to CJK-adjacent prose -> numeric user_id stays intact on send.
    await typeInto(mainBox(), "请@Alice今天看下");
    await act(async () => sendButtons()[0].click());
    await flush();

    const firstSend = calls.find((c) => c.method === "POST" && c.path === "/messaging/lark/conversations/7001/outbound");
    expect(firstSend?.body).toMatchObject({
      selected_sender: "larkcli:bot",
      text: "请@Alice今天看下",
      mentions: [{ ref: "7000000000000000001", name: "Alice" }],
    });

    // Pick Alice again, then edit text to invalid leading boundary "cc@Alice" -> mentions is stripped.
    await act(async () => mainBox().focus());
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    await typeInto(mainBox(), "@Al");
    await act(async () => { await vi.advanceTimersByTimeAsync(200); });
    await flush();
    vi.useRealTimers();
    const aliceOpt2 = [...document.querySelectorAll<HTMLElement>('[role="option"]')].find((el) => el.textContent?.includes("Alice"))!;
    expect(aliceOpt2).toBeDefined();
    await act(async () => aliceOpt2.dispatchEvent(new MouseEvent("mousedown", { bubbles: true })));
    await act(async () => aliceOpt2.click());
    await flush();

    await typeInto(mainBox(), "cc@Alice please check");
    await act(async () => sendButtons()[0].click());
    await flush();

    const outboundCalls = calls.filter((c) => c.method === "POST" && c.path === "/messaging/lark/conversations/7001/outbound");
    expect(outboundCalls).toHaveLength(2);
    expect(outboundCalls[1].body).toMatchObject({
      selected_sender: "larkcli:bot",
      text: "cc@Alice please check",
    });
    expect((outboundCalls[1].body as { mentions?: unknown }).mentions).toBeUndefined();
  });
});
