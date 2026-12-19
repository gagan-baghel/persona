import { describe, expect, it } from "vitest";
import { t } from "../i18n";
import { autoAllowChoice, autoAllowDetail, autoAllowLabel, autoAllowRuleDuration, autoAllowRuleScope, type AutoAllowRule } from "./auto-allow";
import { whenText } from "./sent";

const rule = (over: Partial<AutoAllowRule>): AutoAllowRule => ({
  id: "cr_1", connector: "ext", action: "ext_update", scope: "conversation", duration: "conversation", active: true, ...over,
});

describe("auto-allow words", () => {
  it("labels each choice by how long and where it holds", () => {
    expect(autoAllowLabel({ scope: "conversation", duration: "conversation" })).toBe(t("chat-interactions.auto_allow_conversation"));
    expect(autoAllowLabel({ scope: "tool_target", duration: "24h" })).toBe(t("chat-interactions.auto_allow_target_day"));
    expect(autoAllowLabel({ scope: "tool_target", duration: "7d" })).toBe(t("chat-interactions.auto_allow_target_week"));
    expect(autoAllowLabel({ scope: "tool_target", duration: "forever" })).toBe(t("chat-interactions.auto_allow_target_forever"));
  });

  it("says what a choice covers, naming the target the hub pinned", () => {
    expect(autoAllowDetail({ scope: "tool_target", duration: "24h", target: "account_id=a1" }, "Update"))
      .toBe(t("chat-interactions.auto_allow_target_detail", { tool: "Update", target: "account_id=a1" }));
    expect(autoAllowDetail({ scope: "tool_target", duration: "24h", delegated: true }, "Resolve"))
      .toBe(t("chat-interactions.auto_allow_target_delegated_detail", { tool: "Resolve" }));
    expect(autoAllowDetail({ scope: "conversation", duration: "conversation" }, "Update"))
      .toBe(t("chat-interactions.auto_allow_conversation_detail", { tool: "Update" }));
  });

  it("sends only the scope and duration back", () => {
    expect(autoAllowChoice({ scope: "tool_target", duration: "7d", target: "account_id=a1", delegated: true })).toEqual({ scope: "tool_target", duration: "7d" });
  });

  it("describes a rule's scope and lifetime for Settings", () => {
    expect(autoAllowRuleScope(rule({}))).toBe(t("settings-sent.auto_rule_scope_conversation"));
    expect(autoAllowRuleScope(rule({ scope: "tool_target", target: "account_id=a1" }))).toBe(t("settings-sent.auto_rule_scope_target", { target: "account_id=a1" }));
    expect(autoAllowRuleDuration(rule({ duration: "forever" }))).toBe(t("settings-sent.auto_rule_until_revoked"));
    expect(autoAllowRuleDuration(rule({}))).toBe(t("settings-sent.auto_rule_while_conversation"));
    expect(autoAllowRuleDuration(rule({ active: false, duration: "forever" }))).toBe(t("settings-sent.auto_rule_expired"));
    const expires = "2026-12-14T01:30:00Z";
    expect(autoAllowRuleDuration(rule({ scope: "tool_target", duration: "24h", expires_at: expires })))
      .toBe(t("settings-sent.auto_rule_until", { when: whenText(expires) }));
  });
});
