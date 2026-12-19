import { useEffect, useState } from "react";
import { t } from "../../i18n";
import { api, errorText } from "../../lib/api";
import { MANAGER_HEADER } from "../../lib/manager-choice";
import { toast } from "../../ui/atoms";
import { Group, Row, Switch } from "./SettingsParts";

interface ParkWatchProfile {
  manager?: string;
  park_watch_auto_approve?: boolean;
}

/** Command-watch approval lives apart from supervision and task follow-up so its write and rollback stay local. */
export function ParkWatchAutoApprove({ manager, profile, onSaved }: {
  manager: string;
  profile: object | null;
  onSaved?: (profile: ParkWatchProfile) => void;
}) {
  const current = profile as ParkWatchProfile | null;
  const stored = current?.park_watch_auto_approve;
  const [value, setValue] = useState(stored);
  const [busy, setBusy] = useState(false);

  useEffect(() => { setValue(stored); }, [stored, manager]);

  if (typeof stored !== "boolean" || typeof value !== "boolean" || !profile) return null;
  const readOnly = current?.manager !== manager;
  const label = t("settings-park-watch.auto_approve");

  const save = async (on: boolean) => {
    if (busy || readOnly || value === on) return;
    const before = value;
    setBusy(true);
    setValue(on);
    try {
      const saved = await api<ParkWatchProfile>("/assistant", {
        method: "PUT",
        headers: { [MANAGER_HEADER]: manager },
        json: { park_watch_auto_approve: on },
      });
      if (saved.manager !== manager || saved.park_watch_auto_approve !== on) {
        throw new Error(t("settings-park-watch.unconfirmed"));
      }
      setValue(saved.park_watch_auto_approve);
      onSaved?.(saved);
    } catch (e) {
      setValue(before);
      toast(t("settings-assistantsettings.save_failed", { error: errorText(e) }), "error");
    } finally {
      setBusy(false);
    }
  };

  return (
    <Group title={t("settings-park-watch.title")}>
      <Row anchor="park-watch-auto-approve" label={label} hint={t("settings-park-watch.hint")} wrapHint>
        <Switch on={value} onChange={(on) => void save(on)} disabled={busy || readOnly} label={label} />
      </Row>
    </Group>
  );
}
