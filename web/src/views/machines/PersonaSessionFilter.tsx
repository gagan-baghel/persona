import { useId } from "react";
import { t } from "../../i18n";
import { Row, RowFailed, Switch } from "../settings/SettingsParts";
import { usePersonaSessionFilter } from "./usePersonaSessionFilter";

export function PersonaSessionFilter({ machineID, manager }: { machineID: string; manager?: string }) {
  const hintID = useId();
  const { value, pending, error, refresh, change } = usePersonaSessionFilter(machineID, manager);

  if (!value && !error) return null;
  const label = t("machines-machinedetail.persona_sessions_only");
  return <div className="my-3 rounded-card bg-surface shadow-card">
    {value ? <Row label={label} wrapHint hint={<span id={hintID}>
      {value.scope === "machine" ? t("machines-machinedetail.persona_sessions_machine_hint") : <>
        {t("machines-machinedetail.persona_sessions_hint")}
        {!value.configured && <> {t("machines-machinedetail.persona_sessions_defaults")}</>}
      </>}
    </span>}>
      <Switch on={pending ?? value.on} disabled={pending !== null}
        label={label} describedBy={hintID} onChange={(on) => void change(on)} />
    </Row> : <RowFailed text={t("machines-machinedetail.persona_sessions_load_failed", { error })}
      retry={t("app.retry")} onRetry={refresh} />}
  </div>;
}
