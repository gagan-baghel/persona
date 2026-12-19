import { useEffect, useState } from "react";
import { t } from "../../i18n";
import { ApiError } from "../../lib/api";
import { Button, Spinner, toast } from "../../ui/atoms";
import {
  loadAutoPopupPreference, saveAutoPopupPreference, useAutoPopupPreference,
} from "./hub-changelog";
import { openLatestWhatsNew } from "./open-whats-new";
import { Row, Switch } from "./SettingsParts";

export function WhatsNewButton() {
  const [opening, setOpening] = useState(false);
  const show = async () => {
    setOpening(true);
    try {
      await openLatestWhatsNew();
    } catch {
      toast(t("whats-new.load_failed"), "error");
    } finally {
      setOpening(false);
    }
  };
  return <Button className="font-sans pointer-coarse:min-h-11" busy={opening}
    onClick={() => { void show(); }}>{t("whats-new.open")}</Button>;
}

export function HubChangelogPreference() {
  const preference = useAutoPopupPreference();
  const [loadState, setLoadState] = useState<"loading" | "unavailable" | "failed" | "ready">("loading");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    void loadAutoPopupPreference(controller.signal).then(
      () => { if (!controller.signal.aborted) setLoadState("ready"); },
      (e: unknown) => {
        if (!controller.signal.aborted) setLoadState(e instanceof ApiError && e.status === 404 ? "unavailable" : "failed");
      },
    );
    return () => controller.abort();
  }, [attempt]);
  const save = async (enabled: boolean) => {
    try {
      await saveAutoPopupPreference(enabled);
    } catch {
      toast(t("whats-new.save_failed"), "error");
    }
  };
  if (loadState === "unavailable") return null;
  const label = t("whats-new.auto_popup");
  return (
    <Row label={label} wrapLabel anchor="changelog-auto-popup">
      {preference.enabled !== undefined
        ? <Switch label={label} on={preference.enabled} disabled={preference.saving} onChange={(on) => { void save(on); }} />
        : loadState === "loading"
          ? <Spinner />
          : <Button onClick={() => { setLoadState("loading"); setAttempt((n) => n + 1); }}>{t("whats-new.retry")}</Button>}
    </Row>
  );
}
