// Settings › Agents › Agent preferences › "How Agents open" (#5424, lib/agent-open.ts): where an Agent or a task opened
// from a chat goes, the side panel beside the chat (the default) or a full page. Kept by this browser; a change made in
// another tab shows here too.
import { useEffect, useId, useState } from "react";
import { t } from "../../i18n";
import { AGENT_OPEN_KEY, agentOpenMode, setAgentOpenMode, type AgentOpen } from "../../lib/agent-open";
import { cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { onSegmentKey } from "../../ui/Segmented";
import { AgentOpenSketch } from "./AgentSettingPreviews";

export function AgentOpenRow() {
  const [mode, setMode] = useState(agentOpenMode);
  const hintId = useId();
  useEffect(() => {
    const other = (e: StorageEvent) => {
      if (e.key === AGENT_OPEN_KEY || e.key === null) setMode(agentOpenMode());
    };
    addEventListener("storage", other);
    return () => removeEventListener("storage", other);
  }, []);
  const choose = (next: AgentOpen) => {
    setAgentOpenMode(next);
    setMode(agentOpenMode());
  };
  const options: { v: AgentOpen; label: string }[] = [
    { v: "panel", label: t("settings-agentopen.panel") },
    { v: "page", label: t("settings-agentopen.page") },
  ];
  return (
    <div className="px-4 py-2.5" data-row="" data-settings-row="agent-open">
      <div className="text-meta text-ink" data-row-label="">{t("settings-agentopen.label")}</div>
      <p id={hintId} data-row-hint="" className="mt-0.5 text-submeta leading-snug text-ink-3">{t("settings-agentopen.hint")}</p>
      <div role="radiogroup" aria-label={t("settings-agentopen.label")} aria-describedby={hintId} className="mt-2 grid grid-cols-2 gap-2">
        {options.map(({ v, label }, index) => (
          <button
            key={v}
            type="button"
            role="radio"
            aria-checked={mode === v}
            tabIndex={mode === v ? 0 : -1}
            onClick={() => choose(v)}
            onKeyDown={(event) => onSegmentKey(event, index, options.length, (next) => choose(options[next].v))}
            className={cx(
              "flex min-w-0 flex-col gap-1.5 rounded-card border p-2 text-left focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent",
              mode === v ? "border-accent bg-accent-tint ring-1 ring-accent" : "border-line bg-inset hover:bg-hover",
            )}
          >
            <span className="flex w-full items-center justify-between gap-1 text-label font-medium text-ink">
              {label}
              <Icon name="check" size={14} className={cx("shrink-0 text-accent", mode !== v && "invisible")} />
            </span>
            <AgentOpenSketch mode={v} />
          </button>
        ))}
      </div>
    </div>
  );
}
