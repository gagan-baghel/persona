// "Calling…" while a call pressed where there was no conversation yet waits for it (dialing.ts, docs/assistant/voice.md
// 6.14): over the new-conversation page's composer while the conversation opens, then in the conversation's composer
// place until its call starts and the bar takes over. Shaped like the bar, with the bar's End as Cancel.
import { useEffect, useState } from "react";
import { t } from "../../../i18n";
import { EASE } from "../../../ui/atoms";
import { Icon } from "../../../ui/icons";
import { hangUp, useShowsDialing, type Dialing } from "../dialing";

/** After this long the line says opening the conversation is still going (the new-conversation page's SLOW_START_MS). */
const SLOW_MS = 8000;

export function VoiceDialing({ dialing }: { dialing: Dialing }) {
  useShowsDialing();
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    const left = SLOW_MS - (Date.now() - dialing.since);
    setSlow(left <= 0);
    if (left <= 0) return;
    const timer = setTimeout(() => setSlow(true), left);
    return () => clearTimeout(timer);
  }, [dialing.since]);
  return (
    <div data-testid="voice-dialing" data-voice-dialing={dialing.ending ? "ending" : dialing.sid ? "connecting" : "opening"} role="status" className="flex min-h-12 items-center gap-2 rounded-card border border-line bg-surface p-1.5 shadow-card" style={{ animation: `pop-in 200ms ${EASE} both` }}>
      <span className="flex size-9 shrink-0 items-center justify-center rounded-full bg-ai-tint text-ai">
        <Icon name="call" size={17} stroke={2} className="animate-pulse busy-motion" />
      </span>
      <span className="min-w-0 flex-1 pl-0.5">
        <span data-testid="voice-dialing-status" className="block truncate text-meta font-medium text-ink">{t("voice.dialing", { name: dialing.label })}</span>
        <span className="block truncate text-submeta text-ink-3">
          {dialing.ending ? t("voice.dialing_ending") : dialing.sid ? t("voice.status_connecting") : slow ? t("voice.dialing_slow") : t("voice.dialing_opening")}
        </span>
      </span>
      {!dialing.ending && <button
        type="button"
        data-testid="voice-dialing-cancel"
        aria-label={t("voice.dialing_cancel")}
        title={t("voice.dialing_cancel")}
        onClick={() => hangUp(dialing)}
        className="touch-hit flex size-9 shrink-0 items-center justify-center rounded-full bg-danger-fill text-white transition-[filter,transform] duration-150 hover:brightness-105 active:scale-[0.94]"
      >
        <Icon name="hangUp" size={17} stroke={1.9} />
      </button>}
    </div>
  );
}
