// Direction session filings (#11391, #11515, #11516, #22441): filing a session under a direction
// (`PUT /api/v1/assistant/sessions/{mid}/{sid}/direction`) and reading one direction in a single call
// (`GET /api/v1/assistant/directions/{id}`), gated behind the hub's `direction_sessions` feature.
import { api, enc } from "./api";
import {
  isDirectionSessionsRouteMissing,
  markDirectionSessionsMissing,
  resetDirectionSessionsGate,
} from "./direction-sessions-gate";
export { filedSessionRoute } from "./filed-session-route";
import {
  directionTreeNow,
  leaderDirections,
  normalizeFiledSession,
  type DirectionFiledSession,
  type DirectionTree,
} from "./direction-tree";
import { sessionTitle } from "./format";
import type { AgentState, Session } from "./types";

export {
  DIRECTION_SESSIONS_FEATURE,
  canFileSessionToDirection,
  clearDirectionSessionsMissing,
  directionSessionsOn,
  isDirectionSessionsMissing,
  isDirectionSessionsRouteMissing,
  markDirectionSessionsMissing,
  subscribeDirectionSessionsAvailability,
  useDirectionSessionsOn,
  type FileEligibilityFacts,
} from "./direction-sessions-gate";

/** Where a filing write puts a session: a direction id, `""` for on its own, or `null` to remove its book entry. */
export type DirectionFilingTarget = string | null;

export interface DirectionFilingAnswer {
  direction: string | null;
  previous: string | null;
  changed: boolean;
}

export interface DirectionDetailRead {
  id: string;
  name: string;
  ended_at?: string;
  sessions: DirectionFiledSession[];
  sessions_unavailable: boolean;
}

/** Test / logout helper: clears missing-route state, detaches watchers, and clears change listeners. */
export function resetDirectionSessions(): void {
  filedChangeListeners.clear();
  resetDirectionSessionsGate();
}

// ── Filing change notifications (for open DirectionDetail views) ────────────

type FiledChangeListener = (directionIds: readonly (string | null)[]) => void;
const filedChangeListeners = new Set<FiledChangeListener>();

export function subscribeDirectionFiledChanges(listener: FiledChangeListener): () => void {
  filedChangeListeners.add(listener);
  return () => {
    filedChangeListeners.delete(listener);
  };
}

export function notifyDirectionFiledChanges(directionIds: readonly (string | null)[]): void {
  filedChangeListeners.forEach((l) => l(directionIds));
}

// ── REST API ────────────────────────────────────────────────────────────────

/** Files a session under a direction id, sets it on its own (`""`), or removes its book entry (`null`, keeping the
 *  `direction` key explicit because an omitted key means `""` to the hub). */
export async function fileSessionToDirection(
  machineId: string,
  sessionId: string,
  direction: DirectionFilingTarget,
  opts: { signal?: AbortSignal; headers?: HeadersInit } = {},
): Promise<DirectionFilingAnswer> {
  const path = `/assistant/sessions/${enc(machineId)}/${enc(sessionId)}/direction`;
  try {
    const res = await api<Record<string, unknown>>(path, {
      method: "PUT",
      json: { direction },
      signal: opts.signal,
      headers: opts.headers,
    });
    return {
      direction: typeof res?.direction === "string" ? res.direction : null,
      previous: typeof res?.previous === "string" ? res.previous : null,
      changed: res?.changed === true,
    };
  } catch (err) {
    if (isDirectionSessionsRouteMissing(err)) markDirectionSessionsMissing();
    throw err;
  }
}

/** Reads one direction's detail (`GET /api/v1/assistant/directions/{id}`), including quiet/offline/unlisted sessions. */
export async function readDirectionDetail(
  id: string,
  opts: { signal?: AbortSignal; headers?: HeadersInit } = {},
): Promise<DirectionDetailRead> {
  const path = `/assistant/directions/${enc(id)}`;
  try {
    const res = await api<Record<string, unknown>>(path, {
      dedupe: false,
      signal: opts.signal,
      headers: opts.headers,
    });
    const rawSessions = Array.isArray(res?.sessions) ? res.sessions : [];
    const sessions = orderFiledSessions(
      rawSessions.map(normalizeFiledSession).filter((s): s is DirectionFiledSession => s !== undefined),
    );
    return {
      id: typeof res?.id === "string" && res.id ? res.id : id,
      name: typeof res?.name === "string" ? res.name : "",
      ...(typeof res?.ended_at === "string" && res.ended_at ? { ended_at: res.ended_at } : {}),
      sessions,
      sessions_unavailable: res?.sessions_unavailable === true,
    };
  } catch (err) {
    if (isDirectionSessionsRouteMissing(err)) markDirectionSessionsMissing();
    throw err;
  }
}

// ── Ordering, standing, title, and navigation helpers (aligned with iOS #11516) ──

function stateRank(state: string): number {
  if (state === "needs_you") return 0;
  if (state === "working") return 1;
  return 2;
}

function parsedTime(iso?: string): number {
  if (!iso) return Number.NEGATIVE_INFINITY;
  const ms = Date.parse(iso);
  return Number.isFinite(ms) ? ms : Number.NEGATIVE_INFINITY;
}

/** Orders filed sessions: needs_you first, then working, then the rest; newest `at` first within each; id tiebreak. */
export function orderFiledSessions(sessions: readonly DirectionFiledSession[]): DirectionFiledSession[] {
  return [...sessions].sort((a, b) => {
    const ra = stateRank(a.state);
    const rb = stateRank(b.state);
    if (ra !== rb) return ra - rb;
    const ta = parsedTime(a.at);
    const tb = parsedTime(b.at);
    if (ta !== tb) return tb - ta;
    const ka = `${a.machine_id}/${a.session_id}`;
    const kb = `${b.machine_id}/${b.session_id}`;
    return ka < kb ? -1 : ka > kb ? 1 : 0;
  });
}

const OWN_STATES = new Set<AgentState>(["needs_you", "working", "idle", "unread", "offline", "unknown"]);

export type FiledSessionStanding =
  | { kind: "state"; state: AgentState; dot: AgentState }
  | { kind: "computer_offline"; dot: "offline" }
  | { kind: "list_unknown"; dot: "unknown" }
  | { kind: "not_listed"; dot: "unknown"; at?: string }
  | { kind: "computer_removed"; dot: "offline" }
  | { kind: "unknown_standing"; dot: "unknown" };

/** Resolves where a filed session stands, matching iOS `DirectionPageLogic.standing`. */
export function filedSessionStanding(
  session: Pick<DirectionFiledSession, "state" | "at">,
  liveState?: AgentState,
): FiledSessionStanding {
  switch (session.state) {
    case "computer_offline":
      return { kind: "computer_offline", dot: "offline" };
    case "list_unknown":
      return { kind: "list_unknown", dot: "unknown" };
    case "not_listed":
      return { kind: "not_listed", dot: "unknown", at: session.at };
    case "computer_removed":
      return { kind: "computer_removed", dot: "offline" };
    default:
      if (OWN_STATES.has(session.state as AgentState)) {
        const state = liveState ?? (session.state as AgentState);
        return { kind: "state", state, dot: state };
      }
      return { kind: "unknown_standing", dot: "unknown" };
  }
}

/** Prefers the live session's current title, falling back to the filed title, then `fallback`. */
export function filedSessionTitle(
  session: Pick<DirectionFiledSession, "title">,
  live?: Session,
  fallback = "Agent",
): string {
  if (live?.title && live.title !== "Claude Code") return live.title;
  if (session.title) return session.title;
  if (live) {
    const derived = sessionTitle(live);
    if (derived) return derived;
  }
  return fallback;
}

/** Finds the direction id currently listing this session in the live tree, if any. */
export function findFiledDirectionId(
  machineId: string,
  sessionId: string,
  tree: DirectionTree | null | undefined = directionTreeNow(),
): string | undefined {
  for (const d of leaderDirections(tree)) {
    if (d.sessions?.some((s) => s.machine_id === machineId && s.session_id === sessionId)) return d.id;
  }
  return undefined;
}
