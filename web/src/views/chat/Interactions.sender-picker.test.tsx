// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { setConfirmationEnabled } from "../../lib/approval-confirmation";
import { cardTapKey } from "../../lib/card-tap-key";
import { loadPages } from "../../lib/lazy-page";
import { getState } from "../../lib/store";
import type { Interaction, SenderOption, Session } from "../../lib/types";
import { useApprovalReview } from "./ApprovalReview";
import { InteractionCard } from "./Interactions";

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
  hint: "1 @mention cannot be linked and will be sent as plain text.",
};

const disabledBotOption: SenderOption = {
  ...botOption,
  disabled: true,
  unavailable_reason: "The bot is not in this group.",
};

const baseCard = (overrides: Partial<Interaction> = {}): Interaction => ({
  id: "p_send",
  machine_id: "m",
  session_id: "s",
  kind: "permission",
  tool_name: "message_send",
  summary: "Send message to Example Team",
  outward_write: true,
  editable_text: "Hello team",
  can_clarify: true,
  sender_options: [botOption, userOption],
  default_sender: "larkcli:bot",
  ...overrides,
});

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  calls.length = 0;
  apiState.gate = null;
  setConfirmationEnabled(true);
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
const button = (text: string) => [...host.querySelectorAll("button")].find((b) => b.textContent === text || b.textContent === `${text}Enter`);
const radios = () => [...host.querySelectorAll<HTMLButtonElement>('[role="radiogroup"] [role="radio"]')];
const radioByKey = (key: string) => host.querySelector<HTMLButtonElement>(`[role="radio"][data-sender-key="${key}"]`)!;
const cardRoot = () => host.querySelector<HTMLElement>("[data-card-keys]")!;
const setValue = (el: HTMLInputElement | HTMLTextAreaElement, value: string) => act(() => {
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value")!.set!.call(el, value);
  el.dispatchEvent(new Event("input", { bubbles: true }));
});
const keydown = (el: Element, key: string, init: KeyboardEventInit = {}) => act(() => {
  el.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...init }));
});

describe("PermissionCard in-card sender picker", () => {
  it("renders accessible radiogroup options with label, detail, DM scope cues, and hint", async () => {
    const dmCard = baseCard({
      sender_options: [
        {
          key: "larkcli:bot",
          label: "Bot",
          detail: "Bot <-> Example User",
          connector: "larkcli",
          identity: "bot",
          chat_scope: "bot_dm",
        },
        {
          key: "ext_personal:user",
          label: "Personal (Example User)",
          detail: "You <-> Example User",
          connector: "ext_personal",
          identity: "user",
          chat_scope: "owner_dm",
          hint: "Mentions will degrade to plain text.",
        },
      ],
      default_sender: "larkcli:bot",
    });

    act(() => root.render(<InteractionCard ix={dmCard} />));
    const group = host.querySelector('[role="radiogroup"]');
    expect(group).not.toBeNull();
    expect(radios()).toHaveLength(2);
    expect(radioByKey("larkcli:bot").getAttribute("aria-checked")).toBe("true");
    expect(radioByKey("ext_personal:user").getAttribute("aria-checked")).toBe("false");

    // Scope cues clearly distinguish Bot DM vs 1:1 DM as you.
    expect(radioByKey("larkcli:bot").querySelector('[data-sender-scope="bot_dm"]')?.textContent)
      .toBe(t("chat-interactions.outbound_scope_bot_dm"));
    expect(radioByKey("ext_personal:user").querySelector('[data-sender-scope="owner_dm"]')?.textContent)
      .toBe(t("chat-interactions.outbound_scope_owner_dm"));
    expect(radioByKey("larkcli:bot").textContent).toContain("Bot <-> Example User");
    expect(host.querySelector("[data-sender-hint]")).toBeNull();

    // Selecting the option with a hint displays the hint cleanly.
    act(() => radioByKey("ext_personal:user").click());
    await flush();
    expect(radioByKey("ext_personal:user").getAttribute("aria-checked")).toBe("true");
    expect(host.querySelector("[data-sender-hint]")?.textContent).toBe("Mentions will degrade to plain text.");
  });

  it("blocks Allow and Enter on a disabled default until the owner explicitly picks an enabled sender", async () => {
    setConfirmationEnabled(false);
    const ix = baseCard({
      sender_options: [disabledBotOption, userOption],
      default_sender: "larkcli:bot",
    });

    act(() => root.render(<InteractionCard ix={ix} />));
    expect(radioByKey("larkcli:bot").getAttribute("aria-checked")).toBe("true");
    expect(radioByKey("larkcli:bot").getAttribute("aria-disabled")).toBe("true");
    expect(radioByKey("ext_personal:user").getAttribute("aria-checked")).toBe("false");
    expect(host.querySelector("[data-sender-unavailable-reason]")?.textContent).toBe("The bot is not in this group.");
    expect(host.querySelector("[data-sender-status]")?.textContent).toContain(t("chat-interactions.outbound_sender_pick_available"));

    const allowBtn = button(t("chat-interactions.allow"))!;
    expect(allowBtn.disabled).toBe(true);
    act(() => cardRoot().focus());
    expect(host.querySelector("[data-card-actions] kbd")).toBeNull();
    keydown(cardRoot(), "Enter");
    await flush();
    expect(calls).toEqual([]);

    // Explicitly choosing the enabled option unlocks Allow and Enter.
    act(() => radioByKey("ext_personal:user").click());
    await flush();
    expect(host.querySelector("[data-sender-unavailable-reason]")).toBeNull();
    expect(button(t("chat-interactions.allow"))!.disabled).toBe(false);
    act(() => cardRoot().focus());
    expect(host.querySelector("[data-card-actions] kbd")).not.toBeNull();
    keydown(cardRoot(), "Enter");
    await flush();
    expect(calls).toEqual([{ path: "/interactions/p_send/resolve", body: { allow: true, selected_sender: "ext_personal:user" } }]);
  });

  it("never auto-selects a personal user option when default_sender is empty or unmatched", async () => {
    setConfirmationEnabled(false);
    for (const default_sender of ["", undefined, "missing:key"]) {
      calls.length = 0;
      const ix = baseCard({
        sender_options: [userOption],
        default_sender,
      });
      act(() => root.render(<InteractionCard ix={ix} />));
      expect(radios().every((r) => r.getAttribute("aria-checked") === "false")).toBe(true);
      expect(radios()[0].tabIndex).toBe(0);
      expect(host.querySelector("[data-sender-status]")?.textContent).toBe(t("chat-interactions.outbound_sender_pick_required"));
      expect(button(t("chat-interactions.allow"))!.disabled).toBe(true);

      act(() => cardRoot().focus());
      keydown(cardRoot(), "Enter");
      await flush();
      expect(calls).toEqual([]);

      // Keyboard navigation inside the radiogroup selects the option and moves focus.
      act(() => radios()[0].focus());
      keydown(radios()[0], "ArrowDown");
      await flush();
      expect(radioByKey("ext_personal:user").getAttribute("aria-checked")).toBe("true");
      expect(document.activeElement).toBe(radioByKey("ext_personal:user"));
      expect(button(t("chat-interactions.allow"))!.disabled).toBe(false);

      act(() => root.render(null));
    }
  });

  it("shows unavailable_reason when clicking a disabled option and keeps Deny, Clarify, and Dismiss active", async () => {
    setConfirmationEnabled(false);
    const ix = baseCard({
      sender_options: [disabledBotOption, userOption],
      default_sender: "ext_personal:user",
    });

    act(() => root.render(<InteractionCard ix={ix} />));
    expect(button(t("chat-interactions.allow"))!.disabled).toBe(false);

    // Clicking the disabled option shows why it cannot be used and disables Allow/Enter.
    act(() => radioByKey("larkcli:bot").click());
    await flush();
    expect(radioByKey("larkcli:bot").getAttribute("aria-checked")).toBe("true");
    expect(host.querySelector("[data-sender-unavailable-reason]")?.textContent).toBe("The bot is not in this group.");
    expect(button(t("chat-interactions.allow"))!.disabled).toBe(true);
    act(() => cardRoot().focus());
    keydown(cardRoot(), "Enter");
    await flush();
    expect(calls).toEqual([]);

    // Clarify still opens cleanly while a disabled sender is selected.
    const clarifyBtn = button(t("chat-interactions.have_question"))!;
    expect(clarifyBtn.disabled).toBe(false);
    act(() => clarifyBtn.click());
    await flush();
    expect(host.querySelector("[data-approval-question]")).not.toBeNull();

    // Deny never includes selected_sender.
    act(() => button(t("chat-interactions.deny"))!.click());
    await flush();
    expect(calls).toEqual([{ path: "/interactions/p_send/resolve", body: { allow: false, message: t("chat-interactions.denied_message") } }]);

    // Dismiss never includes selected_sender.
    calls.length = 0;
    const dismissBtn = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("chat-interactions.hand_back")}"]`)!;
    act(() => dismissBtn.click());
    await flush();
    expect(calls).toEqual([{ path: "/interactions/p_send/resolve", body: { dismiss: true } }]);
  });

  it("shows none-available guidance when every sender option is disabled", () => {
    const ix = baseCard({
      sender_options: [
        disabledBotOption,
        { ...userOption, disabled: true, unavailable_reason: "Sign in required." },
      ],
      default_sender: "larkcli:bot",
    });

    act(() => root.render(<InteractionCard ix={ix} />));
    expect(host.querySelector("[data-sender-unavailable-reason]")?.textContent).toBe("The bot is not in this group.");
    expect(host.querySelector("[data-sender-status]")?.textContent).toContain(t("chat-interactions.outbound_sender_none_available"));
    expect(button(t("chat-interactions.allow"))!.disabled).toBe(true);
    expect(button(t("chat-interactions.deny"))!.disabled).toBe(false);
  });

  it("cancels an active RowConfirm immediately when switching sender by click or keyboard", async () => {
    const ix = baseCard();
    act(() => root.render(<InteractionCard ix={ix} />));

    // Open RowConfirm under Bot.
    act(() => button(t("chat-interactions.allow"))!.click());
    expect(button(t("approval-impact.confirm"))).toBeDefined();

    // Switching sender to Personal cancels RowConfirm immediately.
    act(() => radioByKey("ext_personal:user").click());
    await flush();
    expect(button(t("approval-impact.confirm"))).toBeUndefined();
    expect(calls).toEqual([]);

    // Switching back to Bot does NOT reopen RowConfirm.
    act(() => radioByKey("larkcli:bot").click());
    await flush();
    expect(button(t("approval-impact.confirm"))).toBeUndefined();

    // Open RowConfirm again, then move selection via ArrowDown -> RowConfirm cancels immediately.
    act(() => button(t("chat-interactions.allow"))!.click());
    expect(button(t("approval-impact.confirm"))).toBeDefined();
    act(() => radioByKey("larkcli:bot").focus());
    keydown(radioByKey("larkcli:bot"), "ArrowDown");
    await flush();
    expect(radioByKey("ext_personal:user").getAttribute("aria-checked")).toBe("true");
    expect(button(t("approval-impact.confirm"))).toBeUndefined();

    // Now deliberately Allow + Confirm under Personal.
    act(() => button(t("chat-interactions.allow"))!.click());
    act(() => button(t("approval-impact.confirm"))!.click());
    await flush();
    expect(calls).toEqual([{ path: "/interactions/p_send/resolve", body: { allow: true, selected_sender: "ext_personal:user" } }]);
  });

  it("submits edited_text together with selected_sender on Allow and omits edited_text when unchanged", async () => {
    const ix = baseCard();
    act(() => root.render(<InteractionCard ix={ix} />));

    act(() => radioByKey("ext_personal:user").click());
    act(() => button(t("chat-interactions.edit_text"))!.click());
    await flush();
    setValue(host.querySelector("textarea")!, "Updated outbound copy");
    await flush();

    act(() => button(t("chat-interactions.allow"))!.click());
    act(() => button(t("approval-impact.confirm"))!.click());
    await flush();
    expect(calls).toEqual([
      {
        path: "/interactions/p_send/resolve",
        body: { allow: true, edited_text: "Updated outbound copy", selected_sender: "ext_personal:user" },
      },
    ]);

    // Whitespace-only edited text still disables Allow even with a valid sender selected.
    setValue(host.querySelector("textarea")!, "   \n ");
    await flush();
    expect(button(t("chat-interactions.allow"))!.disabled).toBe(true);
  });

  it("stays orthogonal to the #18612 deny-note guard and never sends selected_sender on deny", async () => {
    setConfirmationEnabled(false);
    const ix = baseCard();
    act(() => root.render(<InteractionCard ix={ix} />));

    act(() => radioByKey("ext_personal:user").click());
    act(() => button(t("chat-interactions.edit_text"))!.click());
    act(() => button(t("chat-interactions.deny_note"))!.click());
    await flush();

    setValue(host.querySelector("textarea")!, "Edited body");
    setValue(host.querySelector<HTMLInputElement>("input")!, "Wrong channel");
    await flush();

    expect(button(t("chat-interactions.allow"))!.disabled).toBe(true);
    expect(button(t("chat-interactions.reason_deny_submit"))!.className).toContain("bg-ink");

    act(() => cardRoot().focus());
    keydown(cardRoot(), "Enter");
    await flush();
    expect(calls).toEqual([]);

    // Inline deny with note sends only allow:false + message (no selected_sender / edited_text).
    act(() => button(t("chat-interactions.reason_deny_submit"))!.click());
    await flush();
    expect(calls).toEqual([{ path: "/interactions/p_send/resolve", body: { allow: false, message: "Wrong channel" } }]);

    // Clearing the deny note preserves BOTH selected sender and edited text.
    calls.length = 0;
    act(() => button(t("chat-interactions.clear_deny_note"))!.click());
    await flush();
    expect(radioByKey("ext_personal:user").getAttribute("aria-checked")).toBe("true");
    expect(button(t("chat-interactions.allow"))!.disabled).toBe(false);
    act(() => button(t("chat-interactions.allow"))!.click());
    await flush();
    expect(calls).toEqual([
      {
        path: "/interactions/p_send/resolve",
        body: { allow: true, edited_text: "Edited body", selected_sender: "ext_personal:user" },
      },
    ]);
  });

  it("never shows Always allow or alwaysScope when sender_options are present", () => {
    setConfirmationEnabled(false);
    const ix = baseCard({
      outward_write: undefined,
      editable_text: undefined,
      always_honored: true,
      always_label: "Send in this chat",
    });

    act(() => root.render(<InteractionCard ix={ix} />));
    expect(button(t("chat-interactions.always_allow"))).toBeUndefined();
    expect(host.textContent).not.toContain("Send in this chat");
  });

  it("preserves explicit user selection across unrelated re-renders and resets when ix or options change", async () => {
    const ix = baseCard();
    act(() => root.render(<InteractionCard ix={ix} />));

    act(() => radioByKey("ext_personal:user").click());
    await flush();
    expect(radioByKey("ext_personal:user").getAttribute("aria-checked")).toBe("true");

    // Unrelated re-render with fresh object/array references and identical option values keeps user selection.
    const cloned = baseCard({
      sender_options: [{ ...botOption }, { ...userOption }],
      summary: "Updated summary",
    });
    act(() => root.render(<InteractionCard ix={cloned} />));
    expect(radioByKey("ext_personal:user").getAttribute("aria-checked")).toBe("true");

    // Changing option availability resets cleanly to default_sender.
    const updated = baseCard({
      sender_options: [botOption, { ...userOption, disabled: true, unavailable_reason: "Disconnected" }],
    });
    act(() => root.render(<InteractionCard ix={updated} />));
    await flush();
    expect(radioByKey("larkcli:bot").getAttribute("aria-checked")).toBe("true");

    // Returning to the original options snapshot (R1 -> R2 -> R1 jitter) must NEVER resurrect the prior user pick.
    act(() => root.render(<InteractionCard ix={baseCard()} />));
    await flush();
    expect(radioByKey("larkcli:bot").getAttribute("aria-checked")).toBe("true");
    expect(radioByKey("ext_personal:user").getAttribute("aria-checked")).toBe("false");

    // Switching to another interaction id resets cleanly.
    act(() => radioByKey("ext_personal:user").click());
    act(() => root.render(<InteractionCard ix={baseCard({ id: "p_send_2" })} />));
    await flush();
    expect(radioByKey("larkcli:bot").getAttribute("aria-checked")).toBe("true");
  });

  it("rejects a malformed option with an empty key when default_sender is empty", async () => {
    setConfirmationEnabled(false);
    const malformed = baseCard({
      sender_options: [
        { key: "", label: "Malformed", connector: "ext_personal", identity: "user" },
        userOption,
      ],
      default_sender: "",
    });
    act(() => root.render(<InteractionCard ix={malformed} />));
    expect(radios().every((r) => r.getAttribute("aria-checked") === "false")).toBe(true);
    expect(button(t("chat-interactions.allow"))!.disabled).toBe(true);

    // Clicking the empty-key option must neither check it nor enable Allow.
    act(() => radios()[0].click());
    await flush();
    expect(radios().every((r) => r.getAttribute("aria-checked") === "false")).toBe(true);
    expect(button(t("chat-interactions.allow"))!.disabled).toBe(true);

    // Picking the valid option works normally.
    act(() => radioByKey("ext_personal:user").click());
    await flush();
    expect(radioByKey("ext_personal:user").getAttribute("aria-checked")).toBe("true");
    expect(button(t("chat-interactions.allow"))!.disabled).toBe(false);
  });

  it("keeps Enter on a focused radio button scoped to the radio instead of triggering card Allow", async () => {
    setConfirmationEnabled(false);
    const ix = baseCard();
    act(() => root.render(<InteractionCard ix={ix} />));

    const radio = radioByKey("ext_personal:user");
    act(() => radio.focus());
    keydown(radio, "Enter");
    await flush();
    expect(calls).toEqual([]);
  });

  it("locks the sender picker fieldset while submission is in flight", async () => {
    setConfirmationEnabled(false);
    let release!: () => void;
    apiState.gate = () => new Promise<void>((resolve) => { release = resolve; });

    const ix = baseCard();
    act(() => root.render(<InteractionCard ix={ix} />));
    act(() => button(t("chat-interactions.allow"))!.click());

    const fieldset = host.querySelector<HTMLFieldSetElement>("[data-permission-sender]")!;
    expect(fieldset.disabled).toBe(true);

    release();
    await flush();
    expect(fieldset.disabled).toBe(false);
  });

  it("maintains ApprovalReview and cardTapKey parity for sender_options cards", async () => {
    const senderOnlyIx: Interaction = {
      id: "p_review",
      machine_id: "m",
      session_id: "s",
      kind: "permission",
      tool_name: "custom_outbound",
      sender_options: [botOption, userOption],
      default_sender: "larkcli:bot",
    };

    // cardTapKey changes on default_sender or option key/disabled changes, not on identical re-renders.
    expect(cardTapKey(senderOnlyIx)).toBe(cardTapKey({ ...senderOnlyIx, sender_options: [{ ...botOption }, { ...userOption }] }));
    expect(cardTapKey(senderOnlyIx)).not.toBe(cardTapKey({ ...senderOnlyIx, default_sender: "ext_personal:user" }));
    expect(cardTapKey(senderOnlyIx)).not.toBe(cardTapKey({ ...senderOnlyIx, sender_options: [disabledBotOption, userOption] }));

    let latest!: ReturnType<typeof useApprovalReview>;
    function Harness({ ix, selected }: { ix: Interaction; selected?: string }) {
      latest = useApprovalReview(ix, selected);
      return null;
    }

    act(() => root.render(<Harness ix={senderOnlyIx} selected="larkcli:bot" />));
    expect(latest.impact).toBe("send");
    expect(latest.choice).toBeNull();

    act(() => {
      expect(latest.request("allow")).toBe(true);
    });
    expect(latest.choice).toBe("allow");

    // Changing selected sender invalidates confirmation immediately and clears pending state.
    act(() => root.render(<Harness ix={senderOnlyIx} selected="ext_personal:user" />));
    await flush();
    expect(latest.choice).toBeNull();

    // Switching back does not resurrect the invalidated confirmation.
    act(() => root.render(<Harness ix={senderOnlyIx} selected="larkcli:bot" />));
    await flush();
    expect(latest.choice).toBeNull();

    // Refreshing sender_options in place invalidates confirmation too.
    act(() => {
      expect(latest.request("allow")).toBe(true);
    });
    expect(latest.choice).toBe("allow");
    act(() => root.render(<Harness ix={{ ...senderOnlyIx, sender_options: [disabledBotOption, userOption] }} selected="larkcli:bot" />));
    await flush();
    expect(latest.choice).toBeNull();
  });

  it("renders larkcli plain-text mention hint alongside user-identity warning without obscuring it and preserves edited mentions", async () => {
    setConfirmationEnabled(true);
    const larkCLIUserWithHint = {
      key: "larkcli:user",
      label: "Me (lark-cli)",
      detail: "Group: Release Sync",
      connector: "larkcli",
      identity: "user" as const,
      chat_scope: "owner_dm" as const,
      hint: "Sent as plain text via lark-cli (no real mention): @Alice Chen.",
    };
    const larkUser = {
      key: "lark:acct:1:user",
      label: "Me (Alice)",
      detail: "Group: Release Sync",
      connector: "lark",
      identity: "user" as const,
      chat_scope: "owner_dm" as const,
    };
    const ix = baseCard({
      summary: "Send this message?\nPlain-text @ (no real mention): @Alice Chen\nMessage text:\n@Alice Chen please review",
      editable_text: "@Alice Chen please review",
      sender_options: [larkCLIUserWithHint, larkUser],
      default_sender: "larkcli:user",
    });

    act(() => root.render(<InteractionCard ix={ix} />));
    await flush();

    // Hint is shown prominently in [data-sender-hint] AND does not obscure either owner_dm scope cue or the ApprovalImpactLine warning.
    const hintEl = host.querySelector("[data-sender-hint]");
    expect(hintEl?.textContent).toBe(larkCLIUserWithHint.hint);
    expect(radioByKey("larkcli:user").querySelector('[data-sender-scope="owner_dm"]')?.textContent)
      .toBe(t("chat-interactions.outbound_scope_owner_dm"));
    expect(host.querySelector('p[role="status"]')?.textContent).toContain(t("approval-impact.send"));
    expect(host.textContent).toContain("Plain-text @ (no real mention): @Alice Chen");

    // Open the progressive-disclosure editor, edit the body while keeping @Alice Chen, and confirm Allow.
    act(() => button(t("chat-interactions.edit_text"))!.click());
    await flush();
    const editor = host.querySelector<HTMLTextAreaElement>("textarea")!;
    expect(editor).not.toBeNull();
    setValue(editor, "请@Alice Chen今天确认一下");
    await flush();

    act(() => button(t("chat-interactions.allow"))!.click());
    act(() => button(t("approval-impact.confirm"))!.click());
    await flush();
    expect(calls).toEqual([
      {
        path: `/interactions/${ix.id}/resolve`,
        body: { allow: true, edited_text: "请@Alice Chen今天确认一下", selected_sender: "larkcli:user" },
      },
    ]);
  });
});
