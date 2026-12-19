import { useEffect, useState } from "react";
import { t } from "../../i18n";
import { api } from "../../lib/api";
import { MANAGER_HEADER } from "../../lib/manager-choice";

/** A metadata-only preview; never sends a key or contacts the model provider. */
export function useClaudeAPIWarning(input: object | null, manager?: string) {
 const key = JSON.stringify(input);
 const [result, setResult] = useState({ key: "", warning: "", ready: false });
 useEffect(() => {
  if (key === "null") return;
  const controller = new AbortController();
  api<{ api_warning?: string }>("/launchers/api-risk", {
   method: "POST", json: JSON.parse(key), signal: controller.signal,
   headers: manager ? { [MANAGER_HEADER]: manager } : undefined,
  }).then((r) => { if (!controller.signal.aborted) setResult({ key, warning: r.api_warning ?? "", ready: true }); })
   .catch(() => { if (!controller.signal.aborted) setResult({ key, warning: t("settings-modelconfiguration.claude_api_preview_unavailable"), ready: true }); });
  return () => controller.abort();
 }, [key, manager]);
 return { ...(result.key === key ? result : { warning: "", ready: key === "null" }), loaded: key === "null" || result.ready };
}

export function ClaudeAPIWarning({ warning }: { warning?: string }) {
 return warning ? <div role="note" data-testid="claude-api-warning" className="rounded-control bg-inset px-3 py-2.5 text-label text-ink-2">{warning}</div> : null;
}
