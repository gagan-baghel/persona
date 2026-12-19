// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { setConfirmationEnabled } from "../../lib/approval-confirmation";
import { loadPages } from "../../lib/lazy-page";
import { getState } from "../../lib/store";
import type { Interaction, SenderOption, Session } from "../../lib/types";

const mockState = vi.hoisted(() => ({
  opsCalls: [] as { path: string; body: Record<string, unknown> }[],
  apiCalls: [] as { path: string; method?: string; json?: Record<string, unknown>; signal?: AbortSignal }[],
  adaptHandler: null as null | ((json?: Record<string, unknown>) => Promise<{ text: string }>),
}));

// the rest of lib/ops stays real: pages that loadPages() loads read its constants as they load
vi.mock("../../lib/ops", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/ops")>(),
  apiOp: vi.fn(async (path: string, init: { json: Record<string, unknown> }) => {
    mockState.opsCalls.push({ path, body: init.json });
    return {};
  }),
}));

vi.mock("../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../lib/api")>()),
  api: vi.fn(async (path: string, init?: { method?: string; json?: Record<string, unknown>; signal?: AbortSignal }) => {
    mockState.apiCalls.push({ path, method: init?.method, json: init?.json, signal: init?.signal });
    if (path === "/assistant/outbound/adapt-tone" && mockState.adaptHandler) {
      return mockState.adaptHandler(init?.json);
    }
    return {};
  }),
}));

import { InteractionCard } from "./Interactions";

await loadPages();

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const botOption: SenderOption = {
  key: "larkcli:bot",
  label: "Bot",
  detail: "Group: Example Team",
  connector: "larkcli",
  identity: "bot",
  chat_scope: "group",
};

const userOption: SenderOption = {
  key: "ext_personal:user",
  label: "Personal (Example User)",
  detail: "Group: Example Team",
  connector: "ext_personal",
  identity: "user",
  chat_scope: "group",
};

const card = (): Interaction => ({
  id: "p_tone_send",
  machine_id: "m",
  session_id: "s",
  kind: "permission",
  tool_name: "message_send",
  summary: "Send message to Example Team",
  outward_write: true,
  editable_text: "Example Owner will ship PR #42 at 14:30.",
  sender_options: [botOption, userOption],
  default_sender: "larkcli:bot",
});

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  mockState.opsCalls.length = 0;
  mockState.apiCalls.length = 0;
  mockState.adaptHandler = null;
  setConfirmationEnabled(false);
  Object.assign(getState(), {
    sessions: { m: [{ machine_id: "m", session_id: "s" } as Session] },
    interactions: [],
    answered: {},
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  setConfirmationEnabled(true);
  host.remove();
});

const flush = async () => {
  for (let i = 0; i < 4; i++) await act(async () => { await Promise.resolve(); });
};

const radioByKey = (key: string) => host.querySelector<HTMLButtonElement>(`[role="radio"][data-sender-key="${key}"]`)!;
const convertBtn = () => host.querySelector<HTMLButtonElement>('[data-testid="outbound-tone-convert"]');
const restoreBtn = () => host.querySelector<HTMLButtonElement>('[data-testid="outbound-tone-restore"]');
const editorTextarea = () => host.querySelector<HTMLTextAreaElement>("[data-permission-text] textarea");
const allowBtn = () => [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("chat-interactions.allow") || b.textContent === `${t("chat-interactions.allow")}Enter`)!;

describe("PermissionCard cross-identity tone adaptation", () => {
  it("opens edit mode with adapted text and submits edited_text + selected_sender on explicit Allow", async () => {
    mockState.adaptHandler = async () => ({ text: "I will ship PR #42 at 14:30." });
    act(() => root.render(<InteractionCard ix={card()} />));
    await flush();

    // Initially same identity (bot): no tone banner, editor closed.
    expect(host.querySelector("[data-outbound-tone-banner]")).toBeNull();
    expect(editorTextarea()).toBeNull();

    // Switch to user -> banner appears, no model call yet.
    act(() => radioByKey(userOption.key).click());
    expect(convertBtn()).not.toBeNull();
    expect(mockState.apiCalls).toHaveLength(0);

    // Click Convert -> automatically opens edit textarea with converted text; does NOT send yet!
    act(() => convertBtn()!.click());
    await flush();
    expect(mockState.opsCalls).toHaveLength(0);
    expect(editorTextarea()?.value).toBe("I will ship PR #42 at 14:30.");
    expect(restoreBtn()).not.toBeNull();

    // Clicking Restore reverts to exact original draft.
    act(() => restoreBtn()!.click());
    expect(editorTextarea()?.value).toBe("Example Owner will ship PR #42 at 14:30.");

    // Convert again and explicitly Allow -> sends edited_text + selected_sender for audit.
    act(() => convertBtn()!.click());
    await flush();
    act(() => allowBtn().click());
    await flush();

    expect(mockState.opsCalls).toHaveLength(1);
    expect(mockState.opsCalls[0].body).toMatchObject({
      allow: true,
      edited_text: "I will ship PR #42 at 14:30.",
      selected_sender: userOption.key,
    });
  });

  it("blocks Allow button and Enter shortcut while conversion is in flight, and aborts without overwriting on manual edit", async () => {
    let resolveAdapt!: (value: { text: string }) => void;
    mockState.adaptHandler = () => new Promise<{ text: string }>((resolve) => {
      resolveAdapt = resolve;
    });

    act(() => root.render(<InteractionCard ix={card()} />));
    await flush();

    // Open editor first so the user can edit while a tone conversion is running.
    const editToggle = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("chat-interactions.edit_text"))!;
    act(() => editToggle.click());
    expect(editorTextarea()).not.toBeNull();

    act(() => radioByKey(userOption.key).click());
    act(() => convertBtn()!.click());
    expect(mockState.apiCalls).toHaveLength(1);
    const signal = mockState.apiCalls[0].signal!;
    expect(signal.aborted).toBe(false);

    // Allow button must be disabled and Enter key on card root must be blocked while converting.
    expect(allowBtn().disabled).toBe(true);
    const cardRoot = host.querySelector<HTMLElement>("[tabindex]")!;
    act(() => {
      cardRoot.focus();
      cardRoot.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
    });
    expect(mockState.opsCalls).toHaveLength(0);

    // Editing the textarea aborts the in-flight conversion and preserves the manual edit even after late resolution.
    act(() => {
      const el = editorTextarea()!;
      Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value")!.set!.call(el, "Manual edit wins.");
      el.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(signal.aborted).toBe(true);
    await act(async () => {
      resolveAdapt({ text: "Stale conversion" });
    });
    await flush();
    expect(editorTextarea()?.value).toBe("Manual edit wins.");
    expect(allowBtn().disabled).toBe(false);
  });

  it("does not open editor textarea when a neutral draft returns unchanged text", async () => {
    const neutral = { ...card(), editable_text: "OK, 14:30 works." };
    mockState.adaptHandler = async () => ({ text: "OK, 14:30 works." });

    act(() => root.render(<InteractionCard ix={neutral} />));
    await flush();

    act(() => radioByKey(userOption.key).click());
    act(() => convertBtn()!.click());
    await flush();

    expect(editorTextarea()).toBeNull();
    expect(host.querySelector('[data-outbound-tone-banner="unchanged"]')).not.toBeNull();
  });
});
