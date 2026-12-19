// Assistant-scoped dictation and meeting recording settings for integration details.
import { useCallback, useEffect, useId, useMemo, useState, useSyncExternalStore } from "react";
import { t } from "../../../i18n";
import { credentialOwner, errorText, subscribeCredentialOwner } from "../../../lib/api";
import { applyAssistantDictationConfig, type DictationMode } from "../../../lib/dictation-config";
import type { HubExtension } from "../../../lib/extensions";
import { useKnownDefault } from "../../../lib/manager-choice";
import { ownedAssistant } from "../../../lib/scoped-assistant-api";
import { refreshAssistant } from "../../../lib/store";
import { Loading, toast } from "../../../ui/atoms";
import { MeetingGlossaryRow, MeetingServiceRow } from "../MeetingTranscriptionRows";
import {
  Group,
  Row,
  RowFailed,
  SettingsHint,
  settingsFieldClass,
  settingsInputClass,
  Switch,
} from "../SettingsParts";
import { useScopedAssistant } from "../../../lib/useScopedAssistant";

interface VoiceMeetingsProfile {
  manager?: string;
  dictation_transcription_mode?: DictationMode;
  dictation_transcription_extension?: string;
  dictation_transcription_ready?: boolean;
  meeting_attendance_default?: string;
  meeting_transcription_extension?: string;
  meeting_glossary?: string[];
  meeting_transcription_ready?: boolean;
  meeting_quiet_minutes?: number;
  meeting_limit_minutes?: number;
  meeting_quiet_auto_end?: boolean;
  recording_days?: number;
  recording_audio_days?: number;
  recording_text_days?: number;
  minutes_days?: number;
}

interface VoiceMeetingsTransport {
  read<T>(path: string, fresh?: boolean): Promise<T>;
  put<T>(path: string, json: unknown): Promise<T>;
}

type VoiceMeetingsScope = "voice" | "recording";

type RetentionField = "recording_days" | "recording_audio_days" | "recording_text_days" | "minutes_days";

const RETENTION_BOUNDS: Record<RetentionField, { min: number; max: number }> = {
  recording_days: { min: 1, max: 365 },
  recording_audio_days: { min: 1, max: 3650 },
  recording_text_days: { min: 1, max: 3650 },
  minutes_days: { min: 1, max: 3650 },
};

const MEETING_ROLES = ["off", "listener", "participant"] as const;
const MEETING_QUIET_CHOICES = [0, 10, 20, 30, 60];
const MEETING_LIMIT_CHOICES = [0, 60, 120, 180, 240, 360];

const withChoice = (choices: number[], value: number) =>
  choices.includes(value) ? choices : [...choices, value].sort((a, b) => a - b);

const reminderLabel = (minutes: number) =>
  minutes === 0
    ? t("settings-assistantsettings.meeting_reminder_off")
    : minutes % 60 === 0
      ? t("settings-assistantsettings.meeting_reminder_hours", { hours: minutes / 60 })
      : t("settings-assistantsettings.meeting_reminder_minutes", { minutes });

/**
 * Renders voice dictation or meeting recording settings with write-receipt owner and
 * field verification, default-manager-only local dictation config updates, and legacy retention compatibility.
 */
function VoiceMeetingsSections({
  manager,
  owner,
  scope,
  transport,
  reloadKey = 0,
  hideWhenUnavailable = false,
}: {
  manager: string;
  owner: string;
  scope: VoiceMeetingsScope;
  transport: VoiceMeetingsTransport;
  reloadKey?: number;
  /** When embedded inside an extension/module detail, silently omit if the assistant reports none of the scoped fields. */
  hideWhenUnavailable?: boolean;
}) {
  const defaultId = useKnownDefault();
  const [info, setInfo] = useState<VoiceMeetingsProfile | null>(null);
  const [error, setError] = useState("");
  const [speechServices, setSpeechServices] = useState<HubExtension[]>([]);
  const [busyField, setBusyField] = useState<string | null>(null);
  const [retentionTries, setRetentionTries] = useState(0);
  const quietEndHintId = useId();

  const includeVoice = scope === "voice";
  const includeRecording = scope === "recording";
  const sectionTitle = t(includeVoice ? "settings-assistantsettings.dictation_title" : "settings-assistantsettings.meetings_title");

  const load = useCallback((fresh = false) => {
    setError("");
    let alive = true;
    void transport.read<VoiceMeetingsProfile>("/assistant", fresh).then(
      (profile) => {
        if (alive && owner === credentialOwner()) setInfo(profile);
      },
      (e) => {
        if (alive && owner === credentialOwner()) setError(errorText(e));
      },
    );
    return () => {
      alive = false;
    };
  }, [transport, owner]);

  useEffect(() => load(reloadKey > 0), [load, reloadKey]);

  const wantsSpeechServices =
    (includeVoice && typeof info?.dictation_transcription_mode === "string") ||
    (includeRecording && typeof info?.meeting_transcription_extension === "string");

  useEffect(() => {
    if (!wantsSpeechServices) return;
    let alive = true;
    void transport.read<{ extensions?: HubExtension[] }>("/extensions").then(
      (res) => {
        if (alive) setSpeechServices(res.extensions ?? []);
      },
      () => {
        if (alive) setSpeechServices([]);
      },
    );
    return () => {
      alive = false;
    };
  }, [transport, wantsSpeechServices]);

  if (error && !info) {
    return (
      <Group
        anchor={scope === "recording" ? "meetings" : "voice-dictation"}
        title={sectionTitle}
      >
        <RowFailed text={error} retry={t("settings-hubsettings.retry")} onRetry={() => void load(true)} />
      </Group>
    );
  }

  if (!info) return <Group><div className="px-4 py-3"><Loading /></div></Group>;

  const ownerMismatch = Boolean(info.manager && info.manager !== manager);

  const saveDictation = async (
    field: "dictation_transcription_mode" | "dictation_transcription_extension",
    value: string,
  ) => {
    setBusyField(field);
    try {
      const saved = await transport.put<VoiceMeetingsProfile>("/assistant", { [field]: value });
      if (saved.manager !== manager || saved[field] !== value) {
        throw new Error(t("settings-assistantsettings.dictation_unconfirmed"));
      }
      setInfo((cur) =>
        cur
          ? {
              ...cur,
              dictation_transcription_mode: saved.dictation_transcription_mode,
              dictation_transcription_extension: saved.dictation_transcription_extension,
              dictation_transcription_ready: saved.dictation_transcription_ready,
            }
          : saved,
      );
      if (manager === defaultId && owner === credentialOwner()) {
        applyAssistantDictationConfig(saved);
      }
      void refreshAssistant().catch(() => {});
    } catch (e) {
      toast(t("settings-assistantsettings.save_failed", { error: errorText(e) }), "error");
    } finally {
      setBusyField(null);
    }
  };

  const saveMeetingRole = async (role: string) => {
    setBusyField("meeting_attendance_default");
    try {
      const saved = await transport.put<VoiceMeetingsProfile>("/assistant", {
        meeting_attendance_default: role,
      });
      if (saved.manager !== manager || saved.meeting_attendance_default !== role) {
        throw new Error(t("settings-assistantsettings.meeting_attendance_unconfirmed"));
      }
      setInfo((cur) => (cur ? { ...cur, meeting_attendance_default: saved.meeting_attendance_default } : saved));
      void refreshAssistant().catch(() => {});
    } catch (e) {
      toast(t("settings-assistantsettings.save_failed", { error: errorText(e) }), "error");
    } finally {
      setBusyField(null);
    }
  };

  const saveMeetingTranscription = async (
    patch: { meeting_transcription_extension?: string; meeting_glossary?: string[] },
  ): Promise<boolean> => {
    setBusyField("meeting_transcription");
    try {
      const saved = await transport.put<VoiceMeetingsProfile>("/assistant", patch);
      if (saved.manager !== manager) throw new Error(t("settings-assistantsettings.meeting_attendance_unconfirmed"));
      if (
        patch.meeting_transcription_extension !== undefined &&
        saved.meeting_transcription_extension !== patch.meeting_transcription_extension
      ) {
        throw new Error(t("settings-assistantsettings.meeting_attendance_unconfirmed"));
      }
      if (
        patch.meeting_glossary !== undefined &&
        (!Array.isArray(saved.meeting_glossary) ||
          saved.meeting_glossary.length !== patch.meeting_glossary.length ||
          saved.meeting_glossary.some((term, idx) => term !== patch.meeting_glossary![idx]))
      ) {
        throw new Error(t("settings-assistantsettings.meeting_attendance_unconfirmed"));
      }
      setInfo((cur) =>
        cur
          ? {
              ...cur,
              meeting_transcription_extension: saved.meeting_transcription_extension,
              meeting_glossary: saved.meeting_glossary,
              meeting_transcription_ready: saved.meeting_transcription_ready,
            }
          : saved,
      );
      return true;
    } catch (e) {
      toast(t("settings-assistantsettings.save_failed", { error: errorText(e) }), "error");
      return false;
    } finally {
      setBusyField(null);
    }
  };

  const saveMeetingGuard = async (patch: {
    meeting_quiet_minutes?: number;
    meeting_limit_minutes?: number;
    meeting_quiet_auto_end?: boolean;
  }) => {
    setBusyField("meeting_guard");
    try {
      const saved = await transport.put<VoiceMeetingsProfile>("/assistant", patch);
      if (
        saved.manager !== manager ||
        (patch.meeting_quiet_minutes !== undefined && saved.meeting_quiet_minutes !== patch.meeting_quiet_minutes) ||
        (patch.meeting_limit_minutes !== undefined && saved.meeting_limit_minutes !== patch.meeting_limit_minutes) ||
        (patch.meeting_quiet_auto_end !== undefined && saved.meeting_quiet_auto_end !== patch.meeting_quiet_auto_end)
      ) {
        throw new Error(t("settings-assistantsettings.meeting_attendance_unconfirmed"));
      }
      setInfo((cur) =>
        cur
          ? {
              ...cur,
              meeting_quiet_minutes: saved.meeting_quiet_minutes,
              meeting_limit_minutes: saved.meeting_limit_minutes,
              meeting_quiet_auto_end: saved.meeting_quiet_auto_end,
            }
          : saved,
      );
    } catch (e) {
      toast(t("settings-assistantsettings.save_failed", { error: errorText(e) }), "error");
    } finally {
      setBusyField(null);
    }
  };

  const saveRetention = async (field: RetentionField, days: number) => {
    setBusyField("retention");
    try {
      const saved = await transport.put<VoiceMeetingsProfile>("/assistant", { [field]: days });
      const textDays = saved.recording_text_days ?? saved.recording_days;
      const expected =
        field === "minutes_days" && days !== 0 ? (textDays === 0 ? 0 : Math.max(days, textDays ?? days)) : days;
      if (saved.manager !== manager || saved[field] !== expected) {
        throw new Error(t("settings-assistantsettings.retention_unconfirmed"));
      }
      setInfo((cur) =>
        cur
          ? {
              ...cur,
              recording_days: saved.recording_days,
              recording_audio_days: saved.recording_audio_days,
              recording_text_days: saved.recording_text_days,
              minutes_days: saved.minutes_days,
            }
          : saved,
      );
    } catch (e) {
      toast(t("settings-assistantsettings.save_failed", { error: errorText(e) }), "error");
    } finally {
      setBusyField(null);
      setRetentionTries((n) => n + 1);
    }
  };

  const hasDictation = includeVoice && typeof info.dictation_transcription_mode === "string";
  const hasMeetings =
    includeRecording &&
    (typeof info.meeting_attendance_default === "string" ||
      typeof info.meeting_transcription_extension === "string" ||
      Array.isArray(info.meeting_glossary));
  const hasReminders =
    includeRecording &&
    typeof info.meeting_quiet_minutes === "number" &&
    typeof info.meeting_limit_minutes === "number";
  const quietReminderOff = info.meeting_quiet_minutes === 0;
  const hasSplitRetention =
    includeRecording &&
    typeof info.recording_text_days === "number" &&
    typeof info.recording_audio_days === "number";
  const hasLegacyRetention = includeRecording && !hasSplitRetention && typeof info.recording_days === "number";

  if (!hasDictation && !hasMeetings && !hasReminders && !hasSplitRetention && !hasLegacyRetention) {
    if (hideWhenUnavailable) return null;
    return (
      <Group anchor={scope === "recording" ? "meetings" : "voice-dictation"} title={sectionTitle}>
        <SettingsHint>{t("settings-v2.voice_meetings_unavailable")}</SettingsHint>
      </Group>
    );
  }

  const dictationStatusHint =
    !hasDictation || info.dictation_transcription_mode === "device"
      ? undefined
      : t(
          info.dictation_transcription_ready
            ? "settings-assistantsettings.dictation_ready"
            : info.dictation_transcription_mode === "hub"
              ? "settings-assistantsettings.dictation_not_ready_hub"
              : "settings-assistantsettings.dictation_not_ready",
        );

  const dictationServiceOptions = speechServices
    .filter((ext) => !ext.manager || ext.manager === manager)
    .flatMap((ext) =>
      (ext.contributes?.transcription ?? []).map((id) => ({
        value: `${ext.id}/${id}`,
        label: (ext.contributes?.transcription?.length ?? 0) > 1 ? `${ext.name} · ${id}` : ext.name,
      })),
    );
  const missingDictationService =
    Boolean(info.dictation_transcription_extension) &&
    !dictationServiceOptions.some((o) => o.value === info.dictation_transcription_extension);

  return (
    <div data-settings-v2-voice-meetings={scope}>
      {hasDictation && (
        <Group anchor="voice-dictation" title={t("settings-assistantsettings.dictation_title")}>
          <Row
            label={t("settings-assistantsettings.dictation_engine")}
            hint={info.dictation_transcription_mode === "device" ? undefined : dictationStatusHint}
            stackOnNarrow
          >
            <select
              aria-label={t("settings-assistantsettings.dictation_engine")}
              className={`${settingsFieldClass} max-sm:w-full`}
              disabled={ownerMismatch || busyField === "dictation_transcription_mode"}
              value={info.dictation_transcription_mode}
              onChange={(e) => void saveDictation("dictation_transcription_mode", e.target.value)}
            >
              {(["auto", "hub", "device"] as const).map((mode) => (
                <option key={mode} value={mode}>
                  {t(`settings-assistantsettings.dictation_${mode}`)}
                </option>
              ))}
            </select>
          </Row>
          {info.dictation_transcription_mode !== "device" && (
            <Row label={t("settings-assistantsettings.dictation_service")} stackOnNarrow>
              <select
                aria-label={t("settings-assistantsettings.dictation_service")}
                className={`${settingsFieldClass} max-sm:w-full`}
                disabled={ownerMismatch || busyField === "dictation_transcription_extension"}
                value={info.dictation_transcription_extension ?? ""}
                onChange={(e) => void saveDictation("dictation_transcription_extension", e.target.value)}
              >
                <option value="">{t("settings-assistantsettings.dictation_default")}</option>
                {dictationServiceOptions.map((o) => (
                  <option key={o.value} value={o.value}>
                    {o.label}
                  </option>
                ))}
                {missingDictationService && (
                  <option value={info.dictation_transcription_extension}>
                    {t("settings-assistantsettings.dictation_service_missing")}
                  </option>
                )}
              </select>
            </Row>
          )}
        </Group>
      )}

      {hasMeetings && (
        <Group anchor="meetings" title={t("settings-assistantsettings.meetings_title")}>
          {typeof info.meeting_attendance_default === "string" && (
            <Row
              label={t("settings-assistantsettings.meeting_attendance")}
              hint={t("settings-assistantsettings.meeting_attendance_footer")}
              stackOnNarrow
            >
              <select
                aria-label={t("settings-assistantsettings.meeting_attendance")}
                value={info.meeting_attendance_default}
                disabled={ownerMismatch || busyField === "meeting_attendance_default"}
                className={`${settingsFieldClass} max-sm:w-full`}
                onChange={(e) => void saveMeetingRole(e.target.value)}
              >
                {!(MEETING_ROLES as readonly string[]).includes(info.meeting_attendance_default) && (
                  <option value={info.meeting_attendance_default} disabled>
                    {info.meeting_attendance_default}
                  </option>
                )}
                {MEETING_ROLES.map((role) => (
                  <option key={role} value={role}>
                    {t(`settings-assistantsettings.meeting_attendance_${role}`)}
                  </option>
                ))}
              </select>
            </Row>
          )}
          {typeof info.meeting_transcription_extension === "string" && (
            <MeetingServiceRow
              value={info.meeting_transcription_extension}
              services={speechServices}
              manager={manager}
              disabled={ownerMismatch || busyField === "meeting_transcription"}
              onChange={(value) => void saveMeetingTranscription({ meeting_transcription_extension: value })}
            />
          )}
          {Array.isArray(info.meeting_glossary) && (
            <MeetingGlossaryRow
              terms={info.meeting_glossary}
              disabled={ownerMismatch || busyField === "meeting_transcription"}
              onSave={(terms) => saveMeetingTranscription({ meeting_glossary: terms })}
            />
          )}
        </Group>
      )}

      {hasReminders && (
        <Group anchor="meeting-reminders" title={t("settings-assistantsettings.meeting_reminders_title")}>
          <Row label={t("settings-assistantsettings.meeting_quiet_reminder")}>
            <select
              aria-label={t("settings-assistantsettings.meeting_quiet_reminder")}
              className={settingsFieldClass}
              value={info.meeting_quiet_minutes}
              disabled={ownerMismatch || busyField === "meeting_guard"}
              onChange={(e) => void saveMeetingGuard({ meeting_quiet_minutes: Number(e.target.value) })}
            >
              {withChoice(MEETING_QUIET_CHOICES, info.meeting_quiet_minutes!).map((m) => (
                <option key={m} value={m}>
                  {reminderLabel(m)}
                </option>
              ))}
            </select>
          </Row>
          <Row label={t("settings-assistantsettings.meeting_limit_reminder")}>
            <select
              aria-label={t("settings-assistantsettings.meeting_limit_reminder")}
              className={settingsFieldClass}
              value={info.meeting_limit_minutes}
              disabled={ownerMismatch || busyField === "meeting_guard"}
              onChange={(e) => void saveMeetingGuard({ meeting_limit_minutes: Number(e.target.value) })}
            >
              {withChoice(MEETING_LIMIT_CHOICES, info.meeting_limit_minutes!).map((m) => (
                <option key={m} value={m}>
                  {reminderLabel(m)}
                </option>
              ))}
            </select>
          </Row>
          <Row
            label={t("settings-assistantsettings.meeting_quiet_auto_end")}
            hintId={quietEndHintId}
            hint={
              <>
                {quietReminderOff && <span className="block text-ink-2">{t("settings-assistantsettings.meeting_quiet_auto_end_inactive_hint")}</span>}
                {t("settings-assistantsettings.meeting_reminders_footer")}
              </>
            }
            muted={quietReminderOff}
            wrapHint
            wrapLabel
          >
            <Switch
              on={info.meeting_quiet_auto_end === true}
              disabled={ownerMismatch || busyField === "meeting_guard" || quietReminderOff}
              describedBy={quietEndHintId}
              onChange={(on) => void saveMeetingGuard({ meeting_quiet_auto_end: on })}
              label={t("settings-assistantsettings.meeting_quiet_auto_end")}
            />
          </Row>
        </Group>
      )}

      {hasSplitRetention && (
        <Group anchor="recordings" title={t("settings-assistantsettings.recordings_title")}>
          <RetentionDaysRow
            field="recording_audio_days"
            label={t("settings-assistantsettings.recording_audio_days")}
            hint={t("settings-assistantsettings.recordings_footer_split")}
            value={info.recording_audio_days!}
            tries={retentionTries}
            disabled={ownerMismatch || busyField === "retention"}
            onSave={(days) => void saveRetention("recording_audio_days", days)}
          />
          <RetentionDaysRow
            field="recording_text_days"
            label={t("settings-assistantsettings.recording_text_days")}
            value={info.recording_text_days!}
            tries={retentionTries}
            disabled={ownerMismatch || busyField === "retention"}
            onSave={(days) => void saveRetention("recording_text_days", days)}
          />
          {typeof info.minutes_days === "number" && (
            <RetentionDaysRow
              field="minutes_days"
              label={t("settings-assistantsettings.minutes_days")}
              value={info.minutes_days}
              tries={retentionTries}
              disabled={ownerMismatch || busyField === "retention"}
              onSave={(days) => void saveRetention("minutes_days", days)}
            />
          )}
        </Group>
      )}

      {hasLegacyRetention && (
        <Group anchor="recordings" title={t("settings-assistantsettings.recordings_title")}>
          <RetentionDaysRow
            field="recording_days"
            label={t("settings-assistantsettings.recording_days")}
            hint={t(
              typeof info.minutes_days === "number"
                ? "settings-assistantsettings.recordings_footer"
                : "settings-assistantsettings.recordings_footer_with_minutes",
            )}
            value={info.recording_days!}
            tries={retentionTries}
            disabled={ownerMismatch || busyField === "retention"}
            onSave={(days) => void saveRetention("recording_days", days)}
          />
          {typeof info.minutes_days === "number" && (
            <RetentionDaysRow
              field="minutes_days"
              label={t("settings-assistantsettings.minutes_days")}
              value={info.minutes_days}
              tries={retentionTries}
              disabled={ownerMismatch || busyField === "retention"}
              onSave={(days) => void saveRetention("minutes_days", days)}
            />
          )}
        </Group>
      )}
    </div>
  );
}

/** Assistant-bound wrapper used inside unified IntegrationDetail (`scope-guardrail` compliant). */
export function ScopedVoiceMeetingsSettings({
  manager,
  scope,
  reloadKey = 0,
  hideWhenUnavailable = true,
}: {
  manager: string;
  scope: VoiceMeetingsScope;
  reloadKey?: number;
  hideWhenUnavailable?: boolean;
}) {
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, credentialOwner);
  const { client } = useScopedAssistant(ownedAssistant(manager), "assistant-settings", scope);
  const transport = useMemo<VoiceMeetingsTransport>(() => ({
    read: <T,>(path: string, fresh?: boolean) => client.read<T>(path, { fresh }),
    put: <T,>(path: string, json: unknown) => client.request<T>(path, { method: "PUT", json }),
  }), [client]);

  return (
    <VoiceMeetingsSections
      key={`${manager}:${owner}:${scope}`}
      manager={manager}
      owner={owner}
      scope={scope}
      transport={transport}
      reloadKey={reloadKey}
      hideWhenUnavailable={hideWhenUnavailable}
    />
  );
}

function RetentionDaysRow({
  field,
  label,
  hint,
  value,
  tries,
  disabled,
  onSave,
}: {
  field: RetentionField;
  label: string;
  hint?: string;
  value: number;
  tries: number;
  disabled: boolean;
  onSave: (days: number) => void;
}) {
  const { min, max } = RETENTION_BOUNDS[field];
  const canForever = field !== "recording_days";
  const savedForever = canForever && value === 0;
  const [forever, setForever] = useState(savedForever);
  const [draft, setDraft] = useState(String(value));

  useEffect(() => {
    setDraft(String(value));
    setForever(savedForever);
  }, [value, tries, savedForever]);

  const reset = () => {
    setDraft(String(value));
    setForever(savedForever);
  };
  const days = Number(draft.trim());
  const valid = forever || (/^\d+$/.test(draft.trim()) && days >= min && days <= max);
  const commit = () => {
    if (forever || !valid || disabled) return;
    if (days !== value) onSave(days);
    else setDraft(String(value));
  };

  return (
    <Row label={label} hint={valid ? hint : t("settings-assistantsettings.days_range", { min, max })}>
      {canForever && (
        <select
          aria-label={label}
          value={forever ? "forever" : "days"}
          disabled={disabled}
          className={settingsFieldClass}
          onChange={(e) => {
            if (e.target.value === "forever") {
              if (!savedForever) onSave(0);
              else reset();
            } else {
              setDraft(String(value || 365));
              setForever(false);
            }
          }}
        >
          <option value="forever">{t("settings-assistantsettings.forever")}</option>
          <option value="days">{t("settings-assistantsettings.days_unit")}</option>
        </select>
      )}
      {!forever && (
        <input
          type="number"
          inputMode="numeric"
          min={min}
          max={max}
          step={1}
          aria-label={label}
          aria-invalid={!valid || undefined}
          value={draft}
          disabled={disabled}
          onChange={(e) => setDraft(e.target.value)}
          onBlur={commit}
          onKeyDown={(e) => {
            if (e.key === "Enter") commit();
            else if (e.key === "Escape") reset();
          }}
          className={`${settingsInputClass} max-w-20 text-right tabular-nums`}
        />
      )}
      {field === "recording_days" && (
        <span className="whitespace-nowrap text-label text-ink-3">{t("settings-assistantsettings.days_unit")}</span>
      )}
    </Row>
  );
}
