import { t } from "../../i18n";
import { Pill, Row, Switch } from "./SettingsParts";

/** The three prompt-slimming switches the hub keeps as their own settings (assistant.prompt_runtime_slim,
 *  assistant.prompt_context_dedup, assistant.prompt_worker_slim), and the switches of the same form beside them
 *  (assistant.schedule_conclusion_relay, #30415; assistant.schedule_launcher_fallback, #30414). The hub reports each
 *  one's effective value: under Autonomous it is on (the tier turns them on without rewriting what you saved, #29028),
 *  otherwise what you saved. */
export const PROMPT_SLIM_FIELDS = [
  "prompt_runtime_slim", "prompt_context_dedup", "prompt_worker_slim", "schedule_conclusion_relay", "schedule_launcher_fallback",
] as const;
export type PromptSlimField = (typeof PROMPT_SLIM_FIELDS)[number];
export type PromptSlimInfo = Partial<Record<PromptSlimField, boolean>> & { orchestration_policy?: string };

const ANCHORS: Record<PromptSlimField, string> = {
  prompt_runtime_slim: "prompt-runtime-slim",
  prompt_context_dedup: "prompt-context-dedup",
  prompt_worker_slim: "prompt-worker-slim",
  schedule_conclusion_relay: "schedule-conclusion-relay",
  schedule_launcher_fallback: "schedule-launcher-fallback",
};

/** The switches the hub reported in a reply, so a tier change can take the effective values it now applies. */
export function promptSlimOf(info: PromptSlimInfo | null | undefined): Partial<Record<PromptSlimField, boolean>> {
  const out: Partial<Record<PromptSlimField, boolean>> = {};
  for (const field of PROMPT_SLIM_FIELDS) {
    const value = info?.[field];
    if (typeof value === "boolean") out[field] = value;
  }
  return out;
}

/** True when the hub reports at least one of the switches (an older hub leaves them out, and they stay hidden). */
export function hasPromptSlim(info: PromptSlimInfo | null | undefined): boolean {
  return PROMPT_SLIM_FIELDS.some((field) => typeof info?.[field] === "boolean");
}

/**
 * The switches under the orchestration tier, shared by Settings v2 AutomationPage and legacy AssistantSettings. Each
 * shows the effective value the hub reports. Under Autonomous a switch the hub reports on is read-only, labelled
 * "On with Full autonomy", and never writes; otherwise each one saves only its own field through onChange.
 *
 * A hub from before #29028 lets a saved value win under Autonomous and may report a switch off there: that switch stays
 * editable, because on that hub what is saved is what applies, so the page never shows a value the hub does not use.
 */
export function PromptSlimRows({
  info,
  disabled,
  busyField,
  onChange,
}: {
  info: PromptSlimInfo;
  disabled?: boolean;
  busyField?: string | null;
  onChange: (field: PromptSlimField, on: boolean) => void;
}) {
  const autonomous = info.orchestration_policy === "autonomous";
  return (
    <>
      {PROMPT_SLIM_FIELDS.map((field) => {
        const value = info[field];
        if (typeof value !== "boolean") return null;
        const locked = autonomous && value;
        const label = t(`settings-assistantsettings.${field}`);
        const hint = t(`settings-assistantsettings.${field}_hint`);
        const lockedNote = t("settings-assistantsettings.prompt_slim_with_autonomous");
        // On a narrow screen the pill would squeeze the label, so the note leads the hint there instead.
        return (
          <Row
            key={field}
            anchor={ANCHORS[field]}
            label={label}
            hint={locked ? <><span className="sm:hidden" data-prompt-slim-note="">{lockedNote} · </span>{hint}</> : hint}
            wrapHint
          >
            <div className="flex items-center gap-2" data-prompt-slim={field} data-locked={locked ? "autonomous" : undefined}>
              {locked && <Pill size="sm" className="max-sm:hidden">{lockedNote}</Pill>}
              <Switch
                on={value}
                disabled={locked || disabled || busyField === field}
                title={locked ? lockedNote : undefined}
                onChange={(on) => {
                  if (!locked) onChange(field, on);
                }}
                label={label}
              />
            </div>
          </Row>
        );
      })}
    </>
  );
}
