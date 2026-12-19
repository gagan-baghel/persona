import { useId, useState } from "react";
import { t } from "../../i18n";
import { cx } from "../../ui/atoms";
import { Row, settingsInputClass, Switch } from "./SettingsParts";

export interface SupervisionDigestState {
  supervision_digest_enabled?: boolean;
  supervision_batch_minutes?: number;
  supervision_todo_interval_minutes?: number;
  supervision_dedup_window_minutes?: number;
}

export type SupervisionDigestPatch = {
  supervision_digest_enabled?: boolean;
  supervision_batch_minutes?: number;
  supervision_todo_interval_minutes?: number;
  supervision_dedup_window_minutes?: number;
};

const DIGEST_FIELDS = [
  ["supervision_batch_minutes", "supervision_digest_batch"],
  ["supervision_todo_interval_minutes", "supervision_digest_todo_interval"],
  ["supervision_dedup_window_minutes", "supervision_digest_dedup_window"],
] as const;

const MAX_DIGEST_MINUTES = 1440;

export function supportsSupervisionDigest<T extends SupervisionDigestState>(
  info: T | null | undefined,
): info is T & Required<SupervisionDigestState> {
  return (
    typeof info?.supervision_digest_enabled === "boolean"
    && typeof info.supervision_batch_minutes === "number"
    && typeof info.supervision_todo_interval_minutes === "number"
    && typeof info.supervision_dedup_window_minutes === "number"
  );
}

/**
 * Shared routine supervision digest editor (#24025).
 * Used by both Settings v2 (`AutomationPage`) and standalone Assistant Profile (`AssistantSettings`).
 */
export function SupervisionDigestRows({
  info,
  disabled,
  routineMessagesOff,
  onSave,
}: {
  info: SupervisionDigestState | null | undefined;
  disabled?: boolean;
  routineMessagesOff?: boolean;
  onSave: (patch: SupervisionDigestPatch) => void;
}) {
  const hintId = useId();
  if (!supportsSupervisionDigest(info)) return null;

  return (
    <>
      <Row
        label={t("settings-assistantsettings.supervision_digest")}
        hint={t(routineMessagesOff ? "settings-assistantsettings.supervision_routine_inactive_hint" : "settings-assistantsettings.supervision_digest_hint")}
        hintId={hintId}
        muted={routineMessagesOff}
        wrapHint
        wrapLabel
        anchor="supervision-digest"
      >
        <Switch
          on={info.supervision_digest_enabled === true}
          onChange={(on) => onSave({ supervision_digest_enabled: on })}
          disabled={disabled}
          className={routineMessagesOff ? "opacity-60" : undefined}
          describedBy={hintId}
          label={t("settings-assistantsettings.supervision_digest")}
        />
      </Row>
      {info.supervision_digest_enabled && DIGEST_FIELDS.map(([field, labelKey]) => {
        const label = t(`settings-assistantsettings.${labelKey}`);
        return (
          <Row
            key={field}
            label={label}
            hint={t(`settings-assistantsettings.${labelKey}_hint`)}
            wrapHint
            wrapLabel
            stackOnNarrow
            anchor={field.replaceAll("_", "-")}
          >
            <DigestMinutesField
              value={info[field] ?? 0}
              disabled={disabled}
              label={label}
              onCommit={(minutes) => onSave({ [field]: minutes })}
            />
            <span className="whitespace-nowrap">{t("settings-assistantsettings.supervision_digest_minutes")}</span>
          </Row>
        );
      })}
    </>
  );
}

function DigestMinutesField({
  value,
  disabled,
  label,
  onCommit,
}: {
  value: number;
  disabled?: boolean;
  label: string;
  onCommit: (value: number) => void;
}) {
  const [draft, setDraft] = useState(String(value));
  const [was, setWas] = useState(value);
  if (was !== value) {
    setWas(value);
    setDraft(String(value));
  }
  const commit = () => {
    const next = Number(draft);
    setDraft(String(value));
    if (draft.trim() === "" || !Number.isInteger(next) || next < 0 || next > MAX_DIGEST_MINUTES) return;
    if (next !== value) onCommit(next);
  };
  return (
    <input
      type="number"
      inputMode="numeric"
      min={0}
      max={MAX_DIGEST_MINUTES}
      step={1}
      aria-label={label}
      value={draft}
      disabled={disabled}
      onChange={(e) => setDraft(e.target.value)}
      onBlur={commit}
      onKeyDown={(e) => {
        if (e.key === "Enter") e.currentTarget.blur();
      }}
      className={cx(settingsInputClass, "max-w-20 min-h-11 shrink-0 text-right tabular-nums")}
    />
  );
}
