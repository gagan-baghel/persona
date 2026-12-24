/**
 * Pure-TS Quick Command Palette builder for HarmonyOS phones, foldables, and tri-fold workbenches.
 * Zero ArkUI dependencies so host `node --test` suites can verify filtering, ordering, and visibility directly.
 */

import { herdrTabName } from './SessionNaming.ts';
import { plainPreview } from './AgentRowPreview.ts';
import type { SavedPrompt } from './SavedPrompts.ts';
import {
  filterSavedPrompts,
  matchComposerSlashPrompt,
  savedPromptPreview
} from './SavedPrompts.ts';

export type QuickCommandCategory = 'agents' | 'workspaces' | 'prompts' | 'actions';

export type QuickCommandTone = 'needs_you' | 'working' | 'unread' | 'idle' | 'accent' | 'neutral';

export interface QuickSessionInput {
  readonly id: string;
  readonly key?: string;
  readonly title: string;
  readonly subtitle?: string;
  readonly machineName?: string;
  readonly state?: string;
  readonly keywords?: readonly string[];
  readonly herdrTabName?: string;
  readonly preferHerdrTabName?: boolean;
  readonly data?: Record<string, Object>;
}

export interface QuickCommandEntry {
  readonly id: string;
  readonly category: QuickCommandCategory;
  readonly title: string;
  readonly subtitle: string;
  readonly badge: string;
  readonly tone: QuickCommandTone;
  readonly iconKey: string;
  readonly sessionId?: string;
  readonly sessionKey?: string;
  readonly workspaceKind?: string;
  readonly actionId?: string;
  readonly promptId?: string;
  readonly promptText?: string;
  readonly keywords: string[];
}

export interface QuickCommandGroup {
  readonly category: QuickCommandCategory;
  readonly entries: QuickCommandEntry[];
}

export interface QuickCommandLabels {
  readonly mainConversation?: string;
  readonly agents?: string;
  readonly inbox?: string;
  readonly todos?: string;
  readonly knowledge?: string;
  readonly health?: string;
  readonly machines?: string;
  readonly resources?: string;
  readonly settings?: string;
  readonly toggleWorkbench?: string;
  readonly workbenchCode?: string;
  readonly workbenchMachines?: string;
  readonly openXiaoYi?: string;
  readonly openTokenUsage?: string;
  readonly toggleTheme?: string;
  readonly liveViewPreview?: string;
  readonly starredMessages?: string;
  readonly archivedChats?: string;
  readonly exportChat?: string;
  readonly standingAuth?: string;
  readonly fullSearch?: string;
  readonly allChats?: string;
  readonly openSpaces?: string;
  readonly openDirections?: string;
  readonly openNotifications?: string;
  readonly openPushIntercepts?: string;
  readonly openOwnerApproval?: string;
  readonly openStorageMap?: string;
  readonly openSavedPrompts?: string;
  readonly needsYou?: string;
  readonly working?: string;
  readonly unread?: string;
  readonly idle?: string;
  readonly untitledAgent?: string;
}

export interface QuickCommandBuildOptions {
  readonly useHerdrTabName?: boolean;
  readonly inboxVisible?: boolean;
  readonly todosVisible?: boolean;
  readonly knowledgeVisible?: boolean;
  readonly showWorkbench?: boolean;
  readonly showLiveView?: boolean;
  readonly showStarred?: boolean;
  readonly showArchived?: boolean;
  readonly showExportChat?: boolean;
  readonly showStandingAuth?: boolean;
  readonly showFullSearch?: boolean;
  readonly showAllChats?: boolean;
  readonly showSpaces?: boolean;
  readonly showDirections?: boolean;
  readonly showNotifications?: boolean;
  readonly unhandledNotificationCount?: number;
  readonly showPushIntercepts?: boolean;
  readonly showOwnerApproval?: boolean;
  readonly showStorageMap?: boolean;
  readonly showSavedPrompts?: boolean;
  readonly savedPrompts?: readonly SavedPrompt[];
  readonly showShortcuts?: boolean;
  readonly isDark?: boolean;
  readonly labels?: QuickCommandLabels;
}

const MAX_EMPTY_QUERY_AGENTS = 6;
const MAX_EMPTY_QUERY_PROMPTS = 4;

function normalizeSessionState(rawState: string | undefined): 'needs_you' | 'working' | 'unread' | 'idle' {
  const s = (rawState || '').trim().toLowerCase();
  if (s === 'needs_you' || s === 'blocked') return 'needs_you';
  if (s === 'working' || s === 'running') return 'working';
  if (s === 'unread' || s === 'done') return 'unread';
  return 'idle';
}

function sessionPriorityRank(state: 'needs_you' | 'working' | 'unread' | 'idle'): number {
  if (state === 'needs_you') return 0;
  if (state === 'working') return 1;
  if (state === 'unread') return 2;
  return 3;
}

function stateBadgeLabel(
  state: 'needs_you' | 'working' | 'unread' | 'idle',
  labels: QuickCommandLabels | undefined
): string {
  if (state === 'needs_you') return labels?.needsYou || 'Needs you';
  if (state === 'working') return labels?.working || 'Working';
  if (state === 'unread') return labels?.unread || 'Unread';
  return labels?.idle || 'Idle';
}

function resolveAgentTitle(
  session: QuickSessionInput,
  defaultPreferHerdrTab: boolean,
  fallbackTitle: string
): string {
  const preferTab = session.preferHerdrTabName !== undefined ? session.preferHerdrTabName : defaultPreferHerdrTab;
  if (preferTab) {
    const explicitTab = plainPreview(session.herdrTabName || '');
    if (explicitTab) return explicitTab;
    if (session.data) {
      const fromData = plainPreview(herdrTabName(session.data));
      if (fromData) return fromData;
    }
  }
  const clean = plainPreview(session.title || '');
  return clean || fallbackTitle;
}

function matchesQuickQuery(
  tokens: readonly string[],
  title: string,
  subtitle: string,
  machineName: string,
  keywords: readonly string[]
): boolean {
  if (tokens.length === 0) return true;
  const fields: string[] = [title, subtitle, machineName];
  for (const kw of keywords) {
    if (kw) fields.push(kw);
  }
  const lowered = fields.map((f: string) => f.toLowerCase());
  for (const token of tokens) {
    let hit = false;
    for (const candidate of lowered) {
      if (candidate.includes(token)) {
        hit = true;
        break;
      }
    }
    if (!hit) return false;
  }
  return true;
}

function buildAgentEntries(
  tokens: readonly string[],
  sessions: readonly QuickSessionInput[],
  options: QuickCommandBuildOptions
): QuickCommandEntry[] {
  const preferTab = !!options.useHerdrTabName;
  const fallback = options.labels?.untitledAgent || 'Agent';

  interface RankedAgent {
    readonly rank: number;
    readonly index: number;
    readonly entry: QuickCommandEntry;
    readonly machineName: string;
  }

  const ranked: RankedAgent[] = [];
  for (let i = 0; i < sessions.length; i++) {
    const session = sessions[i];
    const state = normalizeSessionState(session.state);
    const title = resolveAgentTitle(session, preferTab, fallback);
    const machine = (session.machineName || '').trim();
    const subtitle = plainPreview(session.subtitle || '') || machine;
    const kw: string[] = [];
    if (session.title && session.title.trim() !== title) kw.push(session.title.trim());
    if (session.herdrTabName && session.herdrTabName.trim() !== title) kw.push(session.herdrTabName.trim());
    if (machine) kw.push(machine);
    kw.push(state);
    if (session.keywords) {
      for (const item of session.keywords) {
        if (item) kw.push(item);
      }
    }
    if (!matchesQuickQuery(tokens, title, subtitle, machine, kw)) continue;
    const entryId = 'agent:' + (session.key || session.id);
    ranked.push({
      rank: sessionPriorityRank(state),
      index: i,
      machineName: machine,
      entry: {
        id: entryId,
        category: 'agents',
        title: title,
        subtitle: subtitle,
        badge: stateBadgeLabel(state, options.labels),
        tone: state,
        iconKey: 'agent',
        sessionId: session.id,
        sessionKey: session.key || session.id,
        keywords: kw
      }
    });
  }

  ranked.sort((a: RankedAgent, b: RankedAgent) => {
    if (a.rank !== b.rank) return a.rank - b.rank;
    return a.index - b.index;
  });

  const limit = tokens.length === 0 ? MAX_EMPTY_QUERY_AGENTS : ranked.length;
  const result: QuickCommandEntry[] = [];
  for (let i = 0; i < ranked.length && i < limit; i++) {
    result.push(ranked[i].entry);
  }
  return result;
}

function buildWorkspaceEntries(
  tokens: readonly string[],
  options: QuickCommandBuildOptions
): QuickCommandEntry[] {
  const labels = options.labels;
  const candidates: QuickCommandEntry[] = [
    {
      id: 'workspace:persona',
      category: 'workspaces',
      title: labels?.mainConversation || 'Main Conversation',
      subtitle: '',
      badge: '',
      tone: 'accent',
      iconKey: 'persona',
      workspaceKind: 'persona',
      keywords: ['main', 'conversation', 'chat', 'persona', 'assistant', '主对话', 'アシスタント']
    },
    {
      id: 'workspace:agents',
      category: 'workspaces',
      title: labels?.agents || 'Agents',
      subtitle: '',
      badge: '',
      tone: 'neutral',
      iconKey: 'agents',
      workspaceKind: 'agents',
      keywords: ['agents', 'sessions', 'claude', 'codex', '智能体', 'エージェント']
    }
  ];

  if (options.inboxVisible !== false) {
    candidates.push({
      id: 'workspace:inbox',
      category: 'workspaces',
      title: labels?.inbox || 'Inbox',
      subtitle: '',
      badge: '',
      tone: 'accent',
      iconKey: 'inbox',
      workspaceKind: 'inbox',
      keywords: ['inbox', 'mail', 'lark', 'messages', '收件箱', '受信トレイ']
    });
  }

  if (options.todosVisible !== false) {
    candidates.push({
      id: 'workspace:todos',
      category: 'workspaces',
      title: labels?.todos || 'Todos',
      subtitle: '',
      badge: '',
      tone: 'neutral',
      iconKey: 'todos',
      workspaceKind: 'todo',
      keywords: ['todos', 'tasks', 'todo', '待办', 'タスク']
    });
  }

  if (options.knowledgeVisible !== false) {
    candidates.push({
      id: 'workspace:knowledge',
      category: 'workspaces',
      title: labels?.knowledge || 'Knowledge',
      subtitle: '',
      badge: '',
      tone: 'accent',
      iconKey: 'knowledge',
      workspaceKind: 'knowledge',
      keywords: ['knowledge', 'docs', 'notes', 'meetings', '知识库', 'ナレッジ']
    });
  }

  candidates.push(
    {
      id: 'workspace:health',
      category: 'workspaces',
      title: labels?.health || 'Health',
      subtitle: '',
      badge: '',
      tone: 'neutral',
      iconKey: 'health',
      workspaceKind: 'health',
      keywords: ['health', 'water', 'wellness', '健康', 'ヘルス']
    },
    {
      id: 'workspace:machines',
      category: 'workspaces',
      title: labels?.resources || labels?.machines || 'Resources',
      subtitle: '',
      badge: '',
      tone: 'neutral',
      iconKey: 'machines',
      workspaceKind: 'resources',
      keywords: ['resources', 'machines', 'devices', 'usage', 'quotas', 'hosts', 'cpu', '资源', '设备', 'マシン']
    },
    {
      id: 'workspace:settings',
      category: 'workspaces',
      title: labels?.settings || 'Settings',
      subtitle: '',
      badge: '',
      tone: 'neutral',
      iconKey: 'settings',
      workspaceKind: 'settings',
      keywords: ['settings', 'preferences', 'config', '设置', '設定']
    }
  );

  return candidates.filter((entry: QuickCommandEntry) =>
    matchesQuickQuery(tokens, entry.title, entry.subtitle, '', entry.keywords)
  );
}

function buildActionEntries(
  tokens: readonly string[],
  options: QuickCommandBuildOptions
): QuickCommandEntry[] {
  const labels = options.labels;
  const showShortcuts = options.showShortcuts !== false;
  const candidates: QuickCommandEntry[] = [];

  if (options.showWorkbench) {
    candidates.push(
      {
        id: 'action:toggle_workbench',
        category: 'actions',
        title: labels?.toggleWorkbench || 'Toggle Live Workbench',
        subtitle: showShortcuts ? 'Ctrl/⌘I' : '',
        badge: '',
        tone: 'accent',
        iconKey: 'workbench',
        actionId: 'toggle_workbench',
        keywords: ['workbench', 'inspector', 'fold', 'toggle', '工作台', 'ワークベンチ']
      },
      {
        id: 'action:workbench_code',
        category: 'actions',
        title: labels?.workbenchCode || 'Switch to Code Tab',
        subtitle: showShortcuts ? 'Ctrl/⌘2' : '',
        badge: '',
        tone: 'accent',
        iconKey: 'code',
        actionId: 'workbench_code',
        keywords: ['code', 'files', 'git', 'terminal', 'workbench', '代码', 'コード']
      },
      {
        id: 'action:workbench_machines',
        category: 'actions',
        title: labels?.workbenchMachines || 'Switch to Machines Tab',
        subtitle: showShortcuts ? 'Ctrl/⌘3' : '',
        badge: '',
        tone: 'neutral',
        iconKey: 'machines',
        actionId: 'workbench_machines',
        keywords: ['machines', 'metrics', 'quota', 'cpu', 'load', '设备', 'マシン']
      }
    );
  }

  candidates.push(
    {
      id: 'action:open_token_usage',
      category: 'actions',
      title: labels?.openTokenUsage || 'Token Usage',
      subtitle: '',
      badge: '',
      tone: 'accent',
      iconKey: 'token_usage',
      actionId: 'open_token_usage',
      keywords: ['token', 'usage', 'heatmap', 'calendar', 'project', 'tokens', '用量', 'トークン']
    },
    {
      id: 'action:open_xiaoyi',
      category: 'actions',
      title: labels?.openXiaoYi || 'Open XiaoYi',
      subtitle: showShortcuts ? 'Ctrl/⌘0' : '',
      badge: '',
      tone: 'accent',
      iconKey: 'xiaoyi',
      actionId: 'open_xiaoyi',
      keywords: ['xiaoyi', 'a2a', 'intent', 'skill', 'voice', '小艺', 'assistant']
    },
    {
      id: 'action:toggle_theme',
      category: 'actions',
      title: labels?.toggleTheme || 'Toggle Light / Dark Theme',
      subtitle: '',
      badge: '',
      tone: 'neutral',
      iconKey: options.isDark ? 'sun' : 'moon',
      actionId: 'toggle_theme',
      keywords: ['theme', 'dark', 'light', 'appearance', 'color', '主题', '深色', '浅色', 'テーマ']
    }
  );

  if (options.showLiveView === true) {
    candidates.push({
      id: 'action:liveview_preview',
      category: 'actions',
      title: labels?.liveViewPreview || 'LiveView Preview',
      subtitle: '',
      badge: '',
      tone: 'accent',
      iconKey: 'liveview',
      actionId: 'liveview_preview',
      keywords: ['liveview', 'live', 'view', 'capsule', 'preview', '实况窗', 'プレビュー']
    });
  }

  if (options.showStarred === true) {
    candidates.push({
      id: 'action:open_starred',
      category: 'actions',
      title: labels?.starredMessages || 'Starred Messages',
      subtitle: '',
      badge: '',
      tone: 'accent',
      iconKey: 'star',
      actionId: 'open_starred',
      keywords: ['starred', 'star', 'saved', 'bookmark', '收藏', '星标', 'お気に入り', 'スター']
    });
  }

  if (options.showArchived === true) {
    candidates.push({
      id: 'action:open_archived',
      category: 'actions',
      title: labels?.archivedChats || 'Archived Chats',
      subtitle: '',
      badge: '',
      tone: 'neutral',
      iconKey: 'archive',
      actionId: 'open_archived',
      keywords: ['archived', 'archive', 'unarchive', '归档', 'アーカイブ']
    });
  }

  if (options.showExportChat === true) {
    candidates.push({
      id: 'action:export_chat',
      category: 'actions',
      title: labels?.exportChat || 'Export Chat',
      subtitle: '',
      badge: '',
      tone: 'accent',
      iconKey: 'export',
      actionId: 'export_chat',
      keywords: ['export', 'markdown', 'share', 'copy', 'transcript', '导出', 'エクスポート']
    });
  }

  if (options.showStandingAuth === true) {
    candidates.push({
      id: 'action:open_standing_auth',
      category: 'actions',
      title: labels?.standingAuth || 'Standing Authorizations',
      subtitle: '',
      badge: '',
      tone: 'accent',
      iconKey: 'standing_auth',
      actionId: 'open_standing_auth',
      keywords: ['standing', 'authorization', 'authorizations', 'grants', 'always', 'permissions', '授权', '权限', '常時許可']
    });
  }

  if (options.showFullSearch === true) {
    candidates.push({
      id: 'action:open_full_search',
      category: 'actions',
      title: labels?.fullSearch || 'Search Chats & Agents',
      subtitle: '',
      badge: '',
      tone: 'accent',
      iconKey: 'search',
      actionId: 'open_full_search',
      keywords: ['search', 'find', 'chats', 'agents', 'full', '搜索', '检索', '検索']
    });
  }

  if (options.showAllChats === true) {
    candidates.push({
      id: 'action:open_all_chats',
      category: 'actions',
      title: labels?.allChats || 'All Chats & Auto',
      subtitle: '',
      badge: '',
      tone: 'neutral',
      iconKey: 'all_chats',
      actionId: 'open_all_chats',
      keywords: ['all', 'chats', 'pinned', 'pin', 'auto', 'automatic', 'inbox', 'tasks', '全部对话', '置顶', '自动对话', 'すべてのチャット', 'ピン留め']
    });
  }

  if (options.showSpaces === true) {
    candidates.push({
      id: 'action:open_spaces',
      category: 'actions',
      title: labels?.openSpaces || 'Spaces',
      subtitle: '',
      badge: '',
      tone: 'accent',
      iconKey: 'spaces',
      actionId: 'open_spaces',
      keywords: ['spaces', 'tracks', 'space.md', 'domain', '空间', 'スペース']
    });
  }

  if (options.showDirections === true) {
    candidates.push({
      id: 'action:open_directions',
      category: 'actions',
      title: labels?.openDirections || 'Directions',
      subtitle: '',
      badge: '',
      tone: 'accent',
      iconKey: 'directions',
      actionId: 'open_directions',
      keywords: ['direction', 'directions', 'tree', 'filed', '方向', '常驻', 'ディレクション']
    });
  }

  if (options.showNotifications === true) {
    candidates.push({
      id: 'action:open_notifications',
      category: 'actions',
      title: labels?.openNotifications || 'Inbox › History',
      subtitle: '',
      badge: '',
      tone: 'accent',
      iconKey: 'notifications',
      actionId: 'open_notifications',
      keywords: ['notifications', 'alerts', 'briefing', 'silent', 'held', 'history', 'inbox', '通知', '提醒', '记录', '收件箱', '通知センター', '履歴']
    });
  }

  if (options.showPushIntercepts === true) {
    candidates.push({
      id: 'action:open_push_intercepts',
      category: 'actions',
      title: labels?.openPushIntercepts || 'Push Intercepts',
      subtitle: '',
      badge: '',
      tone: 'neutral',
      iconKey: 'push_intercepts',
      actionId: 'open_push_intercepts',
      keywords: ['push', 'intercepts', 'ln-mode', 'quiet', 'low distraction', '推送拦截', '低打扰', '通知制御']
    });
  }

  if (options.showOwnerApproval === true) {
    candidates.push({
      id: 'action:open_owner_approval',
      category: 'actions',
      title: labels?.openOwnerApproval || 'Exact Approval Replies',
      subtitle: '',
      badge: '',
      tone: 'neutral',
      iconKey: 'owner_approval',
      actionId: 'open_owner_approval',
      keywords: ['approval', 'phrases', 'reply', 'owner', 'exact', '确认短语', '审批回复', '承認フレーズ']
    });
  }

  if (options.showStorageMap === true) {
    candidates.push({
      id: 'action:open_storage_map',
      category: 'actions',
      title: labels?.openStorageMap || 'Disk Storage Map',
      subtitle: '',
      badge: '',
      tone: 'accent',
      iconKey: 'storage_map',
      actionId: 'open_storage_map',
      keywords: ['storage', 'disk', 'usage', 'map', 'space', 'cleanup', '磁盘', '存储', 'ストレージ']
    });
  }

  if (options.showSavedPrompts === true) {
    candidates.push({
      id: 'action:open_saved_prompts',
      category: 'actions',
      title: labels?.openSavedPrompts || 'Saved Prompts',
      subtitle: '',
      badge: '',
      tone: 'accent',
      iconKey: 'saved_prompts',
      actionId: 'open_saved_prompts',
      keywords: ['saved', 'prompts', 'templates', 'slash', '/', '提示词', '模板', 'プロンプト']
    });
  }

  return candidates.filter((entry: QuickCommandEntry) =>
    matchesQuickQuery(tokens, entry.title, entry.subtitle, '', entry.keywords)
  );
}

function buildPromptEntries(
  cleanQuery: string,
  tokens: readonly string[],
  options: QuickCommandBuildOptions
): QuickCommandEntry[] {
  if (options.showSavedPrompts !== true || !options.savedPrompts || options.savedPrompts.length === 0) {
    return [];
  }
  const source = options.savedPrompts;
  let matched: SavedPrompt[];
  if (cleanQuery.startsWith('/') && !/\s/.test(cleanQuery)) {
    matched = matchComposerSlashPrompt(source, cleanQuery);
  } else if (tokens.length === 0) {
    matched = source.slice(0, MAX_EMPTY_QUERY_PROMPTS);
  } else {
    matched = filterSavedPrompts(source, cleanQuery);
  }

  return matched.map((prompt: SavedPrompt) => ({
    id: 'prompt:' + prompt.id,
    category: 'prompts',
    title: '/' + prompt.name,
    subtitle: savedPromptPreview(prompt.text, 96).replace(/\n+/g, ' '),
    badge: '',
    tone: 'accent',
    iconKey: 'prompt',
    promptId: prompt.id,
    promptText: prompt.text,
    keywords: [prompt.name, '/' + prompt.name, prompt.text]
  }));
}

/**
 * Builds grouped, urgent-first Quick Command Palette entries matching `query`.
 */
export function buildQuickCommandGroups(
  query: string,
  sessions: readonly QuickSessionInput[],
  options: QuickCommandBuildOptions = {}
): QuickCommandGroup[] {
  const cleanQuery = (query || '').trim().toLowerCase();
  const tokens = cleanQuery ? cleanQuery.split(/\s+/).filter((part: string) => !!part) : [];

  const groups: QuickCommandGroup[] = [];
  const agents = buildAgentEntries(tokens, sessions, options);
  if (agents.length > 0) {
    groups.push({ category: 'agents', entries: agents });
  }
  const workspaces = buildWorkspaceEntries(tokens, options);
  if (workspaces.length > 0) {
    groups.push({ category: 'workspaces', entries: workspaces });
  }
  const prompts = buildPromptEntries(cleanQuery, tokens, options);
  if (prompts.length > 0) {
    groups.push({ category: 'prompts', entries: prompts });
  }
  const actions = buildActionEntries(tokens, options);
  if (actions.length > 0) {
    groups.push({ category: 'actions', entries: actions });
  }
  return groups;
}
