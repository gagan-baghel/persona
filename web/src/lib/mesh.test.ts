import { describe, expect, it } from "vitest";
import { executionMachineId, hubCount, hubLabel, isSwitchedMachine, machineWithHub, routeText } from "./mesh";
import type { Machine } from "./types";

const m = (id: string, hub?: [string, string], route?: Machine["route"]): Machine => ({
  id,
  name: id.toUpperCase(),
  online: true,
  ...(hub ? { hub_id: hub[0], hub_name: hub[1] } : {}),
  route,
});

describe("mesh labels", () => {
  it("say nothing with one hub or an older hub without hub_id", () => {
    const old = [m("a"), m("b")];
    expect(hubCount(old)).toBe(1);
    expect(hubLabel(old[0], old)).toBe("");
    const one = [m("a", ["h1", "家里"]), m("b", ["h1", "家里"])];
    expect(hubLabel(one[0], one)).toBe("");
    expect(machineWithHub("a", one)).toBe("A");
    expect(routeText({ ...one[0], route: { via: "local", hops: 0, rtt_ms: 3 } }, one)).toBe("");
  });

  it("name the hub once the list spans two hubs", () => {
    const two = [m("a", ["h1", "家里"]), m("b", ["h2", "公司"], { via: "peer", hops: 1, rtt_ms: 24 })];
    expect(hubCount(two)).toBe(2);
    expect(hubLabel(two[1], two)).toBe("公司");
    expect(machineWithHub("b", two)).toBe("公司 · B");
    expect(routeText(two[1], two)).toBe("经互联的 Persona 服务器 · 1 跳 · 24 ms");
  });

  it("fall back to the hub id when a hub has no name", () => {
    const two = [m("a", ["h1", ""]), m("b", ["h2", "公司"])];
    expect(hubLabel(two[0], two)).toBe("h1");
  });

  it("resolves active execution machine while distinguishing cross-machine switches", () => {
    expect(executionMachineId({ machine_id: "mac-a" })).toBe("mac-a");
    expect(isSwitchedMachine({ machine_id: "mac-a" })).toBe(false);
    expect(executionMachineId({ machine_id: "mac-a", execution_machine_id: "mac-a" })).toBe("mac-a");
    expect(isSwitchedMachine({ machine_id: "mac-a", execution_machine_id: "mac-a" })).toBe(false);
    expect(executionMachineId({ machine_id: "mac-a", execution_machine_id: "mac-b" })).toBe("mac-b");
    expect(isSwitchedMachine({ machine_id: "mac-a", execution_machine_id: "mac-b" })).toBe(true);
    // Migrated chats running on the assistant's current home computer are not flagged as switched away.
    expect(isSwitchedMachine({ machine_id: "retired-hub", execution_machine_id: "new-hub" }, "new-hub")).toBe(false);
    expect(isSwitchedMachine({ machine_id: "retired-hub", execution_machine_id: "mac-b" }, "new-hub")).toBe(true);
    expect(executionMachineId(undefined)).toBe("");
    expect(isSwitchedMachine(null)).toBe(false);
  });
});
