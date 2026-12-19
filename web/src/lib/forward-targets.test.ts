import { describe, expect, it } from "vitest";
import { forgetForwards } from "./forward-memory";
import { forwardBlocks, takesForward, targetDetail, targetTitle, type TargetBlock } from "./forward-targets";
import type { SidebarGroupOrder } from "./sidebar-order";
import type { Session } from "./types";

// Forward to's lists (#3899, #28723; iOS ForwardTests' targets): the sidebar's order, what it leaves out and search.

const session = (machine: string, id: string, updated: number, fields: Partial<Session> = {}): Session =>
  ({ machine_id: machine, session_id: id, title: id, cwd: `/w/${id}`, status: "idle", state: "idle", updated_at: new Date(updated * 1000).toISOString(), ...fields }) as Session;

const all = [
  session("macbook", "here", 50),
  session("macbook", "tests", 100, { agent: "codex", space_name: "weather" }),
  session("studio", "photos", 200, { status: "working", state: "working" }),
  session("studio", "ended", 300, { status: "offline", state: "offline" }),
  session("server", "notes", 400, { assistant: true }),
  session("server", "main", 500, { assistant: true }),
  session("server", "health", 600, { assistant: true, space: "health" }),
  session("nas", "away", 700),
  session("macbook", "archived", 800, { archived: true }),
  session("macbook", "readonly", 900, { source_kind: "codex_history", capabilities: { read: true } }),
];
const machines = [
  { id: "macbook", name: "MacBook Pro" },
  { id: "studio", name: "Mac Studio" },
  { id: "nas", name: "NAS" },
];
const at = (id: string) => all.find((s) => s.session_id === id)!;
const byLatest = (a: Session, b: Session) => (b.updated_at ?? "").localeCompare(a.updated_at ?? "");

const blocks = (o: { agents?: SidebarGroupOrder[] | null; persona?: Parameters<typeof forwardBlocks>[0]["persona"]; query?: string; sessions?: Session[] } = {}) =>
  forwardBlocks({
    all: o.sessions ?? all,
    from: "macbook/here",
    main: "server/main",
    persona: o.persona ?? { groups: [], rest: [] },
    agents: o.agents ?? null,
    machines,
    rowOrder: byLatest,
    query: o.query ?? "",
    online: (mid) => mid !== "nas",
    conversationTitle: (s) => s.title,
  });
const ids = (b: TargetBlock[], id?: TargetBlock["id"]) => b.filter((x) => !id || x.id === id).flatMap((x) => x.groups.flatMap((g) => g.sessions)).map((x) => x.session_id);
const titles = (b: TargetBlock[], id: TargetBlock["id"]) => b.find((x) => x.id === id)?.groups.map((g) => g.title);

describe("Forward to's lists", () => {
  it("are the sidebar's Persona groups and its Agents' as drawn, under the same headings", () => {
    const b = blocks({
      persona: { groups: [{ id: "recent", title: "Recent", sessions: [at("notes")] }], rest: [] },
      agents: [{ title: "Pinned", keys: ["studio/photos"] }, { title: "MacBook Pro", keys: ["macbook/tests"] }],
    });
    expect(b.map((x) => x.id)).toEqual(["persona", "agents"]);
    expect(ids(b)).toEqual(["notes", "photos", "tests"]);
    expect(titles(b, "agents")).toEqual(["Pinned", "MacBook Pro"]);
  });

  it("leave out this chat, the main chat, Health, archived, read-only and an ended or offline computer's Agent, and a group left empty", () => {
    const b = blocks({
      persona: { groups: [{ id: "recent", title: "", sessions: [at("main"), at("health"), at("notes")] }], rest: [] },
      agents: [{ title: "All", keys: ["macbook/here", "studio/ended", "nas/away", "macbook/archived", "macbook/readonly", "studio/photos"] }, { title: "Empty", keys: ["macbook/here"] }],
    });
    expect(ids(b)).toEqual(["notes", "photos", "tests"]);
    expect(titles(b, "agents")).toEqual(["All", "MacBook Pro"]);
  });

  it("list a chat once, where the sidebar has it first, and a chat the page holds twice once", () => {
    const b = blocks({ sessions: [...all, all[1]], agents: [{ title: "Pinned", keys: ["macbook/tests"] }, { title: "MacBook Pro", keys: ["macbook/tests", "studio/photos"] }] });
    expect(ids(b, "agents")).toEqual(["tests", "photos"]);
    expect(titles(b, "agents")).toEqual(["Pinned", "MacBook Pro"]);
  });

  it("put the Agents the sidebar does not draw after its own, by computer, in its row order; all of them when it drew none", () => {
    const more = [...all, session("studio", "later", 250, { status: "working", state: "working" })];
    const drawn = blocks({ sessions: more, agents: [{ title: "Pinned", keys: ["studio/photos"] }] });
    expect(titles(drawn, "agents")).toEqual(["Pinned", "MacBook Pro", "Mac Studio"]);
    expect(ids(drawn, "agents")).toEqual(["photos", "tests", "later"]);
    const none = blocks({ sessions: more });
    expect(titles(none, "agents")).toEqual(["MacBook Pro", "Mac Studio"]);
    expect(ids(none, "agents")).toEqual(["tests", "later", "photos"]);
  });

  it("end with Persona's chats the sidebar does not show, in its order, then any other the page holds, the latest first", () => {
    const extra = [session("server", "older", 10, { assistant: true }), session("server", "newer", 20, { assistant: true })];
    const b = blocks({ sessions: [...all, ...extra], persona: { groups: [], rest: [extra[0]] } });
    expect(b.map((x) => x.id)).toEqual(["agents", "more"]);
    expect(ids(b, "more")).toEqual(["older", "notes", "newer"]);
  });

  it("only leave out what does not match when searching, and find ended Agents in their place", () => {
    const order = [{ title: "Mac Studio", keys: ["studio/ended", "studio/photos"] }];
    expect(ids(blocks({ agents: order }))).toEqual(["photos", "tests", "notes"]);
    expect(ids(blocks({ agents: order, query: "mac studio" }))).toEqual(["ended", "photos"]);
    expect(ids(blocks({ query: "notes" }))).toEqual(["notes"]);
    expect(ids(blocks({ query: "codex weather" }))).toEqual(["tests"]);
    for (const q of ["health", "main", "away", "here", "archived"]) expect(blocks({ query: q })).toEqual([]);
  });

  it("describe a row by who answers and its project, and its computer where rows mix them", () => {
    expect(targetDetail(all[1])).toBe("Codex · weather");
    expect(targetDetail(all[2], "Mac Studio")).toBe("Claude · photos · Mac Studio");
    expect(targetDetail(all[4])).toBe("Persona");
    expect(takesForward(all[0], "macbook/here", true, () => true)).toBe(false);
  });

  it("name a Windows computer's folder by its own separator (#9901)", () => {
    const win = session("pc", "w", 10, { title: "", cwd: "C:\\Users\\me\\code\\app" });
    expect(targetDetail(win, "Work PC")).toBe("Claude · app · Work PC");
    expect(targetTitle(win, (s) => s.title)).toBe("app");
    expect(targetDetail(session("pc", "u", 10, { cwd: "\\\\server\\share\\notes\\" }))).toBe("Claude · notes");
  });
});

class MemoryStorage {
  private m = new Map<string, string>();
  getItem(k: string) { return this.m.get(k) ?? null; }
  setItem(k: string, v: string) { this.m.set(k, v); }
  removeItem(k: string) { this.m.delete(k); }
}

describe("the recent targets an older page kept", () => {
  it("are forgotten on sign-out, even when storage is blocked", () => {
    const store = new MemoryStorage() as unknown as Storage;
    store.setItem("forward.recentTargets", JSON.stringify(["persona", "session:m/a"]));
    forgetForwards(store);
    expect(store.getItem("forward.recentTargets")).toBeNull();
    const blocked = { removeItem() { throw new DOMException("blocked", "SecurityError"); } } as unknown as Storage;
    expect(() => forgetForwards(blocked)).not.toThrow();
  });
});
