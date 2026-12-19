// The alert sheet's section for a limit the node reports nearly used up (#20496, docs/server/machines.md "Health
// problems"): the user's processes or Persona's open files on that computer. What: the count against its limit (and the
// program holding ended processes it never cleaned up, when the node names one). Why: what the limit is and what fails
// at it, and that Persona refuses new Agents there while it is reached. What you can do: quit programs or restart the
// computer, or restart Persona there; hand the work to another computer. Tokens only.
import { formatNumber, t } from "../../i18n";
import { ofLimitLabel, type MachineAlert } from "../../lib/machine-alerts";
import { Button } from "../../ui/atoms";
import { Figure, SheetPart, ShareBar } from "./AlertParts";

export function LimitSection({ alert, redeploy, onHandoff }: {
  alert: MachineAlert & { kind: "processes" | "open_files" };
  /** Redeploy, which restarts Persona on the computer (open files only; shown when the hub can deploy). */
  redeploy?: React.ReactNode;
  onHandoff?: () => void;
}) {
  const { kind, used = 0, limit = 0, severity } = alert;
  const tone = severity === "critical" ? "critical" : severity === "warning" ? "warning" : undefined;
  const files = kind === "open_files";
  return (
    <>
      <SheetPart part="what">
        <div className="grid grid-cols-2 gap-3" data-testid="limit-figures">
          <Figure label={files ? t("machines-alerts.open_files_figure") : t("machines-alerts.processes_figure")} value={ofLimitLabel(used, limit)} tone={tone} />
        </div>
        <div className="mt-2">
          <ShareBar share={limit > 0 ? used / limit : 0} tone={tone} />
        </div>
        {alert.culprit && (
          <p className="mt-2 text-meta leading-relaxed text-ink-2" data-testid="limit-culprit">
            {t("machines-alerts.processes_culprit", { culprit: alert.culprit, number: formatNumber(alert.culpritCount ?? 0) })}
          </p>
        )}
      </SheetPart>
      <SheetPart part="why">
        <p className="text-meta leading-relaxed text-ink-2">{files ? t("machines-alerts.open_files_why") : t("machines-alerts.processes_why")}</p>
        {severity === "critical" && <p className="mt-1.5 text-meta font-medium leading-relaxed text-ink" data-testid="limit-refused">{t("machines-alerts.limit_refused")}</p>}
      </SheetPart>
      <SheetPart part="do">
        <p className="text-meta leading-relaxed text-ink-2">
          {files ? t("machines-alerts.open_files_do") : alert.culprit ? t("machines-alerts.processes_do_culprit", { culprit: alert.culprit }) : t("machines-alerts.processes_do")}
        </p>
        {(onHandoff || (files && redeploy)) && (
          <div className="mt-2 flex flex-wrap gap-2">
            {files && redeploy}
            {onHandoff && (
              <Button tone="secondary" icon="forward" onClick={onHandoff} testId="handoff">
                {t("machines-alerts.handoff")}
              </Button>
            )}
          </div>
        )}
      </SheetPart>
    </>
  );
}
