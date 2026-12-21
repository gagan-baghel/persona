import { harmonyPlacementRows, nativeActionOrder, nativePlacementActions, placementResetPatch,
  placementVisibilityPatch } from './UIPlacementProjection';
import type { NativePlacementActions, UIPlacementChoice, UIPlacementFormFactor, UIPlacementOption, UIPlacementRegion,
  UIPlacementRow } from './UIPlacementProjection';
import type { UIPlacementRead } from './UIPlacementsLegacyCompat';
import type { UIPlacementEditorStatus } from './UIPlacementReads';
import type { UIPlacementID, UIPlacementOp, UIPlacementPatch, UIPlacementVisibility } from '../models/UIPlacementsWire';

export type SecondaryPlacementGroup = 'sidebar' | 'inbox' | 'tasks' | 'agents' | 'terminal' | 'files';
export type SecondaryPlacementSection = 'sidebarConversations' | 'inboxList' | 'inboxDetail' | 'taskBoard' | 'taskDetail' |
  'agentDirectory' | 'agentRow' | 'worktree' | 'agentHistory' | 'terminal' | 'filePreview' | 'fileBrowser' | 'workspaceTabs';

interface SecondaryOption extends UIPlacementOption {
  regular?: UIPlacementVisibility;
  compactOnly?: boolean;
}

interface SecondaryRegion {
  section: SecondaryPlacementSection;
  group: SecondaryPlacementGroup;
  label: string;
  region: UIPlacementRegion;
  options: SecondaryOption[];
}

function option(id: UIPlacementID, label: string, defaultVisibility: UIPlacementVisibility = 'pinned',
  regular?: UIPlacementVisibility, compactOnly: boolean = false): SecondaryOption {
  return { id, label, defaultVisibility, regular, compactOnly };
}

function region(section: SecondaryPlacementSection, group: SecondaryPlacementGroup, id: string, label: string,
  options: SecondaryOption[]): SecondaryRegion {
  return { section, group, label, region: { id, entries: options.map((action: SecondaryOption) => action.id), variants: [] },
    options };
}

// Bundled positions keep the native arrangement before a Hub accepts the catalog binding.
// The Manager recommendation supplies the live binding inventory and accepted edits.
const regions: SecondaryRegion[] = [
  region('sidebarConversations', 'sidebar', 'core/navigation.sidebar-conversations', 'conversation_layout_conversation_list', [
    option('core/navigation.conversation-row-direction-badge', 'conversation_layout_direction_badge', 'hidden'),
  ]),
  region('inboxList', 'inbox', 'core/inbox.list-toolbar', 'conversation_layout_inbox_list', [
    option('core/inbox.filters', 'agent_filter_button'),
    option('core/inbox.search', 'search'),
    option('core/inbox.folders', 'inbox_folder_settings_title'),
    option('core/inbox.source-scopes', 'source'),
    option('core/inbox.history', 'inbox_tab_history'),
    option('core/inbox.history-refresh', 'inbox_history_refresh'),
    option('core/inbox.selection-actions', 'batch_select_toggle'),
  ]),
  region('inboxDetail', 'inbox', 'core/inbox.detail-toolbar', 'conversation_layout_inbox_detail', [
    option('core/inbox.create-todo', 'inbox_add_to_todos'),
    option('core/inbox.hand-off', 'handoff'),
    option('core/inbox.detail-status', 'process'),
    option('core/inbox.reply-quote', 'reply'),
  ]),
  region('taskBoard', 'tasks', 'core/tasks.board-toolbar', 'conversation_layout_task_list', [
    option('core/tasks.board-find', 'search'),
    option('core/tasks.open-detail', 'conversation_layout_open_task'),
  ]),
  region('taskDetail', 'tasks', 'core/tasks.detail-toolbar', 'conversation_layout_task_detail', [
    option('core/tasks.done-check', 'todo_complete'),
    option('core/tasks.quiet', 'core_tasks_quiet'),
    option('core/tasks.delete', 'delete'),
    option('core/tasks.open-deliverables', 'conversation_layout_task_links'),
    option('core/tasks.handoff', 'core_tasks_hand_to_agent'),
  ]),
  region('agentDirectory', 'agents', 'core/agents.directory-actions', 'conversation_layout_agent_directory', [
    option('core/agents.directory-search', 'search_sessions', 'more', 'pinned'),
    option('core/agents.directory-filters', 'agent_filter_button'),
    option('core/agents.directory-grouping', 'grouping', 'pinned', 'more'),
    option('core/agents.directory-style', 'phone_agent_display_title', 'more', undefined, true),
    option('core/agents.directory-new-agent', 'new_agent'),
    option('core/agents.directory-new-in-group', 'project_start_here', 'more'),
    option('core/agents.directory-group-actions', 'conversation_layout_agent_group_actions', 'more'),
  ]),
  region('agentRow', 'agents', 'core/agents.row-menu', 'conversation_layout_agent_row', [
    option('core/agents.row-seen', 'agent_mark_seen', 'more'),
    option('core/agents.row-pin', 'agent_pin', 'more'),
    option('core/agents.row-rename', 'rename', 'more'),
    option('core/agents.row-mute', 'mute', 'more'),
    option('core/agents.row-close', 'close', 'more'),
    option('core/agents.row-delete', 'delete', 'more'),
  ]),
  region('worktree', 'agents', 'core/agents.worktree-actions', 'tree_actions', [
    option('core/agents.worktree-open', 'project_view_worktree', 'more'),
    option('core/agents.worktree-new-agent', 'project_start_here', 'more'),
    option('core/agents.worktree-new-child', 'tree_create', 'more'),
    option('core/agents.worktree-rename', 'tree_rename', 'more'),
    option('core/agents.worktree-copy-name', 'project_copy_name', 'more'),
    option('core/agents.worktree-copy-path', 'project_copy_path', 'more'),
    option('core/agents.worktree-parent', 'project_open_parent', 'more'),
    option('core/agents.worktree-delete', 'tree_cleanup', 'more'),
    option('core/agents.worktree-close-space', 'close_space_menu', 'more'),
  ]),
  region('agentHistory', 'agents', 'core/agents.history-actions', 'archived_chats', [
    option('core/agents.history-filter', 'search'),
    option('core/agents.history-restore', 'unarchive'),
  ]),
  region('terminal', 'terminal', 'core/terminal.history-and-pane-actions', 'home_terminal_my_terminals', [
    option('core/terminal.new', 'home_terminal_new_shell'),
    option('core/terminal.history', 'terminals_title'),
    option('core/terminal.rename-tab', 'rename'),
    option('core/terminal.close-tab', 'close'),
    option('core/terminal.shortcuts', 'home_terminal_saved_commands'),
  ]),
  region('filePreview', 'files', 'core/files.preview-toolbar', 'conversation_layout_file_preview', [
    option('core/files.view-mode', 'conversation_layout_file_mode'),
    option('core/files.edit', 'edit'),
    option('core/files.preview-port', 'conversation_layout_preview_port'),
    option('core/files.archive-entry-download', 'download'),
    option('core/files.archive-filter', 'search'),
  ]),
  region('fileBrowser', 'files', 'core/files.browser-toolbar', 'conversation_layout_file_browser', [
    option('core/files.hidden-files', 'session_show_hidden', 'more'),
    option('core/files.new-folder', 'file_edit_new_folder', 'more'),
    option('core/files.new-text', 'file_edit_new_file', 'more'),
    option('core/files.upload', 'upload', 'more'),
    option('core/files.open', 'open', 'more'),
    option('core/files.download', 'download', 'more'),
    option('core/files.rename', 'rename', 'more'),
    option('core/files.move', 'session_tools_move', 'more'),
    option('core/files.copy-to', 'file_copy_to', 'more'),
    option('core/files.copy-path', 'project_copy_path', 'more'),
    option('core/files.delete', 'delete', 'more'),
  ]),
  region('workspaceTabs', 'files', 'core/files.workspace-tabs', 'workspace', [
    option('core/files.workspace-browser', 'files', 'more', 'pinned'),
    option('core/files.workspace-git', 'git', 'more', 'pinned'),
    option('core/files.git-refresh', 'refresh', 'more'),
    option('core/files.git-history', 'session_git_history'),
  ]),
];

function regionFor(section: SecondaryPlacementSection): SecondaryRegion {
  return regions.find((value: SecondaryRegion) => value.section === section)!;
}

function optionsFor(value: SecondaryRegion, formFactor: UIPlacementFormFactor): UIPlacementOption[] {
  if (formFactor === 'compact') return value.options;
  return value.options.filter((entry: SecondaryOption) => !entry.compactOnly).map((entry: SecondaryOption) => ({
    id: entry.id, label: entry.label, defaultVisibility: entry.regular ?? entry.defaultVisibility,
  }));
}

export function secondaryPlacementSections(group: SecondaryPlacementGroup): SecondaryPlacementSection[] {
  return regions.filter((value: SecondaryRegion) => value.group === group).map((value: SecondaryRegion) => value.section);
}

export function secondarySectionLabel(section: SecondaryPlacementSection): string { return regionFor(section).label; }

export function compactWorkspacePlacementID(identity: string): string {
  if (identity === 'workspace.mode.files') return 'core/files.workspace-browser';
  if (identity === 'workspace.mode.git') return 'core/files.workspace-git';
  return '';
}

export function secondaryPlacementLayout(read: UIPlacementRead | undefined, formFactor: UIPlacementFormFactor,
  section: SecondaryPlacementSection): NativePlacementActions {
  const value = regionFor(section);
  return nativePlacementActions(read, value.region, formFactor, optionsFor(value, formFactor), false);
}

export function showDirectionBadges(read: UIPlacementRead | undefined, formFactor: UIPlacementFormFactor,
  orthogonalPins: boolean): boolean {
  return orthogonalPins && secondaryPlacementLayout(read, formFactor, 'sidebarConversations')
    .visibility.get('core/navigation.conversation-row-direction-badge') === 'pinned';
}

export function secondaryPlacementRows(read: UIPlacementRead | undefined, formFactor: UIPlacementFormFactor,
  status: UIPlacementEditorStatus, section: SecondaryPlacementSection): UIPlacementRow[] {
  const value = regionFor(section);
  const layout = secondaryPlacementLayout(read, formFactor, section);
  return harmonyPlacementRows(read, value.region, formFactor, status, optionsFor(value, formFactor), layout);
}

export function secondaryPlacementPatch(read: UIPlacementRead, formFactor: UIPlacementFormFactor,
  section: SecondaryPlacementSection, id: UIPlacementID, choice: UIPlacementChoice): UIPlacementPatch | undefined {
  return placementVisibilityPatch(read, regionFor(section).region, formFactor, id, choice, true);
}

export function secondaryPlacementReset(read: UIPlacementRead, formFactor: UIPlacementFormFactor,
  group: SecondaryPlacementGroup): UIPlacementPatch | undefined {
  const operations: UIPlacementOp[] = [];
  for (const section of secondaryPlacementSections(group)) {
    const patch = placementResetPatch(read, regionFor(section).region, formFactor);
    if (patch) operations.push(...patch.operations);
  }
  return operations.length > 0 ? { owner: read.layout.owner, revision: read.layout.revision, operations } : undefined;
}

export interface SecondaryAction {
  id: UIPlacementID;
  label: string;
  enabled: boolean;
  identity: string;
  selected?: boolean;
  danger: boolean;
}

export function secondaryAction(id: UIPlacementID, label: string, enabled: boolean = true, identity: string = '',
  selected?: boolean, danger: boolean = false): SecondaryAction {
  return { id, label, enabled, identity, selected, danger };
}

/** Include every captured value so ArkUI replaces an item when its native presentation changes. */
export function secondaryActionKey(item: SecondaryAction): string {
  return JSON.stringify([item.id, item.label, item.enabled, item.identity, item.selected, item.danger]);
}

export function secondaryActions(layout: NativePlacementActions, position: UIPlacementVisibility,
  items: SecondaryAction[]): SecondaryAction[] {
  const ids = nativeActionOrder(items.filter((item: SecondaryAction) => layout.visibility.get(item.id) === position)
    .map((item: SecondaryAction) => item.id), layout);
  return ids.map((id: UIPlacementID) => items.find((item: SecondaryAction) => item.id === id)!);
}
