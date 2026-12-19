import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { href, parse } from "./lib/router";
import { routeAfterSwitch, sidebarActiveKey } from "./lib/persona-nav";

describe("/tasks lazy route and navigation contract (#19908)", () => {
  it("loads TasksBasicPage lazily from App.tsx and never eagerly imports features/tasks or views/tasks", () => {
    const app = readFileSync(new URL("./App.tsx", import.meta.url), "utf8");
    expect(app).toContain('lazyPage(() => import("./views/tasks/TasksBasicPage")');
    expect(app).not.toMatch(/^import\s+.*from\s+["']\.\/(?:views|features)\/tasks/m);
  });

  it("parses and formats /tasks and /tasks/:id with optional manager query", () => {
    expect(parse("/tasks")).toEqual({ name: "tasks" });
    expect(parse("/tasks/todo_51", "?manager=team-a")).toEqual({ name: "tasks", id: "todo_51", manager: "team-a" });
    expect(parse("/tasks", "?id=todo_99&manager=team-b")).toEqual({ name: "tasks", id: "todo_99", manager: "team-b" });
    expect(href({ name: "tasks" })).toBe("/tasks");
    expect(href({ name: "tasks", id: "todo_51", manager: "team-a" })).toBe("/tasks/todo_51?manager=team-a");
    expect(sidebarActiveKey({ name: "tasks", id: "todo_51" })).toBe("tasks");
    expect(routeAfterSwitch({ name: "tasks", id: "todo_51" })).toEqual({ name: "tasks" });
    expect(routeAfterSwitch({ name: "tasks" })).toBeNull();
  });
});
