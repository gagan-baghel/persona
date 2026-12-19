// Auto-allow rules (#30587): the card's "always allow" choices as words, and the rules' list and revocation. The hub
// decides which choices a card offers and makes every rule; nothing here infers eligibility.
import { t } from "../i18n";
import type { ScopedAssistantClient } from "./scoped-assistant-api";
import { whenText } from "./sent";
import type { AutoAllowOption } from "./types";

export const AUTO_ALLOW_RULES = "/connectors/sent/auto-allow-rules";

export interface AutoAllowRule {
  id: string;
  connector: string;
  action: string;
  scope: AutoAllowOption["scope"];
  duration: AutoAllowOption["duration"];
  conversation?: string;
  target?: string;
  at?: string;
  expires_at?: string;
  active: boolean;
  interaction_id?: string;
  summary?: string;
}

export const listAutoAllowRules = (client: ScopedAssistantClient, signal?: AbortSignal) =>
  client.read<{ rules: AutoAllowRule[] }>(AUTO_ALLOW_RULES, { signal, fresh: true });
export const revokeAutoAllowRule = (client: ScopedAssistantClient, id: string) =>
  client.request(`${AUTO_ALLOW_RULES}/${encodeURIComponent(id)}`, { method: "DELETE" });
export const revokeAllAutoAllowRules = (client: ScopedAssistantClient) =>
  client.request(AUTO_ALLOW_RULES, { method: "DELETE" });

/** The body an Allow with this choice sends: the hub checks it against the card's own options. */
export const autoAllowChoice = (option: AutoAllowOption) => ({ scope: option.scope, duration: option.duration });

/** The menu row's label: how long it holds. */
export function autoAllowLabel(option: AutoAllowOption): string {
  if (option.scope === "conversation") return t("chat-interactions.auto_allow_conversation");
  return t(`chat-interactions.auto_allow_target_${option.duration === "forever" ? "forever" : option.duration === "7d" ? "week" : "day"}`);
}

/** The row's sentence: what the choice covers, in plain words. */
export function autoAllowDetail(option: AutoAllowOption, tool: string): string {
  if (option.scope === "conversation") return t("chat-interactions.auto_allow_conversation_detail", { tool });
  if (option.delegated || !option.target) return t("chat-interactions.auto_allow_target_delegated_detail", { tool });
  return t("chat-interactions.auto_allow_target_detail", { tool, target: option.target });
}

/** A rule's scope line in Settings. */
export function autoAllowRuleScope(rule: AutoAllowRule): string {
  if (rule.scope === "conversation") return t("settings-sent.auto_rule_scope_conversation");
  return t("settings-sent.auto_rule_scope_target", { target: rule.target ?? "" });
}

/** A rule's duration line in Settings. */
export function autoAllowRuleDuration(rule: AutoAllowRule): string {
  if (!rule.active) return t("settings-sent.auto_rule_expired");
  if (rule.duration === "forever") return t("settings-sent.auto_rule_until_revoked");
  if (rule.duration === "conversation") return t("settings-sent.auto_rule_while_conversation");
  // In full, the way the page writes the moment the rule was made just below, in the app's language (never the browser's).
  return t("settings-sent.auto_rule_until", { when: rule.expires_at ? whenText(rule.expires_at) : "" });
}
