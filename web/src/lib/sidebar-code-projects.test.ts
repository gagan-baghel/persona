import { describe, expect, it } from "vitest";
import type { RepoMachine, RepoTree, RepoWorktree } from "./agent-repos-core";
import { conversationKey, projectConversations, repoPlacementKey } from "./sidebar-code-projects";
import type { Todo } from "./todos";
import type { Machine, Session } from "./types";

const iso = "2026-12-04T00:00:00Z";
const conversation = (id: string, manager?: string): Session => ({
  machine_id: "assistant-machine", session_id: id, ...(manager ? { manager } : {}),
  title: id, cwd: "", status: "idle", state: "idle", assistant: true,
});
const agent = (machine: string, id: string, cwd: string, extra: Partial<Session> = {}): Session => ({
  machine_id: machine, session_id: id, cwd, title: id, status: "idle", state: "idle", ...extra,
});
const todo = (id: string, origin: string, links: Array<{ machine_id: string; session_id: string; released_at?: string | null; dismissed_at?: string | null }>, extra: Partial<Todo> = {}): Todo => ({
  id, title: id, created_at: iso, updated_at: iso, origin,
  agents: links.map((link) => ({ linked_at: iso, ...link })), ...extra,
});

function repoTree(machine: string, repo: string, sessions: Session[], navigation: Session[] = []): RepoTree {
  const worktree: RepoWorktree = {
    key: `${machine}\0${repo}\0${repo}`, name: "app", path: repo, main: true,
    sessions, navigationTree: [...sessions, ...navigation], directSessions: navigation,
    children: [], tree: sessions, childStates: { needs_you: 0, working: 0, done: 0 },
  };
  return { key: `${machine}\0${repo}`, machineId: machine, name: "app", repo, count: sessions.length, worktrees: [worktree] };
}
function machineTree(machine: string, repos: RepoTree[]): RepoMachine {
  const m: Machine = { id: machine, name: machine, online: true };
  return { key: `repo-machine:${machine}`, machine: m, foldKey: `repo-machine:${machine}`, repos, sessions: [], needs: 0 };
}
const fixture = (machine: string, path: string, sessions: Session[], navigation: Session[] = []) => machineTree(machine, [repoTree(machine, path, sessions, navigation)]);

describe("Code project conversation placement", () => {
  it("maps one conversation through its current origin task to the exact rendered repository", () => {
    const a = agent("laptop", "a1", "/home/demo/code/app", { repo_root: "/home/demo/code/app", worktree: "/home/demo/code/app" });
    const todos = [todo("task", "chat", [{ machine_id: "laptop", session_id: "a1" }])];
    const machine = fixture("laptop", "/home/demo/code/app", [a]);
    const result = projectConversations({ conversations: [conversation("chat")], todos, machines: [machine] });
    const key = repoPlacementKey("laptop", machine.repos[0]!.key);
    expect(result.placed.get(conversationKey(conversation("chat")))).toMatchObject({ machineId: "laptop", repoKey: key });
    expect(result.byRepo.get(key)).toEqual([conversation("chat")]);
    expect(result.other).toEqual([]);
  });

  it("does not merge same-named folders on different machines", () => {
    const a1 = agent("laptop", "a1", "/home/demo/code/app");
    const a2 = agent("server", "a2", "/srv/code/app");
    const todos = [todo("t1", "chat-laptop", [{ machine_id: "laptop", session_id: "a1" }]), todo("t2", "chat-server", [{ machine_id: "server", session_id: "a2" }])];
    const machines = [fixture("laptop", "/home/demo/code/app", [a1]), fixture("server", "/srv/code/app", [a2])];
    const result = projectConversations({ conversations: [conversation("chat-laptop"), conversation("chat-server")], todos, machines });
    expect([...result.placed.values()].map((p) => p.repoKey).sort()).toEqual(["laptop\0laptop\0/home/demo/code/app", "server\0server\0/srv/code/app"].sort());
    expect(result.other).toEqual([]);
  });

  it("deduapes repeated current links and accepts a pinned/current Agent supplied as navigation", () => {
    const a = agent("laptop", "a1", "/home/demo/code/app/.worktrees/feature", { repo_root: "/home/demo/code/app", worktree: "/home/demo/code/app/.worktrees/feature" });
    const todos = [
      todo("t1", "chat", [{ machine_id: "laptop", session_id: "a1" }, { machine_id: "laptop", session_id: "a1" }]),
      todo("t2", "chat", [{ machine_id: "laptop", session_id: "a1" }]),
    ];
    const machine = fixture("laptop", "/home/demo/code/app", [], [a]);
    const result = projectConversations({ conversations: [conversation("chat")], todos, machines: [machine] });
    expect(result.placed.size).toBe(1);
    expect(result.byRepo.get(repoPlacementKey("laptop", machine.repos[0]!.key))).toHaveLength(1);
  });

  it("accepts current Agents on different worktrees of the same repository", () => {
    const a1 = agent("laptop", "a1", "/home/demo/code/app", { worktree: "/home/demo/code/app" });
    const a2 = agent("laptop", "a2", "/home/demo/code/app/.worktrees/feature", { worktree: "/home/demo/code/app/.worktrees/feature" });
    const tree = repoTree("laptop", "/home/demo/code/app", [a1]);
    const feature: RepoWorktree = { ...tree.worktrees[0]!, key: "feature", path: "/home/demo/code/app/.worktrees/feature", main: false, sessions: [a2], navigationTree: [a2], directSessions: [a2], tree: [a2] };
    tree.worktrees.push(feature);
    const result = projectConversations({
      conversations: [conversation("chat")],
      todos: [todo("t1", "chat", [{ machine_id: "laptop", session_id: "a1" }, { machine_id: "laptop", session_id: "a2" }])],
      machines: [machineTree("laptop", [tree])],
    });
    expect(result.placed.size).toBe(1);
    expect(result.other).toHaveLength(0);
  });

  it.each([
    ["no origin task", [todo("t1", "", [])]],
    ["released agent", [todo("t1", "chat", [{ machine_id: "laptop", session_id: "a1", released_at: iso }])]],
    ["dismissed agent", [todo("t1", "chat", [{ machine_id: "laptop", session_id: "a1", dismissed_at: iso }])]],
    ["done task", [todo("t1", "chat", [{ machine_id: "laptop", session_id: "a1" }], { done_at: iso })]],
    ["cancelled task", [todo("t1", "chat", [{ machine_id: "laptop", session_id: "a1" }], { cancelled_at: iso })]],
    ["unknown KB project and direction only", [todo("t1", "chat", [], { project: "knowledge-slug", direction_id: "direction" })]],
    ["missing or unrendered loaded agent", [todo("t1", "chat", [{ machine_id: "laptop", session_id: "gone" }])]],
  ])("puts a conversation in Other for %s", (_name, todos) => {
    const a = agent("laptop", "a1", "/home/demo/code/app");
    const result = projectConversations({ conversations: [conversation("chat")], todos: todos as Todo[], machines: [fixture("laptop", "/home/demo/code/app", [a])] });
    expect(result.placed.size).toBe(0);
    expect(result.other.map((c) => c.session_id)).toEqual(["chat"]);
  });

  it("requires every current task and link to agree on one rendered repository", () => {
    const a1 = agent("laptop", "a1", "/home/demo/code/app");
    const a2 = agent("laptop", "a2", "/home/demo/code/api");
    const machines = [machineTree("laptop", [repoTree("laptop", "/home/demo/code/app", [a1]), repoTree("laptop", "/home/demo/code/api", [a2])])];
    const conflicts = [todo("t1", "chat", [{ machine_id: "laptop", session_id: "a1" }]), todo("t2", "chat", [{ machine_id: "laptop", session_id: "a2" }])];
    expect(projectConversations({ conversations: [conversation("chat")], todos: conflicts, machines }).placed.size).toBe(0);
    const missingTree = [todo("t1", "chat", [{ machine_id: "laptop", session_id: "a3" }])];
    expect(projectConversations({ conversations: [conversation("chat")], todos: missingTree, machines }).placed.size).toBe(0);
    const partial = [todo("t1", "chat", [
      { machine_id: "laptop", session_id: "a1" },
      { machine_id: "laptop", session_id: "not-loaded" },
    ])];
    const partialResult = projectConversations({ conversations: [conversation("chat")], todos: partial, machines });
    expect(partialResult.placed.size).toBe(0);
    expect(partialResult.other.map((c) => c.session_id)).toEqual(["chat"]);
  });

  it("does not use another manager's tasks or collide identical conversation ids", () => {
    const chats = [conversation("same", "one"), conversation("same", "two")];
    const a = agent("laptop", "a1", "/home/demo/code/app", { manager: "one" });
    const todos = [todo("t1", "same", [{ machine_id: "laptop", session_id: "a1" }], { manager: "one" })];
    const machines = [fixture("laptop", "/home/demo/code/app", [a])];
    const otherManager = projectConversations({ conversations: chats, todos, machines, manager: "two" });
    expect(otherManager.placed.size).toBe(0);
    expect(otherManager.other).toHaveLength(2);
    const scoped = projectConversations({ conversations: chats, todos, machines, manager: "one" });
    expect([...scoped.placed.keys()]).toEqual(["one\0same"]);
    expect(scoped.other.map(conversationKey)).toEqual(["two\0same"]);
  });

  it("ignores unknown wire fields and never uses them as placement evidence", () => {
    const a = { ...agent("laptop", "a1", "/home/demo/code/app"), future_repo_field: "ignored" };
    const task = {
      ...todo("t1", "chat", [{ machine_id: "laptop", session_id: "a1" }]),
      future_task_field: { nested: true },
      agents: [{ machine_id: "laptop", session_id: "a1", future_link_state: "unknown" }],
    } as unknown as Todo;
    const result = projectConversations({
      conversations: [{ ...conversation("chat"), future_conversation_field: 42 } as Session],
      todos: [task],
      machines: [fixture("laptop", "/home/demo/code/app", [a])],
    });
    expect(result.placed.size).toBe(1);
    expect(result.other).toHaveLength(0);
  });

  it("treats malformed or incomplete wire fields as unknown, never as a path guess", () => {
    const malformed = todo("t1", "chat", [{ machine_id: "", session_id: "a1" }, { machine_id: "laptop", session_id: "" }]);
    const result = projectConversations({ conversations: [conversation("chat")], todos: [malformed], machines: [] });
    expect(result.other).toHaveLength(1);
    expect(() => projectConversations({ conversations: [], todos: [], machines: [] })).not.toThrow();
  });
});
