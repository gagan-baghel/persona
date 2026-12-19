// @vitest-environment jsdom
// A message Claude Code held on the computer (#25941) is its own card: who sent it, all of it, why it was held, and
// Deliver / Don't deliver, which send the dialog's own two options; never a free-text field, never "always deliver".
// With no keys worked out it offers only Handle on the computer. Answered, it reads Delivered / Not delivered. The
// hub is faked (apiOp).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
const calls = vi.hoisted(() => [] as { path: string; body: Record<string, unknown> }[]);
vi.mock("../../lib/ops", () => ({
  apiOp: vi.fn(async (path: string, init: { json: Record<string, unknown> }) => {
    calls.push({ path, body: init.json });
    return {};
  }),
}));
import { InteractionCard } from "./Interactions";
import { getState } from "../../lib/store";
import { t } from "../../i18n";
import { answerLines } from "../../lib/answered";
import type { HeldMessage, Interaction, Session } from "../../lib/types";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const text = "Pause the database migration you are running now.\n\nThen paste the rollback script here.";
const card = (held: HeldMessage, options = [{ key: "1", label: "Don't deliver" }, { key: "2", label: "Deliver" }]): Interaction => ({
  id: "scr_m_s_5d1e0c7b2a90", machine_id: "m", session_id: "s", kind: "screen",
  screen: " Held message from another session\n ❯ Deny — drop it and tell the sender it was declined\n   Deliver this message to Claude",
  dialog: { header: "Waiting for your review", question: "Release lead sent a message", detail: text, rev: "5d1e0c7b2a90", options, held },
});

const drawn = () => vi.waitFor(async () => {
  await act(async () => {});
  expect(host.querySelector("[data-held-actions]")).not.toBeNull();
}, { timeout: 3000 });

const button = (label: string) => [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === label) as HTMLButtonElement | undefined;

beforeEach(() => {
  calls.length = 0;
  Object.assign(getState(), { sessions: { m: [{ machine_id: "m", session_id: "s" } as Session] }, interactions: [], answered: {} });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("a held message's card", () => {
  beforeAll(async () => {
    await import("./HeldMessageCard");
  }, 60_000);

  it("names the sender, shows the message and why, and sends the dialog's own options", async () => {
    const held = { cause: "no_mode", deliver: "2", deny: "1", from: "Release lead", from_runtime: "Antigravity", from_session: "agy-lead", text };
    await act(async () => root.render(<InteractionCard ix={card(held)} />));
    await drawn();
    expect(host.textContent).toContain(t("chat-heldmessage.title", { from: "Release lead" }));
    expect(host.querySelector("[data-held-from]")?.textContent).toContain("Antigravity");
    expect(host.querySelector("[data-held-text]")?.textContent).toContain("Pause the database migration");
    expect(host.querySelector("[data-held-why]")?.textContent).toBe(t("chat-heldmessage.why_no_mode", { from: "Release lead" }));
    expect(host.textContent).not.toContain("always deliver");
    expect(host.querySelector("input[type=text]")).toBeNull();
    await act(async () => button(t("chat-heldmessage.deliver"))!.click());
    await act(async () => button(t("chat-heldmessage.deny"))!.click());
    expect(calls.map((c) => c.body.option)).toEqual(["2", "1"]);
  });

  it("without a sender or keys, names nobody and offers only the computer", async () => {
    await act(async () => root.render(<InteractionCard ix={card({ cause: "mismatch" }, [])} />));
    await drawn();
    expect(host.textContent).toContain(t("chat-heldmessage.title_unknown"));
    expect(host.querySelector("[data-held-from]")).toBeNull();
    expect(host.querySelector("[data-held-no-keys]")).not.toBeNull();
    expect(button(t("chat-heldmessage.deliver"))).toBeUndefined();
    expect(button(t("chat-heldmessage.deny"))).toBeUndefined();
    expect(host.querySelector("[data-held-why]")?.textContent).toBe(t("chat-heldmessage.why_mismatch_unknown"));
  });

  it("reads Delivered / Not delivered once answered", () => {
    const ix = card({ deliver: "2", deny: "1", from: "Release lead" });
    expect(answerLines(ix, { option: "2" })[0].answer).toBe(t("lib-answered.held_delivered"));
    expect(answerLines(ix, { option: "1" })[0].answer).toBe(t("lib-answered.held_declined"));
  });

  // #25972: a Claude in the desktop app / an IDE extension has no readable terminal pane. The hub projects the same
  // card with a keyless held payload (no deliver/deny) and the session row carries only approve (the node grants it
  // for the confirmed held card, not terminal). The card's sole action is "Handle on the computer", which is a bare
  // dismiss: the hub hands the card back and presses no keys.
  it("for a pane-less desktop Claude shows the readonly form and dismisses to the computer", async () => {
    const readonly = card(
      { cause: "no_mode", from: "Release lead", from_runtime: "Antigravity", from_session: "agy-lead", text },
      [],
    );
    readonly.id = "scr_mac_desk-1_ro0123456789abcdef";
    readonly.machine_id = "mac";
    readonly.session_id = "desk-1";
    Object.assign(getState(), {
      sessions: {
        mac: [{
          machine_id: "mac",
          session_id: "desk-1",
          source_kind: "claude_desktop",
          status: "blocked",
          capabilities: { read: true, send: true, approve: true },
        } as Session],
      },
      interactions: [],
      answered: {},
    });
    await act(async () => root.render(<InteractionCard ix={readonly} />));
    await drawn();
    expect(host.querySelector("[data-held-no-keys]")).not.toBeNull();
    expect(button(t("chat-heldmessage.deliver"))).toBeUndefined();
    expect(button(t("chat-heldmessage.deny"))).toBeUndefined();
    expect(host.querySelector("fieldset[disabled]")).toBeNull(); // the approve capability opens the card's actions
    const computer = button(t("chat-heldmessage.computer"));
    expect(computer).toBeTruthy();
    await act(async () => computer!.click());
    await vi.waitFor(() => expect(calls.some((c) => c.body.dismiss === true)).toBe(true));
    expect(calls[calls.length - 1].path).toBe("/interactions/scr_mac_desk-1_ro0123456789abcdef/resolve");
  });
});
