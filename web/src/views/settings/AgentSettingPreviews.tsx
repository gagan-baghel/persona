import { t } from "../../i18n";
import type { AgentOpen } from "../../lib/agent-open";
import { Icon } from "../../ui/icons";

export function AgentOpenSketch({ mode }: { mode: AgentOpen }) {
  return (
    <span aria-hidden="true" data-agent-open-sketch={mode} className="flex w-full overflow-hidden rounded-control border border-line-strong bg-surface">
      {mode === "panel" && (
        <span className="flex w-2/3 flex-col gap-1.5 border-r border-line px-2 py-1.5">
          <Icon name="home" size={12} className="text-ink-2" />
          <span className="h-1.5 w-2/3 rounded-full bg-line-strong" />
          <span className="ml-auto h-1.5 w-1/2 rounded-full bg-accent/20" />
        </span>
      )}
      <span className="flex min-w-0 flex-1 flex-col gap-1.5 bg-accent-tint px-2 py-1.5">
        <span className="flex items-center gap-1.5 text-accent">
          {mode === "page" && <Icon name="chevronLeft" size={12} />}
          <Icon name="agent" size={12} />
        </span>
        <span className="h-1.5 w-full rounded-full bg-accent/20" />
        <span className="h-1.5 w-2/3 rounded-full bg-accent/20" />
      </span>
    </span>
  );
}

const sample = "mx-4 mb-2.5 rounded-control border border-line bg-inset px-2.5 py-2 text-submeta leading-snug text-ink-2";

export function AgentDetailsPreview({ shown }: { shown: boolean }) {
  return (
    <div className={sample} data-settings-preview="agent-details" data-preview-value={shown}>
      <div className="flex items-center gap-1.5">
        <Icon name="agent" size={14} className="shrink-0 text-accent" />
        <div className="min-w-0 flex-1">
          <p className="font-medium text-ink">{t("settings-agents.preview_agent_title")}</p>
          {shown && <p data-preview-detail="">{t("settings-agents.preview_agent_details", { percent: 42, minutes: 3 })}</p>}
        </div>
        <span className="flex shrink-0 items-center gap-1 text-green">
          <Icon name="check" size={12} />
          {t("settings-agents.preview_agent_done")}
        </span>
      </div>
    </div>
  );
}

export function ChangedFilesPreview({ shown }: { shown: boolean }) {
  return (
    <div className={sample} data-settings-preview="changed-files" data-preview-value={shown}>
      <p className="text-ink">{t("settings-agents.preview_reply")}</p>
      {shown && (
        <div data-preview-file-card="" className="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1 rounded-control border border-line bg-surface px-2 py-1.5">
          <span className="flex min-w-0 flex-1 items-center gap-1.5 font-medium text-ink">
            <Icon name="fileDiff" size={14} className="shrink-0 text-ink-2" />
            {t("chat-turnchanges.title", { count: 2 })}
          </span>
          <span className="shrink-0 font-mono tabular-nums">
            <span className="text-diff-add-fg">+12</span>{" "}
            <span className="text-diff-del-fg">−3</span>
          </span>
          <span className="shrink-0 rounded-chip bg-accent-tint px-2 py-0.5 font-medium text-ink">
            {t("chat-turnchanges.review")}
          </span>
        </div>
      )}
    </div>
  );
}
