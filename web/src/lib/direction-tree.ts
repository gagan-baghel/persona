// The direction tree (#4352, docs/assistant/unified-entry.md "The direction tree"): each current leader conversation (a
// "direction", shown as 常驻 / Pinned) with the open tasks it supervises, each task with its state and its agents, and
// last the secretary's group, plus separate homes for ordinary conversations with work. The hub builds it once; the
// sidebar, the To-dos page and the Agents page all draw this one tree and never group or rank the tasks themselves.
// This module is the only one that reads and holds it; the Agents list's shape of it is lib/direction-agent-tree.ts
// (kept apart so this module loads light: lib/store.ts reaches it through lib/direction-names.ts).
// Asked on the socket's hello and again on every {"type":"directions"} push (lib/store.ts); a hub without the route
// (404) answers null, and the screens keep what they showed before (no counts, no grouping by direction).
import { useEffect, useSyncExternalStore } from "react";
import { t } from "../i18n";
import { api, ApiError } from "./api";
import { readSidebarConversationTreeEnabled, subscribeSidebarConversationTree } from "./sidebar-conversation-tree";
import { serverWaitReason, stateName, waitName, type WaitReason } from "./state-labels";
import type { TodoWaitKind } from "./todo-wait-wire";
import type { SpaceSupervisorProjection } from "./supervisor-projection-wire";
import type { TodoResponsible } from "./todos";

export const DIRECTION_TREE_PATH = "/assistant/directions/tree";
// Older hubs ignore this query option. Older clients keep receiving the original secretary grouping.
const CONVERSATION_TREE_PATH = `${DIRECTION_TREE_PATH}?conversation_homes=1`;

/** A task's state in the tree. The hub sends queued as planned with an explicit reason for older clients. */
export type DirectionTaskState = "needs_you" | "review" | "stuck" | "working" | "waiting" | "planned" | "queued";

export const DIRECTION_TASK_STATES: readonly DirectionTaskState[] = ["needs_you", "review", "stuck", "working", "waiting", "planned", "queued"];

export interface DirectionCounts {
  working: number;
  needs_you: number;
  stuck: number;
  review: number;
  /** Open tasks accepted by their supervisor awaiting optional owner verification (`user_check`), subset of `review`. */
  user_check?: number;
  /** Open tasks parked or externally waiting with no running agent; absent from an older hub. */
  waiting?: number;
  /** Not started (#5846): absent from an older hub; normalizeCounts makes it 0. */
  planned?: number;
}

export interface DirectionAgent {
  machine_id: string;
  session_id: string;
  title: string;
  agent?: string;
  assistant?: true;
  /** The session's state as session rows carry it ("" when the hub did not find the session). */
  state: string;
  children?: DirectionAgent[];
}

export interface DirectionTask {
  id: string;
  title: string;
  state: DirectionTaskState;
  /** Wait kind sent by the hub when `state === "waiting"`; absent on older hubs or other states. */
  wait_kind?: TodoWaitKind;
  agents?: DirectionAgent[];
  responsible?: TodoResponsible;
}

export type DirectionSessionSource = "owner" | "leader" | string;

/** A session filed under a direction or opened by its leader conversation (#11391). */
export interface DirectionFiledSession {
  machine_id: string;
  session_id: string;
  title: string;
  agent?: string;
  assistant?: true;
  source: DirectionSessionSource;
  at?: string;
  state: string;
}

/** Normalizes one filed session entry from the hub; malformed entries without ids are dropped. */
export function normalizeFiledSession(raw: unknown): DirectionFiledSession | undefined {
  if (!raw || typeof raw !== "object") return undefined;
  const r = raw as Partial<Record<keyof DirectionFiledSession, unknown>>;
  if (typeof r.machine_id !== "string" || !r.machine_id || typeof r.session_id !== "string" || !r.session_id) return undefined;
  const at = typeof r.at === "string" && r.at ? r.at : undefined;
  const agent = typeof r.agent === "string" && r.agent ? r.agent : undefined;
  return {
    machine_id: r.machine_id,
    session_id: r.session_id,
    title: typeof r.title === "string" ? r.title : "",
    ...(agent ? { agent } : {}),
    ...(r.assistant === true ? { assistant: true } : {}),
    source: typeof r.source === "string" ? r.source : "",
    ...(at ? { at } : {}),
    state: typeof r.state === "string" ? r.state : "",
  };
}

export interface ExternalDirection {
  /** This direction supervises an outside Agent rather than a Persona conversation. */
  external: true;
  /** A complete pair opens that Agent; either one missing leaves the direction without a destination. */
  machine_id?: string;
  session_id?: string;
}

/** The external metadata the hub sent, with fields of another kind or on a conversation-backed direction left out. */
export function normalizeExternalDirection(d: { external?: unknown; machine_id?: unknown; session_id?: unknown } | null | undefined): ExternalDirection | undefined {
  if (d?.external !== true) return undefined;
  const id = (value: unknown) => typeof value === "string" && value.trim() ? value : undefined;
  return { external: true, machine_id: id(d.machine_id), session_id: id(d.session_id) };
}

export interface Direction {
  /** The direction's opaque id (its leader conversation's when it has one); the main conversation's for the secretary. */
  id: string;
  /** The direction's name ("" for the secretary's group). */
  name: string;
  secretary?: boolean;
  /** Outside-Agent metadata (#8236); no Persona conversation is fabricated for it. */
  external?: true;
  machine_id?: string;
  session_id?: string;
  counts: DirectionCounts;
  /** Something under it is at work right now: an Agent of one of its tasks, or one under it, whose session is working,
   *  whatever the task's state (the hub's one rule, #6626). Every direction row's activity mark spins on it, the
   *  working count is not shown. A hub without it: whether it counts a working task, as the rows read it before. */
  running: boolean;
  tasks?: DirectionTask[];
  /** Live sessions (`working` / `needs_you`) filed under this direction (#11391); omitted on older hubs. */
  sessions?: DirectionFiledSession[];
}

export type SpaceSupervisor = Omit<SpaceSupervisorProjection, "tasks" | "counts"> & { tasks: DirectionTask[]; counts: DirectionCounts };

export interface DirectionTree {
  space_supervisors?: SpaceSupervisor[];
  directions: Direction[];
  conversations?: Direction[];
}

/** The tree as the hub sent it, with anything missing or malformed made safe to draw. */
export function normalizeTree(raw: unknown): DirectionTree {
  const wire = raw as { directions?: unknown; conversations?: unknown; space_supervisors?: unknown } | null;
  if (!Array.isArray(wire?.directions)) return { directions: [] };
  const directions = normalizeDirections(wire.directions);
  const reserved = new Set(directions.map((d) => d.id));
  const conversations = normalizeDirections(wire.conversations).filter((d) => !d.secretary && !d.external && !reserved.has(d.id));
  const spaces = normalizeSpaceSupervisors(wire.space_supervisors);
  return { directions, ...(conversations.length ? { conversations } : {}), ...(spaces.length ? { space_supervisors: spaces } : {}) };
}

/** Space rows keep their generated contract and never enter direction/sidebar helpers. */
function normalizeSpaceSupervisors(raw: unknown): SpaceSupervisor[] {
  if (!Array.isArray(raw)) return [];
  return raw.filter((row): row is SpaceSupervisorProjection => Boolean(row) && row.scope === "space" && typeof row.id === "string" && Boolean(row.id) && typeof row.space_slug === "string" && Boolean(row.space_slug))
    .map((row) => {
      const normalized = normalizeDirections([row])[0];
      // Private rows carry only state signals. Never draw accidental details from a newer peer.
      return {
        id: row.id,
        scope: row.scope,
        space_slug: row.space_slug,
        ...(row.private === true ? { private: true } : {}),
        name: row.private ? "" : normalized.name,
        counts: normalized.counts,
        running: normalized.running,
        tasks: row.private ? [] : normalized.tasks ?? [],
        ...(!row.private && row.progress ? { progress: normalizeSpaceProgress(row.progress) } : {}),
      };
    });
}

function normalizeSpaceProgress(raw: unknown): SpaceSupervisorProjection["progress"] {
  if (!raw || typeof raw !== "object") return undefined;
  const progress = raw as Partial<Record<keyof NonNullable<SpaceSupervisorProjection["progress"]>, unknown>>;
  if (typeof progress.at !== "string") return undefined;
  return {
    at: progress.at,
    ...(typeof progress.reached === "string" ? { reached: progress.reached } : {}),
    ...(typeof progress.doing === "string" ? { doing: progress.doing } : {}),
    ...(typeof progress.needs_you === "string" ? { needs_you: progress.needs_you } : {}),
    ...(Array.isArray(progress.links) ? { links: progress.links.filter((link): link is string => typeof link === "string") } : {}),
  };
}

function normalizeDirections(list: unknown): Direction[] {
  if (!Array.isArray(list)) return [];
  const agent = (a: DirectionAgent): DirectionAgent => ({ ...a, title: a.title ?? "", state: a.state ?? "", children: Array.isArray(a.children) ? a.children.filter(validAgent).map(agent) : [] });
  return list.filter((d): d is Direction => !!d && typeof d.id === "string" && Boolean(d.id)).map((d) => {
    const counts = normalizeCounts(d.counts);
    const sessions = Array.isArray(d.sessions) ? d.sessions.map(normalizeFiledSession).filter((s) => s !== undefined) : [];
    const tasks = (Array.isArray(d.tasks) ? d.tasks : [])
      .filter((td): td is DirectionTask => !!td && typeof td.id === "string")
      .map((td): DirectionTask => {
        const responsible = normalizeResponsible(td.responsible);
        const state: DirectionTaskState = td.state === "planned" && (td as { reason?: unknown }).reason === "queued"
          ? "queued" : DIRECTION_TASK_STATES.includes(td.state) ? td.state : "working";
        const wait_kind = state === "waiting" && typeof td.wait_kind === "string" && td.wait_kind ? td.wait_kind as TodoWaitKind : undefined;
        return {
          id: td.id,
          title: td.title ?? "",
          state,
          ...(wait_kind ? { wait_kind } : {}),
          agents: (Array.isArray(td.agents) ? td.agents : []).filter(validAgent).map(agent),
          ...(responsible ? { responsible } : {}),
        };
      });
    return {
      id: d.id,
      name: typeof d.name === "string" ? d.name : "",
      ...(d.secretary ? { secretary: true } : normalizeExternalDirection(d)),
      counts,
      running: typeof d.running === "boolean" ? d.running : counts.working > 0,
      tasks,
      ...(sessions.length > 0 ? { sessions } : {}),
    };
  });
}

/** Each count a finite number, 0 for anything else the hub sent. */
function normalizeCounts(raw: unknown): DirectionCounts {
  const c = (raw ?? {}) as Partial<Record<keyof DirectionCounts, unknown>>;
  const n = (v: unknown) => (typeof v === "number" && Number.isFinite(v) ? v : 0);
  const user_check = n(c.user_check);
  const waiting = n(c.waiting);
  return { working: n(c.working), needs_you: n(c.needs_you), stuck: n(c.stuck), review: n(c.review), ...(user_check > 0 ? { user_check } : {}), ...(waiting > 0 ? { waiting } : {}), planned: n(c.planned) };
}

function validAgent(a: unknown): a is DirectionAgent {
  return !!a && typeof (a as DirectionAgent).machine_id === "string" && typeof (a as DirectionAgent).session_id === "string";
}

function normalizeResponsible(raw: unknown): TodoResponsible | undefined {
  if (!raw || typeof raw !== "object") return undefined;
  const r = raw as Partial<Record<keyof TodoResponsible, unknown>>;
  if (r.kind !== "session" && r.kind !== "person") return undefined;
  const name = typeof r.name === "string" ? r.name.trim() : "";
  if (!name) return undefined;
  const machine_id = typeof r.machine_id === "string" && r.machine_id.trim() ? r.machine_id.trim() : undefined;
  const session_id = typeof r.session_id === "string" && r.session_id.trim() ? r.session_id.trim() : undefined;
  return {
    kind: r.kind,
    name,
    ...(machine_id ? { machine_id } : {}),
    ...(session_id ? { session_id } : {}),
  };
}

/** The directions to show as such: the current leaders (never the secretary's group). */
export function leaderDirections(tree: DirectionTree | null | undefined): Direction[] {
  return tree?.directions.filter((d) => !d.secretary) ?? [];
}

export function secretaryDirection(tree: DirectionTree | null | undefined, id?: string): Direction | undefined {
  return tree?.directions.find((d) => d.secretary && (id === undefined || d.id === id));
}

const NO_CONVERSATION_DIRECTIONS: readonly Direction[] = [];

export function conversationDirections(tree: DirectionTree | null | undefined): readonly Direction[] {
  return tree?.conversations ?? NO_CONVERSATION_DIRECTIONS;
}

export function hasDirectionChildren(node: Direction | undefined): node is Direction {
  return Boolean(node?.tasks?.length || node?.sessions?.length);
}

/** The secretary's group, when it is to be shown: there is at least one leader and it holds at least one task. */
export function shownSecretary(tree: DirectionTree | null | undefined): Direction | undefined {
  if (!tree || leaderDirections(tree).length === 0) return undefined;
  const s = secretaryDirection(tree);
  return s && (s.tasks?.length ?? 0) > 0 ? s : undefined;
}

/** Whether the tree has something to group by: a hub that sends it and at least one leader. */
export function groupsByDirection(tree: DirectionTree | null | undefined): tree is DirectionTree {
  return leaderDirections(tree).length > 0;
}

/** A direction's title: its name; 书记官 for the secretary's group; the id as a last resort (a leader with no name yet). */
export function directionTitle(d: Direction, fallback?: string): string {
  if (d.secretary) return t("lib-todo-tree.secretary");
  return d.name || fallback || d.id;
}

/** Use the same review and wait labels as To-dos and the shared state names. */
export function directionStateName(s: DirectionTaskState, waitKind?: WaitReason): string {
  if (s === "review") return t("assistant-tasks.review_pending");
  if (s === "stuck") return t("lib-state-labels.direction_stuck");
  if (s === "waiting") return waitKind ? waitName(serverWaitReason({ kind: waitKind as TodoWaitKind })) : stateName("waiting");
  return stateName(s === "planned" ? "not_started" : s);
}

/** A task state's text color: needs-you, working, caution for stuck and review, neutral for waiting, and quiet for not
 *  started (Tailwind token classes). */
export const DIRECTION_STATE_TONE: Record<DirectionTaskState, string> = { needs_you: "text-status-needs-ink", working: "text-orange", stuck: "text-orange", review: "text-orange", waiting: "text-ink-2", planned: "text-ink-3", queued: "text-ink-3" };

/** Every agent of a task, its children included, depth first. */
export function taskAgents(td: DirectionTask): DirectionAgent[] {
  const out: DirectionAgent[] = [];
  const walk = (list: readonly DirectionAgent[] | undefined) => list?.forEach((a) => (out.push(a), walk(a.children)));
  walk(td.agents);
  return out;
}

/** The "machine/session" key of an agent. */
export const agentRef = (a: Pick<DirectionAgent, "machine_id" | "session_id">) => `${a.machine_id}/${a.session_id}`;

// ── the store: one tree for the page ─────────────────────────
// The only place the web reads the tree. lib/store.ts asks on hello (readDirectionTreeOnce) and on every `directions`
// push (refreshDirectionTree); the sidebar's 常驻 names and counts (lib/direction-names.ts) are taken from it, and the
// To-dos page and the Agents list draw it, so each change costs one GET however many screens show it.

/** undefined: not asked yet (or asking the first time); null: no tree (an older hub, or the first read failed). */
type Snapshot = DirectionTree | null | undefined;

const listeners = new Set<() => void>();
let tree: Snapshot = undefined;
let reading: Promise<DirectionTree | null> | null = null;
let requestedConversationHomes: boolean | undefined;
/** When the read out (or, once it answered, the last one) was sent, and what the last one that answered gave. */
let readingSince = 0;
let lastRead: { at: number; tree: DirectionTree; conversationHomes: boolean } | null = null;
let queued: Promise<DirectionTree | null> | null = null;
let generation = 0;
/** Reads are numbered as they are sent; an answer older than one already applied is not applied (two reads can be out
 *  at once, a hello's beside one sent before the socket opened, and they can come back in any order). */
let readSeq = 0;
let appliedSeq = 0;
const activeAborts = new Set<AbortController>();

function set(next: Snapshot) {
  if (next === tree) return;
  tree = next;
  listeners.forEach((l) => l());
}

/** An answer that is not a tree (a layer in front of an older hub): a tree always lists its secretary group. */
class NoTree extends Error {}

function read(fresh = false): Promise<DirectionTree | null> {
  const n = generation;
  const conversationHomes = readSidebarConversationTreeEnabled();
  requestedConversationHomes = conversationHomes;
  const at = Date.now();
  const seq = ++readSeq;
  const abort = new AbortController();
  activeAborts.add(abort);
  const path = conversationHomes ? CONVERSATION_TREE_PATH : DIRECTION_TREE_PATH;
  const p: Promise<DirectionTree | null> = api<unknown>(path, { dedupe: !fresh, signal: abort.signal })
    .then((res) => {
      if (!Array.isArray((res as { directions?: unknown } | null)?.directions)) throw new NoTree();
      const next = normalizeTree(res);
      if (n !== generation) return null;
      // a newer read already answered: this one is stale, and its caller gets the tree that read gave
      if (seq < appliedSeq) return tree ?? null;
      appliedSeq = seq;
      if (!conversationHomes) delete next.conversations;
      lastRead = { at, tree: next, conversationHomes };
      set(next);
      return next;
    })
    // an older hub: no tree, and the screens stay as they were. Any other failure keeps the last tree; with none yet
    // it counts as no tree too, so no screen waits on a read that failed (the next hello or push asks again)
    .catch((e: unknown) => {
      if (n === generation && seq > appliedSeq && (e instanceof NoTree || (e instanceof ApiError && e.status === 404) || tree === undefined)) set(null);
      return null;
    })
    .finally(() => {
      activeAborts.delete(abort);
      if (reading === p) reading = null;
    });
  reading = p;
  readingSince = at;
  return p;
}

/** Reads the tree, or joins the read already out (on hello, and for a screen that needs it first): the tree just
 *  read, null when this read gave none. With `since` (hello: when the socket opened), a read sent since then is as good
 *  as a new one (any change after it comes as a push). Without it, while a hello is on its way (the socket is
 *  connecting), it waits for the hello's read instead of sending one beside it. */
export function readDirectionTreeOnce(since?: number): Promise<DirectionTree | null> {
  if (since === undefined) return reading ?? helloWait?.promise ?? read();
  if (reading && readingSince >= since) return reading;
  if (!reading && lastRead && lastRead.at >= since) return Promise.resolve(lastRead.tree);
  return read(Boolean(reading));
}

let helloWait: { promise: Promise<DirectionTree | null>; resolve: (p: Promise<DirectionTree | null>) => void } | null = null;

/** lib/store.ts: a socket is connecting, so a hello that reads the tree is on its way (true); the hello came, or the
 *  socket closed before it (false). The first screen and the sidebar's names then share the hello's one read. */
export function directionTreeAwaitsHello(pending: boolean) {
  if (pending) {
    if (!helloWait) {
      let resolve: (p: Promise<DirectionTree | null>) => void = () => {};
      const promise = new Promise<DirectionTree | null>((r) => (resolve = r));
      helloWait = { promise, resolve };
    }
    return;
  }
  const w = helloWait;
  helloWait = null;
  // the hello's read when it made one (it starts before this is called); otherwise a read for whoever waited
  w?.resolve(reading ?? (tree === undefined ? read() : Promise.resolve(tree)));
}

/** Reads the tree because it changed (a `directions` push): a read already out may have left before the change, so
 *  one more follows it, once however many pushes come meanwhile. */
export function refreshDirectionTree(): Promise<DirectionTree | null> {
  if (!reading) return read();
  if (!queued) {
    const n = generation;
    queued = reading.then(() => {
      if (n !== generation) return null;
      queued = null;
      return read();
    });
  }
  return queued;
}

function discardReads() {
  generation++;
  for (const abort of activeAborts) abort.abort();
  activeAborts.clear();
  reading = null;
  queued = null;
  lastRead = null;
  readingSince = 0;
  readSeq = 0;
  appliedSeq = 0;
}

// Leave the last good tree visible during a mode change so pinned rows and to-dos keep their data.
// A new mode needs an immediate request, even if a refresh for the previous mode is still in flight.
subscribeSidebarConversationTree(() => {
  const enabled = readSidebarConversationTreeEnabled();
  if (requestedConversationHomes === undefined || requestedConversationHomes === enabled) return;
  discardReads();
  const waiting = helloWait;
  helloWait = null;
  const refreshed = read(true);
  waiting?.resolve(refreshed);
});

/** Forget the tree (another login, tests; lib/direction-names.ts's reset calls it). */
export function resetDirectionTree() {
  discardReads();
  requestedConversationHomes = undefined;
  helloWait = null;
  tree = undefined;
}

/** Calls `l` whenever the tree changes (lib/direction-names.ts keeps the 常驻 names and counts from it). */
export function subscribeDirectionTree(l: () => void): () => void {
  listeners.add(l);
  return () => void listeners.delete(l);
}
const snapshot = () => tree;

/** The tree as last read, outside React. */
export const directionTreeNow = snapshot;

/** The sidebar can show the new homes once the server has answered the opt-in request. */
export function hasConversationHomes(snapshot: Snapshot): boolean {
  return lastRead?.conversationHomes === true && lastRead.tree === snapshot;
}

/** The hub's direction tree: undefined until it first answers, null on a hub without one. Asks if nothing has yet. */
export function useDirectionTree(): Snapshot {
  useEffect(() => {
    // after this commit's other effects, where the app opens its socket: the read then waits for that hello
    queueMicrotask(() => tree === undefined && void readDirectionTreeOnce());
  }, []);
  return useSyncExternalStore(subscribeDirectionTree, snapshot, snapshot);
}
