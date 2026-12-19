// @vitest-environment jsdom
// Comprehensive regression tests for #28869 Phase 12-2 / 12-3 / 12-6:
// - Unified DragSubject canvas cross-slot drag & drop (mouse, touch, keyboard, + dwell expand, Esc cancel, pan coexistence)
// - Single unified WorkbenchSelection across canvas, Feed, Fullscreen Inspector, ControlFloatBar & RegionQuickPopover
// - Single-edit immediate UndoToast via buildSingleEditUndo (leaf-only inversion)
// - captureTargetBeforeCopy before cross-scope copy commit
// - History v2 four-source independent rollback (public/private/sidebar/overview) with honest partial failure & single-source retry
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  window.matchMedia = ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

import { initI18n } from "../../../i18n";
import { loadPages } from "../../../lib/lazy-page";
import { chooseManager, resetManagerChoice, setRosterDefault } from "../../../lib/manager-choice";
import { resetRoster, setRoster, type Manager } from "../../../lib/managers";
import { adoptOverview, onOverviewSaved } from "../../../lib/overview-cards";
import { adoptSidebarPrefs, getSidebarPrefs, resetSidebarPrefs } from "../../../lib/sidebar-pages";
import * as client from "../../../lib/ui-placements-client";
import {
  uIPlacementEntryVariantID,
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRegionID,
  uIPlacementRevision,
  uIPlacementScope,
  uIPlacementSlotID,
  type UIPlacementBucket,
  type UIPlacementEntry,
  type UIPlacementEntryChoices,
  type UIPlacementVisibility,
} from "../../../lib/ui-placements-wire";
import {
  COMPOSER_SAVED_PROMPTS_REGION,
  savedPromptPlacementID,
} from "../../chat/composer-saved-prompt-placements";
import { InterfaceLayoutPage } from "../InterfaceLayoutPage";
import { WORKBENCH_REGIONS } from "../interface-layout-catalog";
import {
  buildSingleEditUndo,
  captureLayoutHistoryPayload,
  layoutHistoryStore,
} from "../interface-layout-history";
import { applyOptimisticPlacementEdits, resolveWorkbenchRegion } from "../interface-layout-model";
import {
  createWorkbenchSelection,
  deriveFloatBarState,
  deriveRegionPopoverState,
  selectWorkbenchItem,
  selectWorkbenchRegion,
  withSelectionScope,
} from "./selection";
import {
  buildCanvasComposerDropOps,
  legalComposerDropTargets,
  parseDragSubject,
  PLUS_HOVER_DWELL_MS,
  serializeDragSubject,
} from "./useCanvasDrag";
import { extractLeafChangesFromOps } from "./useWorkbenchPersistence";

vi.mock("../interface-layout-history", async (importOriginal) => {
  const history = await importOriginal<typeof import("../interface-layout-history")>();
  const { shownManager } = await import("../../../lib/manager-choice");
  return {
    ...history,
    layoutHistoryStore: history.createLayoutHistoryStore({ storage: null, managerId: shownManager }),
  };
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const OWNER_ID = uIPlacementManagerID("m-owner");
const PUBLIC_OWNER = { kind: "hub_public" as const, hub_scope: "hub-test", manager_id: OWNER_ID };
const PRIVATE_OWNER = { kind: "assistant_private" as const, hub_scope: "hub-test", manager_id: OWNER_ID };

const ACTIONS_REGION = uIPlacementRegionID("core/composer.actions");
const HEADER_REGION = uIPlacementRegionID("core/conversation.header");
const GLOBAL = uIPlacementScope("global");
const WEB_REGULAR = uIPlacementScope("web:regular");
const IOS_COMPACT = uIPlacementScope("ios:compact");

const ATTACH_ID = uIPlacementID("core/composer.open-attachments");
const MODEL_ID = uIPlacementID("core/composer.model");
const PERM_ID = uIPlacementID("core/composer.permission-mode");
const METER_ID = uIPlacementID("core/composer.context-meter");
const SOURCE_ID = uIPlacementID("core/composer.status-source");
const WORKSPACE_ID = uIPlacementID("core/composer.status-workspace");
const QUOTA_ID = uIPlacementID("core/composer.status-quota");
const TASKS_ID = uIPlacementID("core/conversation.tasks");

const webEntry = (
  id: ReturnType<typeof uIPlacementID>,
  visibility: UIPlacementVisibility,
  extra?: Partial<UIPlacementEntry>,
): UIPlacementEntry => ({
  id,
  binding: { hosts: ["web", "ios"] },
  visibility,
  ...extra,
});

function makeComposerSnapshot(opts?: {
  overrides?: UIPlacementBucket[];
  meterSlots?: readonly ("in-composer" | "bottom-bar")[];
  meterVisibilities?: readonly UIPlacementVisibility[];
  revision?: string;
}): client.PublicPlacements {
  const baseEntries: UIPlacementEntry[] = [
    webEntry(ATTACH_ID, "pinned"),
    webEntry(PERM_ID, "pinned", { slot: uIPlacementSlotID("in-composer") }),
    webEntry(MODEL_ID, "pinned", {
      slot: uIPlacementSlotID("in-composer"),
      variant: uIPlacementEntryVariantID("full"),
    }),
    webEntry(SOURCE_ID, "pinned", { slot: uIPlacementSlotID("bottom-bar") }),
    webEntry(WORKSPACE_ID, "pinned", { slot: uIPlacementSlotID("bottom-bar") }),
    webEntry(METER_ID, "pinned", {
      slot: uIPlacementSlotID("bottom-bar"),
      variant: uIPlacementEntryVariantID("bar"),
    }),
    webEntry(QUOTA_ID, "pinned", { slot: uIPlacementSlotID("bottom-bar") }),
  ];

  const headerEntries: UIPlacementEntry[] = [
    webEntry(TASKS_ID, "pinned"),
  ];

  const choices: UIPlacementEntryChoices[] = [
    {
      scope: WEB_REGULAR,
      region_id: ACTIONS_REGION,
      id: METER_ID,
      slots: (opts?.meterSlots ?? ["in-composer", "bottom-bar"]).map((s) => uIPlacementSlotID(s)),
      variants: ["bar", "ring", "percent"].map((v) => uIPlacementEntryVariantID(v)),
      visibilities: [...(opts?.meterVisibilities ?? ["pinned", "more", "hidden"])],
    },
    {
      scope: WEB_REGULAR,
      region_id: ACTIONS_REGION,
      id: MODEL_ID,
      slots: [uIPlacementSlotID("in-composer"), uIPlacementSlotID("bottom-bar")],
      variants: [uIPlacementEntryVariantID("full"), uIPlacementEntryVariantID("compact")],
      visibilities: ["pinned", "more", "hidden"],
    },
    {
      scope: WEB_REGULAR,
      region_id: ACTIONS_REGION,
      id: PERM_ID,
      slots: [uIPlacementSlotID("in-composer"), uIPlacementSlotID("bottom-bar")],
      variants: [uIPlacementEntryVariantID("label"), uIPlacementEntryVariantID("compact")],
      visibilities: ["pinned", "more", "hidden"],
    },
    {
      scope: WEB_REGULAR,
      region_id: ACTIONS_REGION,
      id: SOURCE_ID,
      slots: [uIPlacementSlotID("in-composer"), uIPlacementSlotID("bottom-bar")],
      variants: [uIPlacementEntryVariantID("label"), uIPlacementEntryVariantID("icon")],
      visibilities: ["pinned", "more", "hidden"],
    },
    {
      scope: WEB_REGULAR,
      region_id: ACTIONS_REGION,
      id: WORKSPACE_ID,
      slots: [uIPlacementSlotID("in-composer"), uIPlacementSlotID("bottom-bar")],
      variants: [uIPlacementEntryVariantID("workspace-branch"), uIPlacementEntryVariantID("branch")],
      visibilities: ["pinned", "more", "hidden"],
    },
    {
      scope: WEB_REGULAR,
      region_id: ACTIONS_REGION,
      id: QUOTA_ID,
      slots: [uIPlacementSlotID("in-composer"), uIPlacementSlotID("bottom-bar")],
      variants: [uIPlacementEntryVariantID("summary"), uIPlacementEntryVariantID("percent")],
      visibilities: ["pinned", "more", "hidden"],
    },
    {
      scope: IOS_COMPACT,
      region_id: ACTIONS_REGION,
      id: MODEL_ID,
      variants: [uIPlacementEntryVariantID("full"), uIPlacementEntryVariantID("compact")],
      visibilities: ["pinned", "more", "hidden"],
    },
  ];

  const overrides = opts?.overrides ?? [];
  const baseSnap: client.PublicPlacements = {
    layout: {
      owner: PUBLIC_OWNER,
      revision: uIPlacementRevision(opts?.revision ?? "rev-1"),
      baseline: [
        { scope: GLOBAL, region_id: HEADER_REGION, entries: headerEntries },
        { scope: GLOBAL, region_id: ACTIONS_REGION, entries: baseEntries },
      ],
      overrides,
    },
    recommendation: {
      digest: "digest-phase12",
      baseline: [
        { scope: GLOBAL, region_id: HEADER_REGION, entries: headerEntries },
        { scope: GLOBAL, region_id: ACTIONS_REGION, entries: baseEntries },
      ],
      entry_choices: choices,
    },
    effective: [
      { scope: WEB_REGULAR, region_id: HEADER_REGION, entries: headerEntries },
      { scope: WEB_REGULAR, region_id: ACTIONS_REGION, entries: baseEntries },
      { scope: IOS_COMPACT, region_id: HEADER_REGION, entries: headerEntries },
      { scope: IOS_COMPACT, region_id: ACTIONS_REGION, entries: [webEntry(ATTACH_ID, "pinned"), webEntry(MODEL_ID, "pinned")] },
    ],
  };

  if (overrides.length > 0) {
    // Apply explicit overrides onto effective entries so tests reflect exact server view.
    for (const ov of overrides) {
      const eff = baseSnap.effective!.find((b) => b.scope === ov.scope && b.region_id === ov.region_id);
      if (!eff?.entries) continue;
      for (const e of ov.entries ?? []) {
        const target = eff.entries.find((candidate) => candidate.id === e.id);
        if (target) {
          if (e.visibility) target.visibility = e.visibility;
          if (e.slot) target.slot = e.slot;
          if (e.variant) target.variant = e.variant;
        }
      }
    }
  }
  return baseSnap;
}

function makePrivateSnapshot(overrides: UIPlacementBucket[] = []): client.PrivatePlacements {
  const promptId = savedPromptPlacementID("daily-brief");
  const base: UIPlacementBucket = {
    scope: GLOBAL,
    region_id: COMPOSER_SAVED_PROMPTS_REGION,
    entries: [{ id: promptId, visibility: "more", binding: { hosts: ["web"] } }],
  };
  return {
    layout: {
      owner: PRIVATE_OWNER,
      revision: uIPlacementRevision("priv-1"),
      baseline: [base],
      overrides,
    },
    recommendation: {
      digest: "priv-digest",
      baseline: [base],
    },
  };
}

function makePointerEvent(
  type: string,
  init: { pointerId?: number; button?: number; clientX?: number; clientY?: number; pointerType?: string } = {},
): Event {
  const ev = new MouseEvent(type, {
    bubbles: true,
    cancelable: true,
    button: init.button ?? 0,
    clientX: init.clientX ?? 0,
    clientY: init.clientY ?? 0,
  });
  Object.defineProperty(ev, "pointerId", { value: init.pointerId ?? 1 });
  Object.defineProperty(ev, "pointerType", { value: init.pointerType ?? "mouse" });
  return ev;
}

function mockRect(el: HTMLElement | null, left: number, top: number, width: number, height: number) {
  if (!el) return;
  el.getBoundingClientRect = () =>
    ({
      left,
      top,
      width,
      height,
      right: left + width,
      bottom: top + height,
      x: left,
      y: top,
      toJSON: () => ({}),
    }) as DOMRect;
}

async function flush(ticks = 6) {
  for (let i = 0; i < ticks; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
}

describe("Phase 12-2/3/6 pure unit models (DragSubject, WorkbenchSelection, Leaf Undo)", () => {
  it("validates DragSubject boundaries, honors entryChoices capabilities, and builds minimal atomic drop ops", () => {
    const snap = makeComposerSnapshot({
      meterSlots: ["in-composer"],
      meterVisibilities: ["pinned", "more"],
    });
    const actionsDef = WORKBENCH_REGIONS.find((r) => r.id === ACTIONS_REGION)!;
    const region = resolveWorkbenchRegion(actionsDef, snap, WEB_REGULAR, "regular");
    const meter = region.items.find((e) => e.item.id === METER_ID)!;

    // 1. Respects server entryChoices strictly (bottom-bar and hidden disallowed here).
    const legal = legalComposerDropTargets(meter, ACTIONS_REGION);
    expect([...legal].sort()).toEqual(["in-composer", "more"]);
    expect(legal.has("bottom-bar")).toBe(false);
    expect(legal.has("hidden")).toBe(false);

    // 2. Rejects wrong DragSubject kind at drop boundary (sidebar-page cannot write to composer.actions).
    expect(
      buildCanvasComposerDropOps(snap, region, WEB_REGULAR, {
        subject: { kind: "sidebar-page", pageId: "inbox" },
        destination: "in-composer",
      }),
    ).toEqual([]);

    // 3. Rejects illegal slot drop.
    expect(
      buildCanvasComposerDropOps(snap, region, WEB_REGULAR, {
        subject: { kind: "placement", owner: "hub_public", regionId: ACTIONS_REGION, entryId: METER_ID },
        destination: "bottom-bar",
      }),
    ).toEqual([]);

    // 4. Cross-slot move + positioned reorder emits ONE atomic batch: [set_slot, move_before].
    const crossSlotOps = buildCanvasComposerDropOps(snap, region, WEB_REGULAR, {
      subject: { kind: "placement", owner: "hub_public", regionId: ACTIONS_REGION, entryId: METER_ID },
      destination: "in-composer",
      anchorItemId: MODEL_ID,
      position: "before",
    });
    expect(crossSlotOps).toEqual([
      { op: "set_slot", target: { region_id: ACTIONS_REGION, id: METER_ID }, slot: "in-composer" },
      { op: "move_before", target: { region_id: ACTIONS_REGION, id: METER_ID }, before_id: MODEL_ID },
    ]);

    // 5. No-op drop back onto same slot & same position produces 0 ops.
    const fullSnap = makeComposerSnapshot();
    const fullRegion = resolveWorkbenchRegion(actionsDef, fullSnap, WEB_REGULAR, "regular");
    expect(
      buildCanvasComposerDropOps(fullSnap, fullRegion, WEB_REGULAR, {
        subject: { kind: "placement", owner: "hub_public", regionId: ACTIONS_REGION, entryId: METER_ID },
        destination: "bottom-bar",
      }),
    ).toEqual([]);

    // 6. DragSubject round-trip serialization rejects malformed payloads.
    const serialized = serializeDragSubject({ kind: "placement", owner: "hub_public", regionId: ACTIONS_REGION, entryId: METER_ID });
    expect(parseDragSubject(serialized)).toEqual({ kind: "placement", owner: "hub_public", regionId: ACTIONS_REGION, entryId: METER_ID });
    expect(parseDragSubject("not-json")).toBeNull();
    expect(parseDragSubject(JSON.stringify({ kind: "unknown" }))).toBeNull();
  });

  it("keeps a single WorkbenchSelection source for FloatBar and RegionQuickPopover", () => {
    const anchor = document.createElement("button");
    const base = createWorkbenchSelection(HEADER_REGION, WEB_REGULAR);
    const withItem = selectWorkbenchItem(base, ACTIONS_REGION, METER_ID, "canvas");

    expect(deriveFloatBarState(withItem, { kind: "item", anchor })).toEqual({
      regionId: ACTIONS_REGION,
      itemId: METER_ID,
      anchor,
    });
    // Region popover is strictly mutually exclusive when an item is selected.
    expect(deriveRegionPopoverState(withItem, { kind: "region", anchor })).toBeNull();

    const regionOnly = selectWorkbenchRegion(withItem, ACTIONS_REGION, "feed");
    expect(regionOnly.itemId).toBeNull();
    expect(deriveFloatBarState(regionOnly, { kind: "item", anchor })).toBeNull();
    expect(deriveRegionPopoverState(regionOnly, { kind: "region", anchor })).toEqual({
      regionId: ACTIONS_REGION,
      anchor,
    });

    const scoped = withSelectionScope(withItem, IOS_COMPACT);
    expect(scoped.scope).toBe(IOS_COMPACT);
  });

  it("extracts exact leaf deltas for buildSingleEditUndo without touching unrelated overrides", () => {
    const snap = makeComposerSnapshot({
      overrides: [
        {
          scope: WEB_REGULAR,
          region_id: HEADER_REGION,
          entries: [{ id: TASKS_ID, visibility: "hidden" }],
        },
        {
          scope: WEB_REGULAR,
          region_id: ACTIONS_REGION,
          entries: [{ id: MODEL_ID, slot: uIPlacementSlotID("in-composer") }],
        },
      ],
    });
    const ops = [
      { op: "set_slot" as const, target: { region_id: ACTIONS_REGION, id: METER_ID }, slot: uIPlacementSlotID("in-composer") },
      { op: "set_entry_variant" as const, target: { region_id: ACTIONS_REGION, id: METER_ID }, variant: uIPlacementEntryVariantID("ring") },
    ];
    const changes = extractLeafChangesFromOps(snap, WEB_REGULAR, ops);
    const undo = buildSingleEditUndo(WEB_REGULAR, { kind: "hub_public", managerId: OWNER_ID }, changes);
    expect(undo.operations).toEqual([
      { op: "clear_override", target: { region_id: ACTIONS_REGION, id: METER_ID }, leaf: "slot" },
      { op: "clear_override", target: { region_id: ACTIONS_REGION, id: METER_ID }, leaf: "entry_variant" },
    ]);
    // Unrelated header override and model override are completely untouched.
    expect(undo.operations.some((op) => "target" in op && op.target.id === TASKS_ID)).toBe(false);
    expect(undo.operations.some((op) => "target" in op && op.target.id === MODEL_ID)).toBe(false);
  });
});

describe("Phase 12-2/3/6 Web Studio UI integration", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeAll(async () => {
    await initI18n("en");
    await import("./preview/scenes/ChatScene");
    await loadPages();
  }, 60_000);

  beforeEach(async () => {
    await initI18n("en");
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
    resetSidebarPrefs();
    adoptOverview([]);
    resetRoster();
    resetManagerChoice();
    const manager = { id: "m-owner", name: "Hub", online: true, default: true, ui_placements_v1: true } as Manager;
    setRoster({ default: manager.id, managers: [manager] });
    setRosterDefault(manager.id);
    chooseManager(manager.id);
    vi.spyOn(client, "usePublicUIPlacementsReadOnly").mockReturnValue(undefined);
    vi.spyOn(client, "usePrivateUIPlacements").mockReturnValue(undefined);
    vi.spyOn(client, "usePrivateUIPlacementsReadOnly").mockReturnValue("not_ready");
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    document.body.innerHTML = "";
    resetSidebarPrefs();
    adoptOverview([]);
    onOverviewSaved(() => {});
    layoutHistoryStore.clearScope(WEB_REGULAR);
    layoutHistoryStore.clearScope(IOS_COMPACT);
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it("drags ContextMeter across slots (zero mid-drag PATCHes, no canvas pan, + dwell preview, Esc cancel, atomic drop PATCH & UndoToast)", async () => {
    let currentSnap = makeComposerSnapshot();
    vi.spyOn(client, "usePublicUIPlacements").mockImplementation(() => currentSnap);
    const patchSpy = vi.spyOn(client, "patchPublicUIPlacements").mockImplementation(async ({ operations, scope }) => {
      const targetScope = uIPlacementScope(scope ?? WEB_REGULAR);
      currentSnap = {
        ...applyOptimisticPlacementEdits(currentSnap, targetScope, operations),
        layout: {
          ...applyOptimisticPlacementEdits(currentSnap, targetScope, operations).layout,
          revision: uIPlacementRevision(`rev-${patchSpy.mock.calls.length + 1}`),
        },
      };
      return { status: "saved", revision: currentSnap.layout.revision };
    });

    await act(async () => root.render(<InterfaceLayoutPage />));
    await act(async () => { await vi.dynamicImportSettled(); });
    await flush();

    const canvas = host.querySelector<HTMLElement>('[data-testid="uil-canvas"]')!;
    const inComposerZone = host.querySelector<HTMLElement>('[data-composer-slot="in-composer"]')!;
    const bottomZone = host.querySelector<HTMLElement>('[data-composer-slot="bottom-bar"]')!;
    const meterWrap = bottomZone.querySelector<HTMLElement>('[data-canvas-draggable="true"][data-composer-drop-item="core/composer.context-meter"]')!;
    const modelWrap = inComposerZone.querySelector<HTMLElement>('[data-canvas-draggable="true"][data-composer-drop-item="core/composer.model"]')!;
    const plusWrap = host.querySelector<HTMLElement>('[data-ui-placement="core/composer.open-attachments"]')!;

    expect(meterWrap).not.toBeNull();
    expect(modelWrap).not.toBeNull();
    expect(plusWrap).not.toBeNull();

    // Mock viewport geometry for deterministic hit-testing in jsdom.
    mockRect(canvas, 0, 0, 1280, 760);
    mockRect(plusWrap, 310, 620, 32, 32);
    mockRect(inComposerZone, 500, 620, 420, 36);
    mockRect(modelWrap, 600, 622, 120, 30);
    mockRect(bottomZone, 310, 670, 500, 28);
    mockRect(meterWrap, 540, 672, 100, 24);

    // 1. Start dragging ContextMeter and hover over `+` trigger for 300ms -> expands `+` drop preview, ZERO PATCHes, ZERO canvas pan.
    vi.useFakeTimers();
    await act(async () => {
      meterWrap.dispatchEvent(makePointerEvent("pointerdown", { clientX: 560, clientY: 682 }));
      window.dispatchEvent(makePointerEvent("pointermove", { clientX: 325, clientY: 635 }));
    });
    expect(patchSpy).toHaveBeenCalledTimes(0);
    expect(canvas.dataset.panX).toBe("0");
    expect(canvas.dataset.panY).toBe("0");
    expect(canvas.dataset.panning).toBeUndefined();
    expect(canvas.dataset.canvasDragging).toBe("true");
    expect(inComposerZone.dataset.dropEligible).toBe("true");
    expect(bottomZone.dataset.dropEligible).toBe("true");
    expect(plusWrap.dataset.dropEligible).toBe("true");
    expect(host.querySelector('[data-testid="uil-composer-hide-drop-zone"]')).not.toBeNull();
    expect(document.body.querySelector('[data-testid="uil-canvas-drag-ghost"]')).not.toBeNull();

    await act(async () => {
      vi.advanceTimersByTime(PLUS_HOVER_DWELL_MS + 20);
    });
    expect(host.querySelector('[data-testid="uil-composer-plus-drop-preview"]')).not.toBeNull();

    // 2. Press Escape -> cancels drag cleanly with ZERO network requests.
    await act(async () => {
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    });
    expect(patchSpy).toHaveBeenCalledTimes(0);
    expect(canvas.dataset.canvasDragging).toBeUndefined();
    expect(document.body.querySelector('[data-testid="uil-canvas-drag-ghost"]')).toBeNull();
    vi.useRealTimers();

    // 3. Touch drag ContextMeter from bottom-bar -> in-composer before Model -> ONE atomic PATCH [set_slot, move_before].
    await act(async () => {
      meterWrap.dispatchEvent(makePointerEvent("pointerdown", { pointerId: 5, pointerType: "touch", clientX: 560, clientY: 682 }));
      window.dispatchEvent(makePointerEvent("pointermove", { pointerId: 5, pointerType: "touch", clientX: 620, clientY: 635 }));
    });
    expect(modelWrap.dataset.dropInsert).toBe("before");
    expect(patchSpy).toHaveBeenCalledTimes(0);

    await act(async () => {
      window.dispatchEvent(makePointerEvent("pointerup", { pointerId: 5, pointerType: "touch", clientX: 620, clientY: 635 }));
    });
    await flush();

    expect(patchSpy).toHaveBeenCalledTimes(1);
    expect(patchSpy.mock.calls[0][0].operations).toEqual([
      { op: "set_slot", target: { region_id: ACTIONS_REGION, id: METER_ID }, slot: "in-composer" },
      { op: "move_before", target: { region_id: ACTIONS_REGION, id: METER_ID }, before_id: MODEL_ID },
    ]);
    expect(canvas.dataset.panX).toBe("0");
    expect(canvas.dataset.panY).toBe("0");

    // 4. Immediate single-edit UndoToast appears and clicking Undo reverts ONLY the leaves touched by the drag.
    const undoToast = document.body.querySelector<HTMLElement>('[data-testid="uil-undo-toast"]')!;
    expect(undoToast).not.toBeNull();
    await act(async () => {
      undoToast.querySelector<HTMLButtonElement>('[data-testid="uil-undo-action"]')!.click();
    });
    await flush();

    expect(patchSpy).toHaveBeenCalledTimes(2);
    const undoOps = patchSpy.mock.calls[1][0].operations;
    expect(undoOps).toEqual(
      expect.arrayContaining([
        { op: "clear_override", target: { region_id: ACTIONS_REGION, id: METER_ID }, leaf: "slot" },
        { op: "clear_override", target: { region_id: ACTIONS_REGION, id: METER_ID }, leaf: "order" },
      ]),
    );
    expect(document.body.querySelector('[data-testid="uil-undo-toast"]')).toBeNull();

    // 5. Empty-canvas drag still pans smoothly alongside draggable controls.
    await act(async () => {
      canvas.dispatchEvent(makePointerEvent("pointerdown", { clientX: 40, clientY: 40 }));
      window.dispatchEvent(makePointerEvent("pointermove", { clientX: 90, clientY: 70 }));
      window.dispatchEvent(makePointerEvent("pointerup", { clientX: 90, clientY: 70 }));
    });
    expect(Number(canvas.dataset.panX)).toBe(50);
    expect(Number(canvas.dataset.panY)).toBe(30);
  });

  it("supports keyboard cross-slot switch (Alt+ArrowUp/Down), keyboard reorder, and ControlFloatBar non-drag step buttons", async () => {
    let currentSnap = makeComposerSnapshot();
    vi.spyOn(client, "usePublicUIPlacements").mockImplementation(() => currentSnap);
    const patchSpy = vi.spyOn(client, "patchPublicUIPlacements").mockImplementation(async ({ operations }) => {
      currentSnap = {
        ...applyOptimisticPlacementEdits(currentSnap, WEB_REGULAR, operations),
        layout: {
          ...applyOptimisticPlacementEdits(currentSnap, WEB_REGULAR, operations).layout,
          revision: uIPlacementRevision(`rev-${patchSpy.mock.calls.length + 1}`),
        },
      };
      return { status: "saved", revision: currentSnap.layout.revision };
    });

    await act(async () => root.render(<InterfaceLayoutPage />));
    await act(async () => { await vi.dynamicImportSettled(); });
    await flush();

    const meterWrap = host.querySelector<HTMLElement>(
      '[data-composer-slot="bottom-bar"] [data-canvas-draggable="true"][data-composer-drop-item="core/composer.context-meter"]',
    )!;
    expect(meterWrap).not.toBeNull();

    // Keyboard Alt+ArrowUp moves ContextMeter from bottom-bar -> in-composer.
    await act(async () => {
      meterWrap.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowUp", altKey: true, bubbles: true, cancelable: true }));
    });
    await flush();
    expect(patchSpy).toHaveBeenCalledTimes(1);
    expect(patchSpy.mock.calls[0][0].operations).toEqual([
      { op: "set_slot", target: { region_id: ACTIONS_REGION, id: METER_ID }, slot: "in-composer" },
    ]);

    // Click ContextMeter on canvas -> ControlFloatBar shows non-drag Move Left / Move Right step buttons.
    const movedMeter = host.querySelector<HTMLElement>(
      '[data-composer-slot="in-composer"] [data-composer-drop-item="core/composer.context-meter"]',
    )!;
    await act(async () => movedMeter.click());
    await flush();
    const prevBtn = document.body.querySelector<HTMLButtonElement>('[data-popover-step="prev"]')!;
    expect(prevBtn).not.toBeNull();
    expect(prevBtn.disabled).toBe(false);
    await act(async () => prevBtn.click());
    await flush();
    expect(patchSpy).toHaveBeenCalledTimes(2);
    expect(patchSpy.mock.calls[1][0].operations[0]?.op).toBe("move_before");
  });

  it("synchronizes a single WorkbenchSelection across Canvas, Feed, ControlFloatBar, and Fullscreen Inspector", async () => {
    vi.spyOn(client, "usePublicUIPlacements").mockReturnValue(makeComposerSnapshot());
    await act(async () => root.render(<InterfaceLayoutPage />));
    await act(async () => { await vi.dynamicImportSettled(); });
    await flush();

    // 1. Click ContextMeter on canvas -> FloatBar + Feed card share the same single selection.
    const meterOnCanvas = host.querySelector<HTMLElement>('[data-ui-placement="core/composer.context-meter"]')!;
    await act(async () => meterOnCanvas.click());
    await flush();

    expect(document.body.querySelector('[data-uil-float-bar="true"]')?.getAttribute("data-selected-item")).toBe(METER_ID);
    const composerCard = host.querySelector<HTMLElement>('[data-feed-slot="core/composer.actions"]')!;
    expect(composerCard.dataset.active).toBe("true");
    expect(composerCard.dataset.selectedItem).toBe(METER_ID);

    // 2. Click a different row in Feed (Model) -> updates the same selection and dismisses stale FloatBar.
    const modelRow = composerCard.querySelector<HTMLElement>(`[data-deck-row="${MODEL_ID}"]`)!;
    await act(async () => modelRow.click());
    await flush();

    expect(composerCard.dataset.selectedItem).toBe(MODEL_ID);
    expect(document.body.querySelector('[data-uil-float-bar="true"]')).toBeNull();

    // 3. Enter Fullscreen -> Inspector displays the exact same selected item bar & allows switching selection cleanly.
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="uil-fullscreen-toggle"]')!.click();
    });
    await flush();
    const selectedBar = document.body.querySelector<HTMLElement>('[data-testid="uil-inspector-selected-item"]')!;
    expect(selectedBar).not.toBeNull();
    expect(selectedBar.dataset.selectedItem).toBe(MODEL_ID);
  });

  it("captures destination snapshot via captureTargetBeforeCopy before copy commit and executes 4-source History v2 rollback with single-source retry", async () => {
    const promptId = savedPromptPlacementID("daily-brief");
    let currentPublic = makeComposerSnapshot({
      overrides: [{ scope: WEB_REGULAR, region_id: HEADER_REGION, entries: [{ id: TASKS_ID, visibility: "hidden" }] }],
    });
    let currentPrivate = makePrivateSnapshot([
      { scope: WEB_REGULAR, region_id: COMPOSER_SAVED_PROMPTS_REGION, entries: [{ id: promptId, visibility: "pinned" }] },
    ]);
    adoptSidebarPrefs({ order: ["inbox", "home"], shown: ["inbox"], hidden: [] });

    vi.spyOn(client, "usePublicUIPlacements").mockImplementation(() => currentPublic);
    vi.spyOn(client, "usePrivateUIPlacements").mockImplementation(() => currentPrivate);
    vi.spyOn(client, "usePrivateUIPlacementsReadOnly").mockReturnValue(undefined);

    // Seed a v2 history snapshot with default public/private/sidebar state.
    const targetPayload = captureLayoutHistoryPayload({
      publicSnapshot: makeComposerSnapshot(),
      privateSnapshot: makePrivateSnapshot(),
      scope: WEB_REGULAR,
      managerId: "m-owner",
      sidebarPrefs: { order: [], shown: [], hidden: [] },
      overviewPrefs: [],
    });
    layoutHistoryStore.captureBeforeAction(WEB_REGULAR, targetPayload, "before_restore");

    const publicPatch = vi.spyOn(client, "patchPublicUIPlacements").mockImplementation(async ({ operations, scope }) => {
      const targetScope = uIPlacementScope(scope ?? WEB_REGULAR);
      currentPublic = applyOptimisticPlacementEdits(currentPublic, targetScope, operations);
      return { status: "saved", revision: uIPlacementRevision("pub-2") };
    });

    // Fail private source on first rollback attempt, succeed on single-source retry!
    let failPrivateOnce = true;
    const privatePatch = vi.spyOn(client, "patchPrivateUIPlacements").mockImplementation(async () => {
      if (failPrivateOnce) {
        failPrivateOnce = false;
        return { status: "read_only", reason: "owner_unavailable" };
      }
      currentPrivate = makePrivateSnapshot();
      return { status: "saved", revision: uIPlacementRevision("priv-2") };
    });

    await act(async () => root.render(<InterfaceLayoutPage />));
    await flush();

    // 1. Open History popover: verify v2 owner badge + 4 independent source checkboxes (public & private checked by default, sidebar & overview opt-in).
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="uil-history-trigger"]')!.click();
    });
    await flush();

    const pop = host.querySelector<HTMLElement>('[data-testid="uil-history-popover"]')!;
    expect(pop.querySelector('[data-history-source="public"]')?.getAttribute("data-checked")).toBe("true");
    expect(pop.querySelector('[data-history-source="private"]')?.getAttribute("data-checked")).toBe("true");
    expect(pop.querySelector('[data-history-source="sidebar"]')?.getAttribute("data-checked")).toBeNull();
    expect(pop.querySelector('[data-history-source="overview"]')?.getAttribute("data-checked")).toBeNull();
    const firstItem = pop.querySelector<HTMLElement>("[data-history-entry]")!;
    expect(firstItem.dataset.historySchema).toBe("2");
    expect(firstItem.dataset.historyOwner).toBe("hub_public");

    // Opt in to sidebar restoration too.
    await act(async () => {
      pop.querySelector<HTMLInputElement>('[data-history-source="sidebar"] input')!.click();
    });
    await flush();
    expect(pop.querySelector('[data-history-source="sidebar"]')?.getAttribute("data-checked")).toBe("true");

    // 2. Click Restore: public + sidebar succeed while private fails -> popover stays open and reports exact per-source status!
    await act(async () => {
      pop.querySelector<HTMLButtonElement>(`[data-history-restore="${firstItem.dataset.historyEntry}"]`)!.click();
    });
    await flush(10);

    expect(publicPatch).toHaveBeenCalledTimes(1);
    expect(privatePatch).toHaveBeenCalledTimes(1);
    expect(getSidebarPrefs().order).toEqual([]);

    const report = host.querySelector<HTMLElement>('[data-testid="uil-history-rollback-report"]')!;
    expect(report).not.toBeNull();
    expect(report.querySelector('[data-history-report-source="public"]')?.getAttribute("data-history-report-outcome")).toBe("succeeded");
    expect(report.querySelector('[data-history-report-source="private"]')?.getAttribute("data-history-report-outcome")).toBe("failed");
    expect(report.querySelector('[data-history-report-source="sidebar"]')?.getAttribute("data-history-report-outcome")).toBe("succeeded");

    // 3. Click single-source Retry on failed private source -> retries ONLY private (never re-runs public)!
    await act(async () => {
      report.querySelector<HTMLButtonElement>('[data-history-retry-source="private"]')!.click();
    });
    await flush(8);

    expect(publicPatch).toHaveBeenCalledTimes(1);
    expect(privatePatch).toHaveBeenCalledTimes(2);
    expect(host.querySelector('[data-testid="uil-history-rollback-report"]')).toBeNull();

    // 4. Cross-scope Copy calls captureTargetBeforeCopy before committing PATCH, storing a v2 snapshot for ios:compact.
    currentPublic = makeComposerSnapshot({
      overrides: [{ scope: WEB_REGULAR, region_id: HEADER_REGION, entries: [{ id: TASKS_ID, visibility: "hidden" }] }],
    });
    await act(async () => root.render(<InterfaceLayoutPage />));
    await flush();
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="uil-copy-scope-trigger"]')!.click();
    });
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-copy-target="ios:compact"]')!.click();
    });
    await loadPages();
    await flush();

    const confirmCopyBtn = document.body.querySelector<HTMLButtonElement>('[data-testid="uil-copy-diff-confirm"]')!;
    expect(confirmCopyBtn).not.toBeNull();
    await act(async () => confirmCopyBtn.click());
    await flush();
    const targetHistory = layoutHistoryStore.getEntries(IOS_COMPACT);
    expect(targetHistory).toHaveLength(1);
    expect(targetHistory[0]?.schemaVersion).toBe(2);
    expect(targetHistory[0]?.reason).toBe("pre_edit");
  });

  it("rolls back optimistic canvas drag preview on 409 conflict and refuses blind retry for conflicted history sources", async () => {
    const authoritative = makeComposerSnapshot({
      overrides: [{ scope: WEB_REGULAR, region_id: HEADER_REGION, entries: [{ id: TASKS_ID, visibility: "hidden" }] }],
    });
    vi.spyOn(client, "usePublicUIPlacements").mockReturnValue(authoritative);
    const patchSpy = vi.spyOn(client, "patchPublicUIPlacements").mockResolvedValue({
      status: "conflict",
      reason: "revision_conflict",
      latest: authoritative,
    });

    await act(async () => root.render(<InterfaceLayoutPage />));
    await act(async () => { await vi.dynamicImportSettled(); });
    await flush();

    const canvas = host.querySelector<HTMLElement>('[data-testid="uil-canvas"]')!;
    const inComposerZone = host.querySelector<HTMLElement>('[data-composer-slot="in-composer"]')!;
    const bottomZone = host.querySelector<HTMLElement>('[data-composer-slot="bottom-bar"]')!;
    const meterWrap = bottomZone.querySelector<HTMLElement>('[data-composer-drop-item="core/composer.context-meter"]')!;

    mockRect(canvas, 0, 0, 1280, 760);
    mockRect(inComposerZone, 500, 620, 420, 36);
    mockRect(bottomZone, 310, 670, 500, 28);
    mockRect(meterWrap, 540, 672, 100, 24);

    // Drag ContextMeter into in-composer -> server returns 409 -> reverts to bottom-bar + shows conflict banner, no UndoToast.
    await act(async () => {
      meterWrap.dispatchEvent(makePointerEvent("pointerdown", { clientX: 560, clientY: 682 }));
      window.dispatchEvent(makePointerEvent("pointermove", { clientX: 560, clientY: 635 }));
      window.dispatchEvent(makePointerEvent("pointerup", { clientX: 560, clientY: 635 }));
    });
    await flush();

    expect(patchSpy).toHaveBeenCalledTimes(1);
    expect(host.querySelector('[data-composer-slot="bottom-bar"] [data-ui-placement="core/composer.context-meter"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="uil-conflict-banner"]')).not.toBeNull();
    expect(document.body.querySelector('[data-testid="uil-undo-toast"]')).toBeNull();

    // History v2 rollback hitting 409 conflict reports "conflict" and omits blind retry button.
    const defaultPayload = captureLayoutHistoryPayload({
      publicSnapshot: makeComposerSnapshot(),
      privateSnapshot: undefined,
      scope: WEB_REGULAR,
      managerId: "m-owner",
      sidebarPrefs: { order: [], shown: [], hidden: [] },
      overviewPrefs: [],
    });
    layoutHistoryStore.captureBeforeAction(WEB_REGULAR, defaultPayload, "before_restore");
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="uil-history-trigger"]')!.click();
    });
    await flush();
    const pop = host.querySelector<HTMLElement>('[data-testid="uil-history-popover"]')!;
    const restoreBtn = pop.querySelector<HTMLButtonElement>("[data-history-restore]")!;
    await act(async () => restoreBtn.click());
    await flush();

    const report = host.querySelector<HTMLElement>('[data-testid="uil-history-rollback-report"]')!;
    expect(report).not.toBeNull();
    expect(report.querySelector('[data-history-report-source="public"]')?.getAttribute("data-history-report-outcome")).toBe("conflict");
    expect(report.querySelector('[data-history-retry-source="public"]')).toBeNull();
  });
});
