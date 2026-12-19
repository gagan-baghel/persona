// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { POOL_SLOTS_FOLD_KEY, PoolSlotsBoard, SlotRow, usePoolSlots } from "./PoolSlotsBoard";
import {
  registerPoolBindingSlot,
  registerPoolPanel,
  registerPoolSlotGroup,
  resetPoolSlotsForTest,
  type PoolBindingContext,
} from "./pool-slots";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};

beforeEach(async () => {
  await initI18n("en");
  localStorage.clear();
  resetPoolSlotsForTest();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  resetPoolSlotsForTest();
});

function Harness({ ctx }: { ctx: PoolBindingContext }) {
  const slots = usePoolSlots(ctx);
  return (
    <PoolSlotsBoard
      slots={slots}
      ctx={ctx}
      pools={[{ id: "p1", name: "Pool 1", kind: "node" }]}
      renderBinding={(slot) => (
        <SlotRow key={slot.id} slotId={slot.id} label={slot.labelKey} hint={slot.hintKey}>
          <span>{slot.read(ctx) || "unset"}</span>
        </SlotRow>
      )}
    />
  );
}

describe("PoolSlotsBoard", () => {
  it("opens groups by default, persists folding in localStorage, and lazily loads panels on expand", async () => {
    const loadPanel = vi.fn(async () => () => <div data-testid="lazy-panel-body">Loaded panel</div>);
    registerPoolSlotGroup({ id: "core", labelKey: "Core", order: 10, defaultOpen: true });
    registerPoolBindingSlot({
      id: "chat",
      group: "core",
      labelKey: "Main chat",
      hintKey: "Everyday chat",
      requiredKind: "node",
      purposeIds: [],
      read: () => "p1",
      write: async () => undefined,
    });
    registerPoolPanel({
      id: "projects",
      group: "core",
      titleKey: "Projects",
      hintKey: "Per-project pool",
      references: async () => [{ poolId: "p1", label: "Demo" }],
      load: loadPanel,
    });

    await act(async () => {
      root.render(<Harness ctx={{ purposes: [] }} />);
    });
    await flush();

    // Group starts open, panel starts folded and unloaded.
    expect(host.querySelector('[data-pool-slot="chat"]')).toBeTruthy();
    expect(loadPanel).not.toHaveBeenCalled();

    // Expanding the panel lazily loads and renders it.
    const panelBtn = host.querySelector<HTMLButtonElement>('[data-testid="pool-panel-toggle-projects"]')!;
    await act(async () => {
      panelBtn.click();
    });
    await flush();
    expect(loadPanel).toHaveBeenCalledTimes(1);
    expect(host.querySelector('[data-testid="lazy-panel-body"]')?.textContent).toBe("Loaded panel");

    // Folding the group hides its body and persists to localStorage.
    const groupBtn = host.querySelector<HTMLButtonElement>('[data-testid="pool-slot-group-toggle-core"]')!;
    await act(async () => {
      groupBtn.click();
    });
    await flush();
    expect(host.querySelector('[data-pool-slot="chat"]')).toBeNull();
    expect(JSON.parse(localStorage.getItem(POOL_SLOTS_FOLD_KEY) || "{}")).toMatchObject({
      "group:core": false,
      "panel:projects": true,
    });
  });
});
