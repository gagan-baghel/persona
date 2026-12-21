import { useEffect, useState } from "react";
import { t } from "../../i18n";
import { errorText } from "../../lib/api";
import { isAgyAccount } from "../../lib/agy-account-group";
import { runsAssistant } from "../../lib/assistant-chat";
import { isLauncherNotLoggedIn, launcherBlock } from "../../lib/launcher-health";
import { launcherModels, machineLaunchers, modelName, type LauncherModels } from "../../lib/launcher-models";
import { launcherSupervisionPolicy } from "../../lib/launcher-supervision";
import { modelQuotaReason } from "../../lib/quota";
import type { Launcher, ModelPick } from "../../lib/types";
import { Button } from "../../ui/atoms";

export function AgySwitchTarget({ mid, machine, manager, model, supervised, disabled, onChange }: {
  mid: string; machine: string; manager?: string; model?: string; supervised: boolean; disabled: boolean;
  onChange: (pick: ModelPick | null) => void;
}) {
  const [accounts, setAccounts] = useState<Launcher[]>();
  const [account, setAccount] = useState("");
  const [catalog, setCatalog] = useState<LauncherModels | null>();
  const [selected, setSelected] = useState("");
  const [error, setError] = useState("");
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    setAccounts(undefined);
    setAccount("");
    setError("");
    onChange(null);
    void machineLaunchers(mid, { purpose: "assistant", manager, signal }).then(result => {
      if (signal.aborted) return;
      setAccounts((result.launchers ?? []).filter(item => isAgyAccount(item.name) && runsAssistant(item) && !launcherBlock(item) && !isLauncherNotLoggedIn(item)
        && (!supervised || launcherSupervisionPolicy(item))));
    }, failure => { if (!signal.aborted) setError(errorText(failure)); });
    return () => controller.abort();
  }, [mid, manager, supervised, revision, onChange]);
  useEffect(() => {
    if (!account) return;
    const controller = new AbortController();
    const { signal } = controller;
    void launcherModels(mid, account, { purpose: "assistant", manager, signal }).then(list => {
      if (signal.aborted) return;
      setCatalog(list);
      const match = list?.models.find(item => item.id === model && !item.custom && !modelQuotaReason(list, item.resolved || item.id) && !modelQuotaReason(list, item.id));
      if (match && match.id !== "default" && !list?.locked) {
        setSelected(match.id);
        onChange({ launcher: account, model: match.id });
      }
    }, failure => { if (!signal.aborted) setError(errorText(failure)); });
    return () => controller.abort();
  }, [mid, account, manager, model, onChange]);
  const hint = t("agy-profiles.choose", { machine });
  return <div className="mt-3 space-y-2 text-meta">
    <p role="status">{hint}</p>
    <select data-target-account="" className="w-full rounded-control bg-inset px-2 py-2" value={account} disabled={disabled || !accounts?.length}
      aria-label={t("agy-profiles.accounts")} onChange={event => {
        onChange(null);
        setCatalog(undefined);
        setSelected("");
        setError("");
        setAccount(event.target.value);
      }}>
      <option value="" disabled>{accounts ? t("agy-profiles.accounts") : t("common.loading")}</option>
      {accounts?.map(item => <option key={item.name} value={item.name}>{item.display_name ? `${item.display_name} · ${item.name}` : item.name}</option>)}
    </select>
    {account && catalog && <select data-target-model="" className="w-full rounded-control bg-inset px-2 py-2" aria-label={hint}
      value={selected} disabled={disabled} onChange={event => {
        setSelected(event.target.value);
        const value = event.target.value;
        onChange(catalog.locked || value === "default" ? { launcher: account } : { launcher: account, model: value });
      }}>
      <option value="" disabled>{hint}</option>
      {catalog.models.filter(item => !item.custom && (!catalog.locked || item.default)).map(item => {
        const reason = modelQuotaReason(catalog, item.resolved || item.id) ?? modelQuotaReason(catalog, item.id);
        return <option key={item.id} disabled={Boolean(reason)} value={item.id}>{modelName(item)}{reason && ` · ${reason}`}</option>;
      })}
    </select>}
    {account && catalog === undefined && !error && <p role="status">{t("common.loading")}</p>}
    {(error || accounts?.length === 0 || (account && catalog !== undefined && !catalog?.models.length)) &&
      <div role="alert" className="space-y-1 text-orange">
        {error || t("agy-profiles.unavailable")}
        <Button size="sm" onClick={() => setRevision(value => value + 1)}>{t("agy-profiles.retry")}</Button>
      </div>}
  </div>;
}
