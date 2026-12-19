// What waits for the user at each assistant (docs/assistant/managers.md "Clients"): the switcher's count beside the other
// assistants and the dot on the sidebar's avatar. A count is the agents waiting (a pending card to approve or answer,
// or a session in Needs you; one agent with both counts once) plus the assistant's inbox items that need the user
// (`inbox_needs_you` of the roster; a hub without it: the agents only). The agents are counted here from what the hub
// already pushes: sessions and cards carry their `manager`.
import { useMemo } from "react";
import type { AgentMutes } from "./agent-groups";
import { stateOf } from "./format";
import { requestHome, requestHomeMachine } from "./child-sessions";
import { supervisorHeld, supervisorHeldOnly } from "./supervisor-held";
import { useShownManager } from "./manager-choice";
import { installedManagers, ownerIn, switcherShowsSeveral, useRoster, type ManagerList } from "./managers";
import { isMuted } from "./session-actions";
import { directoryVisibleCards, useCompleteAgentSessions, useFullAgentSessions } from "./sessions";
import { agentsNeedsYouCount, currentCountsHub } from "./counts-view";
import { useStore } from "./store";
import type { Interaction, Session } from "./types";

const NO_MUTES: AgentMutes = { spaces: [], sessions: [] };

/** The agents waiting for the user, per manager id (the same rule on every client): a session of the manager that is
 *  not a quiet task's and not muted, with a pending card or in Needs you, counts once however many cards it has; a
 *  pending card on no session (a script's request) counts by itself. A card is muted as in the Inbox's list of agents
 *  waiting (lib/inbox.ts interactionMuted): its session, or its session's space, is. The assistant's own conversations
 *  count by their cards only, as the sidebar's Needs you leaves them out. */
export function waitingAgents(list: ManagerList, sessions: readonly Session[], interactions: readonly Interaction[], mutes: AgentMutes = NO_MUTES): Record<string, number> {
  const waiting = new Map<string, Set<string>>();
  const add = (manager: string | undefined, key: string) => {
    const id = ownerIn(list, manager);
    if (!waiting.has(id)) waiting.set(id, new Set());
    waiting.get(id)!.add(key);
  };
  const keyOf = (mid: string, sid: string) => `${mid}/${sid}`;
  const scopedKey = (manager: string | undefined, key: string) => JSON.stringify([ownerIn(list, manager), key]);
  const byKey = new Map(sessions.map((s) => [scopedKey(s.manager, keyOf(s.machine_id, s.session_id)), s]));
  const counted = (s: Session) => !s.quiet && !isMuted(s, mutes);
  // an agent waiting only on cards its task's supervisor holds, and those cards, are not the user's yet (lib/supervisor-held.ts)
  const held = supervisorHeldOnly(interactions);
  for (const s of sessions) {
    if (s.assistant) continue;
    const key = keyOf(s.machine_id, s.session_id);
    const waits = s.view ? s.view.counted : counted(s) && stateOf(s) === "needs_you" && !held.has(key);
    if (waits) add(s.manager, key);
  }
  for (const ix of interactions) {
    if (ix.mirror_of || supervisorHeld(ix)) continue;
    if (!ix.session_id) {
      add(ix.manager, `card:${ix.id}`);
      continue;
    }
    // a child session's card counts for its parent (#5120): one agent waiting, however many of its children ask
    const homeMid = requestHomeMachine(ix);
    const home = requestHome(ix);
    const key = keyOf(homeMid, home);
    const s = byKey.get(scopedKey(ix.manager, key));
    // a session not in the list (not read yet): muted by its own switch only, as interactionMuted does
    if (s?.view && !s.assistant) continue;
    if (s ? !counted(s) : isMuted({ machine_id: homeMid, session_id: home }, mutes)) continue;
    add(ix.manager, key);
  }
  return Object.fromEntries([...waiting].map(([id, keys]) => [id, keys.size]));
}

/** The switcher's Persona-conversation part stays on today's local rule until it consumes `persona_cards` (step 12).
 *  Only cards whose home is a known Persona conversation join: Agents and sessionless cards are already in the view. */
function personaConversationCards(list: ManagerList, sessions: readonly Session[], interactions: readonly Interaction[], mutes: AgentMutes): Record<string, number> {
  const conversations = sessions.filter((s) => s.assistant);
  const keys = new Set(conversations.map((s) => JSON.stringify([ownerIn(list, s.manager), `${s.machine_id}/${s.session_id}`])));
  const cards = interactions.filter((ix) => ix.session_id && keys.has(JSON.stringify([ownerIn(list, ix.manager), `${requestHomeMachine(ix)}/${requestHome(ix)}`])));
  return waitingAgents(list, conversations, cards, mutes);
}

/** Each installed assistant's count: its agents waiting plus its inbox items that need the user (none where the
 *  roster has no `inbox_needs_you`). */
export function managerBadges(list: ManagerList, sessions: readonly Session[], interactions: readonly Interaction[], mutes: AgentMutes = NO_MUTES, serverAgents?: (manager: string) => number | undefined, personaSessions: readonly Session[] = sessions): Record<string, number> {
  const agents = waitingAgents(list, sessions, interactions, mutes);
  let persona: Record<string, number> | undefined;
  return Object.fromEntries(installedManagers(list).map((m) => {
    const canonical = serverAgents?.(m.id);
    const local = canonical === undefined ? agents[m.id] ?? 0 : canonical + ((persona ??= personaConversationCards(list, personaSessions, interactions, mutes))[m.id] ?? 0);
    return [m.id, local + Math.max(0, m.inbox_needs_you ?? 0)];
  }));
}

const NONE: Record<string, number> = {};

/** Switcher badges and their complete session reads are enabled only when the switcher lists several assistants. */
export function useManagerBadges(): Record<string, number> {
  const roster = useRoster();
  const several = switcherShowsSeveral(roster);
  const { sessions } = useFullAgentSessions(several, true);
  const complete = useCompleteAgentSessions(several, true).sessions;
  const interactions = useStore((s) => directoryVisibleCards(s.interactions));
  const mutes = useStore((s) => s.mutes);
  const counts = useStore((s) => ({ views: s.countsViews, features: s.features }));
  return useMemo(() => (several ? managerBadges(roster, sessions, interactions, mutes,
    (id) => agentsNeedsYouCount(counts.views, currentCountsHub(), counts.features, roster, id), complete) : NONE),
  [several, roster, sessions, complete, interactions, mutes, counts]);
}

/** Whether the sidebar avatar shows a waiting dot. Returns false with one visible assistant because there is nobody
 *  else to switch to. */
export function useOthersWaiting(): boolean {
  const badges = useManagerBadges();
  const current = useShownManager();
  return Object.entries(badges).some(([id, n]) => id !== current && n > 0);
}
