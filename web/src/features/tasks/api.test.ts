// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError, credentialOwner, setPairedToken, setToken } from "../../lib/api";
import { MANAGER_HEADER, resetManagerChoice } from "../../lib/manager-choice";
import type { ManagerList } from "../../lib/managers";
import {
  acceptTask,
  addTaskGate,
  addTaskLink,
  answerTaskAsk,
  bindInboxEntityToTask,
  applyTaskWrittenToCache,
  clearTaskCache,
  clearTaskExternalRun,
  confirmInboxItemTaskLink,
  createTask,
  createTaskFromInbox,
  deleteTask,
  dismissTaskDecision,
  doneCheckTask,
  editTask,
  filterTaskSummaries,
  tasksSearchOnHub,
  getCachedTaskCounts,
  getCachedTaskDetail,
  getCachedTaskList,
  invalidateCachedTaskLists,
  isNeedsYouTaskPhase,
  isTaskManagerOfflineError,
  isTaskNotFoundError,
  isTasksContractsUnavailableError,
  linkInboxItemsToTask,
  listTasks,
  markTaskSeen,
  putTaskExternalRun,
  readTaskDetail,
  readTaskTimeline,
  rebindInboxItemTaskLink,
  recordTaskDecision,
  removeTaskGate,
  removeTaskLink,
  resolveTasksCapability,
  retryTaskStart,
  satisfyTaskGate,
  setCachedTaskDetail,
  setCachedTaskList,
  setTaskQuiet,
  shouldContinueTaskPaging,
  supportsTasksInbox,
  TASK_REVISION_HEADER,
  taskCompositeKey,
  taskExternalRunID,
  taskExternalRunSource,
  taskID,
  taskImagePath,
  taskListApiFilter,
  taskManagerID,
  unbindTaskAgent,
  undoTaskInboxFiling,
  undoDismissTaskDecision,
  unlinkInboxItemFromTask,
  unmarkTaskSeen,
  type TaskDetailsResponse,
  type TaskCreateRetry,
  type TaskSummary,
} from "./index";

function jsonRes(body: unknown, status = 200, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json", ...headers },
  });
}

describe("Core Task Kernel API client & capability negotiation", () => {
  beforeEach(() => {
    setToken("");
    clearTaskCache();
    resetManagerChoice();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    vi.useRealTimers();
    setToken("");
    clearTaskCache();
  });

  it("fetches thin flat list with cursor, ETag and X-Persona-Tasks-Revision, never requesting board", async () => {
    const calls: { url: string; headers: Headers }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string, init?: RequestInit) => {
        calls.push({ url: String(input), headers: new Headers(init?.headers) });
        if (calls.length === 2) {
          return Promise.resolve(
            new Response(null, {
              status: 304,
              headers: { ETag: 'W/"tasks-v1-abc"', [TASK_REVISION_HEADER]: 'W/"tr-task-v1-1"' },
            }),
          );
        }
        return Promise.resolve(
          jsonRes(
            {
              tasks: [
                {
                  id: "todo_1",
                  manager: "assistant",
                  title: "Ship Phase 2",
                  phase: "working",
                  updated_at: "2026-12-01T10:00:00Z",
                },
              ],
              counts: { open: 1, closed: 0, needs_you: 0 },
              next_cursor: "cur_next",
            },
            200,
            { ETag: 'W/"tasks-v1-abc"', [TASK_REVISION_HEADER]: 'W/"tr-task-v1-1"' },
          ),
        );
      }),
    );

    const first = await listTasks({ limit: 25, cursor: "cur_0", manager: "team-mgr" });
    expect(first.notModified).toBe(false);
    if (!first.notModified) {
      expect(first.data.tasks).toHaveLength(1);
      expect(first.data.counts).toEqual({ open: 1, closed: 0, needs_you: 0 });
      expect(first.data.next_cursor).toBe("cur_next");
      expect(first.etag).toBe('W/"tasks-v1-abc"');
      expect(first.revision).toBe('W/"tr-task-v1-1"');
    }
    expect(calls[0]!.url).toContain("/api/v1/tasks?");
    expect(calls[0]!.url).toContain("limit=25");
    expect(calls[0]!.url).toContain("cursor=cur_0");
    expect(calls[0]!.url).not.toContain("board");
    expect(calls[0]!.url).not.toContain("/todos");
    expect(calls[0]!.headers.get(MANAGER_HEADER)).toBe("team-mgr");

    const revalidated = await listTasks({ etag: 'W/"tasks-v1-abc"', manager: "team-mgr" });
    expect(revalidated.notModified).toBe(true);
    expect(calls[1]!.headers.get("If-None-Match")).toBe('W/"tasks-v1-abc"');
  });

  it("negotiates per-manager capabilities and requires common support across multiple online managers", () => {
    const mixedRoster = {
      default: "assistant",
      managers: [
        { id: "assistant", name: "Default", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true },
        { id: "older", name: "Older", online: true, tasks_contracts_v1: false, tasks_write_routes_v1: false },
      ],
    };
    expect(resolveTasksCapability({ roster: mixedRoster, targetManager: "assistant" })).toEqual({
      canRead: true,
      canWrite: true,
      known: true,
    });
    expect(resolveTasksCapability({ roster: mixedRoster, targetManager: "older" })).toEqual({
      canRead: false,
      canWrite: false,
      known: true,
    });
    // Aggregate across online managers without a single target requires common support.
    expect(resolveTasksCapability({ roster: mixedRoster })).toEqual({
      canRead: false,
      canWrite: false,
      known: true,
    });
    // Fallback when roster has not loaded yet:
    expect(resolveTasksCapability({ features: ["tasks_contracts_v1"], assistant: { tasks_kernel: false } })).toEqual({
      canRead: true,
      canWrite: false,
      known: true,
    });
  });

  it("strictly distinguishes 404 task_not_found from offline, contracts-unavailable, and generic 404", () => {
    expect(isTaskNotFoundError(new ApiError(404, "not found", { code: "task_not_found" }))).toBe(true);
    expect(isTaskNotFoundError(new ApiError(404, "route missing", {}))).toBe(false);
    expect(isTaskNotFoundError(new ApiError(503, "offline", { code: "assistant_offline" }))).toBe(false);
    expect(isTaskNotFoundError(new ApiError(409, "off", { code: "tasks_contracts_unavailable" }))).toBe(false);
    expect(isTaskManagerOfflineError(new ApiError(503, "offline", { code: "assistant_offline" }))).toBe(true);
    expect(isTasksContractsUnavailableError(new ApiError(409, "off", { code: "tasks_contracts_unavailable" }))).toBe(true);
  });

  it("offers Inbox commands only when the addressed assistant advertises them", () => {
    const roster = { default: "current", managers: [
      { id: "current", name: "Current", online: true, tasks_inbox_v1: true },
      { id: "older", name: "Older", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true },
      { id: "away", name: "Away", online: false, tasks_inbox_v1: true },
    ] };
    expect(supportsTasksInbox({ roster })).toBe(true);
    expect(supportsTasksInbox({ roster, targetManager: "older", features: ["tasks_inbox_v1"] })).toBe(false);
    expect(supportsTasksInbox({ roster, targetManager: "away" })).toBe(false);
    expect(supportsTasksInbox({ features: ["tasks_inbox_v1"] })).toBe(true);
    expect(supportsTasksInbox({ assistant: { tasks_kernel: true } })).toBe(false);
  });

  it("sends the five Inbox commands with the owner's header and round-trips filing undo", async () => {
    const manager = "work";
    const task = "todo/a";
    const item = { id: "mail:thread/42", version: "inbox-version" };
    const undo = { items: [{ ...item, archive_id: "archive-token" }] };
    const ref = { provider: "github", item: { kind: "issue", id: "org/repo#42" } };
    const link = { items: [item], mark_done: true, forward_once: true };
    const create = { items: [item], direction_id: "direction", part_of: "parent", bind_entity: ref };
    const binding = { external_ref: ref, policy: { delivery_route: "supervisor_first" as const } };
    const rebind = { to_task_id: "todo/b" };
    const calls: unknown[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
      const path = new URL(input, location.origin).pathname;
      calls.push([init?.method, path, new Headers(init?.headers).get(MANAGER_HEADER), init?.body && JSON.parse(String(init.body))]);
      if (init?.method === "DELETE") return new Response(null, { status: 204 });
      if (path.endsWith("/confirm")) return jsonRes({ link: { id: "link_confirmed", kind: "inbox_item", external_ref: `inbox:${item.id}`, role: "context", created_at: "", updated_at: "" } });
      if (path.endsWith("/rebind")) return jsonRes({ link: { id: "link_rebound", kind: "inbox_item", external_ref: `inbox:${item.id}`, role: "context", created_at: "", updated_at: "" } });
      if (path.endsWith("/undo")) return jsonRes({ changed: [item.id] });
      if (path.endsWith("/from-inbox")) return jsonRes({ task: { id: "new-task" }, links: [] }, 201);
      if (path.endsWith("/inbox-entity-binding")) return jsonRes({ binding: { id: "binding" }, link: { id: "link" } }, 201);
      return jsonRes({ links: [{ id: "link" }], forward_scheduled: [item.id], changed: [item.id], undo });
    }));

    const result = await linkInboxItemsToTask(task, link, manager);
    expect(result).toMatchObject({ forward_scheduled: [item.id], undo });
    await expect(undoTaskInboxFiling(task, result.undo!, manager)).resolves.toEqual({ changed: [item.id] });
    await unlinkInboxItemFromTask(task, item.id, manager);
    await expect(confirmInboxItemTaskLink(task, item.id, manager)).resolves.toMatchObject({ link: { id: "link_confirmed" } });
    await expect(rebindInboxItemTaskLink(task, item.id, rebind, manager)).resolves.toMatchObject({ link: { id: "link_rebound" } });
    await expect(createTaskFromInbox(create, manager)).resolves.toMatchObject({ task: { id: "new-task" } });
    await expect(bindInboxEntityToTask(task, binding, manager)).resolves.toMatchObject({ binding: { id: "binding" } });
    expect(calls).toEqual([
      ["POST", "/api/v1/tasks/todo%2Fa/inbox-items", manager, link],
      ["POST", "/api/v1/tasks/todo%2Fa/inbox-items/undo", manager, undo],
      ["DELETE", "/api/v1/tasks/todo%2Fa/inbox-items/mail%3Athread%2F42", manager, undefined],
      ["POST", "/api/v1/tasks/todo%2Fa/inbox-items/mail%3Athread%2F42/confirm", manager, undefined],
      ["POST", "/api/v1/tasks/todo%2Fa/inbox-items/mail%3Athread%2F42/rebind", manager, rebind],
      ["POST", "/api/v1/tasks/from-inbox", manager, create],
      ["POST", "/api/v1/tasks/todo%2Fa/inbox-entity-binding", manager, binding],
    ]);
  });

  it("cold-reads detail & timeline by (manager, id) and executes Core write endpoints with exact paths and headers", async () => {
    const seen: { method: string; url: string; manager: string | null; opId: string | null; body: unknown }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string, init?: RequestInit) => {
        const headers = new Headers(init?.headers);
        seen.push({
          method: init?.method ?? "GET",
          url: String(input),
          manager: headers.get(MANAGER_HEADER),
          opId: headers.get("X-Persona-Op-Id"),
          body: init?.body ? JSON.parse(String(init.body)) : undefined,
        });
        const url = String(input);
        if (url.endsWith("/timeline")) {
          return Promise.resolve(jsonRes({ id: "todo_42", manager: "mgr-b", events: [{ kind: "created", at: "2026-12-01T00:00:00Z" }] }));
        }
        if (url.endsWith("/tasks/todo_42") && (init?.method ?? "GET") === "GET") {
          return Promise.resolve(
            jsonRes({
              task: { id: "todo_42", manager: "mgr-b", title: "Cold task", notes: "", phase: "idle", created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z", done_at: null, quiet: false, agents: [] },
              criteria: [],
              rounds: [],
              decisions: [],
            }),
          );
        }
        return Promise.resolve(jsonRes({ ok: true, task: { id: "todo_42", manager: "mgr-b", title: "Cold task", notes: "", created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z", quiet: false } }));
      }),
    );

    const detail = await readTaskDetail("todo_42", { manager: "mgr-b" });
    expect(detail.task.id).toBe("todo_42");
    expect(detail.task.manager).toBe("mgr-b");
    const tl = await readTaskTimeline("todo_42", { manager: "mgr-b" });
    expect(tl.events).toHaveLength(1);

    await createTask({ title: "New item", notes: "Context" }, "mgr-b", "op-1");
    await editTask("todo_42", { title: "Renamed", done: true }, "mgr-b");
    await setTaskQuiet("todo_42", true, "mgr-b");
    await markTaskSeen("todo_42", "mgr-b");
    await unmarkTaskSeen("todo_42", "mgr-b");
    await acceptTask("todo_42", { asked_at: "2026-12-01T01:00:00Z", option: "Ship it" }, "mgr-b");
    await answerTaskAsk("todo_42", "todo:decision@2026-12-01T01:00:00Z", { text: "Go ahead" }, "mgr-b", "op-2");
    await dismissTaskDecision("todo_42", "2026-12-01T01:00:00Z", "mgr-b");
    await undoDismissTaskDecision("todo_42", "2026-12-01T01:00:00Z", "dismiss_abc123", "mgr-b");
    await doneCheckTask("todo_42", true, "mgr-b");
    await retryTaskStart("todo_42", undefined, "mgr-b");
    await recordTaskDecision("todo_42", { question: "Scope?", choice: "Core only" }, "mgr-b");
    await addTaskGate("todo_42", { kind: "pr_merged", target: "https://github.com/org/repo/pull/1" }, "mgr-b");
    await satisfyTaskGate("todo_42", "blk_1", "mgr-b");
    await removeTaskGate("todo_42", "blk_1", "mgr-b");
    await addTaskLink("todo_42", { kind: "github_pr", external_ref: "org/repo#1", role: "delivery" }, "mgr-b");
    await removeTaskLink("todo_42", "link_1", "mgr-b");
    await putTaskExternalRun(
      "todo_42",
      {
        source: taskExternalRunSource("ci"),
        run_id: taskExternalRunID("run-9"),
        status: "running",
        updated_at: "2026-12-01T02:00:00Z",
      },
      "mgr-b",
    );
    await clearTaskExternalRun("todo_42", "mgr-b");
    await unbindTaskAgent("todo_42", "mac-1", "sess-1", "mgr-b");
    await deleteTask("todo_42", "mgr-b");

    expect(seen.every((s) => s.manager === "mgr-b")).toBe(true);
    expect(seen.some((s) => s.method === "POST" && s.url.endsWith("/api/v1/tasks") && s.opId === "op-1")).toBe(true);
    expect(seen.some((s) => s.method === "POST" && s.url.includes("/asks/todo%3Adecision%402026-12-01T01%3A00%3A00Z/answer") && s.opId === "op-2")).toBe(true);
    expect(seen.find((s) => s.url.endsWith("/api/v1/tasks/todo_42/decision-dismiss"))?.body).toEqual({
      review_at: "2026-12-01T01:00:00Z",
    });
    expect(seen.find((s) => s.url.endsWith("/api/v1/tasks/todo_42/decision-undo-dismiss"))?.body).toEqual({
      review_at: "2026-12-01T01:00:00Z",
      dismissal_id: "dismiss_abc123",
    });
    expect(seen.some((s) => s.method === "DELETE" && s.url.endsWith("/api/v1/tasks/todo_42/links?id=link_1"))).toBe(true);
    expect(seen.some((s) => s.method === "PUT" && s.url.endsWith("/api/v1/tasks/todo_42/external-run"))).toBe(true);
    expect(seen.some((s) => s.method === "DELETE" && s.url.endsWith("/api/v1/tasks/todo_42/agents/mac-1/sess-1"))).toBe(true);
  });

  it("sends a bare UUID as the default op id, which is all the hub's receipts accept", async () => {
    const opIds: (string | null)[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((_input: string, init?: RequestInit) => {
        opIds.push(new Headers(init?.headers).get("X-Persona-Op-Id"));
        return Promise.resolve(jsonRes({ ok: true, task: { id: "todo_42", manager: "mgr-b", title: "New item", notes: "", created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z", quiet: false } }));
      }),
    );

    await createTask({ title: "New item" }, "mgr-b");
    await createTask({ title: "New item" }, "mgr-b");
    await answerTaskAsk("todo_42", "todo:decision@2026-12-01T01:00:00Z", { text: "Go ahead" }, "mgr-b");

    expect(opIds).toHaveLength(3);
    for (const id of opIds) expect(id).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i);
    expect(new Set(opIds).size).toBe(3);
  });

  it("reuses one op id across automatic retries of the same create", async () => {
    vi.useFakeTimers();
    const opIds: string[] = [];
    vi.stubGlobal("fetch", vi.fn((_input: string, init?: RequestInit) => {
      opIds.push(new Headers(init?.headers).get("X-Persona-Op-Id")!);
      if (opIds.length === 1) return Promise.reject(new TypeError("connection lost"));
      return Promise.resolve(jsonRes({ ok: true, task: { id: "todo_42", manager: "mgr-b", title: "New item", notes: "", created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z", quiet: false } }));
    }));
    const created = createTask({ title: "New item" }, "mgr-b");
    const completed = expect(created).resolves.toMatchObject({ ok: true });
    await vi.advanceTimersByTimeAsync(500);
    await completed;
    expect(opIds).toHaveLength(2);
    expect(opIds[1]).toBe(opIds[0]);
  });

  it("reuses the saved op id for the same draft's manual retry, then clears it", async () => {
    vi.useFakeTimers();
    const retry: TaskCreateRetry = {};
    const opIds: string[] = [];
    vi.stubGlobal("fetch", vi.fn((_input: string, init?: RequestInit) => {
      opIds.push(new Headers(init?.headers).get("X-Persona-Op-Id")!);
      return Promise.reject(new TypeError("connection lost"));
    }));
    const first = createTask({ title: "Same draft" }, "mgr-b", undefined, retry);
    const failed = expect(first).rejects.toThrow();
    await vi.advanceTimersByTimeAsync(400_000);
    await failed;
    const firstId = opIds[0];

    vi.stubGlobal("fetch", vi.fn((_input: string, init?: RequestInit) => {
      opIds.push(new Headers(init?.headers).get("X-Persona-Op-Id")!);
      return Promise.resolve(jsonRes({ ok: true, task: { id: "todo_42", manager: "mgr-b", title: "Same draft", notes: "", created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z", quiet: false } }));
    }));
    await createTask({ title: "Same draft" }, "mgr-b", undefined, retry);
    expect(opIds.at(-1)).toBe(firstId);

    await createTask({ title: "Changed draft" }, "mgr-b", undefined, retry);
    expect(opIds.at(-1)).not.toBe(firstId);
  }, 10_000);

  it("keeps an uncertain draft's op id while another draft succeeds", async () => {
    vi.useFakeTimers();
    const retry: TaskCreateRetry = {};
    const ids: Record<string, string[]> = { A: [], B: [] };
    let failA = true;
    vi.stubGlobal("fetch", vi.fn((_input: string, init?: RequestInit) => {
      const title = String((JSON.parse(String(init?.body ?? "{}")) as { title?: string }).title ?? "");
      ids[title].push(new Headers(init?.headers).get("X-Persona-Op-Id")!);
      if (title === "A" && failA) return Promise.reject(new TypeError("connection lost"));
      return Promise.resolve(jsonRes({ ok: true, task: { id: `todo_${title}`, manager: "mgr-b", title, notes: "", created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z", quiet: false } }));
    }));

    const first = createTask({ title: "A" }, "mgr-b", undefined, retry);
    const failed = expect(first).rejects.toThrow();
    await vi.advanceTimersByTimeAsync(400_000);
    await failed;
    failA = false;
    await createTask({ title: "B" }, "mgr-b", undefined, retry);
    await createTask({ title: "A" }, "mgr-b", undefined, retry);

    expect(ids.A.at(-1)).toBe(ids.A[0]);
    expect(ids.B[0]).not.toBe(ids.A[0]);
    expect(retry.pending ?? {}).toEqual({});
  }, 10_000);

  it("keeps one op id for the same draft while the credential is unchanged", async () => {
    setToken("synthetic-credential-a");
    vi.useFakeTimers();
    const retry: TaskCreateRetry = {};
    const opIds: string[] = [];
    vi.stubGlobal("fetch", vi.fn((_input: string, init?: RequestInit) => {
      opIds.push(new Headers(init?.headers).get("X-Persona-Op-Id")!);
      return Promise.reject(new TypeError("connection lost"));
    }));
    const failed = expect(createTask({ title: "Credential draft", notes: "Same" }, "mgr-b", undefined, retry)).rejects.toThrow();
    await vi.advanceTimersByTimeAsync(400_000);
    await failed;
    const firstId = opIds[0];
    expect(firstId).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i);
    expect(Object.values(retry.pending ?? {})).toEqual([firstId]);

    vi.stubGlobal("fetch", vi.fn((_input: string, init?: RequestInit) => {
      opIds.push(new Headers(init?.headers).get("X-Persona-Op-Id")!);
      return Promise.resolve(jsonRes({ ok: true, task: { id: "todo_42", manager: "mgr-b", title: "Credential draft", notes: "Same", created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z", quiet: false } }));
    }));
    await createTask({ title: "Credential draft", notes: "Same" }, "mgr-b", undefined, retry);
    expect(opIds.at(-1)).toBe(firstId);
    expect(retry.pending ?? {}).toEqual({});
  }, 10_000);

  it("starts a new op id for the same draft after signing out and after pairing again", async () => {
    setToken("synthetic-credential-a");
    vi.useFakeTimers();
    const retry: TaskCreateRetry = {};
    const opIds: string[] = [];
    const failCreate = () => {
      vi.stubGlobal("fetch", vi.fn((_input: string, init?: RequestInit) => {
        opIds.push(new Headers(init?.headers).get("X-Persona-Op-Id")!);
        return Promise.reject(new TypeError("connection lost"));
      }));
      return expect(createTask({ title: "Shared draft", notes: "Same" }, "mgr-b", undefined, retry)).rejects.toThrow();
    };
    const succeedCreate = () => {
      vi.stubGlobal("fetch", vi.fn((_input: string, init?: RequestInit) => {
        opIds.push(new Headers(init?.headers).get("X-Persona-Op-Id")!);
        return Promise.resolve(jsonRes({ ok: true, task: { id: "todo_42", manager: "mgr-b", title: "Shared draft", notes: "Same", created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z", quiet: false } }));
      }));
      return createTask({ title: "Shared draft", notes: "Same" }, "mgr-b", undefined, retry);
    };

    const firstFailed = failCreate();
    await vi.advanceTimersByTimeAsync(400_000);
    await firstFailed;
    const firstId = opIds[0];

    setToken("");
    const signedOutFailed = failCreate();
    await vi.advanceTimersByTimeAsync(400_000);
    await signedOutFailed;
    const afterSignOut = opIds.at(-1)!;
    expect(afterSignOut).not.toBe(firstId);
    expect(Object.values(retry.pending ?? {})).toEqual([afterSignOut]);

    setPairedToken("synthetic-credential-b");
    await succeedCreate();
    const afterPairing = opIds.at(-1)!;
    expect(afterPairing).not.toBe(firstId);
    expect(afterPairing).not.toBe(afterSignOut);
    expect(retry.pending ?? {}).toEqual({});
  }, 10_000);

  it("retires an anonymous draft's op id once a credential arrives", async () => {
    vi.useFakeTimers();
    const retry: TaskCreateRetry = {};
    const opIds: string[] = [];
    vi.stubGlobal("fetch", vi.fn((_input: string, init?: RequestInit) => {
      opIds.push(new Headers(init?.headers).get("X-Persona-Op-Id")!);
      return Promise.reject(new TypeError("connection lost"));
    }));
    const failed = expect(createTask({ title: "Anonymous draft" }, "mgr-b", undefined, retry)).rejects.toThrow();
    await vi.advanceTimersByTimeAsync(400_000);
    await failed;
    const anonymousId = opIds[0];
    expect(Object.values(retry.pending ?? {})).toEqual([anonymousId]);

    setToken("synthetic-credential-a");
    vi.stubGlobal("fetch", vi.fn((_input: string, init?: RequestInit) => {
      opIds.push(new Headers(init?.headers).get("X-Persona-Op-Id")!);
      return Promise.resolve(jsonRes({ ok: true, task: { id: "todo_42", manager: "mgr-b", title: "Anonymous draft", notes: "", created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z", quiet: false } }));
    }));
    await createTask({ title: "Anonymous draft" }, "mgr-b", undefined, retry);
    expect(opIds.at(-1)).not.toBe(anonymousId);
    expect(retry.pending ?? {}).toEqual({});
  }, 10_000);

  it("retires the saved op id on sign-out and same-token re-login or re-pair, while keeping it on idempotent token writes without storing raw tokens", async () => {
    const secretToken = "synthetic-credential-a";
    setToken(secretToken);
    vi.useFakeTimers();
    const retry: TaskCreateRetry = {};
    const opIds: string[] = [];
    const failCreate = () => {
      vi.stubGlobal("fetch", vi.fn((_input: string, init?: RequestInit) => {
        opIds.push(new Headers(init?.headers).get("X-Persona-Op-Id")!);
        return Promise.reject(new TypeError("connection lost"));
      }));
      return expect(createTask({ title: "Same token draft", notes: "Same" }, "mgr-b", undefined, retry)).rejects.toThrow();
    };
    const succeedCreate = () => {
      vi.stubGlobal("fetch", vi.fn((_input: string, init?: RequestInit) => {
        opIds.push(new Headers(init?.headers).get("X-Persona-Op-Id")!);
        return Promise.resolve(jsonRes({ ok: true, task: { id: "todo_42", manager: "mgr-b", title: "Same token draft", notes: "Same", created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z", quiet: false } }));
      }));
      return createTask({ title: "Same token draft", notes: "Same" }, "mgr-b", undefined, retry);
    };

    const firstFailed = failCreate();
    await vi.advanceTimersByTimeAsync(400_000);
    await firstFailed;
    const firstId = opIds[0]!;
    expect(retry.owner).toMatch(/^credential-\d+$/);
    expect(retry.owner).not.toContain(secretToken);
    expect(Object.keys(retry.pending ?? {}).join(" ")).not.toContain(secretToken);
    expect(firstId).not.toContain(secretToken);

    // Re-writing the same active token must not retire the in-progress credential partition.
    setToken(secretToken);
    const sameTokenRetry = failCreate();
    await vi.advanceTimersByTimeAsync(400_000);
    await sameTokenRetry;
    expect(opIds.at(-1)).toBe(firstId);

    // Signing out and signing back in with the same raw token must start a new partition.
    setToken("");
    setToken(secretToken);
    const reSignedInFailed = failCreate();
    await vi.advanceTimersByTimeAsync(400_000);
    await reSignedInFailed;
    const afterReSignIn = opIds.at(-1)!;
    expect(afterReSignIn).not.toBe(firstId);

    // Re-pairing with the same raw token must also start a fresh partition.
    setPairedToken(secretToken);
    await succeedCreate();
    const afterSameTokenPair = opIds.at(-1)!;
    expect(afterSameTokenPair).not.toBe(firstId);
    expect(afterSameTokenPair).not.toBe(afterReSignIn);
    expect(retry.pending ?? {}).toEqual({});
  }, 10_000);

  it("keeps the replacement credential's pending op id intact when an earlier credential's in-flight creates settle late", async () => {
    setToken("synthetic-credential-a");
    vi.useFakeTimers();
    const retry: TaskCreateRetry = {};
    const opIds: string[] = [];
    let rejectLateTransient!: (reason: unknown) => void;
    let resolveLateDefinite!: (response: Response) => void;
    let resolveLateSuccess!: (response: Response) => void;
    let bShouldSucceed = false;
    let callCount = 0;

    vi.stubGlobal("fetch", vi.fn((_input: string, init?: RequestInit) => {
      opIds.push(new Headers(init?.headers).get("X-Persona-Op-Id")!);
      callCount++;
      if (callCount === 1) return new Promise<Response>((_res, rej) => { rejectLateTransient = rej; });
      if (callCount === 2) return new Promise<Response>((res) => { resolveLateDefinite = res; });
      if (callCount === 3) return new Promise<Response>((res) => { resolveLateSuccess = res; });
      if (!bShouldSucceed) return Promise.reject(new TypeError("connection lost"));
      return Promise.resolve(jsonRes({ ok: true, task: { id: "todo_42", manager: "mgr-b", title: "Concurrent draft", notes: "Same", created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z", quiet: false } }));
    }));

    const lateTransient = expect(createTask({ title: "Concurrent draft", notes: "Same" }, "mgr-b", undefined, retry)).rejects.toThrow();
    const lateDefinite = expect(createTask({ title: "Concurrent draft", notes: "Same" }, "mgr-b", undefined, retry)).rejects.toBeInstanceOf(ApiError);
    const lateSuccess = createTask({ title: "Concurrent draft", notes: "Same" }, "mgr-b", undefined, retry);
    const [idA1, idA2, idA3] = opIds;

    setPairedToken("synthetic-credential-b");
    const ownerB = credentialOwner();
    const failedB = expect(createTask({ title: "Concurrent draft", notes: "Same" }, "mgr-b", undefined, retry)).rejects.toThrow();
    await vi.advanceTimersByTimeAsync(400_000);
    await failedB;
    const idB = opIds.at(-1)!;
    expect(idB).not.toBe(idA1);
    expect(idB).not.toBe(idA2);
    expect(idB).not.toBe(idA3);
    expect(retry.owner).toBe(ownerB);
    expect(Object.values(retry.pending ?? {})).toEqual([idB]);

    // All three late settlements from Credential A arrive after Credential B owns `retry`.
    rejectLateTransient(new TypeError("connection lost"));
    await lateTransient;
    resolveLateDefinite(jsonRes({ error: "stale" }, 400));
    await lateDefinite;
    resolveLateSuccess(jsonRes({ ok: true, task: { id: "todo_old", manager: "mgr-b", title: "Concurrent draft", notes: "Same", created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z", quiet: false } }));
    await lateSuccess;

    expect(retry.owner).toBe(ownerB);
    expect(Object.values(retry.pending ?? {})).toEqual([idB]);

    bShouldSucceed = true;
    await createTask({ title: "Concurrent draft", notes: "Same" }, "mgr-b", undefined, retry);
    expect(opIds.at(-1)).toBe(idB);
    expect(retry.pending ?? {}).toEqual({});
  }, 10_000);

  it("drops retired pending state when an in-flight create fails transiently after sign-out before any new create", async () => {
    setToken("synthetic-credential-a");
    vi.useFakeTimers();
    const retry: TaskCreateRetry = {};
    let rejectLate!: (reason: unknown) => void;
    let phase: "seed" | "inflight" = "seed";

    vi.stubGlobal("fetch", vi.fn(() => {
      if (phase === "seed") return Promise.reject(new TypeError("connection lost"));
      return new Promise<Response>((_res, rej) => { rejectLate = rej; });
    }));

    const seeded = expect(createTask({ title: "Earlier draft" }, "mgr-b", undefined, retry)).rejects.toThrow();
    await vi.advanceTimersByTimeAsync(400_000);
    await seeded;
    expect(Object.keys(retry.pending ?? {})).toHaveLength(1);

    phase = "inflight";
    const inflight = expect(createTask({ title: "Late draft" }, "mgr-b", undefined, retry)).rejects.toThrow();
    await vi.advanceTimersByTimeAsync(400_000);
    setToken("");
    rejectLate(new TypeError("connection lost"));
    await inflight;

    expect(retry.pending).toBeUndefined();
    expect(retry.owner).toBeUndefined();
  }, 10_000);

  it("stops automatic retries once the credential changes during backoff and clears retired state on late settlement", async () => {
    setToken("synthetic-credential-a");
    vi.useFakeTimers();
    const retry: TaskCreateRetry = {};
    const authHeaders: (string | null)[] = [];
    vi.stubGlobal("fetch", vi.fn((_input: string, init?: RequestInit) => {
      authHeaders.push(new Headers(init?.headers).get("Authorization"));
      return Promise.reject(new TypeError("connection lost"));
    }));

    const creating = expect(createTask({ title: "Backoff draft" }, "mgr-b", undefined, retry)).rejects.toMatchObject({ name: "AbortError" });
    setPairedToken("synthetic-credential-b");
    await vi.advanceTimersByTimeAsync(1_000);
    await creating;

    expect(authHeaders).toEqual(["Bearer synthetic-credential-a"]);
    expect(retry.pending).toBeUndefined();
    expect(retry.owner).toBeUndefined();

    // A late 200 for a retired credential before the replacement creates also drops stale pending drafts.
    setToken("synthetic-credential-a");
    let resolveLate!: (response: Response) => void;
    let phase: "seed" | "inflight" = "seed";
    vi.stubGlobal("fetch", vi.fn(() => {
      if (phase === "seed") return Promise.reject(new TypeError("connection lost"));
      return new Promise<Response>((res) => { resolveLate = res; });
    }));
    const seeded = expect(createTask({ title: "Earlier draft" }, "mgr-b", undefined, retry)).rejects.toThrow();
    await vi.advanceTimersByTimeAsync(400_000);
    await seeded;
    expect(Object.keys(retry.pending ?? {})).toHaveLength(1);

    phase = "inflight";
    const lateOk = createTask({ title: "Late ok draft" }, "mgr-b", undefined, retry);
    setToken("");
    resolveLate(jsonRes({ ok: true, task: { id: "todo_42", manager: "mgr-b", title: "Late ok draft", notes: "", created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z", quiet: false } }));
    await lateOk;
    expect(retry.pending).toBeUndefined();
    expect(retry.owner).toBeUndefined();
  }, 10_000);

  it("does not automatically retry a definite create refusal", async () => {
    const retry: TaskCreateRetry = {};
    const fetcher = vi.fn(() => Promise.resolve(jsonRes({ error: "invalid title" }, 400)));
    vi.stubGlobal("fetch", fetcher);
    await expect(createTask({ title: "Bad" }, "mgr-b", undefined, retry)).rejects.toBeInstanceOf(ApiError);
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect(retry.pending).toBeUndefined();
  });

  it("keeps cache entries isolated by (manager, id), filters flat summaries, and validates task image paths", () => {    expect(taskCompositeKey("m1", "same")).not.toBe(taskCompositeKey("m2", "same"));
    const makeDetail = (manager: string, title: string): TaskDetailsResponse => ({
      task: {
        id: taskID("same"),
        manager: taskManagerID(manager),
        title,
        notes: "",
        phase: "working",
        created_at: "2026-12-01T00:00:00Z",
        updated_at: "2026-12-01T00:00:00Z",
        done_at: null,
        quiet: false,
        agents: [],
      },
      criteria: [],
      rounds: [],
      decisions: [],
    });
    setCachedTaskDetail("m1", "same", makeDetail("m1", "Manager 1 task"));
    setCachedTaskDetail("m2", "same", makeDetail("m2", "Manager 2 task"));
    expect(getCachedTaskDetail("m1", "same")?.detail.task.title).toBe("Manager 1 task");
    expect(getCachedTaskDetail("m2", "same")?.detail.task.title).toBe("Manager 2 task");

    applyTaskWrittenToCache({
      id: taskID("same"),
      manager: taskManagerID("m1"),
      title: "Updated M1",
      notes: "New note",
      created_at: "2026-12-01T00:00:00Z",
      updated_at: "2026-12-01T01:00:00Z",
      done_at: "2026-12-01T01:00:00Z",
      quiet: true,
    });
    expect(getCachedTaskDetail("m1", "same")?.detail.task.phase).toBe("done");
    expect(getCachedTaskDetail("m2", "same")?.detail.task.phase).toBe("working");

    const rows: TaskSummary[] = [
      { id: taskID("1"), manager: taskManagerID("m1"), title: "Alpha active", phase: "working", updated_at: "2026-12-01T00:00:00Z" },
      { id: taskID("2"), manager: taskManagerID("m1"), title: "Beta decision", phase: "needs_you", updated_at: "2026-12-01T00:00:00Z" },
      { id: taskID("3"), manager: taskManagerID("m1"), title: "Gamma finished", phase: "done", updated_at: "2026-12-01T00:00:00Z" },
      { id: taskID("4"), manager: taskManagerID("m1"), title: "Delta supervisor review", phase: "pending_review", updated_at: "2026-12-01T00:00:00Z" },
    ];
    expect(isNeedsYouTaskPhase("needs_you")).toBe(true);
    expect(isNeedsYouTaskPhase("pending_review")).toBe(true);
    expect(filterTaskSummaries(rows, "active", "").map((r) => r.id)).toEqual(["1", "2", "4"]);
    expect(filterTaskSummaries(rows, "needs_you", "").map((r) => r.id)).toEqual(["2", "4"]);
    expect(filterTaskSummaries(rows, "done", "").map((r) => r.id)).toEqual(["3"]);
    expect(filterTaskSummaries(rows, "active", "beta").map((r) => r.id)).toEqual(["2"]);
    // The loaded rows are searched by title only (#25604): not by id, manager or wait.
    expect(filterTaskSummaries(rows, "active", "m1").map((r) => r.id)).toEqual([]);

    expect(taskImagePath("t1", "img1", "/api/v1/tasks/t1/images/img1?manager=m1")).toBe("/tasks/t1/images/img1");
    expect(taskImagePath("t1", "img1", "https://evil.example/img1")).toBeNull();
  });

  it("passes optional filter query param, isolates cache by (manager, filter), and guards legacy pagination", async () => {
    const urls: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        urls.push(String(input));
        return Promise.resolve(jsonRes({ tasks: [], counts: { open: 1, closed: 2, needs_you: 0 } }));
      }),
    );

    expect(taskListApiFilter("active")).toBe("active");
    expect(taskListApiFilter("needs_you")).toBe("needs_you");
    expect(taskListApiFilter("done")).toBe("closed");

    await listTasks({ manager: "m1", filter: "active", limit: 50 });
    await listTasks({ manager: "m1", filter: "needs_you", limit: 50 });
    await listTasks({ manager: "m1", filter: "closed", limit: 50 });
    await listTasks({ manager: "m1", limit: 50 });

    expect(urls[0]).toContain("filter=active");
    expect(urls[1]).toContain("filter=needs_you");
    expect(urls[2]).toContain("filter=closed");
    expect(urls[3]).not.toContain("filter=");

    const openRow: TaskSummary = {
      id: taskID("t_open"),
      manager: taskManagerID("m1"),
      title: "Open work",
      phase: "working",
      updated_at: "2026-12-01T10:00:00Z",
    };
    const doneRow: TaskSummary = {
      id: taskID("t_done"),
      manager: taskManagerID("m1"),
      title: "Done work",
      phase: "done",
      updated_at: "2026-12-01T09:00:00Z",
    };

    setCachedTaskList(
      "m1",
      { tasks: [openRow], counts: { open: 1, closed: 2, needs_you: 0 }, etag: '"e-active"', fetchedAt: 100 },
      "replace",
      "active",
    );
    setCachedTaskList(
      "m1",
      { tasks: [doneRow], counts: { open: 1, closed: 2, needs_you: 0 }, etag: '"e-done"', fetchedAt: 200 },
      "replace",
      "done",
    );
    setCachedTaskList(
      "m2",
      { tasks: [], counts: { open: 0, closed: 0, needs_you: 0 }, etag: '"e-m2"', fetchedAt: 150 },
      "replace",
      "active",
    );

    expect(getCachedTaskList("m1", "active")?.tasks.map((r) => r.id)).toEqual(["t_open"]);
    expect(getCachedTaskList("m1", "done")?.tasks.map((r) => r.id)).toEqual(["t_done"]);
    expect(getCachedTaskList("m1", "needs_you")).toBeUndefined();
    expect(getCachedTaskCounts("m1")).toEqual({ open: 1, closed: 2, needs_you: 0 });

    // Invalidating m1 while keeping active clears active's etag, evicts sibling done cache, and leaves m2 intact.
    invalidateCachedTaskLists("m1", "active");
    expect(getCachedTaskList("m1", "active")?.tasks.map((r) => r.id)).toEqual(["t_open"]);
    expect(getCachedTaskList("m1", "active")?.etag).toBeUndefined();
    expect(getCachedTaskList("m1", "done")).toBeUndefined();
    expect(getCachedTaskList("m2", "active")?.etag).toBe('"e-m2"');

    // Upgraded server (homogeneous filter results) trusts nextCursor.
    expect(
      shouldContinueTaskPaging({
        filter: "active",
        tasks: [openRow],
        counts: { open: 1, closed: 500, needs_you: 0 },
        nextCursor: "c2",
      }),
    ).toBe(true);

    // Legacy server (mixed phases) stops active once counts.open items are collected.
    expect(
      shouldContinueTaskPaging({
        filter: "active",
        tasks: [openRow, doneRow],
        counts: { open: 1, closed: 500, needs_you: 0 },
        nextCursor: "c2",
      }),
    ).toBe(false);

    // Legacy server continues active when fewer than counts.open items have been found so far.
    expect(
      shouldContinueTaskPaging({
        filter: "active",
        tasks: [openRow, doneRow],
        counts: { open: 3, closed: 500, needs_you: 0 },
        nextCursor: "c2",
      }),
    ).toBe(true);

    // Rolling-upgrade Hub filtering an older Manager may return an empty page with a non-empty nextCursor;
    // mixedResponse is false (0 < 0), so paging must continue.
    expect(
      shouldContinueTaskPaging({
        filter: "needs_you",
        tasks: [],
        counts: { open: 5, closed: 500, needs_you: 2 },
        nextCursor: "c2",
      }),
    ).toBe(true);
    expect(
      shouldContinueTaskPaging({
        filter: "active",
        tasks: [],
        counts: { open: 5, closed: 500, needs_you: 0 },
        nextCursor: "c2",
      }),
    ).toBe(true);

    // Legacy server (mixed phases) MUST NOT stop needs_you early when matchedCount >= counts.needs_you
    // (older counts.needs_you omits deferred/can_wait items), as long as unscanned open tasks remain.
    const needsRow: TaskSummary = {
      id: taskID("t_needs"),
      manager: taskManagerID("m1"),
      title: "Need decision",
      phase: "needs_you",
      updated_at: "2026-12-01T11:00:00Z",
    };
    expect(
      shouldContinueTaskPaging({
        filter: "needs_you",
        tasks: [needsRow, doneRow],
        counts: { open: 3, closed: 500, needs_you: 1 },
        nextCursor: "c2",
      }),
    ).toBe(true);

    // Legacy server stops needs_you once all counts.open open tasks have been scanned (avoiding closed history).
    expect(
      shouldContinueTaskPaging({
        filter: "needs_you",
        tasks: [needsRow, openRow, doneRow],
        counts: { open: 2, closed: 500, needs_you: 1 },
        nextCursor: "c2",
      }),
    ).toBe(false);

    // Legacy server stops needs_you when counts.needs_you=0 and all open tasks have already been scanned.
    expect(
      shouldContinueTaskPaging({
        filter: "needs_you",
        tasks: [openRow, doneRow],
        counts: { open: 1, closed: 500, needs_you: 0 },
        nextCursor: "c2",
      }),
    ).toBe(false);

    // Legacy server stops needs_you immediately when counts.open=0.
    expect(
      shouldContinueTaskPaging({
        filter: "needs_you",
        tasks: [doneRow],
        counts: { open: 0, closed: 500, needs_you: 0 },
        nextCursor: "c2",
      }),
    ).toBe(false);

    // Legacy server continues done when page 1 had only open tasks and counts.closed > 0.
    expect(
      shouldContinueTaskPaging({
        filter: "done",
        tasks: [openRow],
        counts: { open: 1, closed: 5, needs_you: 0 },
        nextCursor: "c2",
      }),
    ).toBe(true);

    // Missing cursor always stops.
    expect(
      shouldContinueTaskPaging({
        filter: "active",
        tasks: [openRow],
        counts: { open: 5, closed: 0, needs_you: 0 },
        nextCursor: undefined,
      }),
    ).toBe(false);
  });
});

describe("tasksSearchOnHub (#25604)", () => {
  it("follows the roster entries, never the hello alone", () => {
    expect(tasksSearchOnHub({ roster: null })).toBe(false);
    const roster = {
      default: "a",
      managers: [
        { id: "a", name: "A", online: true, tasks_search_v1: true },
        { id: "b", name: "B", online: true },
        { id: "away", name: "Away", online: false, tasks_search_v1: true },
      ],
    } as ManagerList;
    expect(tasksSearchOnHub({ roster, targetManager: "a" })).toBe(true);
    expect(tasksSearchOnHub({ roster, targetManager: "b" })).toBe(false);
    expect(tasksSearchOnHub({ roster, targetManager: "away" })).toBe(false);
    expect(tasksSearchOnHub({ roster })).toBe(false);
    expect(tasksSearchOnHub({ roster: { ...roster, managers: [roster.managers[0], roster.managers[2]] } })).toBe(true);
  });
});
