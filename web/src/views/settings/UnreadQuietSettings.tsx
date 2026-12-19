import { useState, type FormEvent } from "react";
import { t } from "../../i18n";
import { saveAgentsDisplay, type AgentsDisplay } from "../../lib/agents-display";
import { Button } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { Row, settingsFieldClass, settingsInputClass, Switch } from "./SettingsParts";

const QUIET_ORIGINS = ["lark_agent", "extension", "channel"] as const;
const SETTLE_PRESETS = [0, 24, 48, 72, 168] as const;
const MAX_PREFIXES = 20;
const MAX_PREFIX_CHARS = 64;

export function UnreadQuietSettings({ value, saving }: { value: AgentsDisplay; saving: boolean }) {
  const [draftPrefix, setDraftPrefix] = useState("");
  const origins = value.unread_quiet_origins;
  const prefixes = value.unread_quiet_prefixes;
  const settleHours = value.unread_settle_hours;

  const toggleOrigin = (origin: string) => {
    if (!origins || saving) return;
    const next = origins.includes(origin) ? origins.filter((item) => item !== origin) : [...origins, origin];
    void saveAgentsDisplay({ unread_quiet_origins: next });
  };

  const trimmedDraft = draftPrefix.trim();
  const canAddPrefix = Boolean(
    prefixes &&
      !saving &&
      trimmedDraft.length > 0 &&
      !/\p{Cc}/u.test(trimmedDraft) &&
      [...trimmedDraft].length <= MAX_PREFIX_CHARS &&
      prefixes.length < MAX_PREFIXES &&
      !prefixes.includes(trimmedDraft),
  );

  const addPrefix = async (e: FormEvent) => {
    e.preventDefault();
    if (!prefixes || !canAddPrefix) return;
    const ok = await saveAgentsDisplay({ unread_quiet_prefixes: [...prefixes, trimmedDraft] });
    if (ok) setDraftPrefix("");
  };

  const removePrefix = (target: string) => {
    if (!prefixes || saving) return;
    void saveAgentsDisplay({ unread_quiet_prefixes: prefixes.filter((item) => item !== target) });
  };

  return (
    <>
      {value.hide_routine_task_unread !== undefined && (
        <Row
          label={t("settings-agents.hide_routine_task_unread")}
          hint={t("settings-agents.hide_routine_task_unread_hint")}
          wrapLabel
          wrapHint
          anchor="quiet-routine-task-unread"
        >
          <Switch
            on={value.hide_routine_task_unread}
            disabled={saving}
            onChange={(on) => void saveAgentsDisplay({ hide_routine_task_unread: on })}
            label={t("settings-agents.hide_routine_task_unread")}
          />
        </Row>
      )}
      {origins !== undefined && (
        <Row
          label={t("settings-agents.unread_quiet_origins")}
          hint={t("settings-agents.unread_quiet_origins_hint")}
          wrapLabel
          wrapHint
          anchor="quiet-unread-origins"
        >
          <div className="flex flex-wrap justify-end gap-2">
            {QUIET_ORIGINS.map((origin) => {
              const checked = origins.includes(origin);
              return (
                <label
                  key={origin}
                  className="touch-hit inline-flex cursor-pointer items-center gap-1.5 rounded-control border border-line bg-field px-2.5 py-1 text-meta text-ink select-none has-[:disabled]:opacity-60"
                >
                  <input
                    type="checkbox"
                    checked={checked}
                    disabled={saving}
                    onChange={() => toggleOrigin(origin)}
                    className="size-3.5 accent-[var(--accent)]"
                  />
                  <span>{t(`settings-agents.unread_quiet_origin_${origin}`)}</span>
                </label>
              );
            })}
          </div>
        </Row>
      )}
      {prefixes !== undefined && (
        <div data-settings-row="quiet-unread-prefixes" className="px-4 py-3">
          <div className="min-w-0">
            <div className="text-body font-medium text-ink">{t("settings-agents.unread_quiet_prefixes")}</div>
            <p className="mt-0.5 text-meta leading-relaxed text-ink-3">{t("settings-agents.unread_quiet_prefixes_hint")}</p>
          </div>
          {prefixes.length > 0 ? (
            <div className="mt-2.5 flex flex-wrap gap-1.5" role="list">
              {prefixes.map((prefix) => (
                <span
                  key={prefix}
                  role="listitem"
                  className="inline-flex max-w-full items-center gap-1 rounded-control border border-line bg-field pl-2.5 pr-1 py-0.5 text-meta text-ink"
                >
                  <span className="truncate font-mono text-xs">{prefix}</span>
                  <button
                    type="button"
                    disabled={saving}
                    aria-label={t("settings-agents.unread_quiet_prefixes_remove", { prefix })}
                    onClick={() => removePrefix(prefix)}
                    className="touch-hit inline-flex size-5 shrink-0 items-center justify-center rounded-control text-ink-3 hover:bg-hover hover:text-ink disabled:opacity-50"
                  >
                    <Icon name="x" size={11} stroke={2.2} />
                  </button>
                </span>
              ))}
            </div>
          ) : (
            <p className="mt-2 text-meta text-ink-3">{t("settings-agents.unread_quiet_prefixes_empty")}</p>
          )}
          <form onSubmit={addPrefix} className="mt-2.5 flex items-center gap-2">
            <input
              type="text"
              value={draftPrefix}
              disabled={saving || prefixes.length >= MAX_PREFIXES}
              onChange={(e) => setDraftPrefix(e.target.value)}
              placeholder={t("settings-agents.unread_quiet_prefixes_placeholder")}
              aria-label={t("settings-agents.unread_quiet_prefixes")}
              className={settingsInputClass}
            />
            <Button type="submit" size="sm" disabled={!canAddPrefix}>
              {t("settings-agents.unread_quiet_prefixes_add")}
            </Button>
          </form>
        </div>
      )}
      {settleHours !== undefined && (
        <Row
          label={t("settings-agents.unread_settle_hours")}
          hint={t("settings-agents.unread_settle_hours_hint")}
          wrapLabel
          wrapHint
          anchor="quiet-unread-settle-hours"
        >
          <select
            aria-label={t("settings-agents.unread_settle_hours")}
            value={String(settleHours)}
            disabled={saving}
            onChange={(e) => void saveAgentsDisplay({ unread_settle_hours: Number(e.target.value) })}
            className={settingsFieldClass}
          >
            {SETTLE_PRESETS.map((hours) => (
              <option key={hours} value={String(hours)}>
                {hours === 0 ? t("settings-agents.unread_settle_off") : t(`settings-agents.unread_settle_${hours}h`)}
              </option>
            ))}
            {!SETTLE_PRESETS.includes(settleHours as (typeof SETTLE_PRESETS)[number]) && (
              <option value={String(settleHours)}>
                {t("settings-agents.unread_settle_custom", { hours: settleHours })}
              </option>
            )}
          </select>
        </Row>
      )}
    </>
  );
}
