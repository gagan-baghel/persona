import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { currentLanguage, t } from "../../i18n";
import { errorText } from "../../lib/api";
import { Button } from "../../ui/atoms";
import { Group, Row, settingsFieldClass, SettingsHint, Switch } from "./SettingsParts";
import { SettingsChapter } from "./SettingsToc";

// Match assistant/{profile,profile_write,idle_compact_settings,main_compact_window}.go and
// assistantwire/idle_compaction.go. The Hub validates writes and owns the effective policy.
const IDLE_MINUTES = { min: 1, max: 1_440 };
const IDLE_TOKENS = { min: 10_000, max: 10_000_000 };
const NUMBERS = {
  main_compact_window: { defaultValue: 400_000, min: 100_000, max: 10_000_000, range: "range_main" },
  idle_auto_compact_minutes: { defaultValue: 30, ...IDLE_MINUTES, range: "range_minutes" },
  idle_auto_compact_tokens: { defaultValue: 300_000, ...IDLE_TOKENS, range: "range_tokens" },
  agy_idle_auto_compact_minutes: { defaultValue: 10, ...IDLE_MINUTES, range: "range_minutes" },
  agy_idle_auto_compact_tokens: { defaultValue: 200_000, ...IDLE_TOKENS, range: "range_tokens" },
  idle_release_minutes: { defaultValue: 20, min: 5, max: 55, range: "range_minutes" },
};
type NumberField = keyof typeof NUMBERS;
const NUMBER_FIELDS = Object.keys(NUMBERS) as NumberField[];
const IDLE_FIELDS = {
  idle_auto_compact: { minutes: "idle_auto_compact_minutes", tokens: "idle_auto_compact_tokens" },
  agy_idle_auto_compact: { minutes: "agy_idle_auto_compact_minutes", tokens: "agy_idle_auto_compact_tokens" },
} as const;
type ToggleField = keyof typeof IDLE_FIELDS;
const TOGGLE_FIELDS = Object.keys(IDLE_FIELDS) as ToggleField[];
export type AutoCompactProfile = Partial<Record<NumberField, number> & Record<ToggleField, boolean>>;
type Draft = Partial<Record<NumberField, string> & Record<ToggleField, boolean>>;
type Feedback = { kind: "idle" | "saving" | "saved" } | { kind: "error"; text: string };

function NumericSetting({ field, label, value, invalid, disabled, onChange }: {
  field: NumberField; label: string; value: string; invalid: boolean; disabled: boolean; onChange: (value: string) => void;
}) {
  const hintId = useId();
  const { min, max, range } = NUMBERS[field];
  const locale = currentLanguage();
  const hint = t(`settings-autocompact.${range}`, { min: min.toLocaleString(locale), max: max.toLocaleString(locale) });
  return (
    <Row label={<span className="whitespace-normal">{label}</span>} wrapHint hint={
      <span id={hintId} className={invalid ? "text-red" : undefined}>
        {invalid ? t("settings-autocompact.number_invalid", { range: hint }) : hint}
      </span>
    }>
      <input type="number" inputMode="numeric" step={1} min={field === "main_compact_window" ? 0 : min} max={max}
        className={`w-28 ${settingsFieldClass}`} aria-label={label} aria-describedby={hintId} aria-invalid={invalid || undefined}
        value={value} disabled={disabled} onChange={(event) => onChange(event.target.value)} />
    </Row>
  );
}

export function AutoCompactSettings({ profile, readOnly, onSave }: {
  profile: AutoCompactProfile;
  readOnly: boolean;
  onSave: (patch: AutoCompactProfile) => Promise<AutoCompactProfile>;
}) {
  const [draft, setDraft] = useState<Draft>({});
  const [feedback, setFeedback] = useState<Feedback>({ kind: "idle" });
  const [mainUnsupported, setMainUnsupported] = useState(false);
  const mountedRef = useRef(true);
  const savingRef = useRef(false);
  const saving = feedback.kind === "saving";

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const toggleOn = (field: ToggleField) => draft[field] ?? profile[field] ?? true;
  const hasToggle = (field: ToggleField) => typeof profile[field] === "boolean";
  // Even a current Hub omits the main window until it is set. The other seven are always effective values.
  const hasNumber = (field: NumberField) => field === "main_compact_window" ? !mainUnsupported : typeof profile[field] === "number";
  const canEditNumber = (field: NumberField) => {
    const toggle = TOGGLE_FIELDS.find((key) => field === IDLE_FIELDS[key].minutes || field === IDLE_FIELDS[key].tokens);
    return !readOnly && hasNumber(field) && (!toggle || toggleOn(toggle));
  };
  const savedNumber = (field: NumberField) => profile[field] ?? NUMBERS[field].defaultValue;

  const invalid = new Set<NumberField>();
  const patch: AutoCompactProfile = {};
  for (const toggle of TOGGLE_FIELDS) {
    if (!readOnly && hasToggle(toggle) && draft[toggle] !== undefined && draft[toggle] !== profile[toggle]) {
      patch[toggle] = draft[toggle];
    }
  }
  for (const field of NUMBER_FIELDS) {
    const value = draft[field];
    if (value === undefined || !canEditNumber(field)) continue;
    const trimmed = value.trim();
    const parsed = Number(trimmed);
    const { min, max } = NUMBERS[field];
    const valid = trimmed !== "" && Number.isInteger(parsed) &&
      ((parsed >= min && parsed <= max) || (field === "main_compact_window" && parsed === 0));
    if (!valid) invalid.add(field);
    else if (parsed !== savedNumber(field)) patch[field] = parsed;
  }

  const fields = Object.keys(patch) as (keyof AutoCompactProfile)[];
  const canSave = !saving && fields.length > 0 && invalid.size === 0;
  const legacy = readOnly || NUMBER_FIELDS.some((field) => !hasNumber(field)) || TOGGLE_FIELDS.some((toggle) => !hasToggle(toggle));
  const edit = (change: Draft) => {
    if (savingRef.current) return;
    setDraft((current) => ({ ...current, ...change }));
    setFeedback({ kind: "idle" });
  };

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!canSave || savingRef.current) return;
    savingRef.current = true;
    setFeedback({ kind: "saving" });
    try {
      const result = await onSave(patch);
      if (!mountedRef.current) return;
      const validReply = !!result && typeof result === "object" && !Array.isArray(result);
      if (!validReply || fields.some((field) => result[field] !== patch[field])) {
        if (validReply && patch.main_compact_window !== undefined && result.main_compact_window == null) {
          setMainUnsupported(true);
        }
        setFeedback({ kind: "error", text: t("settings-autocompact.unconfirmed") });
        return;
      }
      setDraft({});
      setFeedback({ kind: "saved" });
    } catch (error) {
      if (!mountedRef.current) return;
      setFeedback({ kind: "error", text: t("settings-autocompact.save_error", { error: errorText(error) }) });
    } finally {
      savingRef.current = false;
    }
  }

  function numberRow(field: NumberField, label: string) {
    const editable = canEditNumber(field);
    return <NumericSetting field={field} label={label} value={editable ? draft[field] ?? String(savedNumber(field)) : String(savedNumber(field))}
      invalid={invalid.has(field)} disabled={!editable || saving} onChange={(value) => edit({ [field]: value })} />;
  }

  function idleRows(toggle: ToggleField, label: string) {
    const { minutes, tokens } = IDLE_FIELDS[toggle];
    return <>
      <Row label={<span className="whitespace-normal">{label}</span>}>
        <Switch on={toggleOn(toggle)} onChange={(on) => edit({ [toggle]: on })} label={label}
          disabled={readOnly || !hasToggle(toggle) || saving} />
      </Row>
      {numberRow(minutes, t("settings-autocompact.idle_minutes"))}
      {numberRow(tokens, t("settings-autocompact.context_tokens"))}
    </>;
  }

  return (
    <SettingsChapter id="auto-compaction" title={t("settings-autocompact.title")}>
      <form noValidate onSubmit={(event) => void submit(event)}>
        {legacy && <SettingsHint caution>{t("settings-autocompact.legacy")}</SettingsHint>}
        <Group anchor="main-compact-window" title={t("settings-autocompact.main_title")} footer={t("settings-autocompact.main_hint")}>
          {numberRow("main_compact_window", t("settings-autocompact.main_window"))}
        </Group>
        <Group anchor="idle-auto-compact" title={t("settings-autocompact.idle_title")} footer={t("settings-autocompact.idle_hint")}>
          {idleRows("idle_auto_compact", t("settings-autocompact.idle_enabled"))}
        </Group>
        <Group anchor="agy-idle-auto-compact" title={t("settings-autocompact.agy_title")} footer={t("settings-autocompact.agy_hint")}>
          {idleRows("agy_idle_auto_compact", t("settings-autocompact.agy_enabled"))}
        </Group>
        <Group anchor="idle-release" title={t("settings-autocompact.release_title")} footer={t("settings-autocompact.release_hint")}>
          {numberRow("idle_release_minutes", t("settings-autocompact.release_minutes"))}
        </Group>
        <div className="flex flex-wrap items-center justify-end gap-2">
          <span role="status" className="text-submeta text-ink-3">
            {saving ? t("settings-autocompact.saving") : feedback.kind === "saved" ? t("settings-autocompact.saved") : ""}
          </span>
          {(fields.length > 0 || invalid.size > 0) && <Button tone="quiet" className="min-h-11" disabled={saving} onClick={() => {
            if (savingRef.current) return;
            setDraft({});
            setFeedback({ kind: "idle" });
          }}>{t("common.cancel")}</Button>}
          <Button type="submit" tone="primary" className="min-h-11" busy={saving} disabled={!canSave}>{t("settings-autocompact.save")}</Button>
        </div>
        {feedback.kind === "error" && <SettingsHint alert>{feedback.text}</SettingsHint>}
      </form>
    </SettingsChapter>
  );
}
