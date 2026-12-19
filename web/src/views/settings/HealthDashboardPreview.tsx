import { t } from "../../i18n";
import { cx } from "../../ui/atoms";

export function HealthDashboardPreview({ on }: { on: boolean }) {
  const plan = t("settings-labs.health_dashboard_sample_plan");
  const exercise = t("settings-labs.health_dashboard_sample_exercise");
  const recent = t("settings-labs.health_dashboard_sample_recent");
  const sets = t("settings-labs.health_dashboard_sample_sets");
  const report = t("settings-labs.health_dashboard_sample_report");
  const manage = t("settings-labs.health_dashboard_sample_manage");
  const planCard = <div><strong>{plan}</strong><div>{exercise}</div></div>;
  const recentCard = <div><strong>{recent}</strong><div>{sets}</div></div>;
  return (
    <div className="mt-2 rounded-control border border-line bg-inset p-2.5 text-submeta" data-settings-preview="health-dashboard" data-preview-value={on ? "on" : "off"}>
      <p className="mb-1.5 font-medium">{t("settings-labs.preview")}</p>
      <div className="grid gap-2" style={{ gridTemplateColumns: "repeat(auto-fit, minmax(min(100%, 14rem), 1fr))" }}>
        {[false, true].map((next) => (
          <div key={String(next)} aria-current={next === on || undefined} className={cx(
            "min-w-0 rounded-control bg-surface p-2 break-words",
            next === on ? "ring-1 ring-accent" : "border border-line",
          )}>
            <p className="mb-1 font-medium">{t(next ? "settings-labs.graph_preview_after" : "settings-labs.graph_preview_before")}</p>
            <div className="grid gap-1 text-ink-2" style={{ gridTemplateColumns: next ? "minmax(0, 6fr) minmax(5.5rem, 4fr)" : "minmax(0, 7fr) minmax(5.5rem, 3fr)" }}>
              <div className="min-w-0 rounded-control bg-inset p-1">
                <strong>{t("settings-labs.health_workspace_preview_chat")}</strong>
                <div>{exercise}</div>
              </div>
              <div className="grid min-w-0 gap-1">
                {next && <span>{manage}</span>}
                {next && planCard}
                {recentCard}
                <span>{report}</span>
                {!next && <span>{manage}</span>}
              </div>
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}
