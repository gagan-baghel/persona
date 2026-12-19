import { useSyncExternalStore } from "react";
import { t } from "../../i18n";
import { hasSelectiveUnreadRules, saveAgentsDisplay, useAgentsDisplay, useAgentIntroducedUnreadSupported, useAgentsDisplayEditable, useHideAgentIntroducedUnread } from "../../lib/agents-display";
import { removeStoredValue, storedValue, storeValue } from "../../lib/compatibility";
import { Icon } from "../../ui/icons";

const KEY = "persona.agentIntroducedUnreadHintDismissed";
const listeners = new Set<() => void>();
let fallback = false;
const read = () => storedValue(KEY) === "1" || fallback;
const sub = (fn: () => void) => { listeners.add(fn); return () => { listeners.delete(fn); }; };
const emit = () => listeners.forEach((fn) => fn());
export const dismissAgentIntroducedUnreadHint = (): void => { fallback = true; storeValue(KEY, "1"); emit(); };
export const resetAgentIntroducedUnreadHintDismissed = (): void => { fallback = false; removeStoredValue(KEY); emit(); };

export function AgentIntroducedUnreadControl({ count, showing, onToggleShowing }: { count: number; showing: boolean; onToggleShowing: () => void }) {
  const enabled = useHideAgentIntroducedUnread(), supported = useAgentIntroducedUnreadSupported(), editable = useAgentsDisplayEditable();
  const selective = hasSelectiveUnreadRules(useAgentsDisplay().value);
  const dismissed = useSyncExternalStore(sub, read, read);
  if (count <= 0) return null;
  if (enabled) {
    const k = showing ? (count === 1 ? "shown_one" : "shown_other") : (count === 1 ? "hidden_one" : "hidden_other");
    return (
      <div data-testid="unread-agent-introduced-filter" className="mt-1 flex items-center gap-1.5 rounded-row bg-inset/70 px-2 py-1 text-xs text-ink-2">
        <Icon name="filter" size={11} stroke={2} className="shrink-0 text-ink-3" />
        <span className="min-w-0 flex-1 truncate">{t(selective ? `agents-unread.background_unread_${k}` : `agents-unread.agent_introduced_unread_${k}`, { count })}</span>
        <button type="button" onClick={onToggleShowing} className="touch-hit relative z-10 shrink-0 whitespace-nowrap rounded-control px-1.5 py-0.5 text-xs font-medium text-accent-ink hover:bg-hover">{t(showing ? "agents-unread.agent_introduced_unread_hide" : "agents-unread.agent_introduced_unread_show")}</button>
      </div>
    );
  }
  if (!supported || dismissed) return null;
  return (
    <div data-testid="unread-agent-introduced-hint" className="mt-1 flex items-start gap-1.5 rounded-[8px] bg-inset/70 px-2 py-1.5 text-xs leading-snug text-ink-2 shadow-hairline">
      <div className="min-w-0 flex-1">
        <p className="text-ink-2">{t(count === 1 ? "agents-unread.agent_introduced_unread_hint_one" : "agents-unread.agent_introduced_unread_hint_other", { count })}</p>
        <button type="button" data-testid="unread-agent-introduced-enable" disabled={!editable} onClick={() => void saveAgentsDisplay({ hide_agent_introduced_unread: true })} className="touch-hit relative z-10 mt-1 inline-flex items-center rounded-control bg-surface px-2 py-0.5 text-xs font-medium text-accent-ink shadow-btn hover:bg-hover disabled:opacity-50">{t("agents-unread.agent_introduced_unread_enable")}</button>
      </div>
      <button type="button" data-testid="unread-agent-introduced-dismiss" aria-label={t("agents-unread.agent_introduced_unread_dismiss")} onClick={dismissAgentIntroducedUnreadHint} className="touch-hit relative z-10 flex size-5 shrink-0 items-center justify-center rounded-control text-ink-3 hover:bg-hover hover:text-ink"><Icon name="x" size={11} stroke={2.2} /></button>
    </div>
  );
}
export default AgentIntroducedUnreadControl;
