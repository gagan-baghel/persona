// A compact row for a cluster of consecutive read / search / command steps (WorkGroup.tsx clusterWorkChildren). Nothing
// in the app draws one yet, only its tests: it is a file of its own so the chat's first screen does not carry it (a
// memo() component stays in a bundle that imports its module, drawn or not).
import { memo, useEffect, useState } from "react";
import { t } from "../../i18n";
import { Collapse, cx, Spinner } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { ActionRow, CHEVRON_SLOT, STATUS_SLOT } from "./ActionRow";
import type { WorkClusterNode, WorkProps } from "./WorkGroup";

/** Compact collapsible row for a cluster of consecutive read/search/command steps. */
export const ClusterRow = memo(function ClusterRow({ cluster, p, live }: { cluster: WorkClusterNode; p: WorkProps; live?: boolean }) {
  const running = Boolean(live && cluster.hasRunning);
  const hasError = cluster.hasError;
  const autoOpen = running || hasError;
  const [open, setOpen] = useState(autoOpen);
  useEffect(() => {
    if (autoOpen) setOpen(true);
  }, [autoOpen]);
  return (
    <div className="flex min-w-0 flex-col" data-work-cluster={cluster.category}>
      <button
        type="button"
        onClick={() => setOpen((o) => !o)}
        aria-expanded={open}
        className="group flex w-full min-w-0 items-center gap-1.5 rounded-[8px] px-2 py-[3px] text-left select-none transition-colors duration-150 hover:bg-tool-hover motion-reduce:transition-none [@media(pointer:coarse)]:min-h-10"
      >
        <span role="img" aria-label={running ? t("chat-actionrow.status_running") : hasError ? t("chat-actionrow.status_error") : t("chat-actionrow.status_done")} className={cx(STATUS_SLOT, hasError && !running && "text-red")}>
          {running ? <Spinner size={12} /> : <Icon name={hasError ? "x" : "layers"} size={13} />}
        </span>
        <span className="min-w-0 truncate text-[length:var(--chat-secondary)] font-medium text-tool-ink">{cluster.label}</span>
        <span className="flex-1" />
        {running && (
          <span className="shrink-0 rounded-[4px] bg-field px-1.5 py-[1px] text-submeta font-medium whitespace-nowrap text-ink-2" data-cluster-badge="running">
            {t("chat-workgroup.cluster_running")}
          </span>
        )}
        {hasError && (
          <span className="shrink-0 rounded-[4px] bg-red-tint px-1.5 py-[1px] text-submeta font-medium whitespace-nowrap text-red" data-cluster-badge="error">
            {t("chat-workgroup.cluster_error")}
          </span>
        )}
        <span aria-hidden className={CHEVRON_SLOT}>
          <Icon name={open ? "chevron" : "chevronRight"} size={13} stroke={2.2} />
        </span>
      </button>
      <Collapse open={open} lazy>
        <div className="mt-0.5 ml-3 flex min-w-0 flex-col border-l border-tool-rail/80 pl-2" data-cluster-children>
          {cluster.children.map((s) => (
            <ActionRow key={s.id} step={s} running={live && !s.result} mid={p.mid} sid={p.sid} trace={p.trace} />
          ))}
        </div>
      </Collapse>
    </div>
  );
});
