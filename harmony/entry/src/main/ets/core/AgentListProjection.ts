export interface AgentListRow {
  // The core key includes the owning Hub and manager when source filters are enabled.
  id: string;
  raw: Record<string, Object>;
  source: Object;
  /** Scoped directory ID of the owning top-level row. Explicitly pinned children keep their own entry. */
  familyRoot?: string;
  familyState?: string;
  familyView?: Record<string, Object>;
}
export interface AgentListPreferences {
  pinsSpaces: string[];
  pinsSessions: string[];
  mutesSpaces: string[];
  mutesSessions: string[];
  mutesAllowed: string[];
}
export interface AgentListInput {
  rows: AgentListRow[];
  includeSourceFilters?: boolean;
  history: boolean;
  grouping: string;
  quick: string;
  machineFilter: string;
  query: string;
  reading: boolean;
  kept: string[];
  machines: Record<string, Object>[];
  coreSettings: Record<string, Object>;
  preferencesFor(row: AgentListRow): AgentListPreferences;
  machineIdentity(row: AgentListRow): string;
  machineName(row: AgentListRow): string;
  /** Pending cards, read only by the core's AgentView fallback for sessions from an older manager. */
  interactions?: Record<string, Object>[];
}
export interface CoreAgentListGroup {
  id: string;
  title: string;
  rows: string[];
  visible_rows: string[];
  folded: boolean;
  parent?: string;
  state_counts?: Record<string, Object>;
  spoken?: string;
  presentation?: string;
  titleKey?: string;
  subtitle?: string;
  // An app supplied the position of this project (for example a Codex sidebar pin/order).
  fixedProjectOrder?: boolean;
  firstProject?: boolean;
  lastProject?: boolean;
  capped?: boolean;
  held_seen?: string[];
}
export interface CoreAgentListProjection {
  counts: Record<string, Object>;
  filter_counts?: Record<string, Object>;
  groups: CoreAgentListGroup[];
  unread_shown: string[];
  filtered?: string[];
  /** Actual sessions matched before their parent is added as display context. */
  matchedMembers?: string[];
  /** The query and machine matches before a phone quick filter is applied. */
  queryMatches?: string[];
  unpinned?: string[];
  quiet_title?: string | null;
}
export interface CoreSortInput {
  sessions: Record<string, Object>[];
  machines: Record<string, Object>[];
  pins: Record<string, Object>;
  mutes: Record<string, Object>;
  settings: Record<string, Object>;
  /** Per-Hub preferences from #9027; the legacy maps belong to the default Hub. */
  hub_preferences?: Record<string, Object>;
  /** Manager-qualified preferences override the Hub default only for that manager. */
  manager_preferences?: Record<string, Object>;
  interactions?: Record<string, Object>[];
}
export type CoreProjectSort = (input: string) => string;
