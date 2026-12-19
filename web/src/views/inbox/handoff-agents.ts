import { useEffect, useMemo, useState } from "react";
import { t } from "../../i18n";
import { AGENT_ARCHIVES_FEATURE, listArchived } from "../../lib/agent-archives";
import { errorText } from "../../lib/api";
import { CompleteSessions } from "../../lib/complete-sessions";
import { isAgentOrigin } from "../../lib/agent-filter";
import { useHerdrTabName } from "../../lib/agents-display";
import { agentSearchHit } from "../../lib/agent-search";
import { activityOf, isStoppedAgent, sessionCan, sessionTitle } from "../../lib/format";
import type { InboxItem } from "../../lib/inbox";
import { sessionTargetPath, type AgentChoice } from "../../lib/inbox-handoff";
import { defaultManager, ownerHeaders, sameManager } from "../../lib/manager-choice";
import { machineWithHub } from "../../lib/mesh";
import { agentKey, NO_PINS, pinnedSessions } from "../../lib/pins";
import { SESSIONS_LOOKUP_FEATURE } from "../../lib/runtime-list";
import { deliverySession } from "../../lib/runtime-session";
import { SESSIONS_LIST_FEATURE } from "../../lib/session-list";
import { useCompleteAgentSessions } from "../../lib/sessions";
import { getState, useStore } from "../../lib/store";
import { byTime } from "../../lib/times";
import type { Machine, Session } from "../../lib/types";

export type PickerAgent = { choice: AgentChoice; pinned: boolean; session: Session; disabledReason: string };

/** null hides a row entirely. Only readable rows can explain why they cannot take a hand-off. */
function agentAvailability(s: Session, machine: Machine | undefined, owner?: string): string | null {
  if (!machine || !sameManager(machine.manager, owner) || !sameManager(s.manager, owner) || !s.session_id ||
      s.assistant || s.hidden_by_directory || s.deleted || s.folded_under || isAgentOrigin(s) || !sessionCan(s, "read")) return null;
  if (s.archived) return t("inbox-quick.archived");
  // The same stop evidence as relaypriority.A2AStopped. Idle retirement alone is not an explicit stop.
  const cause = s.capabilities && "stop_cause" in s.capabilities ? s.capabilities.stop_cause : undefined;
  if (cause === "user" || cause === "exit" || cause === "resume_failed" || cause === "compact_failed" ||
      isStoppedAgent(s) || s.turn_error_kind === "stopped" || s.read_only_reason === "stopped" ||
      s.read_only_reason === "agent_stopped" || s.read_only_reason?.startsWith("Agent 已停止")) return t("inbox-quick.stopped"); // i18n-ignore: legacy node reason
  if (s.read_only_reason || !sessionCan(s, "send")) return t("inbox-quick.read_only");
  if (!machine.online || s.state === "offline" || s.status === "offline" || activityOf(s) === "offline") return null;
  return "";
}

function agentChoice(s: Session, machines: Machine[], preferTab = false): AgentChoice {
  return { machine_id: s.machine_id, session_id: s.session_id, title: sessionTitle(s, preferTab), machine: machineWithHub(s.machine_id, machines) };
}

/** An Agent may have stopped or moved since the picker opened, including during Undo. */
export async function validateAgent(item: InboxItem, target: Pick<AgentChoice, "machine_id" | "session_id">): Promise<AgentChoice> {
  const { machine_id: mid, session_id: sid } = target;
  const { features } = getState();
  let row: Session | undefined;
  if (features.includes(SESSIONS_LOOKUP_FEATURE)) {
    row = await deliverySession(mid, sid, item.manager || defaultManager());
  } else {
    // A paging hub without exact lookup may only have the first page in the store.
    const { sessions } = await new CompleteSessions(mid, { headers: ownerHeaders(item.manager), dedupe: false }).read();
    row = sessions.find((s) => s.machine_id === mid && s.session_id === sid);
  }
  if (!row || row.machine_id !== mid || row.session_id !== sid) throw new Error(t("inbox-quick.agent_unavailable"));
  const { machines } = getState();
  const reason = agentAvailability(row, machines.find((m) => m.id === mid), item.manager);
  if (reason !== "") throw new Error(reason || t("inbox-quick.agent_unavailable"));
  return agentChoice(row, machines);
}

export function useHandoffAgents(on: boolean, owner: string, offers: InboxItem["handoff"], query: string) {
  // The active collection omits archived Agents on newer hubs. An archive
  // lookup can explain a disabled pin or match but never grants permission to send.
  const archives = useStore((s) => s.features.includes(AGENT_ARCHIVES_FEATURE));
  const [archive, setArchive] = useState<{ rows: Session[]; error?: string }>();
  useEffect(() => {
    if (!on || !archives) return;
    const ctrl = new AbortController();
    listArchived(ctrl.signal).then(
      (rows) => { if (!ctrl.signal.aborted) setArchive({ rows }); },
      (e) => { if (!ctrl.signal.aborted) setArchive({ rows: [], error: errorText(e) }); },
    );
    return () => { ctrl.abort(); setArchive(undefined); };
  }, [on, archives, owner]);
  const full = useCompleteAgentSessions(on);
  const preferTab = useHerdrTabName();
  const paged = useStore((s) => s.features.includes(SESSIONS_LIST_FEATURE));
  const machines = useStore((s) => s.machines);
  const pins = useStore((s) => s.pins) ?? NO_PINS;
  const interactions = useStore((s) => s.interactions);
  const loading = on && paged && !full.loaded && !full.error;
  const all = useMemo(() => {
    if (!on) return [];
    const hosts = new Map(machines.map((m) => [m.id, m]));
    // With overflow the three preview ids are only examples. Without overflow they are exhaustive.
    const allowed = offers?.targets && !offers.more ? new Set(offers.targets.map(sessionTargetPath)) : undefined;
    const rows = new Map<string, PickerAgent>();
    for (const s of archive ? full.sessions.concat(archive.rows) : full.sessions) {
      const key = agentKey(s);
      const disabledReason = agentAvailability(s, hosts.get(s.machine_id), owner);
      if (disabledReason === null || (!disabledReason && allowed && !allowed.has(key))) continue;
      const previous = rows.get(key);
      if (previous && (previous.disabledReason || (!disabledReason && byTime(s.updated_at, previous.session.updated_at) <= 0))) continue;
      rows.set(key, { choice: agentChoice(s, machines, preferTab), session: s, pinned: false, disabledReason });
    }
    const pinned = pinnedSessions([...rows.values()].map((a) => a.session), pins).map((s) => rows.get(agentKey(s))!);
    for (const a of pinned) a.pinned = true;
    const rest = [...rows.values()].filter((a) => !a.pinned).sort((a, b) => byTime(b.session.updated_at, a.session.updated_at));
    return [...pinned, ...rest];
  }, [on, machines, offers, full.sessions, archive, owner, pins, preferTab]);
  const matches = useMemo(() => {
    if (!query) return all.filter((a) => a.pinned || !a.disabledReason);
    const ctx = { machines, pins, interactions, now: Date.now() };
    return all.filter(({ session }) => agentSearchHit(session, query, ctx, preferTab).score > 0);
  }, [all, query, machines, pins, interactions, preferTab]);
  return { all, matches, loading, error: full.error, archiveError: archive?.error };
}
