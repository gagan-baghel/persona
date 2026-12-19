import { lazy, Suspense, useEffect } from "react";
import { t } from "../../i18n";
import { errorText } from "../../lib/api";
import { refreshAgentsDisplay, retryAgentsDisplay, saveAgentsDisplay, useAgentsDisplay } from "../../lib/agents-display";
import { setBotmuxMode, useBotmuxMode } from "../../lib/botmux-mode";
import { href } from "../../lib/router";
import { refreshTurnChangesSetting, retryTurnChangesSetting, setTurnChangesShown, useTurnChangesSetting } from "../../lib/turn-changes-shown";
import { Spinner } from "../../ui/atoms";
import { DisclosureSection } from "../../ui/DisclosureSection";
import { ChangedFilesPreview } from "./AgentSettingPreviews";
import { CompactRowHints, Row, RowFailed, SettingsHint, Switch } from "./SettingsParts";

// Only while botmux sessions are shown, and only from a hub that has it.
const BotmuxOwnerField = lazy(() => import("./BotmuxOwnerField").then((m) => ({ default: m.BotmuxOwnerField })));
// Only from a hub that advertises the configurable Unread quiet rules.
const UnreadQuietSettings = lazy(() => import("./UnreadQuietSettings").then((m) => ({ default: m.UnreadQuietSettings })));

export function AgentsDisplayRow() {
  const { value, saving, error, change } = useAgentsDisplay();
  const botmuxMode = useBotmuxMode();
  const turnChanges = useTurnChangesSetting();
  useEffect(() => { void refreshAgentsDisplay(); void refreshTurnChangesSetting(); }, []);
  return <>
    {/* the hub's, every device's (lib/turn-changes-shown.ts); an older hub has none: off, and nothing to turn on */}
    <CompactRowHints.Provider value={false}>
      <div>
        <Row label={t("settings.turn_changes_card")} hint={t(turnChanges.unsupported ? "settings.turn_changes_card_unsupported" : "settings-agents.turn_changes_hint")} wrapHint wrapLabel anchor="turn-changes-card">
          {turnChanges.shown === null && turnChanges.error === undefined ? <Spinner /> :
            <Switch on={turnChanges.shown === true} disabled={turnChanges.saving || !turnChanges.canWrite} onChange={(on) => void setTurnChangesShown(on)} label={t("settings.turn_changes_card")} />}
        </Row>
        {turnChanges.shown !== null && <ChangedFilesPreview shown={turnChanges.shown} />}
      </div>
    </CompactRowHints.Provider>
    {turnChanges.error !== undefined && <RowFailed text={errorText(turnChanges.error)} retry={t("app.retry")} onRetry={() => void retryTurnChangesSetting()} />}
    <Row label={t("settings.show_botmux")} hint={t("settings.show_botmux_hint")} wrapHint anchor="botmux-display">
      {value ? <Switch on={value.show_botmux} disabled={saving} onChange={(on) => void saveAgentsDisplay(on)} label={t("settings.show_botmux")} /> : !error && <Spinner />}
    </Row>
    {value?.show_botmux && <Row label={t("settings.show_raw_botmux")} hint={t("settings.show_raw_botmux_hint")} wrapHint anchor="botmux-transcript-format">
      <Switch on={botmuxMode === "all"} onChange={(on) => setBotmuxMode(on ? "all" : "decode")} label={t("settings.show_raw_botmux")} />
    </Row>}
    <SettingsHint>{t("settings.show_botmux_inventory")} <a className="text-accent hover:underline" href={href({ name: "machines" })}>{t("settings.show_botmux_computers")}</a></SettingsHint>
    {value?.show_botmux && value.botmux_owner_union_id !== undefined && <DisclosureSection
      headerClassName="touch-hit flex w-full min-w-0 items-center gap-2 px-4 py-2 text-meta text-ink-2" header={t("settings.botmux_owner_details")}>
      <Suspense fallback={null}>
        <BotmuxOwnerField saved={value.botmux_owner_union_id} disabled={saving} />
      </Suspense>
    </DisclosureSection>}
    {value?.use_herdr_tab_name !== undefined && <Row label={t("settings.use_herdr_tab_name")} hint={t("settings.use_herdr_tab_name_hint")} wrapHint anchor="herdr-tab-session-name">
      <Switch on={value.use_herdr_tab_name} disabled={saving} onChange={(on) => void saveAgentsDisplay({ use_herdr_tab_name: on })} label={t("settings.use_herdr_tab_name")} />
    </Row>}
    {value?.sort_by_activity !== undefined && <Row label={t("settings.sort_by_activity")} hint={t("settings.sort_by_activity_hint")} wrapHint anchor="agents-sort-by-activity">
      <Switch on={value.sort_by_activity} disabled={saving} onChange={(on) => void saveAgentsDisplay({ sort_by_activity: on })} label={t("settings.sort_by_activity")} />
    </Row>}
    {value?.keep_seen_unread !== undefined && <Row label={t("settings.keep_seen_unread")} hint={t("settings.keep_seen_unread_hint")} wrapHint anchor="agents-keep-seen-unread">
      <Switch on={value.keep_seen_unread} disabled={saving} onChange={(on) => void saveAgentsDisplay({ keep_seen_unread: on })} label={t("settings.keep_seen_unread")} />
    </Row>}
    {value?.hide_agent_introduced_unread !== undefined && <Row label={t("settings.hide_agent_introduced_unread")} hint={t("settings.hide_agent_introduced_unread_hint")} wrapHint anchor="quiet-agent-introduced-unread">
      <Switch on={value.hide_agent_introduced_unread} disabled={saving} onChange={(on) => void saveAgentsDisplay({ hide_agent_introduced_unread: on })} label={t("settings.hide_agent_introduced_unread")} />
    </Row>}
    {value?.hide_background_unread !== undefined && <Row label={t("settings-agents.hide_background_unread")} hint={t("settings-agents.hide_background_unread_hint")} wrapLabel wrapHint anchor="quiet-background-unread">
      <Switch on={value.hide_background_unread} disabled={saving} onChange={(on) => void saveAgentsDisplay({ hide_background_unread: on })} label={t("settings-agents.hide_background_unread")} />
    </Row>}
    {value && (
      value.hide_routine_task_unread !== undefined ||
      value.unread_quiet_origins !== undefined ||
      value.unread_quiet_prefixes !== undefined ||
      value.unread_settle_hours !== undefined
    ) && <Suspense fallback={null}><UnreadQuietSettings value={value} saving={saving} /></Suspense>}
    {saving && <SettingsHint><span role="status">{change && "use_herdr_tab_name" in change ? t("settings.herdr_tab_name_saving") : change && ("hide_agent_introduced_unread" in change || "hide_background_unread" in change || "hide_routine_task_unread" in change || "unread_quiet_origins" in change || "unread_quiet_prefixes" in change || "unread_settle_hours" in change) ? t("settings.hide_agent_introduced_unread_saving") : change && "botmux_owner_union_id" in change ? t("settings.botmux_owner_saving") : change && "keep_seen_unread" in change ? t("settings.keep_seen_unread_saving") : t("settings.botmux_saving")}</span></SettingsHint>}
    {error !== undefined && <RowFailed text={errorText(error)} retry={t("app.retry")} onRetry={() => void retryAgentsDisplay()} />}
  </>;
}
