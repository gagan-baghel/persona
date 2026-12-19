import { expect, it } from "vitest";
import { t } from "../i18n";
import { blankTask, modeLabel, runExecutionLines, runsWith, sameTask, taskBody, taskExecutionSummary, validateTask } from "./routines";

it("keeps legacy title edits sparse after canonical empty fields enter the draft", () => {
  for (const binding of [{ launcher: "claude" }, { effort: "high" }, { launcher: "claude", effort: "high" }]) {
    const saved = { ...blankTask(), id: "job", title: "Before", prompt: "Check files", repeat: "interval" as const, every_minutes: 30, session_id: "origin", ...binding };
    const draft = { ...saved, title: "After", launcher: saved.launcher ?? "", effort: saved.effort ?? "" };
    expect(validateTask(draft, new Date(), saved)).toBeNull();
    const body = taskBody(draft, saved);
    for (const key of ["launcher", "model", "effort", "cwd", "execution_machine_id", "model_revision"]) expect(body).not.toHaveProperty(key);
    expect(validateTask({ ...draft, effort: "low" }, new Date(), saved)).not.toBeNull();
  }
});

it("saves task execution edits and clears overrides explicitly", () => {
  const saved = { ...blankTask(), id: "task", launcher: "codex", model: "test-model", cwd: "/work/project", execution_machine_id: "remote", model_revision: 3 };
  const draft = { ...saved, model: "another-model", cwd: "/work/other" };
  expect(sameTask(saved, draft)).toBe(false);
  expect(taskBody(draft, saved)).toMatchObject({ model: "another-model", cwd: "/work/other", model_revision: 3 });
  expect(taskBody({ ...saved, launcher: "", model: "", cwd: "", execution_machine_id: "" }, saved)).toMatchObject({ launcher: "", model: "", cwd: "", execution_machine_id: "" });
  expect(taskBody({ ...saved, cwd: "/work/project " }, saved).cwd).toBe("/work/project ");
  expect(sameTask(saved, { ...saved, cwd: "/work/project " })).toBe(false);
  expect(taskBody(saved, saved)).not.toHaveProperty("model");
  expect(taskBody(blankTask())).not.toHaveProperty("cwd");
});

it("shows resolved inherited and overridden execution without losing model or backend", () => {
  const names = [{ name: "assistant", display_name: "Assistant", agent: "claude" }, { name: "agents", agent: "codex" }];
  const inherited = { ...blankTask(), execution: { machine_id: "box", launcher: "assistant", model: "opus", effort: "high" } };
  expect(runsWith(inherited, names)?.text).toBe(`${t("assistant-taskeditor.follow_assistant")} · Assistant · claude · opus · high`);
  expect(runsWith({ ...inherited, launcher: "agents", execution: { machine_id: "box", launcher: "agents", model: "test-model", effort: "high" } }, names)?.text).toBe("agents · codex · test-model · high");
});

it("only shows an original chat's confirmed execution, even on an older hub or a one-off", () => {
  const task = { ...blankTask(), session_id: "origin", launcher: "legacy", effort: "low", repeat: "interval" as const };
  const execution = { machine_id: "box", launcher: "selected", agent: "codex", model: "chosen", effort: "high" };
  const source = t("assistant-taskeditor.follow_source");
  expect(runsWith({ ...task, execution })?.text).toBe(source);
  expect(runsWith(task)?.text).toBe(source);
  expect(runsWith({ ...task, execution: { ...execution, source_title: "Travel plans" } })?.text)
    .toBe(`${source} · Travel plans · selected · codex · chosen · high`);
  expect(runsWith({ ...task, fresh_each_run: true, repeat: "once", execution: { ...execution, source_title: "" } })?.text)
    .toBe(`${source} · selected · codex · chosen · high`);
  expect(runsWith({ ...task, fresh_each_run: true, execution })?.text).toBe("selected · codex · chosen · high");
});

it("keeps historical unconfigured tasks sparse and preserves their legacy display", () => {
  const legacy = JSON.parse('{"id":"old-task","title":"Daily check","prompt":"Check files","repeat":"daily","time":"09:00","enabled":true}');
  expect(runsWith(legacy)).toBeNull();
  expect(runsWith({ ...legacy, model: "old-unused-model" })).toBeNull();
  const body = taskBody({ ...legacy, title: "Updated title" }, legacy);
  for (const key of ["launcher", "model", "effort", "execution_machine_id", "cwd", "model_revision"]) expect(body).not.toHaveProperty(key);
  expect(runsWith({ ...legacy, execution: { machine_id: "box", launcher: "claude" } })?.text).not.toMatch(/undefined|null/);
});

it("names the engine once when the launcher's title already does", () => {
  const names = [{ name: "relaygate", display_name: "Claude Code · RelayGate", agent: "claude" }, { name: "relaygate-codex", display_name: "RelayGate", agent: "codex" }];
  expect(taskExecutionSummary({ launcher: "relaygate", agent: "claude", model: "claude-opus-5-5", effort: "high" }, names, "默认")).toBe("Claude Code · RelayGate · claude-opus-5-5 · high");
  // a title that doesn't name it keeps the engine
  expect(taskExecutionSummary({ launcher: "relaygate-codex", agent: "codex", model: "gpt-5.5", effort: "" }, names, "默认")).toBe("RelayGate · codex · gpt-5.5 · 默认");
});

it("says a run's settings in words first and keeps the recorded values for its Original fold", () => {
  const ex = { machine_id: "box-7f3a", launcher: "relay", agent: "claude", effort: "high", cwd: "/Users/someone/code/assistant", permission_mode: "bypassPermissions" };
  const { plain, raw } = runExecutionLines(ex, [{ name: "relay", display_name: "Team relay", agent: "claude" }], "Workstation");
  expect(plain[0]).toContain("Team relay");
  expect(plain[0]).toContain(t("settings-modelconfiguration.provider_default"));
  expect(plain[1]).toBe("Workstation · ~/code/assistant");
  expect(plain[2]).toBe(modeLabel("bypassPermissions"));
  expect(plain.join(" ")).not.toContain("box-7f3a");
  expect(plain.join(" ")).not.toContain("bypassPermissions");
  expect(raw).toBe("claude · relay · high · box-7f3a · /Users/someone/code/assistant · bypassPermissions");
  // the default mode says nothing, and a run without a computer or folder has no second line
  expect(runExecutionLines({ machine_id: "", launcher: "claude", permission_mode: "default" }, undefined, "").plain).toHaveLength(1);
});
