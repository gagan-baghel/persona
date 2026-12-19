/**
 * Pure TypeScript BotMux visibility & local transcript display helpers.
 * Mirrors Web `agents-display.ts` / `botmux-mode.ts` (#24088) for HarmonyOS.
 */

import type { BotmuxDisplayMode } from './BotmuxPresentation';
import { isBotmuxSessionData } from './BotmuxPresentation';

export const AGENTS_DISPLAY_SETTINGS_PATH = '/api/v1/agents/display-settings';
export const BOTMUX_DISPLAY_MODE_KEY = 'agent-botmux-mode';

export interface AgentsDisplaySettingsState {
  readonly showBotmuxSupported: boolean;
  readonly showBotmux: boolean;
  readonly configured: boolean;
  readonly useHerdrTabNameSupported: boolean;
  readonly useHerdrTabName: boolean;
  readonly keepSeenUnreadSupported: boolean;
  readonly keepSeenUnread: boolean;
  readonly hideAgentIntroducedUnreadSupported: boolean;
  readonly hideAgentIntroducedUnread: boolean;
  readonly botmuxOwnerUnionId?: string;
}

export function normalizeBotmuxDisplayMode(raw: string | undefined | null): BotmuxDisplayMode {
  return raw === 'all' ? 'all' : 'decode';
}

export function parseAgentsDisplaySettings(raw: Object | undefined): AgentsDisplaySettingsState {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) {
    return {
      showBotmuxSupported: false,
      showBotmux: true,
      configured: false,
      useHerdrTabNameSupported: false,
      useHerdrTabName: false,
      keepSeenUnreadSupported: false,
      keepSeenUnread: false,
      hideAgentIntroducedUnreadSupported: false,
      hideAgentIntroducedUnread: false
    };
  }
  const rec = raw as Record<string, Object>;
  const showBotmuxSupported = typeof rec['show_botmux'] === 'boolean';
  const showBotmux = showBotmuxSupported ? rec['show_botmux'] === true : true;
  const configured = typeof rec['configured'] === 'boolean' ? rec['configured'] === true : false;
  const useHerdrTabNameSupported = typeof rec['use_herdr_tab_name'] === 'boolean';
  const useHerdrTabName = useHerdrTabNameSupported ? rec['use_herdr_tab_name'] === true : false;
  const keepSeenUnreadSupported = typeof rec['keep_seen_unread'] === 'boolean';
  const keepSeenUnread = keepSeenUnreadSupported ? rec['keep_seen_unread'] === true : false;
  const hideAgentIntroducedUnreadSupported = typeof rec['hide_agent_introduced_unread'] === 'boolean';
  const hideAgentIntroducedUnread = hideAgentIntroducedUnreadSupported
    ? rec['hide_agent_introduced_unread'] === true
    : false;
  const botmuxOwnerUnionId = typeof rec['botmux_owner_union_id'] === 'string'
    ? (rec['botmux_owner_union_id'] as string)
    : undefined;

  return {
    showBotmuxSupported,
    showBotmux,
    configured,
    useHerdrTabNameSupported,
    useHerdrTabName,
    keepSeenUnreadSupported,
    keepSeenUnread,
    hideAgentIntroducedUnreadSupported,
    hideAgentIntroducedUnread,
    botmuxOwnerUnionId
  };
}

export function shouldShowBotmuxSessionInAgents(
  sessionData: Record<string, Object> | undefined,
  showBotmux: boolean,
  showBotmuxSupported: boolean,
  demo: boolean
): boolean {
  if (demo || !showBotmuxSupported || showBotmux) return true;
  return !isBotmuxSessionData(sessionData);
}
