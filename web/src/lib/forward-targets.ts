// Forward to's lists (#3899, iOS ForwardTargets): which chats a forward may go to, in what order and under which
// headings. The order is the sidebar's (#28723), so a chat is where the user knows it from: Persona's chats as the
// sidebar's Persona chats block lists them (views/sidebar-persona-order.ts), then the Agents as its Agents block draws
// them now (lib/sidebar-order.ts), each group under the sidebar's heading, a folded group in its place. What the sidebar
// does not show follows: Agents it does not draw (another computer's tab, a filter, a group not read yet, or none drawn
// since the page opened) after its own, by computer, in the sidebar's row order (lib/agent-row-order.ts); Persona's chats
// past Recent's count last, as All chats orders them. A search only leaves out what does not match, never moves a row,
// and also finds ended Agents. Built from the sessions this page already holds; nothing is fetched. No DOM here.
import { sessionCan, activityOf } from "./format";
import { agentLabel, displayTitle, folderName } from "./mentions";
import type { SidebarGroupOrder } from "./sidebar-order";
import type { Session } from "./types";
import { spaceLabel } from "./space-name";

/** A group of targets: the sidebar's heading ("" for rows right under the block's) and its chats, in its order. */
export interface TargetGroup {
  id: string;
  title: string;
  sessions: Session[];
}

/** The sidebar's blocks: Persona chats, Agents, and Persona's chats the sidebar does not show ("more"). */
export interface TargetBlock {
  id: "persona" | "agents" | "more";
  groups: TargetGroup[];
}

/** `<machine>/<session>`. */
export const keyOf = (s: Pick<Session, "machine_id" | "session_id">) => `${s.machine_id}/${s.session_id}`;

/** Whether `s` can take a forward from the chat `from`: another chat that takes messages; an Agent on an online computer,
 *  live or (`ended`) one the send resumes; never Health's conversations or an archived chat. This page holds one hub
 *  (linked hubs' computers are its own), so every chat it has is on the same hub. */
export function takesForward(s: Session, from: string, ended: boolean, online: (mid: string) => boolean): boolean {
  if (keyOf(s) === from || !sessionCan(s, "send") || s.space === "health" || s.archived) return false;
  if (s.assistant) return true;
  return online(s.machine_id) && (ended || activityOf(s) !== "offline");
}

/** A row's second line: who answers there and its project, and its computer where rows mix computers. */
export function targetDetail(s: Session, machine?: string): string {
  if (s.assistant) return "Persona";
  const project = spaceLabel(s)?.trim() || folderName(s.cwd);
  return [agentLabel(s), project, machine].filter(Boolean).join(" · ");
}

/** A row's title. */
export function targetTitle(s: Session, conversationTitle: (s: Session) => string): string {
  return s.assistant ? conversationTitle(s) : displayTitle(s);
}

const latest = (a: Session, b: Session) => (b.updated_at ?? "").localeCompare(a.updated_at ?? "");

/** The blocks for `query`. `persona`: the sidebar's Persona groups (a folded one's chats included) and the chats it does
 *  not show, in All chats' order; `agents`: what its Agents block draws (null: nothing since the page opened);
 *  `machines`: the computers in the sidebar's order with their names; `rowOrder`: its rows' order (agentRowOrder);
 *  `main`: the main conversation's key, which has its own row above the lists. */
export function forwardBlocks(o: {
  all: readonly Session[];
  from: string;
  main?: string;
  persona: { groups: readonly TargetGroup[]; rest: readonly Session[] };
  agents: readonly SidebarGroupOrder[] | null;
  machines: readonly { id: string; name: string }[];
  rowOrder: (a: Session, b: Session) => number;
  query: string;
  online: (mid: string) => boolean;
  conversationTitle: (s: Session) => string;
}): TargetBlock[] {
  const name = (mid: string) => o.machines.find((m) => m.id === mid)?.name ?? mid;
  const terms = o.query.toLowerCase().split(/\s+/).filter(Boolean);
  const searching = terms.length > 0;
  // one row per chat: the page may hold a chat both as a list row and as a chat's details
  const byKey = new Map<string, Session>();
  for (const s of o.all) if (!byKey.has(keyOf(s))) byKey.set(keyOf(s), s);
  const matches = (s: Session) => {
    if (!searching) return true;
    const hay = [targetTitle(s, o.conversationTitle), targetDetail(s, s.assistant ? undefined : name(s.machine_id))].join(" ").toLowerCase();
    return terms.every((w) => hay.includes(w));
  };
  const placed = new Set<string>();
  // the chats of `list` that take the forward and match, each once (in the first place the sidebar has it)
  const take = (list: readonly Session[]) =>
    list.flatMap((x) => {
      const s = byKey.get(keyOf(x)) ?? x;
      const k = keyOf(s);
      if (placed.has(k) || k === o.main || !takesForward(s, o.from, searching, o.online) || !matches(s)) return [];
      placed.add(k);
      return [s];
    });
  const filled = (groups: TargetGroup[]) => groups.filter((g) => g.sessions.length > 0);

  const persona = filled(o.persona.groups.map((g) => ({ ...g, sessions: take(g.sessions.filter((s) => s.assistant)) })));
  const drawn = filled((o.agents ?? []).map((g, i) => ({ id: `agents:${i}`, title: g.title, sessions: take(g.keys.flatMap((k) => byKey.get(k) ?? []).filter((s) => !s.assistant)) })));
  const rest = take([...byKey.values()].filter((s) => !s.assistant).sort(o.rowOrder));
  const known = new Set(o.machines.map((m) => m.id));
  const computers = [...o.machines.map((m) => m.id), ...new Set(rest.map((s) => s.machine_id).filter((id) => !known.has(id)))];
  const byComputer = filled(computers.map((mid) => ({ id: `machine:${mid}`, title: name(mid), sessions: rest.filter((s) => s.machine_id === mid) })));
  const more = take([...o.persona.rest, ...[...byKey.values()].filter((s) => s.assistant).sort(latest)]);

  const out: TargetBlock[] = [];
  if (persona.length) out.push({ id: "persona", groups: persona });
  if (drawn.length || byComputer.length) out.push({ id: "agents", groups: [...drawn, ...byComputer] });
  if (more.length) out.push({ id: "more", groups: [{ id: "more", title: "", sessions: more }] });
  return out;
}
