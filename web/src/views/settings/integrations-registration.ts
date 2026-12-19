// Search terms for the Integrations category, including the names used by older Settings pages.
import { t } from "../../i18n";
import type { LegacyIntegrationTab } from "../../lib/deep-links";
import type { SearchGroup } from "./search";

const joinPath = (...parts: string[]) => parts.join(" › ");
const joinWords = (...parts: string[]) => parts.join(" / ");

const LEGACY_TAB_COPY: Record<LegacyIntegrationTab, { labelKey: string; hintKey: string }> = {
  channels: { labelKey: "settings-nav.tab_channels", hintKey: "settings-nav.hint_channels" },
  connectors: { labelKey: "settings-nav.tab_connectors", hintKey: "settings-nav.hint_connectors" },
  sources: { labelKey: "settings-nav.tab_sources", hintKey: "settings-nav.hint_sources" },
  extensions: { labelKey: "settings-nav.tab_extensions", hintKey: "settings-nav.hint_extensions" },
};

export function integrationSearchKeywords(): string[] {
  return Object.values(LEGACY_TAB_COPY).flatMap(({ labelKey, hintKey }) => [t(labelKey), t(hintKey)]);
}

export function integrationSearchGroups(): SearchGroup[] {
  const flow = t("settings-integrations.view_sources");
  const forward = t("settings-assistantsettings.inbox_todo_forward");
  const bot = "builtin:feishu-bot";
  return [
    { tab: "integrations", group: t("settings-connectors.mail"), anchor: "mail", sub: "builtin:mail" },
    { tab: "integrations", group: t("settings-connectors.lark"), anchor: "lark-display", sub: "builtin:lark" },
    { tab: "integrations", group: t("settings-larkdisplay.title"), hint: joinWords(t("settings-larkdisplay.anti_recall"), t("settings-larkdisplay.edit_history")), anchor: "lark-display", sub: "builtin:lark" },
    { tab: "integrations", group: t("settings-feishubot.title"), hint: t("settings-integrations.feishu_bot_description"), anchor: "", sub: bot },
    { tab: "integrations", group: t("settings-larksync.title"), hint: joinWords(t("settings-larksync.add"), t("settings-larksync.schedule_label")), anchor: "", sub: bot },
    { tab: "integrations", group: t("settings-sent.entry_label"), hint: t("settings-sent.hint"), anchor: "sent", sub: "-sent" },
    { tab: "integrations", group: flow, hint: joinWords(t("settings-nav.tab_sources"), t("settings-nav.hint_sources")), anchor: "inbox-sources", sub: "-sources" },
    { tab: "integrations", group: joinPath(flow, forward), hint: t("settings-assistantsettings.inbox_todo_forward_hint"), anchor: "inbox-todo-forward", sub: "-sources:rules" },
    { tab: "integrations", group: joinPath(flow, t("external-sources.flows")), hint: joinWords(t("external-sources.section"), t("external-sources.add_binding")), anchor: "inbox-sources", sub: "-sources:rules" },
    { tab: "integrations", group: t("settings-integrations.group_extensions"), hint: t("settings-extensions.title"), anchor: "integrations" },
    { tab: "integrations", group: t("settings-extensions.secrets_title"), anchor: "integrations" },
    { tab: "integrations", group: t("settings-extensions.market_title"), anchor: "", sub: "-market" },
    { tab: "integrations", group: t("settings-extensionmarket.manage_markets"), hint: t("settings-extensionmarket.token_optional"), anchor: "", sub: "-markets" },
    ...["thread_mode", "thread_idle_hours"].map((field): SearchGroup => ({
      tab: "integrations",
      group: joinPath(t("settings-integrations.routing_title"), t(`settings-integrations.${field}_title`)),
      hint: field,
      anchor: `configuration-channel-routing-feishu-${field}`,
      sub: bot,
    })),
  ];
}
