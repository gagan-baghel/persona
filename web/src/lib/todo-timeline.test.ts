import { ApiError } from "./api";
import { MANAGER_HEADER } from "./manager-choice";
import { beforeEach, describe, expect, it, vi } from "vitest";

const apiMock = vi.hoisted(() => vi.fn());
vi.mock("./api", async (original) => ({
  ...(await original<typeof import("./api")>()),
  api: (...args: unknown[]) => apiMock(...args),
}));

const { fetchTodoTimeline } = await import("./todo-timeline");

describe("fetchTodoTimeline", () => {
  beforeEach(() => apiMock.mockReset());

  it("reads the typed rounds oldest first and asks for the latest page", async () => {
    const rounds = [
      { id: "start", kind: "start", at: "2026-12-01T08:00:00Z", entries: [] },
      { id: "owner", kind: "owner", at: "2026-12-01T09:00:00Z", entries: [] },
    ];
    apiMock.mockResolvedValueOnce({ rounds, more: true });
    const signal = new AbortController().signal;

    await expect(fetchTodoTimeline("todo/a b", signal)).resolves.toEqual({ rounds });
    // W2-S3 (#34925): the canonical rounds page is /tasks/{id}/rounds; no manager header when none is known.
    expect(apiMock).toHaveBeenCalledWith("/tasks/todo%2Fa%20b/rounds", {
      query: { limit: "100" },
      signal,
    });
    // The reader must never call the colliding /tasks/{id}/timeline event stream.
    expect(apiMock.mock.calls.map(([path]) => path)).not.toContain("/tasks/todo%2Fa%20b/timeline");
  });

  it("stamps the explicit manager owner header on the rounds request", async () => {
    apiMock.mockResolvedValueOnce({ rounds: [] });
    await fetchTodoTimeline("todo-1", undefined, { manager: "team-mgr" });
    expect(apiMock).toHaveBeenCalledWith("/tasks/todo-1/rounds", expect.objectContaining({
      headers: { [MANAGER_HEADER]: "team-mgr" },
    }));
  });

  it("never reads rounds from /tasks/{id}/timeline even when that events route answers 200 {events}", async () => {
    // Anti-collision regression (#34745): Core /tasks/{id}/timeline is the lifecycle event stream and answers 200
    // with {id, manager, events}; a rounds reader pointed there silently normalizes to an empty list.
    const rounds = [{ id: "r1", kind: "start", at: "2026-12-01T08:00:00Z", entries: [] }];
    apiMock.mockImplementation((path: unknown) => {
      if (path === "/tasks/t1/timeline") {
        return Promise.resolve({ id: "t1", manager: "team-mgr", events: [{ kind: "created", at: "2026-12-01T08:00:00Z" }] });
      }
      return Promise.resolve({ rounds });
    });

    await expect(fetchTodoTimeline("t1")).resolves.toEqual({ rounds });
    expect(apiMock.mock.calls.map(([path]) => path)).toEqual(["/tasks/t1/rounds"]);
  });

  it.each<[string, ApiError]>([
    ["non-JSON ServeMux 404", new ApiError(404, "Not Found", {}, false)],
    ["hub standard-text JSON 404", new ApiError(404, "Not Found", { code: "not_found", error: "Not Found" })],
    ["the tasks_contracts_unavailable gate", new ApiError(409, "tasks contracts unavailable", { code: "tasks_contracts_unavailable" })],
  ])("falls back to /todos/{id}/timeline after a pre-handler absence: %s", async (_label, absent) => {
    const rounds = [{ id: "r1", kind: "start", at: "2026-12-01T08:00:00Z", entries: [] }];
    apiMock.mockRejectedValueOnce(absent).mockResolvedValueOnce({ rounds });

    await expect(fetchTodoTimeline("t1")).resolves.toEqual({ rounds });
    expect(apiMock).toHaveBeenNthCalledWith(1, "/tasks/t1/rounds", expect.objectContaining({ query: { limit: "100" } }));
    expect(apiMock).toHaveBeenNthCalledWith(2, "/todos/t1/timeline", expect.objectContaining({ query: { limit: "100" } }));
  });

  it("does not replay the legacy route after a genuine handler 404 on /tasks/{id}/rounds", async () => {
    const handler404 = new ApiError(404, "This to-do no longer exists", {
      code: "task_not_found",
      error: "This to-do no longer exists",
    });
    apiMock.mockRejectedValueOnce(handler404);

    // fetchTodoTimeline maps a 404 to null (the UI hides the section), but apiTaskTwin must not fire a second request.
    await expect(fetchTodoTimeline("t1")).resolves.toBeNull();
    expect(apiMock).toHaveBeenCalledTimes(1);
    expect(apiMock.mock.calls.map(([path]) => path)).toEqual(["/tasks/t1/rounds"]);
  });

  it.each([404, 501])("returns null without throwing for an older hub's %d", async (status) => {
    // A JSON 404 with an empty body is treated as pre-handler absence, so the helper also tries /todos; the timeline
    // maps either prefix's 404/501 to null. A JSON 501 is a matched-route refusal and is not replayed by the helper.
    const errors = status === 404
      ? [new ApiError(status, "not supported", {}), new ApiError(status, "not supported", {})]
      : [new ApiError(status, "not supported", {})];
    for (const error of errors) apiMock.mockRejectedValueOnce(error);
    await expect(fetchTodoTimeline("todo-1")).resolves.toBeNull();
  });

  it.each([403, 409, 500, 503])("keeps a real %d failure retryable by the caller", async (status) => {
    const error = new ApiError(status, "not now", {});
    apiMock.mockRejectedValueOnce(error);
    await expect(fetchTodoTimeline("todo-1")).rejects.toBe(error);
  });

  it("does not hide cancellation as an unsupported hub", async () => {
    const error = new DOMException("aborted", "AbortError");
    apiMock.mockRejectedValueOnce(error);
    await expect(fetchTodoTimeline("todo-1")).rejects.toBe(error);
  });

  it("pages toward older rounds and keeps the whole history strictly oldest first", async () => {
    // Matches the hub's timelinePage contract: the first page is the newest rounds, oldest-first inside the
    // page, and each older page is read with before set to the previous page's oldest round id.
    const newerPage = {
      rounds: [
        { id: "round-3", kind: "background", at: "2026-12-01T10:00:00Z", entries: [] },
        { id: "round-4", kind: "owner", at: "2026-12-01T11:00:00Z", entries: [] },
      ],
      more: true,
    };
    const olderPage = {
      rounds: [
        { id: "round-1", kind: "start", at: "2026-12-01T08:00:00Z", entries: [] },
        { id: "round-2", kind: "owner", at: "2026-12-01T09:00:00Z", entries: [] },
      ],
    };
    apiMock.mockResolvedValueOnce(newerPage).mockResolvedValueOnce(olderPage);

    await expect(fetchTodoTimeline("todo-1")).resolves.toEqual({
      rounds: [...olderPage.rounds, ...newerPage.rounds],
    });
    expect(apiMock.mock.calls.map(([, init]) => (init as { query: Record<string, string> }).query)).toEqual([
      { limit: "100" },
      { limit: "100", before: "round-3" },
    ]);
  });

  it("restarts from the latest page once when the paging round is gone and keeps oldest-first order", async () => {
    const newerPage = {
      rounds: [{ id: "round-3", kind: "background", at: "2026-12-01T10:00:00Z", entries: [] }],
      more: true,
    };
    const olderPage = {
      rounds: [
        { id: "round-1", kind: "start", at: "2026-12-01T08:00:00Z", entries: [] },
        { id: "round-2", kind: "owner", at: "2026-12-01T09:00:00Z", entries: [] },
      ],
    };
    apiMock
      .mockResolvedValueOnce(newerPage)
      .mockRejectedValueOnce(new ApiError(409, "round not found", { code: "round_not_found" }))
      .mockResolvedValueOnce(newerPage)
      .mockResolvedValueOnce(olderPage);

    await expect(fetchTodoTimeline("todo-1")).resolves.toEqual({
      rounds: [...olderPage.rounds, ...newerPage.rounds],
    });
    expect(apiMock.mock.calls.map(([, init]) => (init as { query: Record<string, string> }).query)).toEqual([
      { limit: "100" },
      { limit: "100", before: "round-3" },
      { limit: "100" },
      { limit: "100", before: "round-3" },
    ]);
  });

  it("restarts at most once when the paging cursor keeps failing", async () => {
    const newerPage = {
      rounds: [{ id: "round-3", kind: "background", at: "2026-12-01T10:00:00Z", entries: [] }],
      more: true,
    };
    const gone = new ApiError(409, "round not found", { code: "round_not_found" });
    apiMock.mockResolvedValueOnce(newerPage).mockRejectedValueOnce(gone).mockResolvedValueOnce(newerPage).mockRejectedValueOnce(gone);

    await expect(fetchTodoTimeline("todo-1")).rejects.toBe(gone);
    expect(apiMock).toHaveBeenCalledTimes(4);
  });

  it("stops on an empty older page instead of paging in a loop", async () => {
    apiMock
      .mockResolvedValueOnce({
        rounds: [{ id: "round-1", kind: "start", at: "2026-12-01T08:00:00Z", entries: [] }],
        more: true,
      })
      .mockResolvedValueOnce({ rounds: [], more: true });

    await expect(fetchTodoTimeline("todo-1")).resolves.toEqual({
      rounds: [{ id: "round-1", kind: "start", at: "2026-12-01T08:00:00Z", entries: [] }],
    });
    expect(apiMock).toHaveBeenCalledTimes(2);
  });

  it("stops when a hub answer repeats the paging cursor instead of looping forever", async () => {
    const page = {
      rounds: [{ id: "round-9", kind: "background", at: "2026-12-01T10:00:00Z", entries: [] }],
      more: true,
    };
    apiMock.mockResolvedValueOnce(page).mockResolvedValueOnce(page);

    await expect(fetchTodoTimeline("todo-1")).resolves.toEqual({ rounds: page.rounds });
    expect(apiMock).toHaveBeenCalledTimes(2);
  });

  it("filters malformed nested rounds and entries instead of trusting them", async () => {
    apiMock.mockResolvedValueOnce({
      rounds: [
        { id: "good", kind: "start", at: "2026-12-01T08:00:00Z", entries: [] },
        { id: "missing-at", kind: "start", entries: [] },
        {
          id: "bad-entry",
          kind: "start",
          at: "2026-12-01T08:00:00Z",
          entries: [{ id: "entry", type: "report", at: "2026-12-01T08:01:00Z" }],
        },
        {
          id: "bad-header",
          kind: "start",
          at: "2026-12-01T08:00:00Z",
          header: { id: "header", type: "report" },
          entries: [],
        },
      ],
    });

    await expect(fetchTodoTimeline("todo-1")).resolves.toEqual({
      rounds: [{ id: "good", kind: "start", at: "2026-12-01T08:00:00Z", entries: [] }],
    });
  });

  it("treats a malformed success body as no activity", async () => {
    apiMock.mockResolvedValueOnce({ rounds: null, more: "yes" });
    await expect(fetchTodoTimeline("todo-1")).resolves.toEqual({ rounds: [] });
  });
});
