import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../lib/api";
import { MANAGER_HEADER } from "../../lib/manager-choice";
import { resolveTargetTasksCapability } from "./target-capability";
import { readLegacyTaskDetail } from "./todo-reads";

const current = { id: "current", name: "Current", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true };
const older = { id: "older", name: "Older", online: true };
const roster = { default: current.id, managers: [current, older] };
const unsupported = new ApiError(409, "Contract unavailable", { code: "tasks_contracts_unavailable" });
const legacy = resolveTargetTasksCapability({ roster, linkManager: older.id, readError: unsupported });
const sharedId = "shared/id";

afterEach(() => vi.unstubAllGlobals());

describe("readLegacyTaskDetail", () => {
  it("reads only the confirmed legacy target even when the default has the same task ID", async () => {
    const reads: { path: string; method: string; manager: string | null }[] = [];
    const fetcher = vi.fn(async (path: string, request: RequestInit) => {
      const manager = new Headers(request.headers).get(MANAGER_HEADER);
      reads.push({ path, method: request.method ?? "GET", manager });
      return Response.json({
        todo: { id: sharedId, title: `Task from ${manager}`, notes: "Legacy notes", done_at: null, agents: [] },
      });
    });
    vi.stubGlobal("fetch", fetcher);

    await expect(readLegacyTaskDetail(resolveTargetTasksCapability({ roster }), sharedId)).resolves.toBeNull();
    await expect(readLegacyTaskDetail(legacy, sharedId)).resolves.toEqual({
      id: sharedId, manager: older.id, title: `Task from ${older.id}`, notes: "Legacy notes", done_at: null,
    });
    expect(reads).toEqual([{ path: "/api/v1/todos/shared%2Fid", method: "GET", manager: older.id }]);
  });

  it("skips the legacy read for unknown, offline and forbidden targets", async () => {
    const fetcher = vi.fn();
    vi.stubGlobal("fetch", fetcher);
    for (const readError of [undefined, new ApiError(503, "Offline", { code: "assistant_offline" }), new ApiError(403, "Forbidden", {})]) {
      const target = resolveTargetTasksCapability({ roster, linkManager: older.id, readError });
      await expect(readLegacyTaskDetail(target, sharedId)).resolves.toBeNull();
    }
    expect(fetcher).not.toHaveBeenCalled();
  });

  it.each([{ id: "wrong-id", manager: older.id }, { id: sharedId, manager: current.id }])(
    "rejects a response from the wrong task or manager ($id, $manager)",
    async (identity) => {
      vi.stubGlobal("fetch", vi.fn(async () => Response.json({ todo: { ...identity, title: "Wrong task" } })));
      await expect(readLegacyTaskDetail(legacy, sharedId)).rejects.toThrow("Unexpected identity");
    },
  );

  it("preserves read failures from the confirmed legacy manager", async () => {
    const fetcher = vi.fn(async () => Response.json({ code: "todo_not_found" }, { status: 404 }));
    vi.stubGlobal("fetch", fetcher);
    await expect(readLegacyTaskDetail(legacy, sharedId)).rejects.toMatchObject({ status: 404, code: "todo_not_found" });
    expect(fetcher).toHaveBeenCalledTimes(1);
  });
});
