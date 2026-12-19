import { t } from "../../i18n";
import type { FeedItem } from "../../lib/feed";
import type { MachineHandoffItemState, MachineHandoffJob, MachineHandoffReason } from "../../lib/machine-handoff-wire";
import { href, onLinkClick, type Route } from "../../lib/router";
import { DisclosureSection } from "../../ui/DisclosureSection";
import { Icon } from "../../ui/icons";

function stateLabel(state: MachineHandoffItemState): string {
  switch (state) {
    case "queued": return t("machines-alerts.handoff_queued");
    case "waiting_for_source": return t("machines-alerts.handoff_waiting");
    case "moving": return t("machines-alerts.handoff_moving");
    case "moved": return t("machines-alerts.handoff_moved");
    case "failed": return t("machines-alerts.handoff_failed");
    case "unconfirmed": return t("machines-alerts.handoff_unconfirmed");
    default: return t("machines-alerts.handoff_unknown");
  }
}

function reasonLabel(reason: MachineHandoffReason | undefined): string | undefined {
  switch (reason) {
    case "agent_changed": return t("machines-alerts.handoff_agent_changed");
    case "agent_needs_attention": return t("machines-alerts.handoff_agent_needs_attention");
    case "source_unavailable": return t("machines-alerts.handoff_source_unavailable");
    case "target_unavailable": return t("machines-alerts.handoff_target_unavailable");
    case "workspace_unavailable": return t("machines-alerts.handoff_workspace_unavailable");
    case "start_failed": return t("machines-alerts.handoff_start_failed");
    default: return undefined;
  }
}

export default function MachineHandoffLine({ item }: { item: FeedItem }) {
  const job = item.body as unknown as MachineHandoffJob | undefined;
  if (!job?.items?.length) return null;
  const progress = [
    t("machines-alerts.handoff_moved_count", { count: job.moved, total: job.total }),
    job.failed > 0 && t("machines-alerts.handoff_failed_count", { count: job.failed }),
    job.unconfirmed > 0 && t("machines-alerts.handoff_unconfirmed_count", { count: job.unconfirmed }),
    job.state === "pending" && t("machines-alerts.handoff_in_progress"),
  ].filter(Boolean).join(" · ");
  return (
    <DisclosureSection className="rounded-card border border-line bg-surface text-meta" testId="machine-handoff-summary" chevron="end" chevronClassName="text-ink-3"
      headerClassName="touch-hit flex min-h-11 w-full min-w-0 flex-wrap items-center gap-x-2 gap-y-1 rounded-card px-3 py-2 hover:bg-hover" header={<>
        <Icon name="forward" size={16} className="shrink-0 text-ink-2" />
        <span className="min-w-0 flex-1 font-medium text-ink">
          {t("machines-alerts.handoff_summary", { source: job.source_name, target: job.target_name })}
        </span>
        <span className="text-submeta text-ink-2" aria-live="polite">{progress}</span>
      </>}>
      <ul className="divide-y divide-line border-t border-line px-3">
        {job.items.map((row) => {
          const to: Route | undefined = row.target_session_id ? { name: "session", mid: job.target_machine_id, sid: row.target_session_id } : undefined;
          return <li key={row.session_id} className="py-2" data-handoff-state={row.state}>
            <div className="flex flex-wrap items-baseline justify-between gap-x-2 gap-y-1">
              <span className="min-w-0 break-words text-ink">{row.title || t("lib-format.untitled_session")}</span>
              <span className={row.state === "moved" ? "text-green" : row.state === "failed" ? "text-red" : "text-ink-2"}>
                {stateLabel(row.state)}
              </span>
            </div>
            {row.reason && <p className="mt-0.5 text-submeta text-ink-2">{reasonLabel(row.reason)}</p>}
            {row.state === "unconfirmed" && <p className="mt-0.5 text-submeta text-ink-2">{t("machines-alerts.handoff_unconfirmed_note")}</p>}
            {to && (
              <a href={href(to)} onClick={(event) => onLinkClick(event, to)} className="touch-hit inline-flex items-center text-submeta font-medium text-accent-ink hover:underline">
                {t("machines-alerts.handoff_open_agent")}
              </a>
            )}
          </li>;
        })}
      </ul>
    </DisclosureSection>
  );
}
