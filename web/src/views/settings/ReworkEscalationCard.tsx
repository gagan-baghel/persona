import { useEffect, useRef, useState } from "react";
import { t } from "../../i18n";
import { errorText, isAbort } from "../../lib/api";
import {
  fetchReworkEscalation,
  saveReworkEscalation,
  type ReworkEscalationRequester,
} from "../../lib/rework-escalation-api";
import { Loading, toast } from "../../ui/atoms";
import { RowFailed } from "./SettingsParts";
import { ReworkEscalationSettings } from "./ReworkEscalationSettings";

type LoadState = "loading" | "ready" | "error";

/**
 * The rework escalation document editor's host lifecycle (#31963), embedded as a block inside the Automation page's
 * Supervision & Orchestration Group. It owns its own GET/PUT through the page's manager-scoped `scopedApi` (injected
 * as `requester`, which stamps X-Persona-Manager) so the document stays independent of the `/assistant` profile patch
 * flow; the editor itself stays a pure controlled form.
 */
export function ReworkEscalationCard({
  disabled,
  requester,
}: {
  /** The page's read-only gate: the loaded profile belongs to another manager. */
  disabled?: boolean;
  /** The AutomationPageInner `scopedApi`. Defaults to the global api client. */
  requester?: ReworkEscalationRequester;
}) {
  const [raw, setRaw] = useState<unknown>(null);
  const [loadState, setLoadState] = useState<LoadState>("loading");
  const [loadError, setLoadError] = useState("");
  const [saving, setSaving] = useState(false);
  const [reloadTick, setReloadTick] = useState(0);
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => { mountedRef.current = false; };
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    setLoadState("loading");
    setLoadError("");
    fetchReworkEscalation(controller.signal, requester).then(
      (doc) => {
        if (controller.signal.aborted || !mountedRef.current) return;
        setRaw(doc);
        setLoadState("ready");
      },
      (e: unknown) => {
        if (controller.signal.aborted || isAbort(e) || !mountedRef.current) return;
        setLoadError(errorText(e));
        setLoadState("error");
      },
    );
    return () => controller.abort();
  }, [requester, reloadTick]);

  const handleSave = async (wire: Record<string, unknown>) => {
    setSaving(true);
    try {
      const saved = await saveReworkEscalation(wire, undefined, requester);
      if (!mountedRef.current) return;
      // The hub echoes the stored document; re-seed the dirty baseline from it so a server-normalized shape wins.
      setRaw(saved);
      toast(t("settings-configuration.saved"), "ok");
    } catch (e) {
      if (!mountedRef.current) return;
      toast(t("settings-assistantsettings.save_failed", { error: errorText(e) }), "error");
    } finally {
      if (mountedRef.current) setSaving(false);
    }
  };

  if (loadState === "loading") {
    return (
      <div className="px-4 py-4" data-rework-escalation-loading="">
        <Loading />
      </div>
    );
  }
  if (loadState === "error") {
    return (
      <RowFailed
        text={loadError || t("settings-configuration.error_failed")}
        retry={t("settings-assistantsettings.retry")}
        onRetry={() => setReloadTick((n) => n + 1)}
      />
    );
  }
  return (
    <div className="px-4 py-3.5" data-rework-escalation-card="">
      <ReworkEscalationSettings raw={raw} disabled={disabled} saving={saving} onSave={handleSave} />
    </div>
  );
}
