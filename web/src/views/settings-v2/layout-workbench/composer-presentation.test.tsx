// @vitest-environment jsdom
// Phase 11-6 regression tests (#28869):
// - Unified "Composer & Status Bar" (`core/composer.actions`) when `ui_placements_entry_presentation_v1` is negotiated
// - Smooth degradation to V1 dual-region UI when Hub lacks `ui_placements_entry_presentation_v1`
// - Four-destination atomic PATCH (in-composer / bottom-bar / more / hidden) with minimal binding adoption & slot retention
// - All 6 server-declared entry variants (context-meter, model, status-quota, status-workspace, status-source, permission-mode)
// - Immediate 1:1 ChatScene preview updates, single-entry & region clear_override resets, and save-failure recovery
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
import { ApiError } from "../../../lib/api";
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
import { WORKBENCH_REGIONS } from "../interface-layout-catalog";
import { layoutHistoryStore } from "../interface-layout-history";
import {
  applyOptimisticPlacementEdits,
  buildEntryDestinationOps,
  buildEntryVariantOps,
  buildResetEntryOps,
  buildResetRegionOps,
  buildScopeResetPlan,
  entryChoicesAt,
  resolveWorkbenchRegion,
} from "../interface-layout-model";
import { InterfaceLayoutPage } from "../InterfaceLayoutPage";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const OWNER = {
  kind: "hub_public" as const,
  hub_scope: "hub-test",
  manager_id: uIPlacementManagerID("m-owner"),
};

const ACTIONS_REGION = uIPlacementRegionID("core/composer.actions");
const STATUS_REGION = uIPlacementRegionID("core/composer.status-bar");
const GLOBAL_SCOPE = uIPlacementScope("global");
const REGULAR_SCOPE = uIPlacementScope("web:regular");
const COMPACT_SCOPE = uIPlacementScope("web:compact");

const SIX_CONTROLS: readonly {
  id: string;
  slot: "in-composer" | "bottom-bar";
  variants: readonly string[];
}[] = [
  { id: "core/composer.context-meter", slot: "bottom-bar", variants: ["bar", "ring", "percent"] },
  { id: "core/composer.model", slot: "in-composer", variants: ["full", "compact"] },
  { id: "core/composer.status-quota", slot: "bottom-bar", variants: ["summary", "percent"] },
  { id: "core/composer.status-workspace", slot: "bottom-bar", variants: ["workspace-branch", "branch", "compact"] },
  { id: "core/composer.status-source", slot: "bottom-bar", variants: ["label", "icon"] },
  { id: "core/composer.permission-mode", slot: "in-composer", variants: ["label", "compact"] },
];

const webEntry = (id: string, visibility: UIPlacementVisibility, extra?: Partial<UIPlacementEntry>): UIPlacementEntry => ({
  id: uIPlacementID(id),
  binding: { hosts: ["web"] },
  visibility,
  ...extra,
});

function makeEntryChoices(): UIPlacementEntryChoices[] {
  const out: UIPlacementEntryChoices[] = [];
  for (const scope of [REGULAR_SCOPE, COMPACT_SCOPE]) {
    for (const control of SIX_CONTROLS) {
      out.push({
        scope,
        region_id: ACTIONS_REGION,
        id: uIPlacementID(control.id),
        slots: [uIPlacementSlotID("in-composer"), uIPlacementSlotID("bottom-bar")],
        variants: control.variants.map((v) => uIPlacementEntryVariantID(v)),
        visibilities: ["pinned", "more", "hidden"],
      });
    }
  }
  return out;
}

function makeUnifiedSnapshot(opts?: {
  adoptedIds?: readonly string[];
  overrides?: UIPlacementBucket[];
  effectiveEntries?: UIPlacementEntry[];
  revision?: string;
}): client.PublicPlacements {
  const adoptedSet = new Set(
    opts?.adoptedIds ?? [
      "core/composer.open-attachments",
      "core/composer.model",
      "module/voice/dictation",
      "core/composer.permission-mode",
      "core/composer.status-source",
      "core/composer.status-workspace",
      "core/composer.status-quota",
    ],
  );
  const allRecommendedGlobal: UIPlacementEntry[] = [
    webEntry("core/composer.open-attachments", "pinned"),
    webEntry("core/composer.model", "pinned"),
    webEntry("module/voice/dictation", "pinned"),
    webEntry("core/composer.context-meter", "pinned"),
    webEntry("core/composer.attach-local", "more"),
    webEntry("core/composer.attach-plan", "more"),
    webEntry("core/composer.reference-file", "more"),
    webEntry("core/composer.reference-session", "more"),
    webEntry("core/composer.reference-skill", "more"),
    webEntry("core/composer.permission-mode", "pinned"),
    webEntry("core/composer.status-source", "pinned"),
    webEntry("core/composer.status-workspace", "pinned"),
    webEntry("core/composer.status-quota", "pinned"),
  ];
  const recDefaults = (scope: ReturnType<typeof uIPlacementScope>): UIPlacementBucket => ({
    scope,
    region_id: ACTIONS_REGION,
    entries: SIX_CONTROLS.map((c) => ({
      id: uIPlacementID(c.id),
      slot: uIPlacementSlotID(c.slot),
      variant: uIPlacementEntryVariantID(c.variants[0]!),
    })),
  });
  const baseEntries = allRecommendedGlobal.filter((e) => adoptedSet.has(e.id));
  const overrides = opts?.overrides ?? [];
  const effectiveEntries =
    opts?.effectiveEntries ??
    baseEntries.map((entry) => {
      const ov = overrides
        .filter((b) => b.region_id === ACTIONS_REGION && b.scope === REGULAR_SCOPE)
        .flatMap((b) => b.entries ?? [])
        .find((e) => e.id === entry.id);
      return { ...entry, ...ov };
    });

  return {
    layout: {
      owner: OWNER,
      revision: uIPlacementRevision(opts?.revision ?? "rev-1"),
      baseline: [{ scope: GLOBAL_SCOPE, region_id: ACTIONS_REGION, entries: baseEntries }],
      overrides,
    },
    recommendation: {
      digest: "digest-unified-v1",
      baseline: [
        { scope: GLOBAL_SCOPE, region_id: ACTIONS_REGION, entries: allRecommendedGlobal },
        recDefaults(REGULAR_SCOPE),
        recDefaults(COMPACT_SCOPE),
      ],
      entry_choices: makeEntryChoices(),
    },
    effective: [
      { scope: REGULAR_SCOPE, region_id: ACTIONS_REGION, entries: effectiveEntries },
      { scope: COMPACT_SCOPE, region_id: ACTIONS_REGION, entries: effectiveEntries },
    ],
  };
}

function makeLegacyV1Snapshot(): client.PublicPlacements {
  const actionsEntries = [
    webEntry("core/composer.open-attachments", "pinned"),
    webEntry("core/composer.model", "pinned"),
    webEntry("core/composer.context-meter", "pinned"),
    webEntry("core/composer.permission-mode", "pinned"),
  ];
  const statusEntries = [
    webEntry("core/composer.status-source", "pinned"),
    webEntry("core/composer.status-workspace", "pinned"),
    webEntry("core/composer.status-quota", "pinned"),
  ];
  return {
    layout: {
      owner: OWNER,
      revision: uIPlacementRevision("rev-v1"),
      baseline: [
        { scope: GLOBAL_SCOPE, region_id: ACTIONS_REGION, entries: actionsEntries },
        { scope: GLOBAL_SCOPE, region_id: STATUS_REGION, entries: statusEntries },
      ],
      overrides: [],
    },
    recommendation: {
      digest: "digest-legacy-v1",
      baseline: [
        { scope: GLOBAL_SCOPE, region_id: ACTIONS_REGION, entries: actionsEntries },
        { scope: GLOBAL_SCOPE, region_id: STATUS_REGION, entries: statusEntries },
      ],
    },
  };
}

async function flush(turns = 2) {
  for (let i = 0; i < turns; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
}

describe("Phase 11-6: Composer slot & entry variant model helpers", () => {
  it("inherits entry_choices leaf-by-leaf across global -> regular -> web:regular and gates on negotiated effective view", () => {
    const base = makeUnifiedSnapshot();
    base.recommendation.entry_choices = [
      {
        scope: GLOBAL_SCOPE,
        region_id: ACTIONS_REGION,
        id: uIPlacementID("core/composer.context-meter"),
        slots: [uIPlacementSlotID("in-composer"), uIPlacementSlotID("bottom-bar")],
        variants: [uIPlacementEntryVariantID("bar"), uIPlacementEntryVariantID("ring")],
        visibilities: ["pinned", "more", "hidden"],
      },
      {
        scope: uIPlacementScope("regular"),
        region_id: ACTIONS_REGION,
        id: uIPlacementID("core/composer.context-meter"),
        variants: [uIPlacementEntryVariantID("bar"), uIPlacementEntryVariantID("ring"), uIPlacementEntryVariantID("percent")],
      },
      {
        scope: REGULAR_SCOPE,
        region_id: ACTIONS_REGION,
        id: uIPlacementID("core/composer.context-meter"),
        slots: [],
      },
    ];
    const resolved = entryChoicesAt(base, ACTIONS_REGION, REGULAR_SCOPE).get("core/composer.context-meter");
    // Explicit empty array closes slots; omitted variants/visibilities inherit from regular/global.
    expect(resolved?.slots).toEqual([]);
    expect(resolved?.variants).toEqual(["bar", "ring", "percent"]);
    expect(resolved?.visibilities).toEqual(["pinned", "more", "hidden"]);

    // Legacy V1 snapshot (no effective field) exposes zero entry choices.
    const legacy = { ...base, effective: undefined };
    expect(entryChoicesAt(legacy, ACTIONS_REGION, REGULAR_SCOPE).size).toBe(0);
  });

  it("constructs minimal atomic PATCH batches for all four destinations without clearing slot on more/hidden", () => {
    const snap = makeUnifiedSnapshot({
      adoptedIds: ["core/composer.model", "core/composer.status-workspace"],
    });
    const actionsDef = WORKBENCH_REGIONS.find((r) => r.id === ACTIONS_REGION)!;
    const region = resolveWorkbenchRegion(actionsDef, snap, REGULAR_SCOPE, "regular");

    // 1. Unadopted ContextMeter -> in-composer: adopts ONLY context-meter binding + set_slot(in-composer).
    const meter = region.items.find((e) => e.item.id === "core/composer.context-meter")!;
    expect(meter.source).toBe("adoptable");
    expect(meter.slot).toBe("bottom-bar");
    expect(meter.variant).toBe("bar");
    const moveMeterOps = buildEntryDestinationOps(snap, ACTIONS_REGION, meter, "in-composer", REGULAR_SCOPE);
    expect(moveMeterOps).toEqual([
      {
        op: "adopt_recommendation",
        revision: "rev-1",
        recommendation_digest: "digest-unified-v1",
        confirmed: [{ target: { region_id: ACTIONS_REGION, id: "core/composer.context-meter" }, leaf: "binding" }],
      },
      {
        op: "set_slot",
        target: { region_id: ACTIONS_REGION, id: "core/composer.context-meter" },
        slot: "in-composer",
      },
    ]);

    // 2. Unadopted ContextMeter -> ring variant: adopts ONLY context-meter binding + set_entry_variant(ring).
    const ringOps = buildEntryVariantOps(snap, ACTIONS_REGION, meter, "ring");
    expect(ringOps).toEqual([
      {
        op: "adopt_recommendation",
        revision: "rev-1",
        recommendation_digest: "digest-unified-v1",
        confirmed: [{ target: { region_id: ACTIONS_REGION, id: "core/composer.context-meter" }, leaf: "binding" }],
      },
      {
        op: "set_entry_variant",
        target: { region_id: ACTIONS_REGION, id: "core/composer.context-meter" },
        variant: "ring",
      },
    ]);

    // 3. Live workspace moved to in-composer, then tucked into more / hidden -> NEVER clears slot.
    const workspaceInComposer = applyOptimisticPlacementEdits(snap, REGULAR_SCOPE, [
      { op: "set_slot", target: { region_id: ACTIONS_REGION, id: uIPlacementID("core/composer.status-workspace") }, slot: uIPlacementSlotID("in-composer") },
    ]);
    const resolvedMoved = resolveWorkbenchRegion(actionsDef, workspaceInComposer, REGULAR_SCOPE, "regular");
    const ws = resolvedMoved.items.find((e) => e.item.id === "core/composer.status-workspace")!;
    expect(ws.slot).toBe("in-composer");

    const tuckOps = buildEntryDestinationOps(workspaceInComposer, ACTIONS_REGION, ws, "more", REGULAR_SCOPE);
    expect(tuckOps).toEqual([
      { op: "set_visibility", target: { region_id: ACTIONS_REGION, id: "core/composer.status-workspace" }, visibility: "more" },
    ]);

    const tuckedSnap = applyOptimisticPlacementEdits(workspaceInComposer, REGULAR_SCOPE, tuckOps);
    const wsTucked = resolveWorkbenchRegion(actionsDef, tuckedSnap, REGULAR_SCOPE, "regular").items.find(
      (e) => e.item.id === "core/composer.status-workspace",
    )!;
    expect(wsTucked.visibility).toBe("more");
    expect(wsTucked.slot).toBe("in-composer");

    const hideOps = buildEntryDestinationOps(tuckedSnap, ACTIONS_REGION, wsTucked, "hidden", REGULAR_SCOPE);
    expect(hideOps).toEqual([
      { op: "set_visibility", target: { region_id: ACTIONS_REGION, id: "core/composer.status-workspace" }, visibility: "hidden" },
    ]);
    const hiddenSnap = applyOptimisticPlacementEdits(tuckedSnap, REGULAR_SCOPE, hideOps);
    const wsHidden = resolveWorkbenchRegion(actionsDef, hiddenSnap, REGULAR_SCOPE, "regular").items.find(
      (e) => e.item.id === "core/composer.status-workspace",
    )!;
    expect(wsHidden.visibility).toBe("hidden");
    expect(wsHidden.slot).toBe("in-composer");

    // Returning from hidden -> bottom-bar emits [set_visibility(pinned), set_slot(bottom-bar)] atomically.
    const returnBottomOps = buildEntryDestinationOps(hiddenSnap, ACTIONS_REGION, wsHidden, "bottom-bar", REGULAR_SCOPE);
    expect(returnBottomOps).toEqual([
      { op: "set_visibility", target: { region_id: ACTIONS_REGION, id: "core/composer.status-workspace" }, visibility: "pinned" },
      { op: "set_slot", target: { region_id: ACTIONS_REGION, id: "core/composer.status-workspace" }, slot: "bottom-bar" },
    ]);
  });

  it("clears slot and entry_variant overrides on single-entry reset, region reset, and Restore All while keeping unknown leaves untouched", () => {
    const snap = makeUnifiedSnapshot({
      adoptedIds: [
        "core/composer.context-meter",
        "core/composer.status-workspace",
        "core/composer.model",
      ],
      overrides: [
        {
          scope: REGULAR_SCOPE,
          region_id: ACTIONS_REGION,
          entries: [
            {
              id: uIPlacementID("core/composer.context-meter"),
              visibility: "more",
              slot: uIPlacementSlotID("in-composer"),
              variant: uIPlacementEntryVariantID("ring"),
            },
            {
              id: uIPlacementID("core/composer.status-workspace"),
              slot: uIPlacementSlotID("in-composer"),
              variant: uIPlacementEntryVariantID("branch"),
            },
            {
              id: uIPlacementID("core/composer.model"),
              slot: uIPlacementSlotID("future-dock"),
              variant: uIPlacementEntryVariantID("future-style"),
            },
          ],
        },
      ],
    });

    const entryReset = buildResetEntryOps(
      ACTIONS_REGION,
      uIPlacementID("core/composer.context-meter"),
      snap,
      REGULAR_SCOPE,
    );
    expect(entryReset).toEqual([
      { op: "clear_override", target: { region_id: ACTIONS_REGION, id: "core/composer.context-meter" }, leaf: "visibility" },
      { op: "clear_override", target: { region_id: ACTIONS_REGION, id: "core/composer.context-meter" }, leaf: "slot" },
      { op: "clear_override", target: { region_id: ACTIONS_REGION, id: "core/composer.context-meter" }, leaf: "entry_variant" },
    ]);

    // Unknown slot/variant on model must NOT produce invalid clear_override ops.
    expect(buildResetEntryOps(ACTIONS_REGION, uIPlacementID("core/composer.model"), snap, REGULAR_SCOPE)).toEqual([]);

    const resolvedActions = resolveWorkbenchRegion(
      WORKBENCH_REGIONS.find((r) => r.id === ACTIONS_REGION)!,
      snap,
      REGULAR_SCOPE,
      "regular",
    );
    const recognized = new Set(resolvedActions.region.items.filter((i) => !i.hostProtected).map((i) => i.id as string));
    const regionReset = buildResetRegionOps(ACTIONS_REGION, snap, REGULAR_SCOPE, recognized);
    expect(regionReset).toEqual([
      ...entryReset,
      { op: "clear_override", target: { region_id: ACTIONS_REGION, id: "core/composer.status-workspace" }, leaf: "slot" },
      { op: "clear_override", target: { region_id: ACTIONS_REGION, id: "core/composer.status-workspace" }, leaf: "entry_variant" },
    ]);

    // Restore All plan using resolved regions includes merged status-workspace overrides.
    const plan = buildScopeResetPlan({
      regions: WORKBENCH_REGIONS.map((r) => resolveWorkbenchRegion(r, snap, REGULAR_SCOPE, "regular").region),
      publicSnapshot: snap,
      canWritePublic: true,
      privateSnapshot: undefined,
      canWritePrivate: false,
      privateItemIds: [],
      scope: REGULAR_SCOPE,
      sidebarCustomized: false,
      overviewCustomized: false,
    });
    expect(plan.publicRegionCount).toBe(1);
    expect(plan.publicOps).toEqual(regionReset);
  });
});

describe("Phase 11-6: Workbench UI end-to-end interactions", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeAll(async () => {
    await initI18n("en");
    // Warm lazy ChatScene chunk once so individual UI tests stay fast and deterministic.
    await import("./preview/scenes/ChatScene");
  });

  beforeEach(() => {
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
    vi.spyOn(client, "usePrivateUIPlacements").mockReturnValue(undefined);
    vi.spyOn(client, "usePrivateUIPlacementsReadOnly").mockReturnValue("not_ready");
    vi.spyOn(client, "usePublicUIPlacementsReadOnly").mockReturnValue(undefined);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    layoutHistoryStore.clearScope(REGULAR_SCOPE);
    layoutHistoryStore.clearScope(COMPACT_SCOPE);
    vi.restoreAllMocks();
  });

  it("unifies Composer & Status Bar, updates ChatScene immediately on 4-destination & all 6 variant switches, and resets cleanly", async () => {
    let currentSnap = makeUnifiedSnapshot({
      adoptedIds: [
        "core/composer.open-attachments",
        "core/composer.model",
        "core/composer.permission-mode",
        "core/composer.status-source",
        "core/composer.status-workspace",
        "core/composer.status-quota",
      ],
    });
    const usePublic = vi.spyOn(client, "usePublicUIPlacements").mockImplementation(() => currentSnap);
    const patchSpy = vi.spyOn(client, "patchPublicUIPlacements").mockImplementation(async ({ operations }) => {
      currentSnap = {
        ...applyOptimisticPlacementEdits(currentSnap, REGULAR_SCOPE, operations),
        layout: {
          ...applyOptimisticPlacementEdits(currentSnap, REGULAR_SCOPE, operations).layout,
          revision: uIPlacementRevision(`rev-${patchSpy.mock.calls.length + 1}`),
        },
      };
      return { status: "saved", revision: currentSnap.layout.revision };
    });

    await act(async () => {
      root.render(<InterfaceLayoutPage />);
    });
    await act(async () => {
      await vi.dynamicImportSettled();
    });
    await flush(2);

    // 1. Unified Feed hides redundant core/composer.status-bar card and shows Composer & Status Bar.
    expect(host.querySelector('[data-feed-slot="core/composer.status-bar"]')).toBeNull();
    const composerCard = host.querySelector<HTMLElement>('[data-feed-slot="core/composer.actions"]')!;
    expect(composerCard).not.toBeNull();
    expect(composerCard.textContent).toContain("Composer & Status Bar");

    // Locate menu also omits core/composer.status-bar in unified mode.
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="uil-locate-trigger"]')!.click();
    });
    await flush(2);
    expect(host.querySelector('[data-locate-slot="core/composer.status-bar"]')).toBeNull();
    expect(host.querySelector('[data-locate-slot="core/composer.actions"]')).not.toBeNull();

    // 2. Click ContextMeter directly on ChatScene canvas -> opens rich FloatBar with 4 destinations + Bar/Ring/Percent.
    const bottomSlotBefore = host.querySelector<HTMLElement>('[data-composer-slot="bottom-bar"]')!;
    const meterBtn = bottomSlotBefore.querySelector<HTMLElement>('[data-ui-placement="core/composer.context-meter"]')!;
    expect(meterBtn).not.toBeNull();
    expect(meterBtn.getAttribute("data-context-variant")).toBe("bar");

    await act(async () => {
      meterBtn.click();
    });
    await flush(2);

    const floatBar = document.body.querySelector<HTMLElement>('[data-uil-float-rich="true"]')!;
    expect(floatBar).not.toBeNull();
    expect(floatBar.querySelector('[data-popover-dest="in-composer"]')).not.toBeNull();
    expect(floatBar.querySelector('[data-popover-dest="bottom-bar"]')?.getAttribute("aria-pressed")).toBe("true");
    expect(floatBar.querySelector('[data-popover-dest="more"]')).not.toBeNull();
    expect(floatBar.querySelector('[data-popover-dest="hidden"]')).not.toBeNull();
    expect(floatBar.querySelector('[data-popover-entry-variant="bar"]')?.getAttribute("aria-pressed")).toBe("true");
    expect(floatBar.querySelector('[data-popover-entry-variant="ring"]')).not.toBeNull();
    expect(floatBar.querySelector('[data-popover-entry-variant="percent"]')).not.toBeNull();

    // 3. Click "Composer row" on unadopted ContextMeter -> single atomic PATCH [adopt_recommendation(context-meter), set_slot(in-composer)].
    await act(async () => {
      floatBar.querySelector<HTMLButtonElement>('[data-popover-dest="in-composer"]')!.click();
    });
    await flush(4);
    expect(patchSpy).toHaveBeenCalledTimes(1);
    expect(patchSpy.mock.calls[0][0].operations).toEqual([
      {
        op: "adopt_recommendation",
        revision: "rev-1",
        recommendation_digest: "digest-unified-v1",
        confirmed: [{ target: { region_id: ACTIONS_REGION, id: "core/composer.context-meter" }, leaf: "binding" }],
      },
      {
        op: "set_slot",
        target: { region_id: ACTIONS_REGION, id: "core/composer.context-meter" },
        slot: "in-composer",
      },
    ]);
    // Canvas IMMEDIATELY reflects ContextMeter inside in-composer slot!
    const inBoxSlot = host.querySelector<HTMLElement>('[data-composer-slot="in-composer"]')!;
    expect(inBoxSlot.querySelector('[data-ui-placement="core/composer.context-meter"]')).not.toBeNull();

    // 4. Switch ContextMeter to Ring, then Percent from FloatBar -> immediate canvas update!
    await act(async () => {
      document.body.querySelector<HTMLButtonElement>('[data-popover-entry-variant="ring"]')!.click();
    });
    await flush(4);
    expect(
      host.querySelector('[data-composer-slot="in-composer"] [data-ui-placement="core/composer.context-meter"]')
        ?.getAttribute("data-context-variant"),
    ).toBe("ring");

    await act(async () => {
      document.body.querySelector<HTMLButtonElement>('[data-popover-entry-variant="percent"]')!.click();
    });
    await flush(4);
    expect(
      host.querySelector('[data-composer-slot="in-composer"] [data-ui-placement="core/composer.context-meter"]')
        ?.getAttribute("data-context-variant"),
    ).toBe("percent");

    // 5. Reset ContextMeter via single-entry Reset button in FloatBar -> emits clear_override(slot, entry_variant).
    await act(async () => {
      document.body.querySelector<HTMLButtonElement>('[data-popover-reset-entry="core/composer.context-meter"]')!.click();
    });
    await flush(4);
    const resetOps = patchSpy.mock.calls.at(-1)![0].operations;
    expect(resetOps).toEqual([
      { op: "clear_override", target: { region_id: ACTIONS_REGION, id: "core/composer.context-meter" }, leaf: "slot" },
      { op: "clear_override", target: { region_id: ACTIONS_REGION, id: "core/composer.context-meter" }, leaf: "entry_variant" },
    ]);
    expect(
      host.querySelector('[data-composer-slot="bottom-bar"] [data-ui-placement="core/composer.context-meter"]')
        ?.getAttribute("data-context-variant"),
    ).toBe("bar");

    // 6. Verify all 5 other controls expose exact server variants in RegionEditorBody and update preview live.
    const variantChecks: readonly [string, string][] = [
      ["core/composer.model", "compact"],
      ["core/composer.status-quota", "percent"],
      ["core/composer.status-workspace", "branch"],
      ["core/composer.status-source", "icon"],
      ["core/composer.permission-mode", "compact"],
    ];
    for (const [entryId, nextVariant] of variantChecks) {
      const btn = composerCard.querySelector<HTMLButtonElement>(`[data-entry-variant-btn="${entryId}:${nextVariant}"]`);
      expect(btn).not.toBeNull();
      await act(async () => {
        btn!.click();
      });
      await flush(3);
      expect(patchSpy.mock.calls.at(-1)![0].operations).toEqual([
        { op: "set_entry_variant", target: { region_id: ACTIONS_REGION, id: entryId }, variant: nextVariant },
      ]);
    }
    expect(usePublic).toHaveBeenCalled();
  }, 15_000);

  it("reverts optimistic preview and shows a clear error banner when PATCH fails", async () => {
    const authoritative = makeUnifiedSnapshot({
      adoptedIds: ["core/composer.context-meter", "core/composer.model"],
    });
    vi.spyOn(client, "usePublicUIPlacements").mockReturnValue(authoritative);

    let rejectPatch!: (err: unknown) => void;
    const pendingPatch = new Promise<client.PublicPlacementPatchResult>((_, reject) => {
      rejectPatch = reject;
    });
    vi.spyOn(client, "patchPublicUIPlacements").mockReturnValueOnce(pendingPatch);

    await act(async () => {
      root.render(<InterfaceLayoutPage />);
    });
    await act(async () => {
      await vi.dynamicImportSettled();
    });
    await flush(2);

    const meterInBottom = host.querySelector<HTMLElement>(
      '[data-composer-slot="bottom-bar"] [data-ui-placement="core/composer.context-meter"]',
    )!;
    expect(meterInBottom).not.toBeNull();

    // Click ContextMeter -> click Composer row (triggers immediate optimistic move while PATCH is in flight).
    await act(async () => meterInBottom.click());
    await flush(2);
    await act(async () => {
      document.body.querySelector<HTMLButtonElement>('[data-popover-dest="in-composer"]')!.click();
    });
    await flush(1);

    // While in-flight, ChatScene immediately reflects the optimistic move.
    expect(
      host.querySelector('[data-composer-slot="in-composer"] [data-ui-placement="core/composer.context-meter"]'),
    ).not.toBeNull();

    // Simulate server error -> optimistic preview reverts cleanly, error banner displays, controls re-enable.
    await act(async () => {
      rejectPatch(new ApiError(500, "internal error", {}));
    });
    await flush(4);

    expect(
      host.querySelector('[data-composer-slot="bottom-bar"] [data-ui-placement="core/composer.context-meter"]'),
    ).not.toBeNull();
    expect(
      host.querySelector('[data-composer-slot="in-composer"] [data-ui-placement="core/composer.context-meter"]'),
    ).toBeNull();
    const banner = host.querySelector<HTMLElement>('[data-testid="uil-conflict-banner"]');
    expect(banner).not.toBeNull();
    expect(banner?.textContent).toContain("Could not save your layout change");

    // Buttons are NOT stuck disabled after failure.
    const destBtn = host.querySelector<HTMLButtonElement>(
      '[data-dest-btn="core/composer.context-meter:in-composer"]',
    )!;
    expect(destBtn.disabled).toBe(false);
  });

  it("degrades smoothly on legacy V1 Hub without ui_placements_entry_presentation_v1 (keeps dual regions, zero slot/variant controls)", async () => {
    vi.spyOn(client, "usePublicUIPlacements").mockReturnValue(makeLegacyV1Snapshot());

    await act(async () => {
      root.render(<InterfaceLayoutPage />);
    });
    await act(async () => {
      await vi.dynamicImportSettled();
    });
    await flush(2);

    // Both legacy cards remain visible in Feed.
    expect(host.querySelector('[data-feed-slot="core/composer.actions"]')).not.toBeNull();
    expect(host.querySelector('[data-feed-slot="core/composer.status-bar"]')).not.toBeNull();
    expect(host.querySelector('[data-feed-slot="core/composer.actions"]')?.textContent).toContain("Composer Bar");

    // Zero destination or entry-variant controls anywhere in Feed.
    expect(host.querySelector("[data-dest-btn]")).toBeNull();
    expect(host.querySelector("[data-entry-variant-btn]")).toBeNull();

    // Clicking ContextMeter opens classic 36px FloatBar without rich destination/variant buttons.
    const meter = host.querySelector<HTMLElement>('[data-ui-placement="core/composer.context-meter"]')!;
    await act(async () => meter.click());
    await flush(2);
    const bar = document.body.querySelector<HTMLElement>('[data-testid="uil-quick-popover"]')!;
    expect(bar).not.toBeNull();
    expect(bar.getAttribute("data-uil-float-rich")).toBeNull();
    expect(bar.querySelector("[data-popover-dest]")).toBeNull();
    expect(bar.querySelector("[data-popover-entry-variant]")).toBeNull();
    expect(bar.querySelector('[data-popover-vis="pinned"]')).not.toBeNull();
  });
});
