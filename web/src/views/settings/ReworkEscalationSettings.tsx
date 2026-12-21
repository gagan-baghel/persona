import { useMemo, useState } from "react";
import { t } from "../../i18n";
import {
  DEFAULT_LADDER,
  LADDER_ACTIONS,
  LADDER_TIERS,
  REWORK_KINDS,
  ladderFor,
  parseConfig,
  toWire,
  type LadderAction,
  type ReworkEscalationConfig,
} from "../../lib/rework-escalation";
import { Switch } from "./SettingsParts";
import { Button } from "../../ui/atoms";

const ACTION_KEY: Record<LadderAction, string> = {
  retry: "settings-assistantsettings.rework_escalation_action_retry",
  "effort+": "settings-assistantsettings.rework_escalation_action_effort",
  next: "settings-assistantsettings.rework_escalation_action_next",
  stay: "settings-assistantsettings.rework_escalation_action_stay",
};

/**
 * The opt-in rework escalation editor (#31963). It edits one JSON document the hub stores under
 * assistant.rework_escalation; the caller persists it through the manager settings channel. The master switch is off
 * by default and the whole ladder is only meaningful once enabled.
 */
export function ReworkEscalationSettings({
  raw,
  disabled,
  saving,
  onSave,
}: {
  raw: unknown;
  disabled?: boolean;
  saving?: boolean;
  onSave: (wire: Record<string, unknown>) => Promise<void> | void;
}) {
  const [cfg, setCfg] = useState<ReworkEscalationConfig>(() => parseConfig(raw));
  const [savedTick, setSavedTick] = useState(0);
  const wire = useMemo(() => toWire(cfg), [cfg]);
  const dirty = JSON.stringify(wire) !== JSON.stringify(toWire(parseConfig(raw)));

  const set = (patch: Partial<ReworkEscalationConfig>) => setCfg((c) => ({ ...c, ...patch }));

  const toggleKind = (kind: string, on: boolean) =>
    set({
      excluded_kinds: on
        ? ([...cfg.excluded_kinds, kind] as ReworkEscalationConfig["excluded_kinds"])
        : cfg.excluded_kinds.filter((k) => k !== kind),
    });

  const setCell = (tier: string, index: number, action: LadderAction) => {
    const ladder = ladderFor(cfg, tier).slice();
    ladder[index] = action;
    set({ ladders: { ...cfg.ladders, [tier]: ladder } });
  };

  const addCell = (tier: string) => {
    const ladder = ladderFor(cfg, tier).slice();
    if (ladder.length < 10) ladder.push("stay");
    set({ ladders: { ...cfg.ladders, [tier]: ladder } });
  };

  const removeCell = (tier: string, index: number) => {
    const ladder = ladderFor(cfg, tier).slice();
    ladder.splice(index, 1);
    set({ ladders: { ...cfg.ladders, [tier]: ladder } });
  };

  return (
    <div className="flex flex-col gap-4" data-rework-escalation="">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <div className="text-sm font-medium text-ink">{t("settings-assistantsettings.rework_escalation")}</div>
          <p className="mt-1 text-xs leading-relaxed text-ink-3">
            {t("settings-assistantsettings.rework_escalation_hint")}
          </p>
        </div>
        <Switch
          on={cfg.enabled}
          disabled={disabled || saving}
          label={t("settings-assistantsettings.rework_escalation")}
          onChange={(on) => set({ enabled: on })}
        />
      </div>

      {cfg.enabled ? (
        <>
          <div className="flex items-center gap-2 text-xs text-ink">
            <Switch
              on={cfg.idle_failure}
              disabled={disabled || saving}
              label={t("settings-assistantsettings.rework_escalation_idle")}
              onChange={(on) => set({ idle_failure: on })}
            />
            <span>{t("settings-assistantsettings.rework_escalation_idle")}</span>
          </div>

          <fieldset className="flex flex-col gap-2">
            <legend className="text-xs font-medium text-ink-2">
              {t("settings-assistantsettings.rework_escalation_top")}
            </legend>
            <label className="flex items-center gap-2 text-xs text-ink">
              <input
                type="radio"
                name="rework-top"
                checked={cfg.top_action === "retry_top"}
                disabled={disabled || saving}
                onChange={() => set({ top_action: "retry_top" })}
              />
              {t("settings-assistantsettings.rework_escalation_top_retry")}
            </label>
            <label className="flex items-center gap-2 text-xs text-ink">
              <input
                type="radio"
                name="rework-top"
                checked={cfg.top_action === "owner"}
                disabled={disabled || saving}
                onChange={() => set({ top_action: "owner" })}
              />
              {t("settings-assistantsettings.rework_escalation_top_owner")}
            </label>
          </fieldset>

          <fieldset className="flex flex-col gap-1.5">
            <legend className="text-xs font-medium text-ink-2">
              {t("settings-assistantsettings.rework_escalation_excluded")}
            </legend>
            {REWORK_KINDS.map((kind) => (
              <label key={kind} className="flex items-center gap-2 text-xs text-ink">
                <input
                  type="checkbox"
                  checked={cfg.excluded_kinds.includes(kind)}
                  disabled={disabled || saving}
                  onChange={(e) => toggleKind(kind, e.target.checked)}
                />
                <code className="text-xs">{kind}</code>
              </label>
            ))}
          </fieldset>

          <fieldset className="flex flex-col gap-3">
            <legend className="text-xs font-medium text-ink-2">
              {t("settings-assistantsettings.rework_escalation_ladder")}
            </legend>
            {LADDER_TIERS.map((tier) => {
              const ladder = ladderFor(cfg, tier);
              const isDefault = ladder.join("|") === DEFAULT_LADDER.join("|");
              return (
                <div key={tier} className="rounded-control border border-line p-2.5">
                  <div className="mb-2 flex items-center justify-between gap-2">
                    <code className="text-xs font-medium text-ink">{tier}</code>
                    <div className="flex items-center gap-2">
                      {isDefault ? (
                        <span className="text-xs text-ink-3">default</span>
                      ) : (
                        <Button
                          size="sm"
                          tone="quiet"
                          disabled={disabled || saving}
                          onClick={() => set({ ladders: { ...cfg.ladders, [tier]: [...DEFAULT_LADDER] } })}
                        >
                          reset
                        </Button>
                      )}
                      <Button size="sm" tone="quiet" disabled={disabled || saving || ladder.length >= 10} onClick={() => addCell(tier)}>
                        +
                      </Button>
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5">
                    {ladder.map((action, i) => (
                      <div key={i} className="flex items-center gap-1">
                        <select
                          className="h-7 rounded-control border border-line bg-field px-1 text-xs text-ink"
                          value={action}
                          disabled={disabled || saving}
                          aria-label={`${tier} step ${i + 1}`}
                          onChange={(e) => setCell(tier, i, e.target.value as LadderAction)}
                        >
                          {LADDER_ACTIONS.map((a) => (
                            <option key={a} value={a}>
                              {t(ACTION_KEY[a])}
                            </option>
                          ))}
                        </select>
                        <Button
                          size="sm"
                          tone="quiet"
                          aria-label="remove step"
                          disabled={disabled || saving || ladder.length <= 1}
                          onClick={() => removeCell(tier, i)}
                        >
                          ×
                        </Button>
                        {i < ladder.length - 1 && <span className="text-ink-3">→</span>}
                      </div>
                    ))}
                  </div>
                </div>
              );
            })}
          </fieldset>

          <div className="flex items-center gap-3">
            <Button
              tone="primary"
              disabled={disabled || saving || !dirty}
              onClick={async () => {
                try {
                  await onSave(wire);
                  setSavedTick((n) => n + 1);
                } catch {
                  // The host owns the failure toast; keep the dirty state and the check hidden.
                }
              }}
            >
              {t("common.save")}
            </Button>
            {savedTick > 0 && !dirty && <span className="text-xs text-ok">✓</span>}
          </div>
        </>
      ) : null}
    </div>
  );
}
