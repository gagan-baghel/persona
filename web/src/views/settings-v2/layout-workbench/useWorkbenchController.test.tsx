// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../../i18n";
import { adoptSidebarPrefs, getSidebarPrefs, resetSidebarPrefs } from "../../../lib/sidebar-pages";
import * as client from "../../../lib/ui-placements-client";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRegionID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementBucket,
} from "../../../lib/ui-placements-wire";
import { layoutHistoryStore } from "../interface-layout-history";
import { useWorkbenchController, type WorkbenchController } from "./useWorkbenchController";

vi.mock("../interface-layout-history", async (importOriginal) => {
  const history = await importOriginal<typeof import("../interface-layout-history")>();
  return { ...history, layoutHistoryStore: history.createLayoutHistoryStore({ storage: null }) };
});

const region = uIPlacementRegionID("core/conversation.header");
const tasks = uIPlacementID("core/conversation.tasks");
const share = uIPlacementID("core/conversation.share");
const regular = uIPlacementScope("web:regular");

function snapshot(revision = "first"): client.PublicPlacements {
  const baseline: UIPlacementBucket = {
    region_id: region, scope: uIPlacementScope("global"),
    entries: [{ id: tasks, binding: { hosts: ["web"] }, visibility: "pinned" }],
  };
  return {
    layout: {
      owner: { kind: "hub_public", hub_scope: "test", manager_id: uIPlacementManagerID("owner") },
      revision: uIPlacementRevision(revision), baseline: [baseline],
      overrides: [{ region_id: region, scope: regular, limit: 2, entries: [{ id: tasks, visibility: "hidden" }] }],
    },
    recommendation: {
      digest: "catalog",
      baseline: [baseline, {
        region_id: region, scope: regular,
        entries: [{ id: share, visibility: "more", binding: { hosts: ["web"] } }],
      }],
    },
  };
}

let root: Root;
let controller: WorkbenchController;

function Harness() {
  controller = useWorkbenchController();
  return null;
}

beforeEach(async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  await initI18n("en");
  vi.spyOn(client, "usePublicUIPlacements").mockReturnValue(snapshot());
  vi.spyOn(client, "usePublicUIPlacementsReadOnly").mockReturnValue(undefined);
  vi.spyOn(client, "usePrivateUIPlacements").mockReturnValue(undefined);
  vi.spyOn(client, "usePrivateUIPlacementsReadOnly").mockReturnValue("not_ready");
  root = createRoot(document.createElement("div"));
  act(() => root.render(<Harness />));
});

afterEach(() => {
  act(() => root.unmount());
  layoutHistoryStore.clearScope(regular);
  layoutHistoryStore.clearScope("global");
  resetSidebarPrefs();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("layout workbench controller", () => {
  it("clears only the legacy masks of saved public edits, including a Studio limit change", async () => {
    const state = snapshot();
    const conversations = "core/navigation.sidebar-conversations";
    const machine = "core/navigation.conversation-row-machine";
    const usage = "core/navigation.sidebar-usage";
    const topics = "core/conversation.topics-bar";
    const entries = [[conversations, machine], ["core/navigation.sidebar-footer", usage], ["core/conversation.chrome", topics]];
    for (const [area, id] of entries) {
      const bucket: UIPlacementBucket = {
        region_id: uIPlacementRegionID(area), scope: regular,
        entries: [{ id: uIPlacementID(id), binding: { hosts: ["web"] }, visibility: "hidden" }],
      };
      state.layout.baseline.push(bucket);
      state.recommendation.baseline.push(bucket);
    }
    vi.mocked(client.usePublicUIPlacements).mockReturnValue(state);
    const patch = vi.spyOn(client, "patchPublicUIPlacements").mockResolvedValue({ status: "saved", revision: uIPlacementRevision("next") });
    localStorage.setItem("persona.sidebar-row-display", '{"machineBadge":false,"timestamp":false}');
    localStorage.setItem("persona.sidebar-usage", "0");
    localStorage.setItem("persona.conversation-topics-bar", "0");
    localStorage.setItem("persona.sidebar-recent", "15");
    act(() => root.render(<Harness />));
    const show = (area: string, id: string) => {
      const resolved = controller.layout.regionsById.get(area)!;
      controller.edits.handleVisibilityChange(resolved.region, resolved.items.find((entry) => entry.item.id === id)!, "pinned");
    };
    patch.mockResolvedValueOnce({ status: "conflict", reason: "revision_conflict" });
    await act(async () => show(conversations, machine));
    expect(localStorage.getItem("persona.sidebar-row-display")).toContain("machineBadge");
    for (const [area, id] of entries) await act(async () => show(area, id));
    expect(localStorage.getItem("persona.sidebar-row-display")).toBe('{"timestamp":false}');
    expect(localStorage.getItem("persona.sidebar-usage")).toBeNull();
    expect(localStorage.getItem("persona.conversation-topics-bar")).toBeNull();
    expect(localStorage.getItem("persona.sidebar-recent")).toBe("15");
    await act(async () => controller.edits.handleLimitChange(controller.layout.regionsById.get(conversations)!.region, 8));
    expect(localStorage.getItem("persona.sidebar-recent")).toBeNull();
    localStorage.clear();
  });

  it("shares selection across the canvas and inspector and dismisses the topmost control first", () => {
    const anchor = document.createElement("button");
    // Focusing a phone-only region switches previewViewport to compact WITHOUT silently mutating editingScope (#28869 Phase 12-4).
    act(() => controller.navigation.focusRegion("core/navigation.mobile-tab-bar"));
    expect(controller.navigation.previewViewport).toBe("compact");
    expect(controller.navigation.effectiveScope).toBe("web:regular");
    expect(controller.navigation.scopeMismatch).toEqual({ reason: "region", suggestedScope: "web:compact" });
    expect(controller.layout.activeRegion.id).toBe("core/navigation.mobile-tab-bar");
    act(() => controller.navigation.switchEditingToScope(uIPlacementScope("web:compact")));
    expect(controller.navigation.effectiveScope).toBe("web:compact");
    expect(controller.navigation.scopeMismatch).toBeNull();
    act(() => controller.navigation.selectScope("global"));
    act(() => controller.navigation.focusRegion("core/navigation.sidebar-pages"));
    expect(controller.navigation.formFactor).toBe("regular");
    expect(controller.navigation.effectiveScope).toBe("global");
    expect(controller.navigation.scopeMismatch).toBeNull();
    act(() => controller.navigation.handleSelectItem(region, tasks, anchor));
    expect(controller.navigation.floatBar?.itemId).toBe(tasks);
    act(() => controller.navigation.handleSelectZone(region, anchor));
    expect(controller.navigation.floatBar).toBeNull();
    expect(controller.navigation.regionPopover?.anchor).toBe(anchor);
    act(() => controller.navigation.toolbar.toggleMenu("history"));
    expect(controller.navigation.regionPopover).toBeNull();
    act(() => controller.navigation.toolbar.setConfirmClearHistory(true));
    act(() => controller.navigation.toolbar.toggleMenu("copy"));
    expect(controller.navigation.toolbar).toMatchObject({ historyOpen: false, copyMenuOpen: true, confirmClearHistory: false });
    act(() => controller.navigation.setFullscreen(true));
    const escape = () => { window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" })); };
    act(escape);
    expect(controller.navigation.toolbar.copyMenuOpen).toBe(false);
    expect(controller.navigation.fullscreen).toBe(true);
    act(escape);
    expect(controller.navigation.fullscreen).toBe(false);
  });

  it("dispatches adoption and visibility atomically and records history only on success", async () => {
    let finish!: (result: client.PublicPlacementPatchResult) => void;
    const pending = new Promise<client.PublicPlacementPatchResult>((resolve) => { finish = resolve; });
    const patch = vi.spyOn(client, "patchPublicUIPlacements").mockReturnValueOnce(pending);
    const entry = controller.layout.activeResolved.items.find((row) => row.item.id === share)!;
    act(() => controller.edits.handleVisibilityChange(controller.layout.activeRegion, entry, "hidden"));
    expect(controller.status.canWritePlacements).toBe(false);
    expect(patch).toHaveBeenCalledTimes(1);
    expect(patch.mock.calls[0][0]).toMatchObject({
      formFactor: "regular", scope: "web:regular",
      operations: [
        { op: "adopt_recommendation", revision: "first", recommendation_digest: "catalog" },
        { op: "set_visibility", target: { region_id: region, id: share }, visibility: "hidden" },
      ],
    });
    await act(async () => finish({ status: "conflict", reason: "revision_conflict", latest: snapshot("second") }));
    expect(controller.status.canWritePlacements).toBe(true);
    expect(controller.status.conflictNotice).toBeTruthy();
    expect(controller.history.historyEntries).toHaveLength(0);
    patch.mockResolvedValueOnce({ status: "saved", revision: uIPlacementRevision("third") });
    await act(async () => controller.edits.handleLimitChange(controller.layout.activeRegion, 3));
    expect(controller.status.conflictNotice).toBeNull();
    expect(controller.history.historyEntries[0]?.reason).toBe("pre_edit");
    act(() => controller.navigation.selectScope("global"));
    expect(controller.history.historyEntries).toHaveLength(0);
    expect(layoutHistoryStore.hasActiveSession(regular)).toBe(false);
  });

  it("keeps history open without replaying a rollback rejected by the client", async () => {
    act(() => { layoutHistoryStore.captureBeforeAction(regular, { publicOverrides: [] }, "before_restore"); });
    const target = controller.history.historyEntries[0];
    const latest = snapshot("second");
    latest.layout.overrides = [{ region_id: region, scope: regular, limit: 3 }];
    const patch = vi.spyOn(client, "patchPublicUIPlacements")
      .mockResolvedValueOnce({ status: "conflict", reason: "revision_conflict", latest });
    act(() => controller.navigation.toolbar.toggleMenu("history"));
    await act(() => controller.restore.handleRollbackSnapshot(target));
    expect(patch).toHaveBeenCalledTimes(1);
    expect(patch.mock.calls[0][0].operations).toHaveLength(2);
    expect(controller.status.conflictNotice).toBeTruthy();
    expect(controller.navigation.toolbar.historyOpen).toBe(true);
    expect(controller.history.historyEntries.map((entry) => entry.reason)).toEqual(["before_rollback", "before_restore"]);
  });

  it("captures restore history but stops before changing sidebar preferences when the public write fails", async () => {
    act(() => adoptSidebarPrefs({ order: ["inbox", "home"], shown: [], hidden: [] }));
    const before = getSidebarPrefs();
    const patch = vi.spyOn(client, "patchPublicUIPlacements").mockResolvedValue({ status: "read_only", reason: "owner_changed" });
    act(() => controller.restore.openRestoreDialog());
    act(() => controller.restore.setRestoreIncludeSidebar(true));
    await act(() => controller.restore.handleConfirmRestoreAll());
    expect(patch).toHaveBeenCalledTimes(1);
    expect(patch.mock.calls[0][0].operations).toHaveLength(2);
    expect(controller.history.historyEntries[0]?.reason).toBe("before_restore");
    expect(getSidebarPrefs()).toEqual(before);
    expect(controller.navigation.toolbar.restoreOpen).toBe(true);
    expect(controller.restore.restoringAll).toBe(false);
    patch.mockResolvedValueOnce({ status: "saved", revision: uIPlacementRevision("second") });
    await act(() => controller.restore.handleConfirmRestoreAll());
    expect(getSidebarPrefs().order).toEqual([]);
    expect(controller.navigation.toolbar.restoreOpen).toBe(false);
  });
});
