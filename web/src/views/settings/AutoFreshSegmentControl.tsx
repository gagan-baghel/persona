import { useId, useLayoutEffect, useRef, useState } from "react";
import { t } from "../../i18n";
import { api } from "../../lib/api";
import { MANAGER_HEADER } from "../../lib/manager-choice";
import { refreshAssistant } from "../../lib/store";
import type { AssistantInfo, AutoFreshSegmentSettings } from "../../lib/types";
import { Button, cx } from "../../ui/atoms";
import { CompactRowHints, Row, settingsInputClass, Switch } from "./SettingsParts";

const triggers = ["min_compactions", "max_items", "max_tokens"] as const;
const thresholds = ["idle_minutes", ...triggers] as const;
type Threshold = (typeof thresholds)[number];
type SettingPatch = Partial<Pick<AutoFreshSegmentSettings, "enabled" | Threshold>>;

type AutoFreshSegmentControlProps = {
  value: AutoFreshSegmentSettings;
  manager: string;
  disabled: boolean;
  onSaved: (value: AutoFreshSegmentSettings) => void;
};

export function AutoFreshSegmentControl(props: AutoFreshSegmentControlProps) {
  return <AutoFreshSegmentControlForManager key={props.manager} {...props} />;
}

function AutoFreshSegmentControlForManager({ value, manager, disabled, onSaved }: AutoFreshSegmentControlProps) {
  const [draft, setDraft] = useState<Partial<Record<Threshold, string>>>({});
  const [saving, setSaving] = useState<SettingPatch>();
  const [result, setResult] = useState<"saved" | "failed">();
  const mounted = useRef(false);
  useLayoutEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);
  const id = useId();
  const title = t("settings-assistantsettings.fresh_section_title");
  const enabled = saving?.enabled ?? value.enabled;
  const fields = thresholds.flatMap((field) => {
    const current = value[field];
    const max = value[`${field}_max`];
    const defaultValue = value[`${field}_default`];
    if (current === undefined || max === undefined || defaultValue === undefined) return [];
    return [{ field, current, min: field === "idle_minutes" ? value.idle_minutes_min : 0, max, defaultValue }];
  });
  const defaults: SettingPatch = {};
  const patch: SettingPatch = {};
  const invalid = new Set<Threshold>();
  for (const { field, current, min, max, defaultValue } of fields) {
    defaults[field] = defaultValue;
    const text = draft[field];
    if (text === undefined) continue;
    const number = Number(text);
    if (!text.trim() || !Number.isInteger(number) || number < min || number > max) {
      invalid.add(field);
    } else if (number !== current) {
      patch[field] = number;
    }
  }
  const changed = Object.keys(patch).length > 0;
  const allTriggersOff = triggers.every((field) => value[field] === 0);
  const showThresholds = enabled || allTriggersOff;
  const noTrigger = invalid.size === 0 && triggers.every((field) => (patch[field] ?? value[field]) === 0);
  const controlsDisabled = disabled || saving !== undefined;
  const canSave = !controlsDisabled && changed && invalid.size === 0 && (!enabled || !noTrigger);

  const save = async (next: SettingPatch) => {
    if (controlsDisabled) return;
    setResult(undefined);
    setSaving(next);
    try {
      const reply = await api<AssistantInfo>("/assistant", {
        method: "PUT", headers: { [MANAGER_HEADER]: manager }, json: { auto_fresh_segment: next },
      });
      // A submitted save belongs to the assistant that was selected when it started.
      if (!mounted.current) return;
      const confirmed = reply.auto_fresh_segment;
      if (reply.manager !== manager || !confirmed || Object.entries(next).some(([key, v]) => confirmed[key as keyof SettingPatch] !== v)) {
        throw new Error("Assistant settings reply did not confirm the update");
      }
      onSaved(confirmed);
      if (next.enabled === undefined) setDraft({});
      setResult("saved");
      void refreshAssistant().catch(() => {});
    } catch {
      if (mounted.current) setResult("failed");
    } finally {
      if (mounted.current) setSaving(undefined);
    }
  };

  return (
    <CompactRowHints.Provider value={false}>
      <Row anchor="auto-fresh-segment" label={title} hint={<span id={id}>{t("settings-assistantsettings.fresh_section_hint")}</span>} wrapLabel wrapHint>
        <Switch on={enabled} label={title} describedBy={id} disabled={controlsDisabled || (!enabled && allTriggersOff)} onChange={(on) => void save({ enabled: on })} />
      </Row>
      {showThresholds && fields.map(({ field, current, min, max }) => {
        const label = t(`settings-assistantsettings.fresh_section_${field}`);
        const hintId = `${id}-${field}`;
        const hint = invalid.has(field)
          ? t("settings-assistantsettings.fresh_section_range", { min, max })
          : t(`settings-assistantsettings.fresh_section_${field}_hint`);
        return (
          <Row key={field} label={label} hint={<span id={hintId}>{hint}</span>} wrapLabel wrapHint>
            <input
              type="number" inputMode="numeric" min={min} max={max} step={1}
              aria-label={label} aria-describedby={hintId} aria-invalid={invalid.has(field) || undefined}
              value={saving?.[field] ?? draft[field] ?? current} disabled={controlsDisabled}
              onChange={(e) => {
                setResult(undefined);
                setDraft({ ...draft, [field]: e.target.value });
              }}
              onKeyDown={(e) => { if (e.key === "Enter" && canSave) void save(patch); }}
              className={cx(settingsInputClass, "min-h-11 text-right tabular-nums", field === "max_tokens" ? "max-w-32" : "max-w-24")}
            />
          </Row>
        );
      })}
      {showThresholds && noTrigger && (
        <div role="alert" className="px-4 py-2.5 text-label text-ink-2">
          {t("settings-assistantsettings.fresh_section_threshold_required")}
        </div>
      )}
      {showThresholds && (
        <div className="flex flex-wrap justify-end gap-2 px-4 py-2.5">
          <Button className="min-h-11 whitespace-nowrap" disabled={controlsDisabled || (!changed && !invalid.size && fields.every(({ current, defaultValue }) => current === defaultValue))}
            onClick={() => void save(defaults)}>{t("settings-assistantsettings.restore_default")}</Button>
          <Button tone="primary" className="min-h-11 whitespace-nowrap" disabled={!canSave}
            onClick={() => void save(patch)}>{t("settings-configuration.save")}</Button>
        </div>
      )}
      {(saving || result) && (
        <div role={result === "failed" ? "alert" : "status"} className="px-4 py-2.5 text-label text-ink-2">
          {saving ? t("settings-configuration.saving") : result === "saved" ? t("settings-configuration.saved") : t("settings-assistantsettings.fresh_section_save_failed")}
        </div>
      )}
    </CompactRowHints.Provider>
  );
}
