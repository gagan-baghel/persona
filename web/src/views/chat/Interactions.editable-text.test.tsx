// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { setConfirmationEnabled } from "../../lib/approval-confirmation";
import { COMPOSITION_TAIL_MS } from "../../lib/ime";
import { loadPages } from "../../lib/lazy-page";
import { getState } from "../../lib/store";
import type { Interaction, Session } from "../../lib/types";
import { InteractionCard } from "./Interactions";
import { usePermissionText } from "./permission-text";

await loadPages();

const apiState = vi.hoisted(() => ({
  calls: [] as { path: string; body: Record<string, unknown> }[],
  gate: null as null | (() => Promise<void>),
}));
// the rest of lib/ops stays real: pages that loadPages() loads read its constants as they load
vi.mock("../../lib/ops", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/ops")>(),
  apiOp: vi.fn(async (path: string, init: { json: Record<string, unknown> }) => {
    apiState.calls.push({ path, body: init.json });
    if (apiState.gate) await apiState.gate();
    return {};
  }),
}));

const { calls } = apiState;

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const editable = JSON.parse(JSON.stringify({
  id: "p_edit", machine_id: "m", session_id: "s", kind: "permission", tool_name: "Bash",
  summary: "Send a message", editable_text: "hello world",
})) as Interaction;
let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  calls.length = 0;
  apiState.gate = null;
  setConfirmationEnabled(true);
  Object.assign(getState(), { sessions: { m: [{ machine_id: "m", session_id: "s" } as Session] }, interactions: [], answered: {} });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  setConfirmationEnabled(true);
  host.remove();
});

const flush = async () => { for (let i = 0; i < 4; i++) await act(async () => { await Promise.resolve(); }); };
const button = (text: string) => [...host.querySelectorAll("button")].find((b) => b.textContent === text)!;
const cardRoot = () => host.querySelector<HTMLElement>("[data-card-keys]")!;
const denyInput = () => host.querySelector<HTMLInputElement>("input")!;
const setValue = (el: HTMLInputElement | HTMLTextAreaElement, value: string) => act(() => {
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value")!.set!.call(el, value);
  el.dispatchEvent(new Event("input", { bubbles: true }));
});
const keydown = (el: Element, key: string, init: KeyboardEventInit & { keyCode?: number } = {}) => act(() => {
  const ev = new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...init });
  if (init.keyCode !== undefined) Object.defineProperty(ev, "keyCode", { value: init.keyCode });
  el.dispatchEvent(ev);
});

it("confirms the edited message before sending only edited_text", async () => {
  act(() => root.render(<InteractionCard ix={editable} />));
  expect(host.querySelector("textarea")).toBeNull();
  expect(button(t("chat-interactions.always_allow"))).toBeUndefined();
  act(() => button(t("chat-interactions.edit_text")).click());
  await flush();
  setValue(host.querySelector("textarea")!, "hello $USER\nSecond line `literal`");
  await flush();
  expect(button(t("chat-interactions.always_allow"))).toBeUndefined();
  act(() => button(t("chat-interactions.allow")).click());
  expect(calls).toEqual([]);
  expect(host.querySelector("textarea")?.value).toBe("hello $USER\nSecond line `literal`");
  expect(host.querySelector("textarea")?.matches(":disabled")).toBe(true);
  act(() => button(t("approval-impact.confirm")).click());
  await flush();
  expect(calls).toEqual([{ path: "/interactions/p_edit/resolve", body: { allow: true, edited_text: "hello $USER\nSecond line `literal`" } }]);
});

it("keeps an unchanged allow plain and disables a whitespace-only edit", async () => {
  act(() => root.render(<InteractionCard ix={editable} />));
  act(() => button(t("chat-interactions.edit_text")).click());
  await flush();
  const area = host.querySelector("textarea")!;
  setValue(area, "hello world");
  await flush();
  act(() => button(t("chat-interactions.allow")).click());
  expect(calls).toEqual([]);
  act(() => button(t("approval-impact.confirm")).click());
  await flush();
  expect(calls).toEqual([{ path: "/interactions/p_edit/resolve", body: { allow: true } }]);
  setValue(area, "  \n");
  await flush();
  expect(button(t("chat-interactions.allow")).disabled).toBe(true);
});

it("uses an optional deny note as message, and keeps an empty note as the old deny result", async () => {
  act(() => root.render(<InteractionCard ix={editable} />));
  act(() => button(t("chat-interactions.deny_note")).click());
  await flush();
  setValue(denyInput(), "change the greeting");
  await flush();
  act(() => button(t("chat-interactions.deny")).click());
  await flush();
  expect(calls).toEqual([{ path: "/interactions/p_edit/resolve", body: { allow: false, message: "change the greeting" } }]);
});

it("does not offer editing on a card without editable_text", () => {
  const plain = { ...editable, editable_text: undefined };
  act(() => root.render(<InteractionCard ix={plain} />));
  expect(host.querySelector("[data-permission-text]")).toBeNull();
  expect(host.querySelector("textarea")).toBeNull();
});

it("disables Allow, Always allow, and owner-reply actions while a deny note is present", async () => {
  setConfirmationEnabled(false);
  const withQuickAllows: Interaction = {
    ...editable,
    owner_proposal: true,
    approval_batch_id: "batch-1",
    owner_approval_phrases: ["Send it"],
  };
  act(() => root.render(<InteractionCard ix={withQuickAllows} />));
  const ownerReplyLabel = t("chat-interactions.owner_reply", { phrase: "Send it" });
  expect(button(t("chat-interactions.allow")).disabled).toBe(false);
  expect(button(t("chat-interactions.always_allow")).disabled).toBe(false);
  expect(button(ownerReplyLabel).disabled).toBe(false);

  act(() => button(t("chat-interactions.deny_note")).click());
  await flush();
  setValue(denyInput(), "wrong recipient");
  await flush();

  const allowBtn = button(t("chat-interactions.allow"));
  const alwaysBtn = button(t("chat-interactions.always_allow"));
  const ownerReplyBtn = button(ownerReplyLabel);
  const inlineDenyBtn = button(t("chat-interactions.reason_deny_submit"));

  expect(allowBtn.disabled).toBe(true);
  expect(alwaysBtn.disabled).toBe(true);
  expect(ownerReplyBtn.disabled).toBe(true);
  expect(allowBtn.className).not.toContain("bg-ink");
  expect(inlineDenyBtn.disabled).toBe(false);
  expect(inlineDenyBtn.className).toContain("bg-ink");
  expect(host.querySelector("[data-deny-note-guard]")?.textContent).toContain(t("chat-interactions.reason_blocks_allow"));

  act(() => allowBtn.click());
  act(() => alwaysBtn.click());
  act(() => ownerReplyBtn.click());
  await flush();
  expect(calls).toEqual([]);
});

it("blocks the card-level Enter shortcut and hides the Enter hint while a deny note is present", async () => {
  setConfirmationEnabled(false);
  act(() => root.render(<InteractionCard ix={editable} />));
  act(() => button(t("chat-interactions.deny_note")).click());
  await flush();
  setValue(denyInput(), "hold on");
  await flush();

  act(() => cardRoot().focus());
  expect(host.querySelector("[data-card-actions] kbd")).toBeNull();
  keydown(cardRoot(), "Enter");
  await flush();
  expect(calls).toEqual([]);

  // Collapsing the input still keeps card-level Enter blocked.
  act(() => button(t("chat-interactions.hide_deny_note")).click());
  await flush();
  act(() => cardRoot().focus());
  expect(host.querySelector("[data-card-actions] kbd")).toBeNull();
  keydown(cardRoot(), "Enter");
  await flush();
  expect(calls).toEqual([]);
});

it("submits trimmed deny note via the inline button and guards against duplicate in-flight submits", async () => {
  let release!: () => void;
  apiState.gate = () => new Promise<void>((resolve) => { release = resolve; });

  act(() => root.render(<InteractionCard ix={editable} />));
  act(() => button(t("chat-interactions.deny_note")).click());
  await flush();
  setValue(denyInput(), "  revise the schedule  ");
  await flush();

  const submitBtn = button(t("chat-interactions.reason_deny_submit"));
  act(() => submitBtn.click());
  // Rapid second trigger while busy must not fire a duplicate resolve.
  keydown(denyInput(), "Enter");
  act(() => button(t("chat-interactions.deny")).click());
  expect(calls).toEqual([{ path: "/interactions/p_edit/resolve", body: { allow: false, message: "revise the schedule" } }]);
  expect(submitBtn.getAttribute("aria-busy")).toBe("true");

  release();
  await flush();
  expect(calls).toHaveLength(1);
});

it("submits deny on Enter in the deny note field only outside IME composition and respects busy lock", async () => {
  let now = 1_000;
  const perfSpy = vi.spyOn(performance, "now").mockImplementation(() => now);
  try {
    let release!: () => void;
    apiState.gate = () => new Promise<void>((resolve) => { release = resolve; });

    act(() => root.render(<InteractionCard ix={editable} />));
    act(() => button(t("chat-interactions.deny_note")).click());
    await flush();
    const input = denyInput();
    setValue(input, "  fix the tone  ");
    await flush();

    // IME composing flags and Safari keyCode 229 must not submit.
    keydown(input, "Enter", { isComposing: true });
    keydown(input, "Enter", { keyCode: 229 });
    // Active compositionstart..compositionend and the Safari post-composition tail window must not submit.
    act(() => { input.dispatchEvent(new CompositionEvent("compositionstart", { bubbles: true })); });
    keydown(input, "Enter");
    act(() => { input.dispatchEvent(new CompositionEvent("compositionend", { bubbles: true })); });
    now += COMPOSITION_TAIL_MS - 1;
    keydown(input, "Enter");
    // Shift+Enter and key repeat must not submit.
    now += 100;
    keydown(input, "Enter", { shiftKey: true });
    keydown(input, "Enter", { repeat: true });
    await flush();
    expect(calls).toEqual([]);

    // Plain Enter after composition tail submits the trimmed note once.
    keydown(input, "Enter");
    keydown(input, "Enter");
    expect(calls).toEqual([{ path: "/interactions/p_edit/resolve", body: { allow: false, message: "fix the tone" } }]);
    release();
    await flush();
    expect(calls).toHaveLength(1);
  } finally {
    perfSpy.mockRestore();
  }
});

it("re-enables Allow after clearing the deny note while preserving edited_text", async () => {
  act(() => root.render(<InteractionCard ix={editable} />));
  act(() => button(t("chat-interactions.edit_text")).click());
  act(() => button(t("chat-interactions.deny_note")).click());
  await flush();

  setValue(host.querySelector("textarea")!, "updated outbound text");
  setValue(denyInput(), "wait for review");
  await flush();
  expect(button(t("chat-interactions.allow")).disabled).toBe(true);
  expect(host.textContent).not.toContain(t("chat-interactions.edited_pending"));

  // Clearing the note restores Allow and keeps the edited message intact.
  act(() => button(t("chat-interactions.clear_deny_note")).click());
  await flush();
  expect(denyInput().value).toBe("");
  expect(host.querySelector("[data-deny-note-guard]")).toBeNull();
  expect(host.textContent).toContain(t("chat-interactions.edited_pending"));
  expect(button(t("chat-interactions.allow")).disabled).toBe(false);

  // Whitespace-only edited text still disables Allow even with no deny note.
  setValue(host.querySelector("textarea")!, "   ");
  await flush();
  expect(button(t("chat-interactions.allow")).disabled).toBe(true);

  setValue(host.querySelector("textarea")!, "updated outbound text");
  await flush();
  act(() => button(t("chat-interactions.allow")).click());
  act(() => button(t("approval-impact.confirm")).click());
  await flush();
  expect(calls).toEqual([{ path: "/interactions/p_edit/resolve", body: { allow: true, edited_text: "updated outbound text" } }]);
});

it("keeps Allow locked with an explicit guard and one-click clear when collapsing a non-empty deny note", async () => {
  act(() => root.render(<InteractionCard ix={editable} />));
  act(() => button(t("chat-interactions.deny_note")).click());
  await flush();
  setValue(denyInput(), "do not send yet");
  await flush();

  // Collapse the deny note input without clearing the note.
  act(() => button(t("chat-interactions.hide_deny_note")).click());
  await flush();

  expect(host.querySelector("input")).toBeNull();
  expect(button(t("chat-interactions.allow")).disabled).toBe(true);
  expect(button(t("chat-interactions.deny")).className).toContain("bg-ink");
  const guard = host.querySelector("[data-deny-note-guard]")!;
  expect(guard.textContent).toContain(t("chat-interactions.reason_blocks_allow"));
  const preview = guard.querySelector("[data-deny-note-preview]");
  expect(preview?.textContent).toBe("do not send yet");
  expect(preview?.getAttribute("title")).toBe("do not send yet");

  // Clicking footer Deny sends the collapsed note as message.
  act(() => button(t("chat-interactions.deny")).click());
  await flush();
  expect(calls).toEqual([{ path: "/interactions/p_edit/resolve", body: { allow: false, message: "do not send yet" } }]);

  // Clicking Clear note from the collapsed banner unlocks Allow cleanly.
  calls.length = 0;
  act(() => button(t("chat-interactions.clear_deny_note")).click());
  await flush();
  expect(host.querySelector("[data-deny-note-guard]")).toBeNull();
  expect(button(t("chat-interactions.allow")).disabled).toBe(false);
  expect(button(t("chat-interactions.allow")).className).toContain("bg-ink");
});

it("does not lock Allow on a whitespace-only deny note and keeps plain deny fallback", async () => {
  setConfirmationEnabled(false);
  act(() => root.render(<InteractionCard ix={editable} />));
  act(() => button(t("chat-interactions.deny_note")).click());
  await flush();
  setValue(denyInput(), "   \t  ");
  await flush();

  expect(host.querySelector("[data-deny-note-guard]")).toBeNull();
  expect(button(t("chat-interactions.reason_deny_submit")).disabled).toBe(true);
  expect(button(t("chat-interactions.allow")).disabled).toBe(false);
  expect(button(t("chat-interactions.always_allow")).disabled).toBe(false);

  // Pressing Enter on whitespace-only note submits nothing.
  keydown(denyInput(), "Enter");
  await flush();
  expect(calls).toEqual([]);

  // Footer Deny still uses the default denied message rather than spaces.
  act(() => button(t("chat-interactions.deny")).click());
  await flush();
  expect(calls).toEqual([{ path: "/interactions/p_edit/resolve", body: { allow: false, message: t("chat-interactions.denied_message") } }]);

  // Normal Allow works without interference from whitespace-only note.
  calls.length = 0;
  act(() => button(t("chat-interactions.allow")).click());
  await flush();
  expect(calls).toEqual([{ path: "/interactions/p_edit/resolve", body: { allow: true } }]);
});

it("short-circuits allow() defensively inside usePermissionText whenever a deny note is entered", async () => {
  let latest: ReturnType<typeof usePermissionText> | null = null;
  function Harness({ ix }: { ix: Interaction }) {
    const state = usePermissionText(ix);
    latest = state;
    return <>{state.editor}</>;
  }

  act(() => root.render(<Harness ix={editable} />));
  expect(latest!.canAllow).toBe(true);
  expect(latest!.allow()).toEqual({ allow: true });

  act(() => button(t("chat-interactions.deny_note")).click());
  await flush();
  setValue(denyInput(), "stop sending");
  await flush();

  expect(latest!.hasDenyNote).toBe(true);
  expect(latest!.canAllow).toBe(false);
  expect(latest!.allow()).toBeNull();

  // A refreshed interaction with a new created_at resets any prior deny note.
  act(() => root.render(<Harness ix={{ ...editable, created_at: "2026-11-30T03:00:00Z" }} />));
  await flush();
  expect(latest!.hasDenyNote).toBe(false);
  expect(latest!.canAllow).toBe(true);
});

it("does not trigger Allow or Deny when pressing Enter inside the edited-text textarea", async () => {
  setConfirmationEnabled(false);
  act(() => root.render(<InteractionCard ix={editable} />));
  act(() => button(t("chat-interactions.edit_text")).click());
  await flush();

  const area = host.querySelector("textarea")!;
  setValue(area, "line one");
  await flush();
  act(() => area.focus());
  keydown(area, "Enter");
  await flush();
  expect(calls).toEqual([]);
});

it("resets busy and sending after a failed resolve so retrying deny with the preserved note succeeds", async () => {
  apiState.gate = () => Promise.reject(new Error("network error"));

  act(() => root.render(<InteractionCard ix={editable} />));
  act(() => button(t("chat-interactions.deny_note")).click());
  await flush();
  setValue(denyInput(), "retry this reason");
  await flush();

  const submitBtn = button(t("chat-interactions.reason_deny_submit"));
  act(() => submitBtn.click());
  await flush();
  expect(calls).toEqual([{ path: "/interactions/p_edit/resolve", body: { allow: false, message: "retry this reason" } }]);
  expect(submitBtn.disabled).toBe(false);
  expect(submitBtn.getAttribute("aria-busy")).toBeNull();
  expect(denyInput().value).toBe("retry this reason");
  expect(button(t("chat-interactions.allow")).disabled).toBe(true);

  apiState.gate = null;
  act(() => submitBtn.click());
  await flush();
  expect(calls).toEqual([
    { path: "/interactions/p_edit/resolve", body: { allow: false, message: "retry this reason" } },
    { path: "/interactions/p_edit/resolve", body: { allow: false, message: "retry this reason" } },
  ]);
});
