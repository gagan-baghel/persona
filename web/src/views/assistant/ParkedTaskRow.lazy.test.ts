/// <reference types="node" />
import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import startup from "../../i18n/startup-namespaces.json";
import { startupMatcher } from "../../i18n/startup-keys";

describe("wait information stays off the first screen", () => {
  it("loads wait ordering and new detail copy only with the waiting list", () => {
    const tasks = readFileSync(new URL("./Tasks.tsx", import.meta.url), "utf8");
    // the Parked rows' lazy entry is in TaskRows.tsx, with the other trays' rows, off the first screen
    const rows = readFileSync(new URL("./TaskRows.tsx", import.meta.url), "utf8");
    for (const source of [tasks, rows]) expect(source).not.toMatch(/^import[^;]*from\s+["']\.\/ParkedTaskRow["']/m);
    expect(rows).toContain('lazyPage(() => import("./ParkedTaskRow").then((m) => m.ParkedTaskRows))');
    for (const name of ["assistant-entries", "todo-triage"]) {
      const shared = readFileSync(new URL(`../../lib/${name}.ts`, import.meta.url), "utf8");
      expect(shared).not.toContain('from "./task-wait"');
    }
    const inStartup = startupMatcher(startup);
    expect(inStartup("task-wait.last_contact")).toBe(false);
    // the rows' count meter (TaskRows.tsx TaskProgressMeter) loads with the trays too
    expect(inStartup("assistant-tasks.progress_steps")).toBe(false);
    expect(inStartup("assistant-tasks.progress_subtasks")).toBe(false);
    expect(inStartup("assistant-tasks.tray_running")).toBe(true);
  });
});
