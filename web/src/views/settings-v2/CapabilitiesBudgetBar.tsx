// Block 1 of Settings v2 Capabilities › Skills & Tools (#28440):
// Compact always-loaded context budget bar with 7d/30d window toggle, scene selector,
// inline-confirmed Reset defaults, and graceful 404 degradation for older hubs.
import { useState } from "react";
import { t } from "../../i18n";
import { bytes } from "../../lib/format";
import { Button, Loading } from "../../ui/atoms";
import { Disclosure } from "../../ui/Disclosure";
import { onSegmentKey, SegmentedTrack } from "../../ui/Segmented";
import { Group, Pill, RowConfirm, RowFailed, SettingsHint } from "../settings/SettingsParts";
import {
  CAPABILITY_SCENES,
  CAPABILITY_WINDOWS,
  formatAvgDuration,
  formatRatePercent,
  type CapabilityScene,
  type CapabilityBudgetProjection,
  type CapabilityUsage,
  type CapabilityWindow,
} from "./capabilities-api";
import { ToolSurfaceControl } from "./ToolSurfaceControl";

export interface CapabilitiesBudgetBarProps {
  manager: string;
  usage: CapabilityUsage | null;
  loading: boolean;
  error: string;
  unsupported: boolean;
  windowRange: CapabilityWindow;
  scene: CapabilityScene;
  overrideCount: number;
  resetting: boolean;
  onWindowChange: (next: CapabilityWindow) => void;
  onSceneChange: (next: CapabilityScene) => void;
  onResetAll: () => Promise<void>;
  onRetry: () => void;
  onSurfaceChanged: () => void;
}

export function sceneLabel(scene: CapabilityScene | string): string {
  switch (scene) {
    case "all":
      return t("settings-v2.cap_scene_all");
    case "main":
      return t("settings-v2.cap_scene_main");
    case "ordinary":
      return t("settings-v2.cap_scene_ordinary");
    case "space":
      return t("settings-v2.cap_scene_space");
    case "leader":
      return t("settings-v2.cap_scene_leader");
    default:
      return scene;
  }
}

function clientLabel(client: CapabilityBudgetProjection["profiles"][number]["client"]): string {
  switch (client) {
    case "antigravity": return "Antigravity";
    case "claude_code": return "Claude Code";
    case "codex": return "Codex";
    default: return t("settings-v2.cap_budget_client_unknown");
  }
}

export function CapabilitiesBudgetBar({
  manager,
  usage,
  loading,
  error,
  unsupported,
  windowRange,
  scene,
  overrideCount,
  resetting,
  onWindowChange,
  onSceneChange,
  onResetAll,
  onRetry,
  onSurfaceChanged,
}: CapabilitiesBudgetBarProps) {
  const [confirmReset, setConfirmReset] = useState(false);

  const aggregate = scene === "all";
  const eagerBytes = usage?.eager_context_bytes ?? 0;
  const budgetBytes = usage?.recommended_budget_bytes ?? 0;
  const ratio = budgetBytes > 0 ? eagerBytes / budgetBytes : 0;
  const pct = budgetBytes > 0 ? Math.round(ratio * 100) : 0;
  const barWidth = Math.min(100, Math.max(0, pct));
  const overBudget = !aggregate && budgetBytes > 0 && eagerBytes > budgetBytes;
  const nearBudget = !overBudget && ratio >= 0.85;
  const projection = aggregate ? undefined : usage?.budget_projection;
  const totals = usage?.totals;

  const handleConfirmReset = async () => {
    await onResetAll();
    setConfirmReset(false);
  };

  return (
    <Group
      anchor="context-budget"
      tocTitle={t("settings-v2.cap_budget_toc")}
      title={
        <span className="flex items-center gap-2">
          {t("settings-v2.cap_budget_title")}
          {usage && !unsupported && (aggregate ? (
            <Pill tone="outline" data-cap-aggregate-badge="">
              {t("settings-v2.cap_aggregate_badge")}
            </Pill>
          ) : (
            <Pill tone={overBudget ? "orange" : nearBudget ? "orange" : "accent"}>
              {t("settings-v2.cap_budget_pct", { pct })}
            </Pill>
          ))}
        </span>
      }
      footer={unsupported ? undefined : t("settings-v2.cap_assistant_tip")}
    >
      <ToolSurfaceControl manager={manager} onChanged={onSurfaceChanged} />
      {unsupported ? (
        <SettingsHint>{t("settings-v2.cap_unsupported_hub")}</SettingsHint>
      ) : loading && !usage ? (
        <div className="px-4 py-3.5">
          <Loading />
        </div>
      ) : error && !usage ? (
        <RowFailed text={error} retry={t("settings-skills.retry")} onRetry={onRetry} />
      ) : (
        <div className="sv2-cap-budget" data-cap-budget-bar="" data-cap-budget-aggregate={aggregate ? "true" : undefined}>
          {aggregate ? (
            <div className="sv2-cap-aggregate" data-cap-aggregate-summary="">
              <div className="sv2-cap-aggregate-head">
                <span className="sv2-cap-budget-used">{t("settings-v2.cap_aggregate_title")}</span>
                <span className="sv2-cap-budget-caption">{t("settings-v2.cap_aggregate_caption")}</span>
              </div>
              <div className="sv2-cap-aggregate-stats tabular-nums">
                <span data-cap-aggregate-stat="calls">
                  {t("settings-v2.cap_aggregate_calls", { total: totals?.calls_total ?? 0 })}
                </span>
                <span data-cap-aggregate-stat="direct">
                  {t("settings-v2.cap_aggregate_direct", { total: totals?.calls_direct ?? 0 })}
                </span>
                <span data-cap-aggregate-stat="folded">
                  {t("settings-v2.cap_aggregate_folded", { total: totals?.calls_folded ?? 0 })}
                </span>
                <span className={totals && totals.calls_error > 0 ? "text-red" : undefined} data-cap-aggregate-stat="errors">
                  {t("settings-v2.cap_aggregate_errors", { rate: formatRatePercent(totals?.error_rate ?? 0) })}
                </span>
                <span data-cap-aggregate-stat="duration">
                  {t("settings-v2.cap_aggregate_duration", { duration: formatAvgDuration(totals?.avg_duration_ms ?? 0) })}
                </span>
              </div>
              <SettingsHint>{t("settings-v2.cap_aggregate_hint")}</SettingsHint>
            </div>
          ) : (
            <div className="sv2-cap-budget-top">
              <div className="min-w-0 flex-1">
                <div className="sv2-cap-budget-figures">
                  <span className="sv2-cap-budget-used tabular-nums" data-cap-budget-used="">
                    {bytes(eagerBytes)}
                  </span>
                  <span className="sv2-cap-budget-sep">/</span>
                  <span className="sv2-cap-budget-limit tabular-nums" data-cap-budget-limit="">
                    {budgetBytes > 0 ? bytes(budgetBytes) : "—"}
                  </span>
                  <span className="sv2-cap-budget-caption">
                    {overBudget
                      ? t("settings-v2.cap_budget_over")
                      : t(projection ? "settings-v2.cap_budget_weighted" : "settings-v2.cap_budget_caption")}
                  </span>
                </div>
                <div
                  className="sv2-cap-meter"
                  role="progressbar"
                  aria-label={t("settings-v2.cap_budget_title")}
                  aria-valuenow={pct}
                  aria-valuemin={0}
                  aria-valuemax={100}
                  data-over-budget={overBudget ? "true" : undefined}
                >
                  <div
                    className="sv2-cap-meter-fill"
                    data-tone={overBudget ? "over" : nearBudget ? "warn" : "normal"}
                    style={{ width: `${barWidth}%` }}
                  />
                </div>
                {usage && (
                  <div className="sv2-cap-budget-meta">
                    <span className="tabular-nums">
                      {t("settings-v2.cap_totals_calls", {
                        total: usage.totals.calls_total,
                        direct: usage.totals.calls_direct,
                        folded: usage.totals.calls_folded,
                      })}
                    </span>
                  </div>
                )}
              </div>
            </div>
          )}

          {projection?.unit === "weighted_bytes" && (
            <Disclosure testId="cap-budget-projection">
              <p className="text-submeta text-ink-2">
                {t(projection.source === "session" ? "settings-v2.cap_budget_live" : "settings-v2.cap_budget_reference")}
              </p>
              <ul className="mt-2 space-y-1 text-submeta text-ink-2 tabular-nums">
                {projection.profiles.map((profile) => (
                  <li key={profile.client}>
                    {t("settings-v2.cap_budget_profile", {
                      client: clientLabel(profile.client),
                      used: profile.eager_context_bytes,
                      startup: profile.startup_budget_bytes,
                      discovery: profile.discovery_budget_bytes,
                    })}
                    <p className="text-ink-3">
                      {projection.source === "session" && profile.last_advertised
                        ? t("settings-v2.cap_budget_last_advertised", {
                            used: profile.last_advertised.used_bytes,
                            remaining: profile.last_advertised.remaining_bytes,
                            promoted: profile.last_advertised.promoted_count,
                          })
                        : t("settings-v2.cap_budget_projected_spare", { spare: profile.discovery_spare_bytes })}
                    </p>
                  </li>
                ))}
              </ul>
              <p className="mt-2 text-submeta text-ink-3">{t("settings-v2.cap_budget_weighting")}</p>
            </Disclosure>
          )}

          <div className="sv2-cap-budget-controls">
            <div className="sv2-cap-control-group">
              <SegmentedTrack
                role="radiogroup"
                label={t("settings-v2.cap_window_label")}
                className="sv2-cap-seg"
                thumbClassName="sv2-cap-seg-thumb"
              >
                {CAPABILITY_WINDOWS.map((win, idx) => {
                  const selected = windowRange === win;
                  return (
                    <button
                      key={win}
                      type="button"
                      role="radio"
                      aria-checked={selected}
                      data-selected={selected ? "true" : undefined}
                      data-cap-window={win}
                      tabIndex={selected ? 0 : -1}
                      onClick={() => onWindowChange(win)}
                      onKeyDown={(e) =>
                        onSegmentKey(e, idx, CAPABILITY_WINDOWS.length, (j) => onWindowChange(CAPABILITY_WINDOWS[j]))
                      }
                      className="sv2-cap-seg-btn"
                    >
                      {win === "7d" ? t("settings-v2.cap_window_7d") : t("settings-v2.cap_window_30d")}
                    </button>
                  );
                })}
              </SegmentedTrack>

              <label className="sv2-cap-scene-wrap">
                <span className="sr-only">{t("settings-v2.cap_scene_label")}</span>
                <select
                  aria-label={t("settings-v2.cap_scene_label")}
                  data-cap-scene-select=""
                  value={scene}
                  onChange={(e) => onSceneChange(e.target.value as CapabilityScene)}
                  className="sv2-cap-select"
                >
                  {CAPABILITY_SCENES.map((s) => (
                    <option key={s} value={s}>
                      {sceneLabel(s)}
                    </option>
                  ))}
                </select>
              </label>
            </div>

            {aggregate ? (
              <Button
                tone="secondary"
                size="sm"
                icon="pencil"
                testId="cap-aggregate-edit-main"
                onClick={() => onSceneChange("main")}
              >
                {t("settings-v2.cap_aggregate_edit_main")}
              </Button>
            ) : (
              <div className="sv2-cap-reset-wrap">
                <RowConfirm
                  open={confirmReset}
                  confirm={t("settings-v2.cap_reset_confirm")}
                  busy={resetting}
                  onCancel={() => setConfirmReset(false)}
                  onConfirm={() => void handleConfirmReset()}
                  alignEnd
                  trigger={
                    <Button
                      tone="quiet"
                      size="sm"
                      icon="undo"
                      disabled={resetting || overrideCount === 0}
                      testId="cap-reset-defaults"
                      onClick={() => setConfirmReset(true)}
                    >
                      {overrideCount > 0
                        ? t("settings-v2.cap_reset_defaults_count", { count: overrideCount })
                        : t("settings-v2.cap_reset_defaults")}
                    </Button>
                  }
                />
              </div>
            )}
          </div>

          {error && (
            <div className="border-t border-line">
              <RowFailed text={error} retry={t("settings-skills.retry")} onRetry={onRetry} />
            </div>
          )}
        </div>
      )}
    </Group>
  );
}
