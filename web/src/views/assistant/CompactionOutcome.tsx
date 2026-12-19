import { useEffect, useState } from "react";
import { t } from "../../i18n";
import { browserStorage } from "../../lib/compatibility";
import { compactionView } from "../../lib/compaction";
import type { Compaction } from "../../lib/types";
import { IconButton } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

const DONE_SHOWN_MS = 4000;

/** The parent keys this notice by the hub update so each outcome has its own display lifetime. */
export function CompactionOutcome({ sessionKey, compaction, observedRunning, hidden }: {
  sessionKey: string;
  compaction: Compaction;
  observedRunning: boolean;
  hidden: boolean;
}) {
  const dismissedKey = `compact-dismissed:${sessionKey}`;
  const [shown, setShown] = useState(() => {
    let dismissed: string | undefined;
    try { dismissed = browserStorage()?.getItem(dismissedKey) ?? undefined; } catch { dismissed = undefined; }
    return compactionView(compaction, observedRunning ? "running" : undefined, Date.now(), dismissed);
  });
  useEffect(() => {
    if (shown?.kind !== "done") return;
    const timer = setTimeout(() => setShown(null), DONE_SHOWN_MS);
    return () => clearTimeout(timer);
  }, [shown]);

  if (hidden || !shown || shown.kind === "running") return null;
  const dismiss = () => {
    if (shown.kind === "failed") {
      try { browserStorage()?.setItem(dismissedKey, shown.key); } catch { /* storage blocked or full */ }
    }
    setShown(null);
  };
  return (
    <div role="status" className="flex min-h-9 items-center gap-2 rounded-card bg-surface px-3 py-1.5 text-tree-row text-ink-2 shadow-card" style={{ animation: "fade-up 200ms ease-out both" }}>
      {shown.kind === "done" ? (
        <>
          <Icon name="check" size={13} stroke={2.2} className="shrink-0 text-green" />
          <span className="min-w-0 flex-1 truncate">{t("assistant-assistantchat.compacted")}</span>
        </>
      ) : (
        <>
          <Icon name="info" size={13} className="shrink-0 text-red" />
          <span className="min-w-0 flex-1 break-words">{t("assistant-assistantchat.compact_failed", { error: shown.error })}</span>
          <IconButton icon="x" label={t("assistant-assistantchat.close")} onClick={dismiss} size={24} iconSize={13} />
        </>
      )}
    </div>
  );
}
