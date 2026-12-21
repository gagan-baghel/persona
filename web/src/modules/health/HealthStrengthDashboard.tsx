import { createContext, useContext, useLayoutEffect, type ReactNode } from "react";
import { t } from "../../i18n";
import { BASE } from "../../lib/base";
import type { UIPush, UISection, UIView } from "../../lib/extension-ui";
import { HEALTH_INTAKE_PAGE, HEALTH_INTAKE_UI } from "../../lib/health-intake-ui";
import { navigate } from "../../lib/router";
import { Button } from "../../ui/atoms";
import { DisclosureSection } from "../../ui/DisclosureSection";
import { ExtensionUI, pageHref, type ExtensionSectionsProps } from "../../views/settings/ExtensionView";
import { ViewSections } from "../../views/extensions/ViewBody";

const HOME = JSON.stringify({ page: "strength.home", home_layout: "dashboard" });
const OVERVIEW = JSON.stringify({ page: "strength.overview", home_layout: "dashboard" });

type StrengthShortcut = "history" | "library";
export type StrengthDetail = UIPush & { shortcut?: StrengthShortcut };

export interface StrengthDashboardOptions {
  onSummary: (summary: string | null) => void;
  onOpen: (page: StrengthDetail) => void;
  onReports: () => void;
  onCoach: () => void;
}

type Options = StrengthDashboardOptions & { onFallback: () => void };
const Dashboard = createContext<Options | null>(null);

export function HealthStrengthDashboard(options: Options) {
  function openPage(page: UIPush): boolean {
    if (page.presentation === "sheet" || (page.ui && page.ui !== HEALTH_INTAKE_PAGE)) return false;
    switch (strengthPage(page.state)) {
      case "strength.overview":
        navigate(pageHref(HEALTH_INTAKE_UI, HEALTH_INTAKE_PAGE, page.state));
        return true;
      case "strength.exercise":
      case "strength.edit":
        options.onOpen(page);
        return true;
      default:
        return false;
    }
  }
  return (
    <div data-testid="health-today-strength">
      <Dashboard.Provider value={options}>
        <ExtensionUI extension={HEALTH_INTAKE_UI} ui={HEALTH_INTAKE_PAGE} state={HOME} compact
          renderSections={StrengthSections} openPage={openPage}
          onFailed={options.onFallback} onUnsupported={options.onFallback} />
      </Dashboard.Provider>
    </div>
  );
}

function strengthPage(state?: string): unknown {
  try {
    return state ? JSON.parse(state)?.page : undefined;
  } catch {
    return undefined;
  }
}

function StrengthSections(props: ExtensionSectionsProps) {
  const { onSummary, onFallback, onOpen, onReports, onCoach } = useContext(Dashboard)!;
  const byKey = new Map(props.view.sections.map((section) => [section.key, section]));
  // These three sections are present even for new users. The other four depend on their data.
  const recent = byKey.get("recent_session");
  const trend = byKey.get("trend");
  const overview = byKey.get("overview");
  const upgraded = Boolean(recent && trend && overview);
  const pending = byKey.get("pending_workouts");
  const plan = byKey.get("today_plan");
  const muscles = byKey.get("muscle_summary");
  const records = byKey.get("records");
  const hasSession = recent?.items.some((item) => item.type === "stat_grid");
  const summary = upgraded ? pending?.title || plan?.title || (hasSession ? recent?.title : null) || t("health.dashboard_no_plan") : null;
  useLayoutEffect(() => {
    if (upgraded) onSummary(summary);
    else onFallback();
  }, [upgraded, summary, onSummary, onFallback]);
  useLayoutEffect(() => () => onSummary(null), [onSummary]);

  if (!recent || !trend || !overview) return null;
  const recentStats = { ...recent, items: recent.items.filter((item) => item.type !== "row") };
  const recentRows = recent.items.filter((item) => item.type === "row");
  const overviewPush = overview.items.find((item) => item.action?.push)?.action?.push;
  const render = (...sections: UISection[]) => <ViewSections {...props} view={{ ...props.view, sections }} />;
  return (
    <div className="health-strength-layout">
      {pending && <div className="health-strength-priority" data-strength-section={pending.key}>{render(pending)}</div>}
      {plan && (
        <div className="health-strength-priority" data-strength-section={plan.key}>
          <PlanSection section={plan} render={render} />
        </div>
      )}
      {!pending && !plan && (
        <section className="health-strength-priority p-3">
          <h3 className="text-card-title font-semibold">{t("health.dashboard_no_plan")}</h3>
          <Button tone="primary" className="health-dashboard-action mt-2" icon="chat" onClick={onCoach}>{t("health.dashboard_ask_coach")}</Button>
        </section>
      )}
      <div className="health-strength-recent" data-strength-section={recent.key}>
        {render(recentStats, ...(muscles ? [muscles] : []), trend)}
        {(recentRows.length > 0 || records) && (
          <DisclosureSection header={t("health.dashboard_session_details")} headerClassName="health-strength-more">
            {render(...(recentRows.length ? [{ ...recent, title: undefined, items: recentRows }] : []), ...(records ? [records] : []))}
          </DisclosureSection>
        )}
      </div>
      <div className="health-strength-shortcuts">
        <Button tone="quiet" icon="history" className="health-dashboard-action" onClick={() => onOpen({ state: OVERVIEW, shortcut: "history", title: t("health.dashboard_history") })}>
          {t("health.dashboard_history")}
        </Button>
        <Button tone="quiet" icon="book" className="health-dashboard-action" onClick={() => onOpen({ state: OVERVIEW, shortcut: "library", title: t("health.dashboard_library") })}>
          {t("health.dashboard_library")}
        </Button>
        <Button tone="quiet" icon="file" className="health-dashboard-action" onClick={onReports}>{t("health.reports")}</Button>
      </div>
      {overviewPush ? (
        <OverviewLink push={overviewPush} />
      ) : render(overview)}
    </div>
  );
}

function PlanSection({ section, render }: { section: UISection; render: (...sections: UISection[]) => ReactNode }) {
  const exercises = section.items.filter((item) => item.type === "row");
  if (exercises.length <= 2) return render(section);
  return (
    <>
      {render({ ...section, footer: undefined, items: exercises.slice(0, 2) })}
      <DisclosureSection header={t("health.dashboard_plan_exercises")} headerClassName="health-strength-more">
        {render({ ...section, title: undefined, footer: undefined, items: exercises.slice(2) })}
      </DisclosureSection>
      {render({ ...section, title: undefined, items: section.items.filter((item) => item.type !== "row") })}
    </>
  );
}

function OverviewLink({ push }: { push: UIPush }) {
  const path = pageHref(HEALTH_INTAKE_UI, push.ui || HEALTH_INTAKE_PAGE, push.state);
  return (
    <a href={BASE + path} className="health-overview-link" data-testid="health-today-strength-open" onClick={(event) => {
      if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return;
      event.preventDefault();
      navigate(path);
    }}>
      {t("health.dashboard_overview")}
    </a>
  );
}

function shortcutView(view: UIView, shortcut: StrengthShortcut): UIView {
  if (strengthPage(view.state) !== "strength.overview") return view;
  const keys = shortcut === "history" ? ["recent_session", "records"] : ["exercises", "offline_library"];
  const sections = view.sections.filter((section) => section.key && keys.includes(section.key));
  return sections.length ? { ...view, sections } : view;
}

export function HealthStrengthDetail({ page, onClose }: { page: StrengthDetail; onClose: () => void }) {
  const render = page.shortcut === "history" ? HistorySections : page.shortcut === "library" ? LibrarySections : undefined;
  return (
    <ExtensionUI extension={HEALTH_INTAKE_UI} ui={page.ui || HEALTH_INTAKE_PAGE} state={page.state}
      title={page.title} bare history={false} onClose={onClose} renderSections={render} />
  );
}

function HistorySections(props: ExtensionSectionsProps) {
  return (
    <>
      <ViewSections {...props} view={shortcutView(props.view, "history")} />
      <OverviewLink push={{ state: OVERVIEW }} />
    </>
  );
}

function LibrarySections(props: ExtensionSectionsProps) {
  return <ViewSections {...props} view={shortcutView(props.view, "library")} />;
}
