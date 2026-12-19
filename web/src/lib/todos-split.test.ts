import { afterEach, describe, expect, it, vi } from "vitest";
import { resolveTargetTasksCapability } from "../features/tasks/target-capability";
import { api, ApiError } from "./api";
import { parse, routePath } from "./router";
import { isPersonalTodosAddress, probeTodosTarget, readPersonalItem, todosSplitTarget } from "./todos-split";

vi.mock("./api", async (original) => ({ ...await original<typeof import("./api")>(), api: vi.fn() }));
const answer = vi.mocked(api);
const signal = new AbortController().signal;
const missing = () => new ApiError(404, "Not found", { code: "not_found" });
const refused = () => new ApiError(409, "Contract unavailable", { code: "tasks_contracts_unavailable" });
const supported = { status: "supported", manager: "work", canWrite: true } as const;

afterEach(() => vi.resetAllMocks());

describe("todosSplitTarget", () => {
  it.each([
    ["/todos", "/tasks"],
    ["/todos?manager=work", "/tasks?manager=work"],
    ["/todos?conversation=side&manager=work", "/tasks?conversation=side&manager=work"],
    ["/todos?id=goal&direction=design&manager=work", "/tasks/goal?direction=design&manager=work"],
    ["/todos?view=board&direction=design", "/tasks?direction=design"],
    ["/todos?view=calendar&mode=week&date=2026-12-09&manager=work", "/personal-todos/calendar/week/2026-12-09?manager=work"],
    ["/todos?view=calendar&date=2026-12-09", "/personal-todos/calendar/default/2026-12-09"],
  ])("normalizes %s to %s with Personal To-dos off", (link, expected) => {
    const url = new URL(link, "https://example.test");
    const route = parse(url.pathname, url.search);
    if (route.name !== "todos") throw new Error("Expected a To-dos link");
    const destination = todosSplitTarget(route, supported, false);
    expect(destination.kind === "replace" && routePath(destination.route)).toBe(expected);
    expect(answer).not.toHaveBeenCalled();
  });

  it("leaves scope on a task addressed by both conversation and direction", () => {
    const route = { name: "todos", id: "shared", conversation: "side", direction: "design", manager: "work" } as const;
    const destination = todosSplitTarget(route, supported, true);
    expect(destination).toEqual({ kind: "replace", route: { ...route, name: "tasks" } });
    if (destination.kind !== "replace") throw new Error("Expected a task link");
    const reloaded = new URL(routePath(destination.route), "https://example.test");
    expect(parse(reloaded.pathname, reloaded.search)).toEqual(destination.route);
  });

  it("runs the personal lookup only for an unscoped item while the target serves the module", () => {
    const route = { name: "todos", id: "one", manager: "work" } as const;
    expect(todosSplitTarget(route, supported, true)).toEqual({ kind: "read-item", manager: "work", id: "one" });
    expect(todosSplitTarget(route, supported, true, true)).toMatchObject({ kind: "replace", route: { name: "module", path: ["items", "one"], manager: "work" } });
    expect(todosSplitTarget(route, supported, true, false)).toEqual({ kind: "replace", route: { name: "tasks", id: "one", manager: "work" } });
  });

  it("only picks the read-only legacy adapter for a confirmed legacy target", () => {
    const route = { name: "todos", id: "same", manager: "work" } as const;
    const legacy = { status: "confirmed_legacy", manager: "work", canWrite: false } as const;
    expect(todosSplitTarget(route, legacy, true)).toEqual({ kind: "legacy", target: legacy });
    for (const status of ["unknown", "offline", "forbidden"] as const) {
      expect(todosSplitTarget(route, { status, manager: "work", canWrite: false }, true)).toEqual({ kind: "unavailable", status });
    }
  });

  it("knows Personal To-dos' address while its module is unavailable", () => {
    expect(isPersonalTodosAddress({ name: "not-found", path: "/personal-todos/items/one" })).toBe(true);
    expect(isPersonalTodosAddress({ name: "not-found", path: "/personal-todos-old" })).toBe(false);
  });
});

describe("addressed reads", () => {
  it.each([true, false, undefined])("checks the target profile after a refusal (tasks_kernel %s)", async (tasksKernel) => {
    answer.mockRejectedValueOnce(refused()).mockResolvedValueOnce({ tasks_kernel: tasksKernel });
    const readError = await probeTodosTarget("work", signal);
    expect(resolveTargetTasksCapability({ linkManager: "work", readError }).status).toBe(tasksKernel ? "unknown" : "confirmed_legacy");
    expect(answer.mock.calls.map(([path, init]) => [path, new Headers(init?.headers).get("X-Persona-Manager")])).toEqual([
      ["/tasks/revision", "work"],
      ["/assistant", "work"],
    ]);
  });

  it("reports a refusal of access without trying the legacy read", async () => {
    const forbidden = new ApiError(403, "Forbidden", { code: "other_manager" });
    answer.mockRejectedValueOnce(forbidden);
    const readError = await probeTodosTarget("work", signal);
    expect(resolveTargetTasksCapability({ linkManager: "work", readError }).status).toBe("forbidden");
    expect(answer).toHaveBeenCalledTimes(1);
  });

  it("opens a Core task after a missing personal item or a schedule-only projection", async () => {
    answer.mockRejectedValueOnce(missing()).mockResolvedValueOnce({ item: { schedule_only: true } });
    await expect(readPersonalItem("one", "work", signal)).resolves.toBe(false);
    await expect(readPersonalItem("one", "work", signal)).resolves.toBe(false);
  });
});
