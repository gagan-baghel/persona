import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it } from "vitest";
import { ActionRow } from "./ActionRow";
import { getState, reset } from "../../lib/store";
import { t } from "../../i18n";
import type { Item } from "../../lib/types";
import type { ToolStep } from "../../lib/work-groups";
import type { Interaction } from "../../lib/types";

const useItem = (): Item => ({
  id: "rm#0", seq: 1, role: "assistant", kind: "tool_use", tool_name: "Bash",
  tool_use_id: "toolu_rm", tool_input: { command: "rm /tmp/scratch.txt" },
});
const pendingRm: ToolStep = { kind: "tool", id: "rm#0", use: useItem(), result: undefined, images: [] };
const deniedResult: Item = {
  id: "rm-r#0", seq: 2, role: "user", kind: "tool_result", tool_use_id: "toolu_rm", is_error: true,
  text: "The owner rejected this tool call from the Persona app.",
};
const deniedOutcomeResult: Item = {
  id: "rm-r#1", seq: 3, role: "user", kind: "tool_result", tool_use_id: "toolu_rm", is_error: true,
  text: "denied by rule", outcome: { status: "denied" },
};
const deniedStep: ToolStep = { kind: "tool", id: "rm#0", use: useItem(), result: deniedResult, images: [] };

const card: Interaction = {
  id: "ix_rm", machine_id: "m", session_id: "s", kind: "permission", tool_name: "Bash",
  tool_use_id: "toolu_rm", tool_input: { command: "rm /tmp/scratch.txt" },
};

afterEach(() => reset());

const ranVerb = () => t("chat-actionrow.verb_run");

describe("ActionRow approval states (N13)", () => {
  it("shows waiting for approval instead of Ran/check while the card is pending", () => {
    Object.assign(getState(), { interactions: [card] });
    const html = renderToStaticMarkup(<ActionRow step={pendingRm} running={false} mid="m" sid="s" />);
    expect(html).toContain(t("chat-actionrow.status_awaiting_approval"));
    expect(html).toContain('data-action-row="Bash"');
    // The accessible name keeps the command after the state word.
    expect(html).toMatch(/aria-label="[^"]*等待批准[^"]*rm \/tmp\/scratch\.txt/);
    // The completed verb and check mark must not be presented as done.
    expect(html).not.toContain(`>${ranVerb()}<`);
  });

  it("returns to the done check once the card is gone and the call finished", () => {
    Object.assign(getState(), { interactions: [] });
    const done: ToolStep = {
      ...pendingRm,
      result: { id: "rm-r#0", seq: 2, role: "user", kind: "tool_result", tool_use_id: "toolu_rm", text: "removed" },
    };
    const html = renderToStaticMarkup(<ActionRow step={done} running={false} mid="m" sid="s" />);
    expect(html).toContain(`>${ranVerb()}<`);
    expect(html).not.toContain(t("chat-actionrow.status_awaiting_approval"));
  });

  it("shows Denied for an approval-denied error result (real receipt prefix)", () => {
    Object.assign(getState(), { interactions: [] });
    const html = renderToStaticMarkup(<ActionRow step={deniedStep} running={false} mid="m" sid="s" />);
    expect(html).toContain(t("chat-actionrow.verb_denied"));
    expect(html).not.toContain(`>${ranVerb()}<`);
  });

  it("shows Denied from the structured outcome even without a receipt prefix", () => {
    Object.assign(getState(), { interactions: [] });
    const step: ToolStep = { ...deniedStep, result: deniedOutcomeResult };
    const html = renderToStaticMarkup(<ActionRow step={step} running={false} mid="m" sid="s" />);
    expect(html).toContain(t("chat-actionrow.verb_denied"));
  });

  it("does not label a localized OS permission error as Denied", () => {
    Object.assign(getState(), { interactions: [] });
    const osError: Item = { id: "r", seq: 2, role: "user", kind: "tool_result", tool_use_id: "toolu_rm", is_error: true, text: "用户权限不足，拒绝访问该文件。" };
    const step: ToolStep = { ...deniedStep, result: osError };
    const html = renderToStaticMarkup(<ActionRow step={step} running={false} mid="m" sid="s" />);
    expect(html).not.toContain(t("chat-actionrow.verb_denied"));
  });

  it("does not mark a completed same-command duplicate as waiting", () => {
    const commandOnlyCard = { ...card, tool_use_id: undefined };
    Object.assign(getState(), { interactions: [commandOnlyCard] });
    const done: ToolStep = {
      ...pendingRm,
      result: { id: "rm-r#0", seq: 2, role: "user", kind: "tool_result", tool_use_id: "toolu_rm", text: "removed" },
    };
    const html = renderToStaticMarkup(<ActionRow step={done} running={false} mid="m" sid="s" />);
    expect(html).not.toContain(t("chat-actionrow.status_awaiting_approval"));
  });

  it("matches an id-less card to a step that has an id via command while unfinished", () => {
    const commandOnlyCard = { ...card, tool_use_id: undefined };
    Object.assign(getState(), { interactions: [commandOnlyCard] });
    const html = renderToStaticMarkup(<ActionRow step={pendingRm} running={false} mid="m" sid="s" />);
    expect(html).toContain(t("chat-actionrow.status_awaiting_approval"));
  });

  it("shows Denied (not Waiting) when the denial result arrives before the card resolves", () => {
    // The card is still in the pending store (resolution event lost/late), but the result is a denial.
    Object.assign(getState(), { interactions: [card] });
    const step: ToolStep = { ...deniedStep, result: deniedOutcomeResult };
    const html = renderToStaticMarkup(<ActionRow step={step} running={false} mid="m" sid="s" />);
    expect(html).toContain(t("chat-actionrow.verb_denied"));
    expect(html).not.toContain(t("chat-actionrow.status_awaiting_approval"));
  });

  it("does not mark a pending card from another session", () => {
    Object.assign(getState(), { interactions: [{ ...card, session_id: "other" }] });
    const html = renderToStaticMarkup(<ActionRow step={pendingRm} running={false} mid="m" sid="s" />);
    expect(html).not.toContain(t("chat-actionrow.status_awaiting_approval"));
  });
});
