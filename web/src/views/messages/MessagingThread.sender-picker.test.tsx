// @vitest-environment jsdom
// Surface 4b integration tests: MessagingThread outbound sender picker chip,
// read-only zero-fetch gating, loading & disabled send gates, native vs /outbound dispatch,
// invalid_sender_selection refresh, and client_id retry discipline.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { MessagingMessage, MessagingSource } from "../../lib/extension-wire";
import { resolveMessagingCapabilities, type MessagingSourceProvider } from "../../lib/messaging-sources";
import type { SenderOption } from "../../lib/types";

const toasts = vi.hoisted(() => [] as { text: string; tone?: string }[]);
vi.mock("../../ui/atoms", async (orig) => ({
  ...(await orig<typeof import("../../ui/atoms")>()),
  toast: (text: string, tone?: string) => void toasts.push({ text, tone }),
}));

import { t } from "../../i18n";
import { resetMessagingSendersCacheForTests } from "../inbox/outbound-senders";
import { MessagingThread } from "./MessagingThread";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

type Reply = { status?: number; body: unknown };
type Route = (path: string, method: string, body: unknown) => Reply | undefined | Promise<Reply | undefined>;

const nativeSender: SenderOption = {
  key: "work_chat:acct:1",
  label: "Alice (Work Chat)",
  connector: "work_chat",
  identity: "user",
  chat_scope: "group",
};

const botSender: SenderOption = {
  key: "work_bot:bot",
  label: "Team Bot",
  connector: "work_bot",
  identity: "bot",
  chat_scope: "group",
};

const disabledBot: SenderOption = {
  ...botSender,
  disabled: true,
  unavailable_reason: "Bot is not a member of this channel.",
};

function deferred<T>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((res) => { resolve = res; });
  return { promise, resolve };
}

function makeProvider(
  source: MessagingSource,
  messages: MessagingMessage[],
  sendMock = vi.fn(async () => ({ message_id: "m_native" })),
): { provider: MessagingSourceProvider; sendMock: typeof sendMock; messagesMock: ReturnType<typeof vi.fn> } {
  const capabilities = resolveMessagingCapabilities(source);
  const messagesMock = vi.fn(async () => ({ messages, has_older: false }));
  const provider: MessagingSourceProvider = {
    source,
    capabilities,
    status: vi.fn(async () => ({ configured: true, connected: true, signed_in: true })),
    conversations: vi.fn(async () => ({ conversations: [] })),
    messages: messagesMock,
    ...(capabilities.canSend ? { send: sendMock } : {}),
    ...(capabilities.canRead ? { markRead: vi.fn(async () => {}) } : {}),
    mediaUrl: (p) => p,
  };
  return { provider, sendMock, messagesMock };
}

let host: HTMLDivElement;
let root: Root;
let route: Route;
const calls: { method: string; path: string; body: unknown }[] = [];

const flush = async (n = 8) => {
  for (let i = 0; i < n; i++) await act(async () => { await Promise.resolve(); });
};

const typeInto = async (el: HTMLTextAreaElement, value: string) => {
  const set = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
  await act(async () => {
    set.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
};

const box = () => host.querySelector<HTMLTextAreaElement>("textarea")!;
const sendBtn = () => [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === t("messages.send"))!;
const chip = () => host.querySelector<HTMLButtonElement>('[data-outbound-sender="chip"]')!;
const radioByKey = (key: string) => document.body.querySelector<HTMLButtonElement>(`[role="radio"][data-sender-key="${key}"]`)!;

beforeEach(() => {
  resetMessagingSendersCacheForTests();
  calls.length = 0;
  toasts.length = 0;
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
    const r = (await route(path, method, parsedBody)) ?? { status: 404, body: { code: "not_found", error: "not found" } };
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
});

const baseMsg: MessagingMessage = {
  id: "m1",
  position: "1",
  sender: { name: "Taylor" },
  mine: false,
  parts: [{ kind: "text", text: "Hello from thread" }],
  text: "Hello from thread",
};

const interactiveSource: MessagingSource = {
  extension: "work-ext",
  id: "work_chat",
  name: "Work Chat",
  icon: "chat",
  capabilities: ["send", "read"],
};

const readOnlySource: MessagingSource = {
  extension: "ro-ext",
  id: "community_dm",
  name: "Community DM",
  icon: "chat",
  capabilities: ["read_only"],
};

describe("Surface 4b: MessagingThread outbound sender picker", () => {
  it("makes zero /senders requests for read-only sources and fails open to provider.send on older-hub 404", async () => {
    const ro = makeProvider(readOnlySource, [baseMsg]);
    await act(async () => root.render(<MessagingThread provider={ro.provider} conversationId="d1" />));
    await flush();
    expect(calls.filter((c) => c.path.includes("/senders"))).toEqual([]);
    expect(host.querySelector('[data-testid="messaging-readonly-notice"]')).not.toBeNull();

    // Interactive source against older hub (404 /senders) -> hides chip and uses native provider.send
    const rw = makeProvider(interactiveSource, [baseMsg]);
    await act(async () => root.render(<MessagingThread provider={rw.provider} conversationId="c1" account="acct-1" />));
    await flush();
    expect(host.querySelector("[data-outbound-sender]")).toBeNull();
    await typeInto(box(), "Legacy send");
    expect(sendBtn().disabled).toBe(false);
    await act(async () => sendBtn().click());
    await flush();
    expect(rw.sendMock).toHaveBeenCalledTimes(1);
    expect(calls.some((c) => c.method === "POST" && c.path.includes("/outbound"))).toBe(false);
  });

  it("gates Send & Enter while loading, stays on provider.send for native default, and dispatches alternate sender via POST /outbound", async () => {
    const pendingSenders = deferred<Reply>();
    const rw = makeProvider(interactiveSource, [baseMsg]);
    route = (path, method) => {
      if (method === "GET" && path === "/messaging/work_chat/conversations/c2/senders?account=acct-1") {
        return pendingSenders.promise;
      }
      if (method === "POST" && path === "/messaging/work_chat/conversations/c2/outbound") {
        return { body: { outcome: "sent", message_ref: "om_work_1", connector: "work_bot" } };
      }
      return undefined;
    };

    await act(async () => root.render(<MessagingThread provider={rw.provider} conversationId="c2" account="acct-1" />));
    await flush();
    await typeInto(box(), "Wait for senders");

    // While /senders is loading -> Send button & Enter / Cmd+Enter blocked
    expect(sendBtn().disabled).toBe(true);
    await act(async () => {
      box().dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
      box().dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", metaKey: true, bubbles: true, cancelable: true }));
    });
    expect(rw.sendMock).not.toHaveBeenCalled();
    expect(calls.some((c) => c.method === "POST" && c.path.includes("/outbound"))).toBe(false);

    // Resolve with native + bot (with hint) -> staying on native default uses provider.send
    const botWithHint = { ...botSender, hint: "Sent as plain text via lark-cli (no real mention): @Alice." };
    pendingSenders.resolve({ body: { options: [nativeSender, botWithHint], default_sender: nativeSender.key } });
    await flush();
    expect(host.querySelector("[data-sender-hint]")).toBeNull();
    expect(sendBtn().disabled).toBe(false);
    await act(async () => sendBtn().click());
    await flush();
    expect(rw.sendMock).toHaveBeenCalledTimes(1);
    expect(box().value).toBe("");

    // Switch to alternate bot sender -> hint renders cleanly and dispatches via POST /api/v1/messaging/work_chat/conversations/c2/outbound
    await act(async () => chip().click());
    await flush();
    await act(async () => radioByKey(botSender.key).click());
    await flush();
    expect(host.querySelector("[data-sender-hint]")?.textContent).toBe(botWithHint.hint);
    await typeInto(box(), "Bot announcement");
    await act(async () => sendBtn().click());
    await flush();

    expect(rw.sendMock).toHaveBeenCalledTimes(1);
    const outCall = calls.find((c) => c.method === "POST" && c.path === "/messaging/work_chat/conversations/c2/outbound");
    expect(outCall).toBeDefined();
    expect(outCall!.body).toMatchObject({
      selected_sender: botSender.key,
      text: "Bot announcement",
      account: "acct-1",
    });
    expect((outCall!.body as { client_id?: string }).client_id).toBeTruthy();
    expect(box().value).toBe("");
    // Thread messages reloaded after outbound send
    expect(rw.messagesMock.mock.calls.length).toBeGreaterThanOrEqual(3);
  });

  it("blocks Send & Enter on disabled sender or empty default, preserves draft & refreshes /senders on invalid_sender_selection, and stabilizes client_id on ambiguous retry", async () => {
    const rw = makeProvider(interactiveSource, [baseMsg]);
    let sendersFetches = 0;
    let postCount = 0;
    route = (path, method) => {
      if (method === "GET" && path === "/messaging/work_chat/conversations/c3/senders") {
        sendersFetches += 1;
        if (sendersFetches === 1) {
          return { body: { options: [disabledBot, nativeSender], default_sender: disabledBot.key } };
        }
        return { body: { options: [botSender, nativeSender], default_sender: nativeSender.key } };
      }
      if (method === "POST" && path === "/messaging/work_chat/conversations/c3/outbound") {
        postCount += 1;
        if (postCount === 1) {
          return { status: 502, body: { code: "assistant_in_doubt", error: "Uncertain delivery", delivered: "unknown", retryable: false } };
        }
        if (postCount === 2) {
          return { status: 400, body: { code: "invalid_sender_selection", error: "Sender changed", delivered: "none", retryable: false } };
        }
        return { body: { outcome: "sent", message_ref: "om_work_2", connector: "work_bot" } };
      }
      return undefined;
    };

    await act(async () => root.render(<MessagingThread provider={rw.provider} conversationId="c3" />));
    await flush();
    await typeInto(box(), "Retry test");

    // Disabled default sender -> Send & Enter blocked, unavailable_reason visible
    expect(host.querySelector("[data-sender-unavailable-reason]")?.textContent).toBe(disabledBot.unavailable_reason);
    expect(sendBtn().disabled).toBe(true);
    await act(async () => {
      box().dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
    });
    expect(calls.some((c) => c.method === "POST")).toBe(false);

    // Refresh via window focus -> bot becomes enabled
    await act(async () => { window.dispatchEvent(new Event("focus")); });
    await flush();
    expect(sendersFetches).toBe(2);

    // Switch to bot and test ambiguous retry (same client_id) then invalid_sender_selection (preserves draft, refreshes /senders, fresh client_id)
    await act(async () => chip().click());
    await flush();
    await act(async () => radioByKey(botSender.key).click());
    await flush();

    // Post 1: assistant_in_doubt -> keeps draft & client_id
    await act(async () => sendBtn().click());
    await flush();
    expect(box().value).toBe("Retry test");
    expect(toasts.at(-1)?.text).toContain("Uncertain delivery");
    expect(sendersFetches).toBe(2);

    // Post 2: retry same text/sender -> same client_id; 400 invalid_sender_selection -> preserves draft, refreshes /senders, drops client_id
    await act(async () => sendBtn().click());
    await flush();
    expect(box().value).toBe("Retry test");
    expect(toasts.at(-1)?.text).toContain("Sender changed");
    expect(sendersFetches).toBe(3);

    // Re-pick bot after refresh -> Post 3 gets fresh client_id and succeeds
    await act(async () => chip().click());
    await flush();
    await act(async () => radioByKey(botSender.key).click());
    await flush();
    await act(async () => sendBtn().click());
    await flush();

    const posts = calls.filter((c) => c.method === "POST" && c.path === "/messaging/work_chat/conversations/c3/outbound");
    expect(posts).toHaveLength(3);
    const cid1 = (posts[0].body as { client_id: string }).client_id;
    const cid2 = (posts[1].body as { client_id: string }).client_id;
    const cid3 = (posts[2].body as { client_id: string }).client_id;
    expect(cid2).toBe(cid1);
    expect(cid3).not.toBe(cid1);
    expect(box().value).toBe("");
  });
});
