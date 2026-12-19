import { afterEach, describe, expect, it, vi } from "vitest";
import { resolveTargetTasksCapability } from "../features/tasks/target-capability";
import { parse, routePath } from "./router";
import { readPersonalItem, todosSplitTarget } from "./todos-split";

const roster = {
  default: "m-0a0a0a",
  managers: ["m-0a0a0a", "m-0b0b0b"].map((id) => ({ id, name: id, online: true, tasks_contracts_v1: true })),
};

afterEach(() => vi.unstubAllGlobals());

describe("Tasks GA legacy links", () => {
  it.each([
    {
      path: "/todos",
      query: "?conversation=conversation-one&manager=m-0a0a0a&id=same",
      expected: { name: "todos", view: "list", conversation: "conversation-one", manager: "m-0a0a0a", id: "same" },
    },
    {
      path: "/todos",
      query: "?direction=release%20notes&manager=m-0b0b0b",
      expected: { name: "todos", direction: "release notes", manager: "m-0b0b0b" },
    },
    {
      path: "/todos",
      query: "?manager=m-0b0b0b",
      expected: { name: "todos", manager: "m-0b0b0b" },
    },
    {
      path: "/todos",
      query: "?view=calendar&mode=week&date=2026-09-01&manager=m-0b0b0b",
      expected: { name: "todos", view: "calendar", mode: "week", date: "2026-09-01", manager: "m-0b0b0b" },
    },
    {
      path: "/todos/same",
      query: "?conversation=conversation-one&direction=release%20notes&manager=m-0b0b0b",
      expected: { name: "todos", id: "same", view: "list", conversation: "conversation-one", direction: "release notes", manager: "m-0b0b0b" },
    },
    {
      path: "/todos/same",
      query: "?manager=m-0b0b0b",
      expected: { name: "todos", manager: "m-0b0b0b", id: "same" },
    },
  ])("preserves the link scope for $path$query through a round trip", ({ path, query, expected }) => {
    const route = parse(path, query);
    expect(route).toEqual(expected);
    const url = new URL(routePath(route), "https://example.test");
    expect(parse(url.pathname, url.search)).toEqual(expected);
  });

  it("classifies the same ID independently on each target Manager", async () => {
    const fetchItem = vi.fn<typeof fetch>(async (_url, init) => Response.json({
      item: { id: "same", schedule_only: new Headers(init?.headers).get("X-Persona-Manager") === "m-0b0b0b" },
    }));
    vi.stubGlobal("fetch", fetchItem);

    const [personal, task] = await Promise.all([
      normalizedAddress("/todos", "?id=same&manager=m-0a0a0a", true),
      normalizedAddress("/todos/same", "?manager=m-0b0b0b", true),
    ]);
    expect(routePath(personal)).toBe("/personal-todos/items/same?manager=m-0a0a0a");
    expect(routePath(task)).toBe("/tasks/same?manager=m-0b0b0b");
    expect(fetchItem.mock.calls.map(([url, init]) => [url, new Headers(init?.headers).get("X-Persona-Manager")])).toEqual([
      ["/api/v1/modules/personal-todos/items/same", "m-0a0a0a"],
      ["/api/v1/modules/personal-todos/items/same", "m-0b0b0b"],
    ]);
  });

  it("gives regular items one home in Tasks with Personal To-dos off and keeps the explicit calendar address", async () => {
    const fetchItem = vi.fn<typeof fetch>();
    vi.stubGlobal("fetch", fetchItem);

    const item = await normalizedAddress("/todos", "?id=same&manager=m-0a0a0a", false);
    const list = await normalizedAddress("/todos", "?manager=m-0b0b0b", false);
    const calendar = await normalizedAddress("/todos", "?view=calendar&mode=year&date=2026-09-01&manager=m-0b0b0b", false);
    expect(routePath(item)).toBe("/tasks/same?manager=m-0a0a0a");
    expect(routePath(list)).toBe("/tasks?manager=m-0b0b0b");
    expect(routePath(calendar)).toBe("/personal-todos/calendar/year/2026-09-01?manager=m-0b0b0b");
    expect(fetchItem).not.toHaveBeenCalled();
  });
});

async function normalizedAddress(path: string, query: string, ready: boolean) {
  const route = parse(path, query);
  if (route.name !== "todos") throw new Error(`Expected a To-dos address for ${path}`);
  const target = resolveTargetTasksCapability({ roster, linkManager: route.manager });
  let destination = todosSplitTarget(route, target, ready);
  if (destination.kind === "read-item") {
    const mine = await readPersonalItem(destination.id, destination.manager, new AbortController().signal);
    destination = todosSplitTarget(route, target, ready, mine);
  }
  if (destination.kind !== "replace") throw new Error(`Expected a replacement for ${path}`);
  return destination.route;
}
