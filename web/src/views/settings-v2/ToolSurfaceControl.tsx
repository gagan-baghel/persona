import { useEffect, useId, useState } from "react";
import { t } from "../../i18n";
import { ApiError, errorText, isAbort } from "../../lib/api";
import { Button, Dialog, Switch } from "../../ui/atoms";
import { Row, RowFailed, SettingsHint } from "../settings/SettingsParts";
import {
  getToolSurface,
  isUnsupportedCapabilityError,
  putToolSurface,
  type ToolSurfaceConfig,
  type ToolSurfaceMode,
} from "./capabilities-api";

export function ToolSurfaceControl({ manager, onChanged }: { manager: string; onChanged: () => void }) {
  const [config, setConfig] = useState<ToolSurfaceConfig | null>(null);
  const [error, setError] = useState("");
  const [saveError, setSaveError] = useState("");
  const [reload, setReload] = useState(0);
  const [pending, setPending] = useState<ToolSurfaceMode | null>(null);
  const [saving, setSaving] = useState(false);
  const hint = useId();
  const confirmation = useId();

  useEffect(() => {
    const controller = new AbortController();
    setError("");
    getToolSurface(manager, controller.signal).then(
      (value) => { if (!controller.signal.aborted) setConfig(value); },
      (failure) => {
        if (controller.signal.aborted || isAbort(failure) || isUnsupportedCapabilityError(failure)
          || (failure instanceof ApiError && failure.status === 403)) return;
        setError(errorText(failure));
      },
    );
    return () => controller.abort();
  }, [manager, reload]);

  if (error) return <RowFailed text={error} retry={t("settings-skills.retry")} onRetry={() => setReload((n) => n + 1)} />;
  if (!config || !isMode(config.configured_mode) || !isMode(config.effective_mode)) return null;
  const locked = Boolean(config.file_mode) || config.source === "manager_file";
  const scope = t(config.includes_directions ? "settings-v2.cap_surface_scope_directions" : "settings-v2.cap_surface_scope_main");
  const apply = async () => {
    if (!pending || saving || locked) return;
    setSaving(true);
    setSaveError("");
    try {
      const value = await putToolSurface(manager, pending, config.configured_mode);
      setConfig(value);
      onChanged();
    } catch (failure) {
      if (failure instanceof ApiError && failure.status === 409) {
        setConfig(null);
        setReload((n) => n + 1);
        onChanged();
        setSaveError(t("settings-v2.cap_surface_conflict"));
      } else {
        setSaveError(t("settings-v2.cap_surface_save_failed", { error: errorText(failure) }));
      }
    } finally {
      setSaving(false);
      setPending(null);
    }
  };
  const close = () => { if (!saving) setPending(null); };
  return (
    <>
      <Row
        anchor="main-tool-surface"
        label={t("settings-v2.cap_surface_title")}
        hint={
          <>
            {scope}{" "}
            {t("settings-v2.cap_surface_active", { mode: modeLabel(config.effective_mode) })}
            {" "}
            {config.source === "load_all_tools" ? t("settings-v2.cap_surface_paused") : t("settings-v2.cap_surface_hint")}
            {locked && <> {t("settings-v2.cap_surface_file")}</>}
          </>
        }
        hintId={hint}
        wrapHint
        wrapLabel
      >
        <Switch
          label={t("settings-v2.cap_surface_title")}
          describedBy={hint}
          on={(config.file_mode ?? config.configured_mode) === "compact"}
          disabled={locked || saving}
          onChange={(on) => {
            setSaveError("");
            setPending(on ? "compact" : "legacy");
          }}
        />
      </Row>
      {saveError && <SettingsHint alert>{saveError}</SettingsHint>}
      <Dialog
        open={pending !== null}
        onClose={close}
        title={t("settings-v2.cap_surface_confirm_title")}
        describedBy={confirmation}
        footer={
          <div className="flex flex-wrap justify-end gap-2">
            <Button tone="quiet" disabled={saving} onClick={close}>{t("common.cancel")}</Button>
            <Button tone="primary" busy={saving} disabled={saving} testId="cap-surface-confirm" onClick={() => void apply()}>
              {t("settings-v2.cap_surface_confirm_action")}
            </Button>
          </div>
        }
      >
        <p id={confirmation} className="text-meta leading-relaxed text-ink-2">
          {scope}{" "}
          {t(pending === "compact" ? "settings-v2.cap_surface_confirm_compact" : "settings-v2.cap_surface_confirm_legacy")}
        </p>
      </Dialog>
    </>
  );
}

function isMode(value: unknown): value is ToolSurfaceMode {
  return value === "legacy" || value === "compact";
}

function modeLabel(mode: ToolSurfaceMode): string {
  return t(mode === "compact" ? "settings-v2.cap_surface_compact" : "settings-v2.cap_surface_legacy");
}
