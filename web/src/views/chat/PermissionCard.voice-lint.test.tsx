// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { setConfirmationEnabled } from "../../lib/approval-confirmation";
import { loadPages } from "../../lib/lazy-page";
import { sha256HexSync } from "../../lib/sha256";
import { getState } from "../../lib/store";
import type { Interaction, Session } from "../../lib/types";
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

vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({
    matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {},
    addListener() {}, removeListener() {}, dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const DRAFT = "The rollout is ready now and I promise we will ship Friday.";

function makeLintCard(overrides: Partial<Interaction> = {}): Interaction {
  return {
    id: "p_voice_1",
    machine_id: "m",
    session_id: "s",
    kind: "permission",
    tool_name: "message_send",
    summary: "Send update to Project Alpha",
    editable_text: DRAFT,
    draft_sha256: sha256HexSync(DRAFT),
    lint_report: {
      lang: "en",
      hard_blocks: [
        {
          code: "POLARITY_FLIP",
          msg: "Polarity reversed compared to source",
          source_clause: "Rollout is not ready yet",
          out_clause: "The rollout is ready now",
        },
      ],
      soft_hints: [
        { code: "EN_MSG_FILLER", msg: "Trim unnecessary filler" },
      ],
      auto_fixes: ["cjk_latin_space", "trailing_period"],
    },
    ...overrides,
  };
}

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("en");
  apiState.calls.length = 0;
  apiState.gate = null;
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
  for (let i = 0; i < 6; i++) {
    await act(async () => { await Promise.resolve(); });
  }
};
const button = (text: string) => [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === text);
const setValue = (el: HTMLInputElement | HTMLTextAreaElement, value: string) => act(() => {
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value")!.set!.call(el, value);
  el.dispatchEvent(new Event("input", { bubbles: true }));
});

describe("PermissionCard outbound voice-gate UI", () => {
  it("renders top red hard_blocks with side-by-side clauses, hides Always allow, and blocks Allow until acknowledged", async () => {
    act(() => root.render(<InteractionCard ix={makeLintCard()} />));
    await flush();

    const alert = host.querySelector("[data-voice-lint-hard-blocks]");
    expect(alert).not.toBeNull();
    expect(alert?.textContent).toContain("Polarity reversed compared to source");
    expect(host.querySelector("[data-voice-lint-source-clause]")?.textContent).toBe("Rollout is not ready yet");
    expect(host.querySelector("[data-voice-lint-out-clause]")?.textContent).toBe("The rollout is ready now");

    // Soft hints section is present and collapsed by default (lazy body not mounted).
    const softSection = host.querySelector("[data-voice-lint-soft-hints]");
    expect(softSection).not.toBeNull();
    expect(host.querySelector("[data-voice-lint-soft-hint]")).toBeNull();

    // Always allow is hidden when hard blocks exist.
    expect(button(t("chat-interactions.always_allow"))).toBeUndefined();

    // Allow is disabled until ack checkbox is checked.
    const allowBtn = button(t("chat-interactions.allow"))!;
    expect(allowBtn.disabled).toBe(true);
    act(() => allowBtn.click());
    await flush();
    expect(apiState.calls).toEqual([]);

    // Checking ack enables Allow and submits ack_hard_blocks + canonical approved_text_sha256.
    const ack = host.querySelector<HTMLInputElement>("[data-voice-lint-ack]")!;
    act(() => ack.click());
    await flush();
    expect(allowBtn.disabled).toBe(false);

    act(() => allowBtn.click());
    await flush();
    expect(apiState.calls).toEqual([
      {
        path: "/interactions/p_voice_1/resolve",
        body: {
          allow: true,
          ack_hard_blocks: true,
          approved_text_sha256: sha256HexSync(DRAFT),
        },
      },
    ]);
  });

  it("expands collapsed soft_hints and auto_fixes disclosure when toggled", async () => {
    act(() => root.render(<InteractionCard ix={makeLintCard()} />));
    await flush();

    const toggle = host.querySelector<HTMLButtonElement>("[data-voice-lint-soft-hints] button")!;
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    act(() => toggle.click());
    await flush();

    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    expect(host.querySelector("[data-voice-lint-soft-hint='EN_MSG_FILLER']")?.textContent).toContain("Trim unnecessary filler");
    const autoFixText = host.querySelector("[data-voice-lint-auto-fixes]")?.textContent ?? "";
    expect(autoFixText).toContain("Removed extra spacing between Chinese and Latin text");
    expect(autoFixText).toContain("Trimmed trailing period on a short reply");
  });

  it("unlocks Allow on edit, attaches optional edit_reason chip, and hashes edited text", async () => {
    act(() => root.render(<InteractionCard ix={makeLintCard()} />));
    await flush();

    const allowBtn = button(t("chat-interactions.allow"))!;
    expect(allowBtn.disabled).toBe(true);

    // Edit reason chips do not appear on an unedited card.
    expect(host.querySelector("[data-edit-reason-chips]")).toBeNull();

    // Open editor and fix the draft.
    act(() => button(t("chat-interactions.edit_text"))!.click());
    await flush();
    const edited = "The rollout is not ready yet; we will share an update once checks pass.";
    setValue(host.querySelector("textarea")!, edited);
    await flush();

    // Editing unlocks Allow without checking ack and reveals optional edit_reason chips.
    expect(allowBtn.disabled).toBe(false);
    const chip = host.querySelector<HTMLButtonElement>("[data-edit-reason='fact_error']")!;
    expect(chip).not.toBeNull();
    act(() => chip.click());
    await flush();
    expect(chip.getAttribute("aria-pressed")).toBe("true");

    act(() => allowBtn.click());
    await flush();
    expect(apiState.calls).toEqual([
      {
        path: "/interactions/p_voice_1/resolve",
        body: {
          allow: true,
          edited_text: edited,
          edit_reason: "fact_error",
          approved_text_sha256: sha256HexSync(edited),
        },
      },
    ]);
  });

  it("attaches optional edit_reason chip on Deny", async () => {
    act(() => root.render(<InteractionCard ix={makeLintCard()} />));
    await flush();

    act(() => button(t("chat-interactions.deny_note"))!.click());
    await flush();
    const chip = host.querySelector<HTMLButtonElement>("[data-edit-reason='overstepped']")!;
    act(() => chip.click());
    await flush();

    act(() => button(t("chat-interactions.deny"))!.click());
    await flush();
    expect(apiState.calls).toEqual([
      {
        path: "/interactions/p_voice_1/resolve",
        body: {
          allow: false,
          message: t("chat-interactions.denied_message"),
          edit_reason: "overstepped",
        },
      },
    ]);
  });

  it("treats CRLF-normalized revert as unchanged, clears edit_reason, and re-disables Allow", async () => {
    const crlfOriginal = "Line one\r\nLine two";
    act(() => root.render(<InteractionCard ix={makeLintCard({ editable_text: crlfOriginal, draft_sha256: sha256HexSync(crlfOriginal) })} />));
    await flush();

    const allowBtn = button(t("chat-interactions.allow"))!;
    expect(allowBtn.disabled).toBe(true);

    act(() => button(t("chat-interactions.edit_text"))!.click());
    await flush();
    const area = host.querySelector("textarea")!;
    setValue(area, "Line one\nLine two updated");
    await flush();
    expect(allowBtn.disabled).toBe(false);
    const chip = host.querySelector<HTMLButtonElement>("[data-edit-reason='tone']")!;
    act(() => chip.click());
    await flush();
    expect(chip.getAttribute("aria-pressed")).toBe("true");

    // Reverting to LF-equivalent text matches the CRLF original: changed becomes false, edit_reason clears, Allow re-locks.
    setValue(area, "Line one\nLine two");
    await flush();
    expect(host.querySelector("[data-edit-reason-chips]")).toBeNull();
    expect(allowBtn.disabled).toBe(true);
  });

  it("resets stale ackHardBlocks whenever editable text changes", async () => {
    act(() => root.render(<InteractionCard ix={makeLintCard()} />));
    await flush();

    const ack = host.querySelector<HTMLInputElement>("[data-voice-lint-ack]")!;
    act(() => ack.click());
    await flush();
    expect(ack.checked).toBe(true);

    act(() => button(t("chat-interactions.edit_text"))!.click());
    await flush();
    const edited = "Updated draft after reviewing warnings.";
    setValue(host.querySelector("textarea")!, edited);
    await flush();

    // Editing resets ackHardBlocks so stale ack is never silently carried onto the new text.
    expect(ack.checked).toBe(false);
    act(() => button(t("chat-interactions.allow"))!.click());
    await flush();
    expect(apiState.calls).toEqual([
      {
        path: "/interactions/p_voice_1/resolve",
        body: {
          allow: true,
          edited_text: edited,
          approved_text_sha256: sha256HexSync(edited),
        },
      },
    ]);
  });

  it("deduplicates rapid double-clicks on Allow while async digest and request are in flight", async () => {
    let releaseGate!: () => void;
    apiState.gate = () => new Promise<void>((resolve) => { releaseGate = resolve; });

    act(() => root.render(<InteractionCard ix={makeLintCard()} />));
    await flush();

    act(() => host.querySelector<HTMLInputElement>("[data-voice-lint-ack]")!.click());
    await flush();

    const allowBtn = button(t("chat-interactions.allow"))!;
    act(() => {
      allowBtn.click();
      allowBtn.click();
    });
    await flush();
    expect(apiState.calls).toHaveLength(1);
    releaseGate();
    await flush();
  });

  it("enforces two-step RowConfirm confirmation when confirmationEnabled is true", async () => {
    setConfirmationEnabled(true);
    act(() => root.render(<InteractionCard ix={makeLintCard()} />));
    await flush();

    act(() => host.querySelector<HTMLInputElement>("[data-voice-lint-ack]")!.click());
    await flush();

    // First click opens RowConfirm without resolving yet.
    act(() => button(t("chat-interactions.allow"))!.click());
    await flush();
    expect(apiState.calls).toEqual([]);

    // Second click on confirm submits ack_hard_blocks + approved_text_sha256.
    act(() => button(t("approval-impact.confirm"))!.click());
    await flush();
    expect(apiState.calls).toEqual([
      {
        path: "/interactions/p_voice_1/resolve",
        body: {
          allow: true,
          ack_hard_blocks: true,
          approved_text_sha256: sha256HexSync(DRAFT),
        },
      },
    ]);
  });

  it("strips duplicate N-1 hard-block prefix from PermissionBody across all locales in strict mode", async () => {
    const cases = [
      {
        name: "en_current",
        prefix: "[Check before sending] 1 fact or commitment warning(s): Polarity reversed",
        rest: "Send update to Project Alpha",
      },
      {
        name: "en_alt",
        prefix: "[Pre-send check] 1 warning: Polarity reversed",
        rest: "Send update to Project Alpha",
      },
      {
        name: "zh",
        prefix: "【发送前核对】发现 1 项事实或承诺风险：可能反转极性",
        rest: "发送消息到项目群",
      },
      {
        name: "ja_current",
        prefix: "【送信前確認】事実・約束に関する警告が 1 件あります：極性の反転",
        rest: "プロジェクトへメッセージを送信",
      },
      {
        name: "ja_alt",
        prefix: "【送信前チェック】警告：極性の反転",
        rest: "プロジェクトへメッセージを送信",
      },
    ];
    for (const tc of cases) {
      act(() => root.render(<InteractionCard ix={makeLintCard({ summary: `${tc.prefix}\n\n${tc.rest}` })} />));
      await flush();

      expect(host.querySelector("[data-voice-lint-hard-blocks]")).not.toBeNull();
      const lead = host.querySelector("[data-approval-lead]");
      expect(lead?.textContent).toContain(tc.rest);
      expect(lead?.textContent).not.toContain(tc.prefix);
    }

    // Warning-only summary becomes empty so no duplicate empty lead renders.
    act(() => root.render(<InteractionCard ix={makeLintCard({ summary: "[Check before sending] 1 fact or commitment warning(s): Polarity reversed" })} />));
    await flush();
    expect(host.querySelector("[data-voice-lint-hard-blocks]")).not.toBeNull();
    expect(host.querySelector("[data-approval-lead]")).toBeNull();

    // Also strips from ApprovalDetails trusted/context summary when tool_input is present.
    act(() => root.render(
      <InteractionCard
        ix={makeLintCard({
          tool_name: "Lark",
          tool_input: { channel: "lark", chat_id: "oc_1" },
          summary: "【发送前核对】发现 1 项事实或承诺风险：可能反转极性\n\n向项目群发送一条消息",
        })}
      />,
    ));
    await flush();
    const ctx = host.querySelector("[data-approval-context]");
    expect(ctx?.textContent).toContain("向项目群发送一条消息");
    expect(ctx?.textContent).not.toContain("【发送前核对】");

    // When hard_blocks is empty, summary is never stripped.
    act(() => root.render(
      <InteractionCard
        ix={makeLintCard({
          lint_report: undefined,
          summary: "[Check before sending] literal user text",
        })}
      />,
    ));
    await flush();
    expect(host.querySelector("[data-approval-lead]")?.textContent).toContain("[Check before sending] literal user text");
  });

  it("renders advisory mode with collapsed downgraded soft hints, no checkbox, and enabled Allow", async () => {
    act(() => root.render(
      <InteractionCard
        ix={makeLintCard({
          lint_report: {
            lang: "zh",
            soft_hints: [
              { code: "ENTITY_NUM_SWAP", msg: "Possible swapped number for ClusterA: source has 2, draft has 8." },
              { code: "POLARITY_FLIP", msg: "Possible dropped negation on field." },
            ],
          },
        })}
      />,
    ));
    await flush();

    // No red hard-blocks banner and no ack checkbox.
    expect(host.querySelector("[data-voice-lint-hard-blocks]")).toBeNull();
    expect(host.querySelector("[data-voice-lint-ack]")).toBeNull();

    // Soft hints are collapsed by default.
    const softSection = host.querySelector("[data-voice-lint-soft-hints]");
    expect(softSection).not.toBeNull();
    expect(host.querySelector("[data-voice-lint-soft-hint]")).toBeNull();

    // Allow is enabled immediately without checking anything.
    const allowBtn = button(t("chat-interactions.allow"))!;
    expect(allowBtn.disabled).toBe(false);

    // Expanding shows the downgraded hints cleanly.
    const toggle = host.querySelector<HTMLButtonElement>("[data-voice-lint-soft-hints] button")!;
    act(() => toggle.click());
    await flush();
    expect(host.querySelector("[data-voice-lint-soft-hint='ENTITY_NUM_SWAP']")?.textContent).toContain("ClusterA");
    expect(host.querySelector("[data-voice-lint-soft-hint='POLARITY_FLIP']")?.textContent).toContain("dropped negation");
  });

  it("renders zero VoiceLintBanner in off mode while still submitting approved_text_sha256 silently", async () => {
    act(() => root.render(
      <InteractionCard
        ix={makeLintCard({
          lint_report: undefined,
        })}
      />,
    ));
    await flush();

    expect(host.querySelector("[data-voice-lint-banner]")).toBeNull();
    expect(host.querySelector("[data-voice-lint-hard-blocks]")).toBeNull();
    expect(host.querySelector("[data-voice-lint-soft-hints]")).toBeNull();
    expect(host.querySelector("[data-voice-lint-ack]")).toBeNull();

    const allowBtn = button(t("chat-interactions.allow"))!;
    expect(allowBtn.disabled).toBe(false);
    act(() => allowBtn.click());
    await flush();

    expect(apiState.calls).toEqual([
      {
        path: "/interactions/p_voice_1/resolve",
        body: {
          allow: true,
          approved_text_sha256: sha256HexSync(DRAFT),
        },
      },
    ]);
  });
});
