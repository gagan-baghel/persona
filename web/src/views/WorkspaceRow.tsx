// The right-hand workspace as drawn (#30419, views/WorkspaceTabs.tsx works out what is in it): its tab row (ui/Tabs) and,
// beside a Persona chat, the picker of the Agent it follows. The side panel loads it only once the trial is on, apart
// from its own chunk, so that chunk does not list ui/Tabs, the menu or the marks among the files it needs: a list the
// first screen carries for every lazy page.
import type { ReactNode } from "react";
import { t } from "../i18n";
import { useStore } from "../lib/store";
import type { WorkspaceTab } from "../lib/workspace";
import { cx, Menu, useMenu, type MenuItem } from "../ui/atoms";
import { Icon } from "../ui/icons";
import { PANEL_TITLE_TEXT } from "../ui/PanelHeader";
import { onSegmentKey, SegmentedTrack } from "../ui/Segmented";
import { StatusMark } from "../ui/StatusMark";
import { Tabs, type TabItem } from "../ui/Tabs";
import { useSidewaysRow } from "../ui/use-sideways-row";
// types only from WorkspaceTabs: a value imported from it would make that module a chunk shared by two lazy parts
import type { ChatAgent } from "./WorkspaceTabs";

export function WorkspaceTabRow({ items, value, onChange, onClose, end, narrow }: {
  items: TabItem<WorkspaceTab>[];
  value: WorkspaceTab;
  onChange: (id: WorkspaceTab) => void;
  onClose: () => void;
  end: ReactNode;
  narrow?: boolean;
}) {
  if (narrow) return <WorkspaceSegments items={items} value={value} onChange={onChange} end={end} />;
  return (
    <Tabs
      items={items}
      value={value}
      onChange={onChange}
      label={t("sidepanel.workspace")}
      onClose={onClose}
      closeLabel={t("side-question.close_tab")}
      end={end}
      data-workspace-tabs=""
      className="shrink-0 flex-nowrap px-3 pt-2"
    />
  );
}

/** Where the panel covers the page (below lg, a phone's whole screen): the same tabs as one segmented control, the
 *  panel's × at its end (#30419, the plan's phone layout). A radio group on SegmentedTrack (docs/design/DESIGN_SYSTEM.md
 *  3.7.1.1; a page writes no tab list of its own), words without marks so four fit a phone's width, each as wide as the
 *  others while they fit and the row scrolling sideways when they do not, the chosen one kept in view. The temporary one
 *  has no × of its own here: the panel's × closes it with the panel, as it does on a wide screen. */
function WorkspaceSegments({ items, value, onChange, end }: {
  items: TabItem<WorkspaceTab>[];
  value: WorkspaceTab;
  onChange: (id: WorkspaceTab) => void;
  end: ReactNode;
}) {
  const row = useSidewaysRow({ chosen: value });
  const choose = (i: number) => {
    const id = items[i]?.id;
    if (id && id !== value) onChange(id);
  };
  return (
    <div data-workspace-tabs="" data-workspace-segments="" className="flex shrink-0 items-center gap-2 border-b border-line px-3 py-2">
      <SegmentedTrack ref={row} role="radiogroup" label={t("sidepanel.workspace")} className="flex min-w-0 flex-1 gap-0.5 overflow-x-auto rounded-control p-0.5 scrollbar-none" thumbClassName="rounded-chip">
        {items.map((it, i) => {
          const on = it.id === value;
          return (
            <button
              key={it.id}
              type="button"
              role="radio"
              aria-checked={on}
              data-selected={on}
              data-workspace-segment={it.id}
              data-testid={it.testId}
              tabIndex={on ? 0 : -1}
              onClick={() => choose(i)}
              onKeyDown={(e) => onSegmentKey(e, i, items.length, choose)}
              className={cx(
                "touch-hit relative z-[1] flex h-8 min-w-fit flex-1 items-center justify-center gap-1 rounded-chip px-2.5 text-meta whitespace-nowrap transition-colors motion-reduce:transition-none",
                on ? "font-medium text-ink" : "text-ink-3",
              )}
            >
              <span className={it.id === "temp" ? "max-w-28 truncate" : undefined}>{it.label}</span>
              {it.trailing}
            </button>
          );
        })}
      </SegmentedTrack>
      {end}
    </div>
  );
}

/** The Agent a Persona chat's workspace follows, as the slim bar's title: its state, name and computer; a menu of the
 *  chat's Agents changes it, the tab shown staying. */
export function SubjectPicker({ agents, shown, onPick }: { agents: readonly ChatAgent[]; shown?: ChatAgent; onPick: (a: ChatAgent) => void }) {
  const menu = useMenu();
  const machines = useStore((s) => s.machines);
  const where = (mid: string) => machines.find((m) => m.id === mid)?.name || mid;
  const items: MenuItem[] = agents.map((a) => ({
    key: a.key, label: a.label, state: a.state, hint: where(a.mid), radio: true, checked: a === shown, onSelect: () => onPick(a),
  }));
  return (
    <div className="min-w-0 flex-1">
      <button
        type="button"
        data-workspace-subject={shown?.key ?? ""}
        aria-haspopup="menu"
        aria-expanded={Boolean(menu.anchor)}
        aria-label={t("sidepanel.pick_agent")}
        onClick={menu.open}
        className="touch-hit -ml-1.5 flex max-w-full min-w-0 items-center gap-1.5 rounded-control px-1.5 py-1 text-left hover:bg-hover"
      >
        {shown?.state && <StatusMark state={shown.state} size="sm" label={false} />}
        <span className={cx("min-w-0 truncate", PANEL_TITLE_TEXT)}>{shown?.label ?? ""}</span>
        {shown && <span className="shrink-0 text-submeta text-ink-3">· {where(shown.mid)}</span>}
        <Icon name="chevron" size={12} stroke={2.1} className="shrink-0 text-ink-3" />
      </button>
      {menu.anchor && <Menu anchor={menu.anchor} onClose={menu.close} items={items} width={320} />}
    </div>
  );
}
