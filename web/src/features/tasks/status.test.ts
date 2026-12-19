import { beforeAll, describe, expect, it } from "vitest";
import { initI18n } from "../../i18n";
import { taskIdleCue, taskIdleText, taskStatusLabel } from "./status";

beforeAll(async () => {
  await initI18n("en");
});

describe("task status words (#24266)", () => {
  it("says why an idle task is idle when the hub does", () => {
    expect(taskStatusLabel({ phase: "idle", idle: { reason: "stopped", since: "2026-11-11T09:00:00Z" } })).toBe("Nobody is working on this");
    expect(taskStatusLabel({ phase: "idle", idle: { reason: "start_failed" } })).toBe("Didn't start");
    expect(taskStatusLabel({ phase: "idle", idle: { reason: "queued" } })).toBe("Queued");
    expect(taskStatusLabel({ phase: "idle", idle: { reason: "finished" } })).toBe("Follow-up");
    expect(taskStatusLabel({ phase: "idle", idle: { reason: "computer_offline" } })).toBe("Computer offline");
    expect(taskStatusLabel({ phase: "idle", idle: { reason: "not_started" } })).toBe("Open");
  });

  it("keeps the phase alone for an older hub, another phase or a reason this build does not know", () => {
    expect(taskStatusLabel({ phase: "idle" })).toBe("Open");
    expect(taskStatusLabel({ phase: "working", idle: { reason: "stopped" } })).toBe("Working");
    expect(taskStatusLabel({ phase: "idle", idle: { reason: "a_later_reason" as "stopped" } })).toBe("Open");
    expect(taskIdleText({ phase: "done", idle: { reason: "stopped" } })).toBeUndefined();
  });

  it("gives a rail row a second line except for a task nobody has started", () => {
    expect(taskIdleCue({ phase: "idle", idle: { reason: "stopped" } })).toBe("Nobody is working on this");
    expect(taskIdleCue({ phase: "idle", idle: { reason: "not_started" } })).toBeUndefined();
    expect(taskIdleCue({ phase: "idle" })).toBeUndefined();
    expect(taskIdleCue(undefined)).toBeUndefined();
  });
});
