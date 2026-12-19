import { t } from "../../i18n";
import { cx } from "../../ui/atoms";
import { Row, settingsFieldClass } from "./SettingsParts";

/** Standard workspace cleanup retention presets supported by Core `/assistant`. */
export const WORKSPACE_CLEANUP_RETENTION_PRESETS = [
  "off",
  "immediate",
  "12h",
  "24h",
  "72h",
  "168h",
] as const;

export type WorkspaceCleanupRetentionPreset = (typeof WORKSPACE_CLEANUP_RETENTION_PRESETS)[number];

/** Default retention when the hub omits the field or has not stored an override yet. */
export const DEFAULT_WORKSPACE_CLEANUP_RETENTION: WorkspaceCleanupRetentionPreset = "24h";

const CUSTOM_HOURS_RE = /^([1-9]\d*)h$/;

/** Returns the effective retention string, falling back to `24h` when absent or blank. */
export function resolveWorkspaceCleanupRetention(value?: string): string {
  const trimmed = value?.trim();
  return trimmed ? trimmed : DEFAULT_WORKSPACE_CLEANUP_RETENTION;
}

export function isPresetWorkspaceCleanupRetention(value: string): value is WorkspaceCleanupRetentionPreset {
  return (WORKSPACE_CLEANUP_RETENTION_PRESETS as readonly string[]).includes(value);
}

/** Parses positive integer hour values (e.g. legacy `manager.json` `"48h"` or `"336h"`). */
export function customRetentionHours(value: string): number | null {
  const match = CUSTOM_HOURS_RE.exec(value);
  if (!match) return null;
  const hours = Number(match[1]);
  return Number.isSafeInteger(hours) && hours > 0 ? hours : null;
}

function customRetentionLabel(value: string): string {
  const hours = customRetentionHours(value);
  if (hours !== null) {
    return t("settings-assistantsettings.workspace_cleanup_retention_custom_hours", { count: hours });
  }
  return t("settings-assistantsettings.workspace_cleanup_retention_custom_raw", { value });
}

/**
 * Shared Core setting row for automatic closed task workspace cleanup retention.
 * Used by both Settings v2 (`AutomationPage`) and legacy Settings (`AssistantSettings`).
 */
export function WorkspaceCleanupRetentionRow({
  value,
  disabled,
  onChange,
}: {
  value?: string;
  disabled?: boolean;
  onChange: (value: string) => void;
}) {
  const resolved = resolveWorkspaceCleanupRetention(value);
  const isCustom = !isPresetWorkspaceCleanupRetention(resolved);

  return (
    <Row
      anchor="workspace-cleanup-retention"
      label={t("settings-assistantsettings.workspace_cleanup_retention")}
      hint={t("settings-assistantsettings.workspace_cleanup_retention_hint")}
      wrapHint
      stackOnNarrow
    >
      <select
        aria-label={t("settings-assistantsettings.workspace_cleanup_retention")}
        value={resolved}
        disabled={disabled}
        className={cx(settingsFieldClass, "w-full sm:w-auto")}
        onChange={(e) => onChange(e.target.value)}
      >
        {isCustom && (
          <option value={resolved}>{customRetentionLabel(resolved)}</option>
        )}
        {WORKSPACE_CLEANUP_RETENTION_PRESETS.map((preset) => (
          <option key={preset} value={preset}>
            {t(`settings-assistantsettings.workspace_cleanup_retention_${preset}`)}
          </option>
        ))}
      </select>
    </Row>
  );
}
