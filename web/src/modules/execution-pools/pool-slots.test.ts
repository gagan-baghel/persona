import { afterEach, describe, expect, it, vi } from "vitest";
import {
  addPoolSlotSource,
  effectiveSlotPool,
  loadPoolSlotSources,
  poolBindingSlots,
  poolPanels,
  poolReferenceIndex,
  poolSlotGroups,
  purposePoolSlot,
  registerPoolBindingSlot,
  registerPoolPanel,
  registerPoolSlotGroup,
  resetPoolSlotsForTest,
} from "./pool-slots";

afterEach(() => {
  resetPoolSlotsForTest();
});

describe("pool-slots registry", () => {
  it("orders groups, binding slots, and component panels deterministically and rejects duplicate IDs", () => {
    registerPoolSlotGroup({ id: "b", labelKey: "group.b", order: 20 });
    registerPoolSlotGroup({ id: "a", labelKey: "group.a", order: 10 });
    registerPoolBindingSlot({
      id: "slot-2",
      group: "b",
      order: 20,
      labelKey: "s2",
      hintKey: "h2",
      requiredKind: "node",
      purposeIds: [],
      read: () => "",
    });
    registerPoolBindingSlot({
      id: "slot-1",
      group: "a",
      order: 10,
      labelKey: "s1",
      hintKey: "h1",
      requiredKind: "api",
      purposeIds: [],
      read: () => "api-pool",
    });
    registerPoolPanel({
      id: "panel-1",
      group: "c",
      titleKey: "p1",
      hintKey: "ph1",
      load: async () => () => null,
    });

    expect(poolSlotGroups().map((g) => g.id)).toEqual(["a", "b", "c"]);
    expect(poolBindingSlots().map((s) => s.id)).toEqual(["slot-1", "slot-2"]);
    expect(poolPanels().map((p) => p.id)).toEqual(["panel-1"]);
    expect(() =>
      registerPoolBindingSlot({
        id: "panel-1",
        group: "a",
        labelKey: "dup",
        hintKey: "dup",
        requiredKind: "node",
        purposeIds: [],
        read: () => "",
      }),
    ).toThrow(/already registered/);
  });

  it("resolves recursive inheritance and builds poolReferenceIndex across slots and panels", () => {
    const main = purposePoolSlot({
      id: "chat",
      group: "assistant",
      labelKey: "Main",
      hintKey: "Main",
      requiredKind: "node",
      purposeIds: ["assistant.main"],
    });
    const agent = purposePoolSlot({
      id: "agent",
      group: "assistant",
      labelKey: "Agent",
      hintKey: "Agent",
      inheritFrom: "chat",
      requiredKind: "node",
      purposeIds: ["agent.new"],
    });
    const lark = {
      id: "lark",
      group: "connectors",
      labelKey: "Lark",
      hintKey: "Lark",
      inheritFrom: "agent",
      requiredKind: "node" as const,
      purposeIds: [],
      read: () => "",
    };
    registerPoolBindingSlot(main);
    registerPoolBindingSlot(agent);
    registerPoolBindingSlot(lark);

    const ctx = {
      purposes: [
        { id: "assistant.main", name: "Main", group: "", kind: "launcher", override: {}, effective: {}, revision: 1, pool: "pool-main" },
        { id: "agent.new", name: "Agent", group: "", kind: "launcher", override: {}, effective: {}, revision: 1 },
      ] as never,
    };

    expect(effectiveSlotPool(main, ctx)).toEqual({ poolId: "pool-main", inherited: false });
    expect(effectiveSlotPool(agent, ctx)).toEqual({ poolId: "pool-main", inherited: true });
    expect(effectiveSlotPool(lark, ctx)).toEqual({ poolId: "pool-main", inherited: true });

    const refs = poolReferenceIndex(
      [main, agent, lark],
      ctx,
      { projects: [{ poolId: "pool-main", label: "Web App" }, { poolId: "pool-other", label: "Mobile" }] },
      (s) => s.labelKey,
    );
    expect(refs.get("pool-main")).toEqual(["Main", "Web App"]);
    expect(refs.get("pool-other")).toEqual(["Mobile"]);
  });

  it("loads lazy slot sources once and isolates source failures", async () => {
    const okLoader = vi.fn(async () => undefined);
    const badLoader = vi.fn(async () => {
      throw new Error("boom");
    });
    addPoolSlotSource(okLoader);
    addPoolSlotSource(badLoader);
    await loadPoolSlotSources();
    await loadPoolSlotSources();
    expect(okLoader).toHaveBeenCalledTimes(1);
    expect(badLoader).toHaveBeenCalledTimes(1);
  });
});
