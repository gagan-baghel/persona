import { useId, type ReactNode } from "react";
import { t } from "../../i18n";
import { DisclosureSection } from "../../ui/DisclosureSection";
import { TabPanel, Tabs } from "../../ui/Tabs";

export type DetailTab = "overview" | "progress";

interface Sections {
  tab?: DetailTab;
  onTab: (tab: DetailTab) => void;
  progressCount: number;
  parent: boolean;
  decisionCount: number;
  header: ReactNode;
  stage: ReactNode;
  progress: ReactNode;
  wait: ReactNode;
  blockers: ReactNode;
  blocks: ReactNode;
  communication: ReactNode;
  sources: ReactNode;
  brief: ReactNode;
  agents: ReactNode;
  externalRun: ReactNode;
  decisions: ReactNode;
  notes: ReactNode;
  images: ReactNode;
  quickAdd: ReactNode;
  relations: ReactNode;
  history: ReactNode;
  events: ReactNode;
}

// Both layouts use the same controls and drafts. The relations slot supplies the header and
// repository bindings even when another tab is selected, so keep the panels mounted.
export function TaskDetailSections(s: Sections) {
  const idBase = useId();
  if (!s.tab) return (
    <div className="tasks-core-detail-body">
      {s.header}{s.progress}{s.wait}{s.blockers}{s.blocks}{s.communication}
      {s.sources}{s.brief}{s.agents}{s.externalRun}{s.decisions}{s.notes}{s.images}
      {s.quickAdd}{s.relations}{s.history}{s.events}
    </div>
  );
  const definition = (s.brief || s.decisions) && (
    <div className="task-overview-panel task-definition">
      {s.brief}
      {s.decisionCount ? (
        <DisclosureSection header={t("tasks-core.section_decisions") + " · " + s.decisionCount}
          headerClassName="inline-flex items-center gap-2 text-meta text-ink-2">
          {s.decisions}
        </DisclosureSection>
      ) : s.decisions}
    </div>
  );
  const work = (s.agents || s.sources || s.externalRun) && <>
    {s.agents}
    {s.sources}
    {s.externalRun}
  </>;
  return (
    <div className="tasks-core-detail-body task-detail-tabs">
      {s.header}
      {s.notes}
      <Tabs<DetailTab> label={t("tasks-core.detail_tabs")} idBase={idBase} value={s.tab} onChange={s.onTab}
        items={[
          { id: "overview", label: t("tasks-core.tab_overview") },
          { id: "progress", label: t("tasks-core.tab_progress"), count: s.progressCount },
        ]}
      />
      <TabPanel idBase={idBase} id="overview" hidden={s.tab !== "overview"}>
        <div className="task-overview-hints">
          {s.blockers}
          {s.communication}
        </div>
        <div className="task-detail-columns">
          {s.relations}
          {!s.parent && definition}
          {(work || (s.parent && definition)) && <div className="task-overview-side">
            {s.parent && definition}
            {work}
          </div>}
        </div>
        {s.blocks}
        {s.images}
      </TabPanel>
      <TabPanel idBase={idBase} id="progress" hidden={s.tab !== "progress"}>
        {s.stage}
        {s.wait}
        {s.progress}
        {s.events}
        {s.history}
        {!s.stage && !s.wait && !s.events && !s.history && <p className="task-progress-empty text-meta text-ink-3">{t("tasks-core.no_progress")}</p>}
      </TabPanel>
    </div>
  );
}
