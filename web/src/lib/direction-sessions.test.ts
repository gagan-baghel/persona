// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "./api";
import {
  canFileSessionToDirection,
  clearDirectionSessionsMissing,
  DIRECTION_SESSIONS_FEATURE,
  directionSessionsOn,
  filedSessionRoute,
  filedSessionStanding,
  filedSessionTitle,
  fileSessionToDirection,
  isDirectionSessionsMissing,
  isDirectionSessionsRouteMissing,
  orderFiledSessions,
  readDirectionDetail,
  resetDirectionSessions,
} from "./direction-sessions";
import { resetDirectionTree, type DirectionTree } from "./direction-tree";
import { reset } from "./store";
import type { AssistantInfo, Session } from "./types";
import type { Todo } from "./todos";

const makeSession = (overrides: Partial<Session> = {}): Session => ({
  machine_id: "mac",
  session_id: "s1",
  title: "Fix build",
  cwd: "/code/app",
  status: "idle",
  state: "working",
  ...overrides,
});

const TREE: DirectionTree = {
  directions: [
    {
      id: "lead-a",
      name: "Product",
      counts: { working: 1, needs_you: 0, stuck: 0, review: 0 },
      running: true,
      tasks: [
        {
          id: "t-sup",
          title: "Supervised task",
          state: "working",
          agents: [{ machine_id: "mac", session_id: "sup-agent", title: "Worker", state: "working" }],
        },
      ],
      sessions: [{ machine_id: "mac", session_id: "filed-1", title: "Filed", source: "owner", state: "working" }],
    },
    {
      id: "main",
      name: "",
      secretary: true,
      counts: { working: 1, needs_you: 0, stuck: 0, review: 0 },
      running: false,
      tasks: [
        {
          id: "t-own-unsup",
          title: "Owner own todo",
          state: "working",
          agents: [{ machine_id: "mac", session_id: "own-agent", title: "Own", state: "working" }],
        },
      ],
    },
  ],
};

const ASSISTANT: AssistantInfo = {
  machine_id: "hub",
  main: "main-chat",
  leaders: ["lead-a"],
  background_supervisor: "bg-sup",
  conversations: [
    makeSession({ machine_id: "hub", session_id: "main-chat", assistant: true, title: "Persona" }),
    makeSession({ machine_id: "hub", session_id: "lead-a", assistant: true, title: "Product" }),
    makeSession({ machine_id: "hub", session_id: "side-chat", assistant: true, title: "Side chat" }),
  ],
};

describe("direction-sessions", () => {
  afterEach(() => {
    resetDirectionSessions();
    resetDirectionTree();
    reset();
    vi.unstubAllGlobals();
  });

  it("gates availability on direction_sessions feature and missing-route fallback", () => {
    expect(directionSessionsOn([])).toBe(false);
    expect(directionSessionsOn([DIRECTION_SESSIONS_FEATURE])).toBe(true);
    expect(isDirectionSessionsRouteMissing(new ApiError(404, "not found", {}))).toBe(true);
    expect(isDirectionSessionsRouteMissing(new ApiError(405, "method not allowed", {}))).toBe(true);
    expect(isDirectionSessionsRouteMissing(new ApiError(404, "not found", { code: "session_not_found" }))).toBe(false);
    expect(isDirectionSessionsRouteMissing(new ApiError(404, "not found", { code: "machine_not_found" }))).toBe(false);
    expect(isDirectionSessionsRouteMissing(new ApiError(404, "not found", { code: "direction_not_found" }))).toBe(false);
    expect(isDirectionSessionsRouteMissing(new ApiError(409, "conflict", { code: "direction_full" }))).toBe(false);
  });

  it("sends PUT with explicit direction key including null for unbinding", async () => {
    const seen: { url: string; method?: string; body?: string }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string, init?: RequestInit) => {
        seen.push({ url, method: init?.method, body: typeof init?.body === "string" ? init.body : undefined });
        return Promise.resolve(
          new Response(JSON.stringify({ direction: null, previous: "lead-a", changed: true }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }),
        );
      }),
    );

    const ans = await fileSessionToDirection("mac/1", "sess#2", null);
    expect(ans).toEqual({ direction: null, previous: "lead-a", changed: true });
    expect(seen).toHaveLength(1);
    expect(seen[0].url).toContain("/api/v1/assistant/sessions/mac%2F1/sess%232/direction");
    expect(seen[0].method).toBe("PUT");
    expect(seen[0].body).toBe('{"direction":null}');

    await fileSessionToDirection("mac", "s1", "");
    expect(seen[1].body).toBe('{"direction":""}');

    await fileSessionToDirection("mac", "s1", "lead-a");
    expect(seen[2].body).toBe('{"direction":"lead-a"}');
  });

  it("hides entries on missing-route 404/405 but not on domain 404 codes", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        Promise.resolve(
          new Response(JSON.stringify({ error: "not found", code: "direction_not_found" }), {
            status: 404,
            headers: { "Content-Type": "application/json" },
          }),
        ),
      ),
    );
    await expect(readDirectionDetail("lead-missing")).rejects.toBeInstanceOf(ApiError);
    expect(isDirectionSessionsMissing()).toBe(false);
    expect(directionSessionsOn([DIRECTION_SESSIONS_FEATURE])).toBe(true);

    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        Promise.resolve(new Response(JSON.stringify({ error: "not found" }), { status: 404, headers: { "Content-Type": "application/json" } })),
      ),
    );
    await expect(fileSessionToDirection("mac", "s1", "lead-a")).rejects.toBeInstanceOf(ApiError);
    expect(isDirectionSessionsMissing()).toBe(true);
    expect(directionSessionsOn([DIRECTION_SESSIONS_FEATURE])).toBe(false);

    clearDirectionSessionsMissing();
    expect(directionSessionsOn([DIRECTION_SESSIONS_FEATURE])).toBe(true);
  });

  it("reads direction detail, orders sessions, and preserves sessions_unavailable and ended_at", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        Promise.resolve(
          new Response(
            JSON.stringify({
              id: "lead-a",
              name: "Product",
              ended_at: "2026-12-03T10:00:00Z",
              sessions_unavailable: false,
              sessions: [
                { machine_id: "m", session_id: "s-idle", title: "Idle", source: "owner", at: "2026-12-04T09:00:00Z", state: "idle" },
                { machine_id: "m", session_id: "s-work-old", title: "Work old", source: "owner", at: "2026-12-04T07:00:00Z", state: "working" },
                { machine_id: "m", session_id: "s-work-new", title: "Work new", source: "leader", at: "2026-12-04T08:00:00Z", state: "working" },
                { machine_id: "m", session_id: "s-needs", title: "Needs you", source: "owner", at: "2026-12-04T06:00:00Z", state: "needs_you" },
              ],
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
        ),
      ),
    );

    const detail = await readDirectionDetail("lead-a");
    expect(detail.name).toBe("Product");
    expect(detail.ended_at).toBe("2026-12-03T10:00:00Z");
    expect(detail.sessions_unavailable).toBe(false);
    expect(detail.sessions.map((s) => s.session_id)).toEqual(["s-needs", "s-work-new", "s-work-old", "s-idle"]);
  });

  it("computes standing, title fallback, ordering, and routes accurately", () => {
    expect(filedSessionStanding({ state: "computer_offline" })).toEqual({ kind: "computer_offline", dot: "offline" });
    expect(filedSessionStanding({ state: "list_unknown" })).toEqual({ kind: "list_unknown", dot: "unknown" });
    expect(filedSessionStanding({ state: "not_listed", at: "2026-12-01T00:00:00Z" })).toEqual({
      kind: "not_listed",
      dot: "unknown",
      at: "2026-12-01T00:00:00Z",
    });
    expect(filedSessionStanding({ state: "computer_removed" })).toEqual({ kind: "computer_removed", dot: "offline" });
    expect(filedSessionStanding({ state: "working" }, "needs_you")).toEqual({ kind: "state", state: "needs_you", dot: "needs_you" });
    expect(filedSessionStanding({ state: "future_unknown_value" })).toEqual({ kind: "unknown_standing", dot: "unknown" });

    expect(filedSessionTitle({ title: "Filed title" }, makeSession({ title: "Live title" }))).toBe("Live title");
    expect(filedSessionTitle({ title: "Filed title" }, makeSession({ title: "Claude Code" }))).toBe("Filed title");
    expect(filedSessionTitle({ title: "" }, undefined, "Agent")).toBe("Agent");

    expect(filedSessionRoute({ machine_id: "mac", session_id: "s1" })).toEqual({ name: "session", mid: "mac", sid: "s1" });
    expect(filedSessionRoute({ machine_id: "hub", session_id: "side-chat" }, undefined, ASSISTANT.conversations)).toEqual({
      name: "persona",
      sid: "side-chat",
    });
    expect(orderFiledSessions([
      { machine_id: "b", session_id: "2", title: "", source: "owner", state: "idle" },
      { machine_id: "a", session_id: "1", title: "", source: "owner", state: "needs_you" },
    ]).map((s) => s.session_id)).toEqual(["1", "2"]);
  });

  it("enforces eligibility rules matching iOS DirectionFilings.offers", () => {
    const supervisedTodo: Todo = {
      id: "t-sup-main",
      title: "Supervised by main",
      created_at: "2026-12-04T00:00:00Z",
      updated_at: "2026-12-04T00:00:00Z",
      supervision: { supervisor: "main-chat" },
      agents: [{ machine_id: "mac", session_id: "main-sup-agent", linked_at: "2026-12-04T00:00:00Z" }],
    };
    const unsupTodo: Todo = {
      id: "t-own-unsup",
      title: "Owner own todo",
      created_at: "2026-12-04T00:00:00Z",
      updated_at: "2026-12-04T00:00:00Z",
      agents: [{ machine_id: "mac", session_id: "own-agent", linked_at: "2026-12-04T00:00:00Z" }],
    };
    const facts = {
      features: [DIRECTION_SESSIONS_FEATURE],
      tree: TREE,
      assistant: ASSISTANT,
      todos: [supervisedTodo, unsupTodo],
    };

    // Allowed: ordinary agent, ordinary conversation, and agent on owner's unsupervised todo
    expect(canFileSessionToDirection(makeSession({ session_id: "free-agent" }), facts)).toBe(true);
    expect(canFileSessionToDirection(makeSession({ machine_id: "hub", session_id: "side-chat", assistant: true }), facts)).toBe(true);
    expect(canFileSessionToDirection(makeSession({ session_id: "own-agent", todo: { id: "t-own-unsup", title: "Owner own todo" } }), facts)).toBe(true);

    // Denied: feature off, main chat, background supervisor, leader, supervised task agent, sub-agent of supervised task
    expect(canFileSessionToDirection(makeSession({ session_id: "free-agent" }), { ...facts, features: [] })).toBe(false);
    expect(canFileSessionToDirection(makeSession({ machine_id: "hub", session_id: "main-chat", assistant: true }), facts)).toBe(false);
    expect(canFileSessionToDirection(makeSession({ machine_id: "hub", session_id: "bg-sup", assistant: true }), facts)).toBe(false);
    expect(canFileSessionToDirection(makeSession({ machine_id: "hub", session_id: "lead-a", assistant: true }), facts)).toBe(false);
    expect(canFileSessionToDirection(makeSession({ session_id: "sup-agent" }), facts)).toBe(false);
    expect(canFileSessionToDirection(makeSession({ session_id: "main-sup-agent" }), facts)).toBe(false);
    expect(canFileSessionToDirection(makeSession({ session_id: "child-1", parent_session_id: "sup-agent" }), facts)).toBe(false);
    expect(canFileSessionToDirection(makeSession({ session_id: "sup-agent@sub1" }), facts)).toBe(false);
  });
});
