// @vitest-environment jsdom
import { act, useSyncExternalStore } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { PublicPlacements } from "../../lib/ui-placements-client";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRegionID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementBucket,
  type UIPlacementEntry,
  type UIPlacementVisibility,
} from "../../lib/ui-placements-wire";

const trayPlacementsState = vi.hoisted(() => {
  const listeners = new Set<() => void>();
  return {
    value: undefined as PublicPlacements | undefined,
    narrow: false,
    set(next: PublicPlacements | undefined) {
      this.value = next;
      for (const fn of listeners) fn();
    },
    subscribe(fn: () => void) {
      listeners.add(fn);
      return () => { listeners.delete(fn); };
    },
  };
});

vi.mock("../../lib/ui-placements-client", async (original) => ({
  ...(await original<typeof import("../../lib/ui-placements-client")>()),
  usePublicUIPlacements: () =>
    useSyncExternalStore(trayPlacementsState.subscribe, () => trayPlacementsState.value, () => trayPlacementsState.value),
  publicPlacementsSnapshot: () => trayPlacementsState.value,
}));

vi.mock("../../lib/viewport", async (original) => ({
  ...(await original<typeof import("../../lib/viewport")>()),
  useMedia: () => trayPlacementsState.narrow,
}));

vi.mock("../../lib/store", async (original) => {
  const real = await original<typeof import("../../lib/store")>();
  return {
    ...real,
    useStore: <T,>(sel: (s: ReturnType<typeof real.getState>) => T) =>
      real.useStore((s) =>
        sel({
          ...s,
          assistant: { ...(s.assistant ?? {}), main: "conv-main", machine_id: "m1" } as never,
        }),
      ),
  };
});

import {
  CONVERSATION_TASK_TRAY_BAR,
  CONVERSATION_TASK_TRAY_FINISHED,
  CONVERSATION_TASK_TRAY_NEEDS,
  CONVERSATION_TASK_TRAY_PARKED,
  CONVERSATION_TASK_TRAY_REGION,
  CONVERSATION_TASK_TRAY_REVIEW,
  CONVERSATION_TASK_TRAY_RUNNING,
  CONVERSATION_TASK_TRAY_SUMMARY,
  CONVERSATION_TASK_TRAY_VERIFY,
  CONVERSATION_TASK_TRAY_WRAPUP,
  DEFAULT_CONVERSATION_TASK_TRAY,
  projectConversationTaskTray,
} from "./conversation-task-tray-placements";
import { AssistantActionBar } from "./Tasks";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const owner = { kind: "hub_public" as const, hub_scope: "test-hub", manager_id: uIPlacementManagerID("assistant") };

function webEntry(id: string, visibility: UIPlacementVisibility): UIPlacementEntry {
  return { id: uIPlacementID(id), visibility, binding: { hosts: ["web"] } };
}

function makeTraySnapshot(override?: Partial<UIPlacementBucket>): PublicPlacements {
  const region_id = uIPlacementRegionID(CONVERSATION_TASK_TRAY_REGION);
  const baselineEntries = [
    webEntry(CONVERSATION_TASK_TRAY_BAR, "pinned"),
    webEntry(CONVERSATION_TASK_TRAY_NEEDS, "pinned"),
    webEntry(CONVERSATION_TASK_TRAY_RUNNING, "pinned"),
    webEntry(CONVERSATION_TASK_TRAY_VERIFY, "pinned"),
    webEntry(CONVERSATION_TASK_TRAY_PARKED, "pinned"),
    webEntry(CONVERSATION_TASK_TRAY_REVIEW, "pinned"),
    webEntry(CONVERSATION_TASK_TRAY_FINISHED, "pinned"),
    webEntry(CONVERSATION_TASK_TRAY_WRAPUP, "pinned"),
    webEntry(CONVERSATION_TASK_TRAY_SUMMARY, "pinned"),
  ];
  return {
    layout: {
      owner,
      revision: uIPlacementRevision("rev-tray-1"),
      baseline: [{ scope: uIPlacementScope("global"), region_id, entries: baselineEntries }],
      overrides: override
        ? [{ scope: uIPlacementScope("web:regular"), region_id, ...override }]
        : [],
    },
    recommendation: {
      digest: "digest-tray",
      baseline: [{ scope: uIPlacementScope("global"), region_id, entries: baselineEntries }],
    },
  };
}

describe("core/conversation.task-tray placements (#28869 Phase 8-2)", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    trayPlacementsState.value = undefined;
    trayPlacementsState.narrow = false;
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.restoreAllMocks();
  });

  it("projects default visibility & order and supports hiding bar or reordering capsules", () => {
    expect(projectConversationTaskTray(undefined, "regular")).toEqual(DEFAULT_CONVERSATION_TASK_TRAY);

    const reordered = makeTraySnapshot({
      order: [
        uIPlacementID(CONVERSATION_TASK_TRAY_RUNNING),
        uIPlacementID(CONVERSATION_TASK_TRAY_FINISHED),
        uIPlacementID(CONVERSATION_TASK_TRAY_NEEDS),
      ],
      entries: [{ id: uIPlacementID(CONVERSATION_TASK_TRAY_PARKED), visibility: "hidden" }],
    });
    const projected = projectConversationTaskTray(reordered, "regular");
    expect(projected.showBar).toBe(true);
    expect(projected.capsuleOrder.indexOf("running")).toBeLessThan(projected.capsuleOrder.indexOf("finished"));
    expect(projected.capsuleOrder.indexOf("finished")).toBeLessThan(projected.capsuleOrder.indexOf("needs"));
    expect(projected.capsuleOrder).not.toContain("parked");

    const hiddenBar = makeTraySnapshot({
      entries: [{ id: uIPlacementID(CONVERSATION_TASK_TRAY_BAR), visibility: "hidden" }],
    });
    expect(projectConversationTaskTray(hiddenBar, "regular")).toEqual({
      showBar: false,
      capsuleOrder: [],
    });
  });

  it("applies projected order & visibility in AssistantActionBar and safely closes hidden trays while keeping next_unanswered intact", async () => {
    // 1. Default unadopted order renders needs then running.
    await act(async () => {
      root.render(<AssistantActionBar conversation="conv-main" />);
    });
    const defaultCapsules = [...host.querySelectorAll<HTMLElement>("[data-tray-entry]")].map(
      (el) => el.dataset.trayEntry,
    );
    expect(defaultCapsules).toEqual(["needs", "running"]);

    // 2. Open "needs" tray, then reorder running before needs and verify DOM order updates.
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-tray-entry="needs"]')!.click();
    });
    expect(host.querySelector('[data-tray-entry="needs"]')?.getAttribute("aria-expanded")).toBe("true");

    await act(async () => {
      trayPlacementsState.set(
        makeTraySnapshot({
          order: [
            uIPlacementID(CONVERSATION_TASK_TRAY_RUNNING),
            uIPlacementID(CONVERSATION_TASK_TRAY_NEEDS),
          ],
        }),
      );
    });
    const reorderedCapsules = [...host.querySelectorAll<HTMLElement>("[data-tray-entry]")].map(
      (el) => el.dataset.trayEntry,
    );
    expect(reorderedCapsules).toEqual(["running", "needs"]);

    // 3. Hide the entire task-tray-bar: task capsules disappear and open tray closes safely,
    //    while non-main next_unanswered stays reachable.
    await act(async () => {
      trayPlacementsState.set(
        makeTraySnapshot({
          entries: [{ id: uIPlacementID(CONVERSATION_TASK_TRAY_BAR), visibility: "hidden" }],
        }),
      );
      root.render(
        <AssistantActionBar
          conversation="conv-side"
          ownAsks={[
            {
              id: "ix-1",
              machine_id: "m1",
              session_id: "conv-side",
              kind: "question",
              title: "Confirm?",
            } as never,
          ]}
        />,
      );
    });
    expect(host.querySelectorAll("[data-tray-entry]")).toHaveLength(0);
    expect(host.querySelector("[data-next-own-ask]")).not.toBeNull();
  });
});
