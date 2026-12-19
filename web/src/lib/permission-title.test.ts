// @vitest-environment node
// The permission card titles every client writes the same way (#23839): the shared table
// spec/fixtures/permission-title/cases.json says which key each card picks, and this replays it. The words themselves
// are this client's, in three languages, and are asserted here too.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { beforeAll, describe, expect, it } from "vitest";
import { initI18n, t } from "../i18n";
import { permissionTitle, permissionTitleKey } from "./permission-title";

type Case = {
  name: string;
  input: { tool_name?: string; command?: string };
  expected: { key: string; values?: Record<string, string> };
};
const { cases } = JSON.parse(readFileSync(join(__dirname, "../../../spec/fixtures/permission-title/cases.json"), "utf8")) as { version: number; cases: Case[] };

describe("permission card titles (shared cases.json)", () => {
  beforeAll(() => initI18n("zh-Hans"));

  it("has a case for each rule its README states, named once", () => {
    expect(cases.length).toBeGreaterThanOrEqual(12);
    expect(new Set(cases.map((c) => c.name)).size).toBe(cases.length);
  });

  for (const c of cases) {
    it(`${c.name} picks its key`, () => {
      const got = permissionTitleKey({ toolName: c.input.tool_name, command: c.input.command });
      expect(got.key).toBe(c.expected.key);
      expect(got.values).toEqual(c.expected.values);
    });
  }

  it("writes Persona's own actions in the owner's words, not the tool's name", async () => {
    await initI18n("zh-Hans");
    expect(permissionTitle({ toolName: "personal_todo_complete" })).toBe("把一个待办标记完成");
    expect(permissionTitle({ toolName: "Bash", command: "ol POST /calendar/events '{}'" })).toBe("在你的日历上加一个日程");
    await initI18n("en");
    expect(permissionTitle({ toolName: "personal_todo_complete" })).toBe("Mark a to-do done");
    await initI18n("ja");
    expect(permissionTitle({ toolName: "personal_todo_complete" })).toBe("ToDo を完了にする");
    await initI18n("zh-Hans");
  });

  it("falls back to what would run, never guessing", async () => {
    for (const lang of ["en", "zh-Hans", "ja"] as const) {
      await initI18n(lang);
      const words = permissionTitle({ toolName: "Bash", command: "npm run deploy" });
      expect(words).toBe(t("notifications.permission_run_fallback", { what: "npm run deploy" }));
      expect(words).toContain("npm run deploy");
    }
    await initI18n("zh-Hans");
    expect(permissionTitle({})).toBe("");
  });
});
