// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../i18n";
import type { Session } from "./types";

import { directionTaskNode } from "./direction-agent-tree";
import {
  DIRECTION_STATE_TONE,
  conversationDirections,
  directionStateName,
  directionTitle,
  directionTreeNow,
  groupsByDirection,
  hasConversationHomes,
  hasDirectionChildren,
  leaderDirections,
  normalizeTree,
  refreshDirectionTree,
  resetDirectionTree,
  directionTreeAwaitsHello,
  readDirectionTreeOnce,
  secretaryDirection,
  shownSecretary,
  type DirectionTree,
} from "./direction-tree";
import { writeSidebarConversationTreeEnabled } from "./sidebar-conversation-tree";

const counts = (working = 0, needs_you = 0, stuck = 0, review = 0, planned = 0) => ({ working, needs_you, stuck, review, planned });

const session = (mid: string, sid: string, state: Session["state"] = "working", extra: Partial<Session> = {}): Session => ({ machine_id: mid, session_id: sid, title: sid, cwd: "/code/app", status: "", state, ...extra });

const TREE: DirectionTree = {
  directions: [
    {
      id: "lead-a",
      name: "Product",
      counts: counts(1, 1),
      running: true,
      tasks: [
        { id: "t1", title: "Ask", state: "needs_you", agents: [{ machine_id: "m", session_id: "s1", title: "one", state: "needs_you", children: [{ machine_id: "m", session_id: "s2", title: "two", state: "working" }] }] },
        { id: "t2", title: "Build", state: "working", agents: [{ machine_id: "m", session_id: "gone", title: "gone", state: "", children: [{ machine_id: "m", session_id: "s3", title: "three", state: "working" }] }] },
      ],
    },
    { id: "lead-b", name: "Infra", counts: counts(), running: false, tasks: [] },
    { id: "main", name: "", secretary: true, counts: counts(1), running: false, tasks: [{ id: "t3", title: "Own", state: "working", agents: [] }] },
  ],
};

describe("direction tree", () => {
  beforeEach(() => localStorage.clear());
  afterEach(() => {
    resetDirectionTree();
    vi.unstubAllGlobals();
  });

  it("is made safe to draw: missing lists empty, unknown states working, zero counts filled in", () => {
    const tree = normalizeTree({ directions: [{ id: "a", name: "A", counts: { working: 2 }, tasks: [{ id: "x", title: "X", state: "weird" }, { title: "no id" }] }, { name: "no id" }] });
    expect(tree.directions).toHaveLength(1);
    expect(tree.directions[0].counts).toEqual(counts(2));
    expect(tree.directions[0].tasks).toEqual([{ id: "x", title: "X", state: "working", agents: [] }]);
    expect(normalizeTree(null)).toEqual({ directions: [] });
    // a count that is not a finite number is 0, never drawn as "null"
    expect(normalizeTree({ directions: [{ id: "b", counts: { working: null, needs_you: "3", stuck: Infinity, review: 1 } }] }).directions[0].counts).toEqual(counts(0, 0, 0, 1));
    // running (#6626) as the hub sent it, whatever the counts; from a hub without it, whether it counts a working task
    const running = (d: object) => normalizeTree({ directions: [{ id: "r", ...d }] }).directions[0].running;
    expect(running({ counts: { working: 3 }, running: false })).toBe(false);
    expect(running({ counts: { needs_you: 1 }, running: true })).toBe(true);
    expect(running({ counts: { working: 1 } })).toBe(true);
    expect(running({ counts: { needs_you: 1 } })).toBe(false);
    expect(running({ counts: { working: 1 }, running: "yes" })).toBe(true);
    // not started (#5846) is kept as the hub sent it, and counted
    const planned = normalizeTree({ directions: [{ id: "c", counts: { planned: 2 }, tasks: [{ id: "p", title: "P", state: "planned" }] }] }).directions[0];
    expect(planned.tasks?.[0].state).toBe("planned");
    expect(planned.counts).toEqual(counts(0, 0, 0, 0, 2));
    // responsible (#12712) is preserved when valid and omitted when malformed or absent
    const withResp = normalizeTree({
      directions: [{
        id: "d",
        counts: { working: 1 },
        tasks: [
          { id: "r1", title: "R1", state: "working", responsible: { kind: "session", name: " ops-watch ", machine_id: " box-1 ", session_id: " s-1 " } },
          { id: "r2", title: "R2", state: "working", responsible: { kind: "invalid", name: "x" } },
          { id: "r3", title: "R3", state: "working", responsible: { kind: "person", name: "   " } },
        ],
      }],
    }).directions[0];
    expect(withResp.tasks?.[0].responsible).toEqual({ kind: "session", name: "ops-watch", machine_id: "box-1", session_id: "s-1" });
    expect("responsible" in (withResp.tasks?.[1] ?? {})).toBe(false);
    // waiting (#31233) preserves valid wait_kind and counts.waiting while staying compatible with older hubs
    const waiting = normalizeTree({
      directions: [{
        id: "w",
        counts: { working: 0, waiting: 2 },
        running: false,
        tasks: [
          { id: "w1", title: "Wait PR", state: "waiting", wait_kind: "pr_merge" },
          { id: "w2", title: "Wait bad kind", state: "waiting", wait_kind: "not_a_real_kind" },
          { id: "w3", title: "Working ignores wait_kind", state: "working", wait_kind: "pr_merge" },
        ],
      }],
    }).directions[0];
    expect(waiting.counts).toEqual({ ...counts(), waiting: 2 });
    expect(waiting.running).toBe(false);
    expect(waiting.tasks?.map((tk) => [tk.id, tk.state, tk.wait_kind])).toEqual([
      ["w1", "waiting", "pr_merge"],
      ["w2", "waiting", "not_a_real_kind"],
      ["w3", "working", undefined],
    ]);
    // Unknown wait_kind values gracefully fall back to the generic waiting label.
    expect(directionStateName("waiting", waiting.tasks?.[1]?.wait_kind)).toBe("待唤醒");
  });

  it("normalizes external metadata without turning a direction id or an incomplete pair into a target", () => {
    const tree = normalizeTree({ directions: [
      { id: "outside", name: "Outside", external: true, machine_id: "mac", session_id: "agent-7" },
      { id: "targetless", name: "Targetless", external: true, machine_id: "mac" },
      { id: "malformed", name: "Malformed", external: true, machine_id: 7, session_id: " " },
      { id: "conversation", name: "Conversation", external: false, machine_id: "hub", session_id: "conversation" },
      { id: "main", secretary: true, external: true, machine_id: "hub", session_id: "main" },
    ] });
    expect(tree.directions.map((d) => ({ id: d.id, external: d.external, machine_id: d.machine_id, session_id: d.session_id }))).toEqual([
      { id: "outside", external: true, machine_id: "mac", session_id: "agent-7" },
      { id: "targetless", external: true, machine_id: "mac", session_id: undefined },
      { id: "malformed", external: true, machine_id: undefined, session_id: undefined },
      { id: "conversation", external: undefined, machine_id: undefined, session_id: undefined },
      { id: "main", external: undefined, machine_id: undefined, session_id: undefined },
    ]);
    // Complete and incomplete pairs become only the routes asserted in SidebarLeaders.test.tsx.
  });

  it("normalizes filed sessions leniently, including directly spawned main sessions", () => {
    const tree = normalizeTree({
      directions: [
        {
          id: "lead-a",
          name: "Product",
          counts: {},
          sessions: [
            { machine_id: "mac", session_id: "s1", title: "Migration", source: "owner", at: "2026-12-04T08:00:00Z", state: "working" },
            { machine_id: "hub", session_id: "c1", title: 42, source: null, at: "", state: "needs_you" },
            { machine_id: "", session_id: "bad" },
            { machine_id: "mac" },
            null,
          ],
        },
        { id: "lead-b", name: "Infra", counts: {}, sessions: [] },
        { id: "main", secretary: true, counts: {}, sessions: [{ machine_id: "studio", session_id: "s2", title: "Check planting dates", source: "leader", state: "working", agent: "codex" }] },
      ],
    });
    expect(tree.directions[0].sessions).toEqual([
      { machine_id: "mac", session_id: "s1", title: "Migration", source: "owner", at: "2026-12-04T08:00:00Z", state: "working" },
      { machine_id: "hub", session_id: "c1", title: "", source: "", state: "needs_you" },
    ]);
    expect("sessions" in tree.directions[1]).toBe(false);
    expect(secretaryDirection(tree, "main")?.sessions).toEqual([{ machine_id: "studio", session_id: "s2", title: "Check planting dates", source: "leader", state: "working", agent: "codex" }]);
  });

  it("keeps ordinary work in separate sidebar homes and omits empty or malformed optional lists", () => {
    const tree = normalizeTree({ ...TREE, conversations: [
      { id: "garden", name: "Herb garden", running: true, tasks: [{ id: "seed", title: "Pick seeds", state: "working" }] },
      { id: "lead-a", running: true },
      { id: "outside", external: true, running: true },
      null,
    ] });
    expect(leaderDirections(tree).map((d) => d.id)).toEqual(["lead-a", "lead-b"]);
    const [garden] = conversationDirections(tree);
    expect(conversationDirections(tree)).toHaveLength(1);
    expect(garden).toMatchObject({ id: "garden", name: "Herb garden", running: true, tasks: [{ id: "seed" }] });
    expect(hasDirectionChildren(garden)).toBe(true);
    expect(hasDirectionChildren(leaderDirections(tree)[1])).toBe(false);
    expect(normalizeTree({ directions: [], conversations: [null] })).toEqual({ directions: [] });
    expect(normalizeTree({ directions: [], conversations: {} })).toEqual({ directions: [] });
  });

  it("groups by direction only with a leader; the secretary's group shows only with a leader and a task", () => {
    expect(groupsByDirection(TREE)).toBe(true);
    expect(leaderDirections(TREE).map((d) => d.id)).toEqual(["lead-a", "lead-b"]);
    expect(shownSecretary(TREE)?.id).toBe("main");
    const alone: DirectionTree = { directions: [TREE.directions[2]] };
    expect(groupsByDirection(alone)).toBe(false);
    expect(shownSecretary(alone)).toBeUndefined();
    const idle: DirectionTree = { directions: [TREE.directions[0], { ...TREE.directions[2], tasks: [] }] };
    expect(shownSecretary(idle)).toBeUndefined();
    expect(groupsByDirection(null)).toBe(false);
    expect(groupsByDirection(undefined)).toBe(false);
  });

  it("says the words of the contract", async () => {
    expect(directionStateName("needs_you")).toBe("需要你");
    expect(directionStateName("review")).toBe("待验收");
    expect(directionStateName("stuck")).toBe("卡住");
    expect(directionStateName("working")).toBe("进行中");
    expect(directionStateName("waiting")).toBe("待唤醒");
    expect(directionStateName("waiting", "pr_merge")).toBe("等 PR 合并");
    expect(directionStateName("waiting", "merge_review")).toBe("等评审合并");
    expect(directionStateName("waiting", "external_event")).toBe("等外部进展");
    expect(directionStateName("waiting", "person_reply")).toBe("等对方回复");
    expect(directionStateName("waiting", "date")).toBe("定时复查");
    expect(directionStateName("waiting", "todo_handoff")).toBe("等前置结果");
    expect(directionStateName("waiting", "parked")).toBe("待唤醒");
    expect(directionStateName("planned")).toBe("未开始");
    expect(DIRECTION_STATE_TONE.waiting).toBe("text-ink-2");
    expect(DIRECTION_STATE_TONE.planned).toBe("text-ink-3");
    expect(directionTitle(TREE.directions[2])).toBe("书记官");
    expect(directionTitle({ id: "x", name: "", counts: counts(), running: false }, "Title")).toBe("Title");
    try {
      await initI18n("en");
      expect(directionStateName("waiting", "pr_merge")).toBe("Waiting for PR merge");
      expect(directionStateName("waiting", "external_event")).toBe("Waiting on external update");
      expect(directionStateName("waiting")).toBe("Waiting");
      await initI18n("ja");
      expect(directionStateName("waiting", "pr_merge")).toBe("PR のマージ待ち");
      expect(directionStateName("waiting", "external_event")).toBe("外部の進展待ち");
      expect(directionStateName("waiting")).toBe("待機中");
    } finally {
      await initI18n("zh-Hans");
    }
  });

  it("maps waiting direction tasks into neutral TreeTodo nodes with wait kind preserved", () => {
    const idle = session("m", "s-idle", "idle");
    const sessions = new Map([["m/s-idle", idle]]);
    const node = directionTaskNode(
      { id: "t-wait", title: "Wait for merge", state: "waiting", wait_kind: "merge_review", agents: [{ machine_id: "m", session_id: "s-idle", title: "Worker", state: "idle" }] },
      sessions,
      new Set<string>(),
      { keyPrefix: "k:", folded: true, standIns: true },
    );
    expect(node.state).toBe("waiting");
    expect(node.taskState).toBe("waiting");
    expect(node.wait).toBe("merge_review");
  });

  it("draws a task's agents as the 常驻 rows do: a child under its parent, an agent the list lacks giving its place to its child", () => {
    const all = [session("m", "s1", "needs_you"), session("m", "s2"), session("m", "s3")];
    const sessions = new Map(all.map((s) => [`${s.machine_id}/${s.session_id}`, s]));
    const placed = new Set<string>();
    const [t1, t2] = (TREE.directions[0].tasks ?? []).map((td) => directionTaskNode(td, sessions, placed, { keyPrefix: "k:", folded: false, standIns: false }));
    expect([[t1.todoId, t1.taskState, t1.state], [t2.todoId, t2.taskState, t2.state]]).toEqual([["t1", "needs_you", "needs_you"], ["t2", "working", "working"]]);
    expect(t1.agents.map((n) => [n.session.session_id, n.children.map((c) => c.session.session_id)])).toEqual([["s1", ["s2"]]]);
    expect(t2.agents.map((n) => n.session.session_id)).toEqual(["s3"]);
  });

  it("is read once for everyone asking while a read is out, again after it for a change; a 404 is no tree", async () => {
    let status = 200;
    const fetch = vi.fn(async (_url: string) => (status === 200 ? new Response(JSON.stringify(TREE), { status: 200, headers: { "Content-Type": "application/json" } }) : new Response(JSON.stringify({ error: "not found" }), { status: 404, headers: { "Content-Type": "application/json" } })));
    vi.stubGlobal("fetch", fetch);
    // hello, the sidebar's names and a screen drawing the tree all at once: one GET
    const [a, b, c] = await Promise.all([readDirectionTreeOnce(), readDirectionTreeOnce(), readDirectionTreeOnce()]);
    const requestUrl = new URL(String(fetch.mock.lastCall?.[0]), window.location.href);
    expect(requestUrl.searchParams.has("conversation_homes")).toBe(false);
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(String((fetch.mock.calls[0] as unknown[])[0])).toContain("/api/v1/assistant/directions/tree");
    expect(a).toBe(b);
    expect(b).toBe(c);
    expect(groupsByDirection(directionTreeNow())).toBe(true);
    // a directions push reads it again
    await refreshDirectionTree();
    expect(fetch).toHaveBeenCalledTimes(2);
    status = 404;
    expect(await refreshDirectionTree()).toBeNull();
    expect(groupsByDirection(directionTreeNow())).toBe(false);
    expect(fetch).toHaveBeenCalledTimes(3);
  });

  it("switches homes immediately and discards a late response from the previous mode", async () => {
    const requests: { url: URL; respond: (body: DirectionTree) => void }[] = [];
    const modern: DirectionTree = {
      directions: TREE.directions,
      conversations: [{ id: "garden", name: "Herb garden", counts: counts(), running: true }],
    };
    vi.stubGlobal("fetch", vi.fn((url: string) => new Promise<Response>((resolve) => {
      requests.push({ url: new URL(url, window.location.href), respond: (body) => resolve(Response.json(body)) });
    })));

    const first = readDirectionTreeOnce();
    await vi.waitFor(() => expect(requests).toHaveLength(1));
    expect(requests[0].url.searchParams.has("conversation_homes")).toBe(false);
    requests[0].respond(TREE);
    const classic = await first;

    writeSidebarConversationTreeEnabled(true);
    await vi.waitFor(() => expect(requests).toHaveLength(2));
    expect(requests[1].url.searchParams.get("conversation_homes")).toBe("1");
    expect(directionTreeNow()).toBe(classic);
    expect(hasConversationHomes(directionTreeNow())).toBe(false);
    requests[1].respond(modern);
    await vi.waitFor(() => expect(hasConversationHomes(directionTreeNow())).toBe(true));
    expect(conversationDirections(directionTreeNow()).map((d) => d.id)).toEqual(["garden"]);

    const stale = refreshDirectionTree();
    await vi.waitFor(() => expect(requests).toHaveLength(3));
    writeSidebarConversationTreeEnabled(false);
    await vi.waitFor(() => expect(requests).toHaveLength(4));
    expect(requests[3].url.searchParams.has("conversation_homes")).toBe(false);
    const latest = readDirectionTreeOnce();
    requests[3].respond(TREE);
    await latest;
    requests[2].respond(modern);
    await stale;
    expect(hasConversationHomes(directionTreeNow())).toBe(false);
    expect(conversationDirections(directionTreeNow())).toEqual([]);
  });

  it("serves a hello with a read sent since the socket opened, and reads again for one sent before", async () => {
    const fetch = vi.fn(async () => new Response(JSON.stringify(TREE), { status: 200, headers: { "Content-Type": "application/json" } }));
    vi.stubGlobal("fetch", fetch);
    const opened = Date.now();
    await readDirectionTreeOnce(); // the first screen's read
    await readDirectionTreeOnce(opened); // the hello right after
    expect(fetch).toHaveBeenCalledTimes(1);
    await readDirectionTreeOnce(Date.now() + 1000); // a later reconnect's hello
    expect(fetch).toHaveBeenCalledTimes(2);
  });

  it("waits for a hello on its way instead of reading beside it", async () => {
    const fetch = vi.fn(async () => new Response(JSON.stringify(TREE), { status: 200, headers: { "Content-Type": "application/json" } }));
    vi.stubGlobal("fetch", fetch);
    directionTreeAwaitsHello(true); // the socket is connecting
    const screen = readDirectionTreeOnce(); // the first screen, the sidebar's names
    await Promise.resolve();
    expect(fetch).not.toHaveBeenCalled();
    const hello = readDirectionTreeOnce(Date.now()); // the hello's own read
    directionTreeAwaitsHello(false);
    expect(await screen).toBe(await hello);
    expect(fetch).toHaveBeenCalledTimes(1);
    // a socket that closed before its hello: whoever waited reads it then
    resetDirectionTree();
    directionTreeAwaitsHello(true);
    const waiting = readDirectionTreeOnce();
    directionTreeAwaitsHello(false);
    expect((await waiting)?.directions).toHaveLength(3);
    expect(fetch).toHaveBeenCalledTimes(2);
  });

  it("is no tree when the answer has no directions (a layer in front of an older hub)", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } })));
    expect(await readDirectionTreeOnce()).toBeNull();
    expect(directionTreeNow()).toBeNull();
  });

  it("treats a failed first read as no tree, and a later read replaces it", async () => {
    let status = 500;
    const fetch = vi.fn(async () => new Response(JSON.stringify(status === 200 ? TREE : { error: "boom" }), { status, headers: { "Content-Type": "application/json" } }));
    vi.stubGlobal("fetch", fetch);
    await refreshDirectionTree();
    expect(directionTreeNow()).toBeNull();
    status = 200;
    await refreshDirectionTree();
    expect(groupsByDirection(directionTreeNow())).toBe(true);
    // a later failure keeps the tree it had
    status = 500;
    await refreshDirectionTree();
    expect(groupsByDirection(directionTreeNow())).toBe(true);
  });

  it("asks once more after a read when a push comes while it is out", async () => {
    let answer: (r: Response) => void = () => {};
    const fetch = vi.fn(() => new Promise<Response>((r) => (answer = r)));
    vi.stubGlobal("fetch", fetch);
    const first = refreshDirectionTree();
    void refreshDirectionTree();
    void refreshDirectionTree();
    await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));
    answer(new Response(JSON.stringify(TREE), { status: 200, headers: { "Content-Type": "application/json" } }));
    await first;
    await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
  });

  it("keeps the newer tree when two reads out at once answer in reverse order", async () => {
    const answers: ((r: Response) => void)[] = [];
    const fetch = vi.fn(() => new Promise<Response>((r) => answers.push(r)));
    vi.stubGlobal("fetch", fetch);
    const json = (tree: DirectionTree) => new Response(JSON.stringify(tree), { status: 200, headers: { "Content-Type": "application/json" } });
    const older = readDirectionTreeOnce(); // sent before the socket opened
    await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));
    const newer = readDirectionTreeOnce(Date.now() + 1000); // the hello's, sent after
    await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
    const renamed: DirectionTree = { directions: [{ ...TREE.directions[0], name: "Newer" }, ...TREE.directions.slice(1)] };
    answers[1](json(renamed));
    await newer;
    expect(directionTreeNow()?.directions[0].name).toBe("Newer");
    answers[0](json(TREE));
    // the stale answer is not applied; its caller gets the current tree
    expect((await older)?.directions[0].name).toBe("Newer");
    expect(directionTreeNow()?.directions[0].name).toBe("Newer");
  });

  it("keeps the newer tree when an older read fails after it", async () => {
    const answers: ((r: Response) => void)[] = [];
    vi.stubGlobal("fetch", vi.fn(() => new Promise<Response>((r) => answers.push(r))));
    const older = readDirectionTreeOnce();
    await vi.waitFor(() => expect(answers).toHaveLength(1));
    const newer = readDirectionTreeOnce(Date.now() + 1000);
    await vi.waitFor(() => expect(answers).toHaveLength(2));
    answers[1](new Response(JSON.stringify(TREE), { status: 200, headers: { "Content-Type": "application/json" } }));
    await newer;
    answers[0](new Response(JSON.stringify({ error: "not found" }), { status: 404, headers: { "Content-Type": "application/json" } }));
    await older;
    expect(groupsByDirection(directionTreeNow())).toBe(true);
  });
});

describe("space supervisor projection compatibility", () => {
  const row = {
    id: "lead-space-1", name: "Travel", scope: "space", space_slug: "travel-space", running: true,
    counts: { working: 2, needs_you: 1, stuck: 0, review: 0, planned: 3 },
    tasks: [{ id: "task-space", title: "Book train", state: "planned", reason: "queued", agents: [{ machine_id: "computer-1", session_id: "worker-1", title: "Compare", state: "working" }] }],
    progress: { doing: "Comparing routes", at: "2026-12-14T10:00:00Z" },
  };

  it("keeps spaces separate from all existing direction and conversation consumers", () => {
    const tree = normalizeTree({ ...TREE, space_supervisors: [row] });
    expect(tree.directions).toEqual(normalizeTree(TREE).directions);
    expect(leaderDirections(tree).map((d) => d.id)).toEqual(["lead-a", "lead-b"]);
    expect(conversationDirections(tree)).toEqual([]);
    expect(tree.space_supervisors?.[0]).toMatchObject({ id: "lead-space-1", space_slug: "travel-space", scope: "space", counts: row.counts, running: true, progress: row.progress });
    expect(tree.space_supervisors?.[0].tasks[0].state).toBe("queued");
  });

  it("accepts legacy absent/empty fields, rejects malformed rows and never guesses spaces from directions", () => {
    expect(normalizeTree(TREE)).not.toHaveProperty("space_supervisors");
    expect(normalizeTree({ ...TREE, space_supervisors: [] })).not.toHaveProperty("space_supervisors");
    const tree = normalizeTree({ directions: [], space_supervisors: [null, {}, { ...row, scope: "direction" }, { ...row, id: "" }, { ...row, space_slug: 42 }, row] });
    expect(tree.space_supervisors).toHaveLength(1);
    expect(leaderDirections(tree)).toEqual([]);
  });

  it("drops private names, task titles, agents and progress while preserving authoritative counts/state", () => {
    const tree = normalizeTree({ directions: [], space_supervisors: [{ ...row, private: true }] });
    expect(tree.space_supervisors?.[0]).toMatchObject({ name: "", tasks: [], counts: row.counts, running: true });
    expect(tree.space_supervisors?.[0].progress).toBeUndefined();
    expect(JSON.stringify(tree)).not.toContain("Book train");
    expect(JSON.stringify(tree)).not.toContain("Comparing routes");
  });
});
