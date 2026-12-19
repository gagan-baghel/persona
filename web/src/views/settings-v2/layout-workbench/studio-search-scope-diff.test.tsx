// @vitest-environment jsdom
// Regression tests for #28869 Phase 12-1 / 12-4 / 12-5:
// - Control/page/extension/hidden global search & locate without scope mutation
// - Explicit separation of previewViewport / previewHost from editingScope
// - Pure leaf-by-leaf cross-scope diff planner + lazy CopyDiffDialog confirmation
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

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
import * as extSlots from "../../../lib/extension-slots";
import { loadPages } from "../../../lib/lazy-page";
import { resetHiddenNavPages, resetSidebarRowDisplay, setNavPageHidden, setSidebarRowDisplayOption } from "../../../lib/sidebar-display";
import { resetSidebarPrefs } from "../../../lib/sidebar-pages";
import * as client from "../../../lib/ui-placements-client";
import {
  uIPlacementEntryVariantID,
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRegionID,
  uIPlacementRevision,
  uIPlacementScope,
  uIPlacementSlotID,
  uIPlacementVariantID,
  type UIPlacementBucket,
} from "../../../lib/ui-placements-wire";
import { InterfaceLayoutPage } from "../InterfaceLayoutPage";
import { layoutHistoryStore } from "../interface-layout-history";
import { createWorkbenchProjection } from "./projection";
import { planCopyScopeDiff } from "./scope-diff";

vi.mock("../interface-layout-history", async (importOriginal) => {
  const history = await importOriginal<typeof import("../interface-layout-history")>();
  return { ...history, layoutHistoryStore: history.createLayoutHistoryStore({ storage: null }) };
});

const HEADER_REGION = uIPlacementRegionID("core/conversation.header");
const COMPOSER_REGION = uIPlacementRegionID("core/composer.actions");
const CHROME_REGION = uIPlacementRegionID("core/conversation.chrome");
const TASKS_ID = uIPlacementID("core/conversation.tasks");
const SHARE_ID = uIPlacementID("core/conversation.share");
const CONTEXT_ID = uIPlacementID("core/composer.context-meter");
const MODEL_ID = uIPlacementID("core/composer.model");
const WORKSPACE_ID = uIPlacementID("core/composer.status-workspace");
const QUOTA_ID = uIPlacementID("core/composer.status-quota");
const ATTACH_ID = uIPlacementID("core/composer.open-attachments");
const PERMISSION_ID = uIPlacementID("core/composer.permission-mode");
const NAV_RAIL_ID = uIPlacementID("core/conversation.nav-rail");

const GLOBAL = uIPlacementScope("global");
const WEB_REGULAR = uIPlacementScope("web:regular");
const WEB_COMPACT = uIPlacementScope("web:compact");
const IOS_COMPACT = uIPlacementScope("ios:compact");

function makeStudioSnapshot(): client.PublicPlacements {
  const headerBase: UIPlacementBucket = {
    region_id: HEADER_REGION,
    scope: GLOBAL,
    variant: uIPlacementVariantID("default"),
    entries: [
      { id: TASKS_ID, visibility: "pinned", binding: { hosts: ["web", "ios", "android", "harmony"] } },
      { id: SHARE_ID, visibility: "more", binding: { hosts: ["web", "ios"] } },
    ],
  };

  const composerBase: UIPlacementBucket = {
    region_id: COMPOSER_REGION,
    scope: GLOBAL,
    entries: [
      { id: ATTACH_ID, visibility: "pinned", binding: { hosts: ["web", "ios", "android", "harmony"] } },
      {
        id: MODEL_ID,
        visibility: "pinned",
        slot: uIPlacementSlotID("in-composer"),
        variant: uIPlacementEntryVariantID("full"),
        binding: { hosts: ["web", "ios", "android", "harmony"] },
      },
      {
        id: PERMISSION_ID,
        visibility: "pinned",
        slot: uIPlacementSlotID("in-composer"),
        binding: { hosts: ["web"] },
      },
      {
        id: CONTEXT_ID,
        visibility: "pinned",
        slot: uIPlacementSlotID("bottom-bar"),
        variant: uIPlacementEntryVariantID("bar"),
        binding: { hosts: ["web"] },
      },
      {
        id: WORKSPACE_ID,
        visibility: "pinned",
        slot: uIPlacementSlotID("bottom-bar"),
        binding: { hosts: ["web"] },
      },
      {
        id: QUOTA_ID,
        visibility: "pinned",
        slot: uIPlacementSlotID("bottom-bar"),
        binding: { hosts: ["web"] },
      },
    ],
  };

  const chromeBase: UIPlacementBucket = {
    region_id: CHROME_REGION,
    scope: WEB_REGULAR,
    entries: [{ id: NAV_RAIL_ID, visibility: "pinned", binding: { hosts: ["web"] } }],
  };

  const webRegularComposerEffective: UIPlacementBucket = {
    region_id: COMPOSER_REGION,
    scope: WEB_REGULAR,
    entries: [
      { id: ATTACH_ID, visibility: "pinned", binding: { hosts: ["web", "ios", "android", "harmony"] } },
      {
        id: MODEL_ID,
        visibility: "pinned",
        slot: uIPlacementSlotID("bottom-bar"),
        variant: uIPlacementEntryVariantID("compact"),
        binding: { hosts: ["web", "ios", "android", "harmony"] },
      },
      {
        id: PERMISSION_ID,
        visibility: "pinned",
        slot: uIPlacementSlotID("in-composer"),
        binding: { hosts: ["web"] },
      },
      {
        id: CONTEXT_ID,
        visibility: "pinned",
        slot: uIPlacementSlotID("in-composer"),
        variant: uIPlacementEntryVariantID("ring"),
        binding: { hosts: ["web"] },
      },
      {
        id: WORKSPACE_ID,
        visibility: "pinned",
        slot: uIPlacementSlotID("bottom-bar"),
        binding: { hosts: ["web"] },
      },
      {
        id: QUOTA_ID,
        visibility: "pinned",
        slot: uIPlacementSlotID("bottom-bar"),
        binding: { hosts: ["web"] },
      },
    ],
  };

  const webRegularHeaderEffective: UIPlacementBucket = {
    region_id: HEADER_REGION,
    scope: WEB_REGULAR,
    variant: uIPlacementVariantID("status"),
    entries: [
      { id: TASKS_ID, visibility: "hidden", binding: { hosts: ["web", "ios", "android", "harmony"] } },
      { id: SHARE_ID, visibility: "pinned", binding: { hosts: ["web", "ios"] } },
    ],
  };

  const iosCompactHeaderEffective: UIPlacementBucket = {
    region_id: HEADER_REGION,
    scope: IOS_COMPACT,
    variant: uIPlacementVariantID("default"),
    entries: [
      { id: TASKS_ID, visibility: "more", binding: { hosts: ["web", "ios", "android", "harmony"] } },
      { id: SHARE_ID, visibility: "more", binding: { hosts: ["web", "ios"] } },
    ],
  };

  const iosCompactComposerEffective: UIPlacementBucket = {
    region_id: COMPOSER_REGION,
    scope: IOS_COMPACT,
    entries: [
      { id: ATTACH_ID, visibility: "pinned", binding: { hosts: ["web", "ios", "android", "harmony"] } },
      {
        id: MODEL_ID,
        visibility: "pinned",
        variant: uIPlacementEntryVariantID("full"),
        binding: { hosts: ["web", "ios", "android", "harmony"] },
      },
    ],
  };

  const webCompactHeaderEffective: UIPlacementBucket = {
    region_id: HEADER_REGION,
    scope: WEB_COMPACT,
    variant: uIPlacementVariantID("default"),
    entries: [
      { id: TASKS_ID, visibility: "pinned", binding: { hosts: ["web", "ios", "android", "harmony"] } },
      { id: SHARE_ID, visibility: "more", binding: { hosts: ["web", "ios"] } },
    ],
  };

  const webCompactComposerEffective: UIPlacementBucket = {
    region_id: COMPOSER_REGION,
    scope: WEB_COMPACT,
    entries: composerBase.entries,
  };

  return {
    layout: {
      owner: { kind: "hub_public", hub_scope: "test", manager_id: uIPlacementManagerID("owner") },
      revision: uIPlacementRevision("rev-10"),
      baseline: [headerBase, composerBase, chromeBase],
      overrides: [
        {
          region_id: HEADER_REGION,
          scope: WEB_REGULAR,
          variant: uIPlacementVariantID("status"),
          entries: [
            { id: TASKS_ID, visibility: "hidden" },
            { id: SHARE_ID, visibility: "pinned" },
          ],
        },
        {
          region_id: COMPOSER_REGION,
          scope: WEB_REGULAR,
          entries: [
            { id: MODEL_ID, slot: uIPlacementSlotID("bottom-bar"), variant: uIPlacementEntryVariantID("compact") },
            { id: CONTEXT_ID, slot: uIPlacementSlotID("in-composer"), variant: uIPlacementEntryVariantID("ring") },
          ],
        },
        {
          region_id: HEADER_REGION,
          scope: IOS_COMPACT,
          entries: [{ id: TASKS_ID, visibility: "more" }],
        },
      ],
    },
    recommendation: {
      digest: "studio-digest",
      baseline: [headerBase, composerBase, chromeBase],
      variant_choices: [
        {
          scope: WEB_REGULAR,
          region_id: HEADER_REGION,
          variants: [uIPlacementVariantID("default"), uIPlacementVariantID("compact"), uIPlacementVariantID("status")],
        },
        {
          scope: IOS_COMPACT,
          region_id: HEADER_REGION,
          variants: [uIPlacementVariantID("default")],
        },
      ],
      entry_choices: [
        {
          scope: WEB_REGULAR,
          region_id: COMPOSER_REGION,
          id: CONTEXT_ID,
          slots: [uIPlacementSlotID("in-composer"), uIPlacementSlotID("bottom-bar")],
          variants: [
            uIPlacementEntryVariantID("bar"),
            uIPlacementEntryVariantID("ring"),
            uIPlacementEntryVariantID("percent"),
          ],
          visibilities: ["pinned", "more", "hidden"],
        },
        {
          scope: WEB_REGULAR,
          region_id: COMPOSER_REGION,
          id: MODEL_ID,
          slots: [uIPlacementSlotID("in-composer"), uIPlacementSlotID("bottom-bar")],
          variants: [uIPlacementEntryVariantID("full"), uIPlacementEntryVariantID("compact")],
          visibilities: ["pinned", "more", "hidden"],
        },
        {
          // Matches PR #30349: iOS declares full/compact variants for model, no bottom-bar slot.
          scope: IOS_COMPACT,
          region_id: COMPOSER_REGION,
          id: MODEL_ID,
          variants: [uIPlacementEntryVariantID("full"), uIPlacementEntryVariantID("compact")],
          visibilities: ["pinned", "more", "hidden"],
        },
      ],
    },
    effective: [
      webRegularHeaderEffective,
      webRegularComposerEffective,
      chromeBase,
      iosCompactHeaderEffective,
      iosCompactComposerEffective,
      webCompactHeaderEffective,
      webCompactComposerEffective,
    ],
  };
}

async function flush() {
  for (let i = 0; i < 6; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
}

describe("scope-diff pure cross-scope planner (#28869 Phase 12-5)", () => {
  it("classifies syncable, unsupported, native-style, and target-customized items leaf-by-leaf", () => {
    const snap = makeStudioSnapshot();
    const resolved = createWorkbenchProjection(snap)(WEB_REGULAR, "regular");
    const plan = planCopyScopeDiff(snap, resolved, WEB_REGULAR, IOS_COMPACT);

    // Syncable operations:
    // - header: tasks visibility (more -> hidden), share visibility (more -> pinned)
    // - composer: model entry_variant (full -> compact)
    expect(plan.operations).toEqual([
      { op: "set_visibility", target: { region_id: HEADER_REGION, id: TASKS_ID }, visibility: "hidden" },
      { op: "set_visibility", target: { region_id: HEADER_REGION, id: SHARE_ID }, visibility: "pinned" },
      { op: "set_entry_variant", target: { region_id: COMPOSER_REGION, id: MODEL_ID }, variant: "compact" },
    ]);
    expect(plan.counts.syncable).toBe(3);

    // Unsupported on iOS: Web-only composer controls (permission, context-meter, workspace, quota) + chrome nav-rail
    expect(plan.counts.unsupported).toBe(5);
    expect(plan.items.unsupported.map((i) => i.entryId)).toContain(CONTEXT_ID);
    expect(plan.items.unsupported.map((i) => i.entryId)).toContain(NAV_RAIL_ID);
    // Zero ops generated for unsupported Web-only entries
    expect(plan.operations.some((op) => "target" in op && op.target.id === CONTEXT_ID)).toBe(false);

    // Native style on iOS: header "status" region variant + composer model "bottom-bar" slot
    expect(plan.counts.nativeStyle).toBe(2);
    expect(plan.items.nativeStyle.map((i) => `${i.regionId}:${i.entryId ?? ""}:${i.leaf}`)).toEqual([
      `${HEADER_REGION}::variant`,
      `${COMPOSER_REGION}:${MODEL_ID}:slot`,
    ]);

    // Target already had an explicit override on header tasks visibility in ios:compact
    expect(plan.counts.targetCustomized).toBe(1);
    expect(plan.items.targetCustomized[0]?.entryId).toBe(TASKS_ID);
    expect(plan.exceedsBatchLimit).toBe(false);
  });

  it("returns an empty plan when source and target scopes are identical", () => {
    const snap = makeStudioSnapshot();
    const resolved = createWorkbenchProjection(snap)(WEB_REGULAR, "regular");
    const plan = planCopyScopeDiff(snap, resolved, WEB_REGULAR, WEB_REGULAR);
    expect(plan.operations).toEqual([]);
    expect(plan.counts).toEqual({ syncable: 0, unsupported: 0, nativeStyle: 0, targetCustomized: 0 });
  });
});

describe("Web Studio search, scope separation & copy diff dialog (#28869 Phase 12-1/4/5)", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(async () => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    await initI18n("en");
    vi.spyOn(client, "usePublicUIPlacements").mockReturnValue(makeStudioSnapshot());
    vi.spyOn(client, "usePublicUIPlacementsReadOnly").mockReturnValue(undefined);
    vi.spyOn(client, "usePrivateUIPlacements").mockReturnValue(undefined);
    vi.spyOn(client, "usePrivateUIPlacementsReadOnly").mockReturnValue("not_ready");
    vi.spyOn(extSlots, "useLoadedExtensionSlot").mockReturnValue([
      {
        extension: "steam-ext",
        id: "library",
        title: "Steam Library",
        icon: "grid",
        slot: "nav_page",
      } as never,
    ]);
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    resetSidebarPrefs();
    resetHiddenNavPages();
    resetSidebarRowDisplay();
    layoutHistoryStore.clearScope(WEB_REGULAR);
    layoutHistoryStore.clearScope(WEB_COMPACT);
    layoutHistoryStore.clearScope(IOS_COMPACT);
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it("decouples previewViewport and previewHost from editingScope with explicit one-click switch (12.4)", async () => {
    const patchSpy = vi
      .spyOn(client, "patchPublicUIPlacements")
      .mockResolvedValue({ status: "saved", revision: uIPlacementRevision("rev-11") });

    await act(async () => root.render(<InterfaceLayoutPage />));
    await flush();

    // Initial state: editing Web Desktop / preview Web Desktop, no mismatch
    expect(host.querySelector('[data-testid="uil-editing-scope-badge"]')?.textContent).toContain("Web Desktop");
    expect(host.querySelector('[data-testid="uil-preview-target-badge"]')?.textContent).toContain("Web Desktop");
    expect(host.querySelector('[data-testid="uil-scope-mismatch-notice"]')).toBeNull();

    // Switch preview viewport to Phone -> editingScope stays Web Desktop
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-form-btn="compact"]')!.click();
    });
    await flush();

    expect(host.querySelector<HTMLElement>('[data-testid="uil-scope-trigger"]')?.dataset.activeScope).toBe("web:regular");
    expect(host.querySelector('[data-testid="uil-preview-target-badge"]')?.textContent).toContain("Web Phone");
    const switchBtn = host.querySelector<HTMLButtonElement>('[data-testid="uil-switch-editing-scope-btn"]')!;
    expect(switchBtn).not.toBeNull();
    expect(switchBtn.dataset.suggestedScope).toBe("web:compact");

    // Editing while previewing Phone STILL writes to web:regular (never silently mutates web:compact)
    await act(async () => {
      host.querySelector<HTMLButtonElement>(`[data-vis-btn="${TASKS_ID}:pinned"]`)!.click();
    });
    await flush();
    expect(patchSpy).toHaveBeenCalledTimes(1);
    expect(patchSpy.mock.calls[0][0].scope).toBe("web:regular");

    // Click explicit one-click switch -> editingScope becomes web:compact & mismatch clears
    await act(async () => switchBtn.click());
    await flush();
    expect(host.querySelector<HTMLElement>('[data-testid="uil-scope-trigger"]')?.dataset.activeScope).toBe("web:compact");
    expect(host.querySelector('[data-testid="uil-scope-mismatch-notice"]')).toBeNull();

    // Switch previewHost to iOS -> editingScope stays web:compact, mismatch suggests ios:compact (iPhone)
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="uil-preview-host-trigger"]')!.click();
    });
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-preview-host-option="ios"]')!.click();
    });
    await flush();

    expect(host.querySelector<HTMLElement>('[data-testid="uil-scope-trigger"]')?.dataset.activeScope).toBe("web:compact");
    expect(host.querySelector('[data-testid="uil-preview-target-badge"]')?.textContent).toContain("iPhone");
    expect(
      host.querySelector<HTMLButtonElement>('[data-testid="uil-switch-editing-scope-btn"]')?.dataset.suggestedScope,
    ).toBe("ios:compact");
  });

  it("keeps the direction badge preview and search in sync with local opt-in only while read-only", async () => {
    const id = "core/navigation.conversation-row-direction-badge";
    vi.mocked(client.usePublicUIPlacements).mockReturnValue(undefined);
    vi.mocked(client.usePublicUIPlacementsReadOnly).mockReturnValue("unsupported");
    await act(async () => root.render(<InterfaceLayoutPage />));
    await flush();
    const input = host.querySelector<HTMLInputElement>('[data-testid="uil-search-input"]')!;
    await act(async () => {
      input.focus();
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "direction badge");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await flush();
    const preview = () => host.querySelector<HTMLElement>(`[data-ui-placement="${id}"]`);
    const status = () => host.querySelector<HTMLElement>(`[data-search-result="${id}"]`)?.dataset.searchStatus;
    expect(status()).toBe("hidden");
    expect(preview()).toBeNull();
    act(() => setSidebarRowDisplayOption("directionBadge", true));
    expect(status()).toBe("visible");
    expect(preview()).not.toBeNull();
    expect(preview()?.dataset.uiGhost).toBeUndefined();

    vi.mocked(client.usePublicUIPlacements).mockReturnValue(makeStudioSnapshot());
    vi.mocked(client.usePublicUIPlacementsReadOnly).mockReturnValue(undefined);
    await act(async () => root.render(<InterfaceLayoutPage />));
    await flush();
    expect(status()).toBe("hidden");
    expect(preview()).toBeNull();
  });

  it("searches by trilingual aliases, dynamic extension pages, and hidden items, locating without changing editingScope (12.1)", async () => {
    setNavPageHidden("inbox", true);

    await act(async () => root.render(<InterfaceLayoutPage />));
    await flush();

    const searchInput = host.querySelector<HTMLInputElement>('[data-testid="uil-search-input"]')!;
    const setQuery = async (val: string) => {
      await act(async () => {
        searchInput.focus();
        const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
        setter.call(searchInput, val);
        searchInput.dispatchEvent(new Event("input", { bubbles: true }));
      });
      await flush();
    };

    // 1. Alias search: "百分比" -> finds Context Meter
    await setQuery("百分比");
    expect(host.querySelector('[data-search-result="core/composer.context-meter"]')).not.toBeNull();

    // 2. Alias search: "分支" -> finds Workspace & Branch; "额度" -> finds Quota; "权限" -> finds Permission Mode
    await setQuery("分支");
    expect(host.querySelector('[data-search-result="core/composer.status-workspace"]')).not.toBeNull();
    await setQuery("额度");
    expect(host.querySelector('[data-search-result="core/composer.status-quota"]')).not.toBeNull();
    await setQuery("权限");
    expect(host.querySelector('[data-search-result="core/composer.permission-mode"]')).not.toBeNull();

    // 3. Dynamic extension page search: "Steam" -> finds p:steam-ext/library
    await setQuery("Steam");
    const extResult = host.querySelector<HTMLButtonElement>('[data-search-result="nav:p:steam-ext/library"]');
    expect(extResult).not.toBeNull();
    expect(extResult?.dataset.searchKind).toBe("extension");

    // 4. Locally hidden sidebar page search: "Inbox" -> shows local_hidden status
    await setQuery("Inbox");
    const hiddenInbox = host.querySelector<HTMLButtonElement>('[data-search-result="nav:inbox"]');
    expect(hiddenInbox).not.toBeNull();
    expect(hiddenInbox?.dataset.searchStatus).toBe("local_hidden");

    // 5. Hidden control search + locate: enables X-Ray without changing editingScope
    await setQuery("Tasks");
    const hiddenTasks = host.querySelector<HTMLButtonElement>(`[data-search-result="${TASKS_ID}"]`)!;
    expect(hiddenTasks).not.toBeNull();
    expect(hiddenTasks.dataset.searchStatus).toBe("hidden");

    expect(host.querySelector<HTMLButtonElement>('[data-testid="uil-show-hidden-toggle"]')?.getAttribute("aria-pressed")).toBe("false");
    await act(async () => hiddenTasks.click());
    await flush();

    expect(host.querySelector<HTMLButtonElement>('[data-testid="uil-show-hidden-toggle"]')?.getAttribute("aria-pressed")).toBe("true");
    expect(host.querySelector<HTMLElement>('[data-testid="uil-scope-trigger"]')?.dataset.activeScope).toBe("web:regular");

    // 6. Locating phone-only mobile-tab-bar switches previewViewport to compact but keeps editingScope on web:regular
    await setQuery("Phone Bottom Tabs");
    const mobileTabResult = host.querySelector<HTMLButtonElement>('[data-search-result="core/navigation.mobile-tab-bar"]')!;
    expect(mobileTabResult).not.toBeNull();
    await act(async () => mobileTabResult.click());
    await flush();

    expect(host.querySelector<HTMLElement>('[data-testid="uil-scope-trigger"]')?.dataset.activeScope).toBe("web:regular");
    expect(host.querySelector<HTMLButtonElement>('[data-form-btn="compact"]')?.getAttribute("aria-pressed")).toBe("true");
    expect(host.querySelector('[data-testid="uil-scope-mismatch-notice"]')).not.toBeNull();
  });

  it("opens CopyDiffDialog with structured metrics & details and applies compatible ops atomically with target history (12.5)", async () => {
    const patchSpy = vi
      .spyOn(client, "patchPublicUIPlacements")
      .mockResolvedValue({ status: "saved", revision: uIPlacementRevision("rev-12") });

    await act(async () => root.render(<InterfaceLayoutPage />));
    await flush();

    // Open Copy to… menu and pick iPhone (ios:compact)
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="uil-copy-scope-trigger"]')!.click();
    });
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-copy-target="ios:compact"]')!.click();
    });
    await flush();

    // Dialog is lazy-loaded on demand and NO PATCH has been sent yet
    await loadPages();
    await flush();
    expect(patchSpy).toHaveBeenCalledTimes(0);
    const dialog = document.querySelector<HTMLElement>('[data-testid="uil-copy-diff-dialog"]')!;
    expect(dialog).not.toBeNull();
    expect(dialog.querySelector('[data-copy-diff-stat="syncable"]')?.textContent).toContain("3");
    expect(dialog.querySelector('[data-copy-diff-stat="unsupported"]')?.textContent).toContain("5");
    expect(dialog.querySelector('[data-copy-diff-stat="nativeStyle"]')?.textContent).toContain("2");
    expect(dialog.querySelector('[data-copy-diff-stat="targetCustomized"]')?.textContent).toContain("1");

    // Expand details drawer
    expect(dialog.querySelector('[data-testid="uil-copy-diff-details"]')).toBeNull();
    await act(async () => {
      dialog.querySelector<HTMLButtonElement>('[data-testid="uil-copy-diff-toggle"]')!.click();
    });
    await flush();
    expect(dialog.querySelector('[data-testid="uil-copy-diff-details"]')).not.toBeNull();
    expect(dialog.querySelector('[data-diff-group="unsupported"] [data-diff-item="core/composer.context-meter"]')).not.toBeNull();

    // Confirm "Apply compatible only" -> single atomic PATCH + target history captured
    await act(async () => {
      dialog.querySelector<HTMLButtonElement>('[data-testid="uil-copy-diff-confirm"]')!.click();
    });
    await flush();

    expect(patchSpy).toHaveBeenCalledTimes(1);
    expect(patchSpy.mock.calls[0][0].scope).toBe("ios:compact");
    expect(patchSpy.mock.calls[0][0].operations).toHaveLength(3);
    expect(document.querySelector('[data-testid="uil-copy-diff-dialog"]')).toBeNull();
    expect(layoutHistoryStore.getEntries(IOS_COMPACT)).toHaveLength(1);
  });

  it("focuses workbench search on `/` even when SettingsV2Shell runs an earlier capture-phase `/` listener", async () => {
    const shellInput = document.createElement("input");
    document.body.appendChild(shellInput);
    const shellCaptureHandler = (e: KeyboardEvent) => {
      if (e.key !== "/" || e.metaKey || e.ctrlKey || e.altKey) return;
      const active = document.activeElement as HTMLElement | null;
      const tag = (active?.tagName ?? "").toLowerCase();
      if (tag === "input" || tag === "textarea" || tag === "select" || active?.isContentEditable) return;
      e.preventDefault();
      shellInput.focus();
    };
    window.addEventListener("keydown", shellCaptureHandler, true);

    try {
      await act(async () => root.render(<InterfaceLayoutPage />));
      await flush();

      const searchInput = host.querySelector<HTMLInputElement>('[data-testid="uil-search-input"]')!;
      // 1. Pressing `/` on non-editable page body reclaims focus from SettingsV2Shell's capture listener
      await act(async () => {
        document.body.dispatchEvent(new KeyboardEvent("keydown", { key: "/", bubbles: true, cancelable: true }));
      });
      await flush();
      expect(document.activeElement).toBe(searchInput);
      expect(host.querySelector('[data-testid="uil-search-results"]')).not.toBeNull();

      // 2. Pressing `/` while already typing inside shellInput must NOT steal focus
      await act(async () => {
        shellInput.focus();
        shellInput.dispatchEvent(new KeyboardEvent("keydown", { key: "/", bubbles: true, cancelable: true }));
      });
      await flush();
      expect(document.activeElement).toBe(shellInput);
    } finally {
      window.removeEventListener("keydown", shellCaptureHandler, true);
      shellInput.remove();
    }
  });

  it("keeps WorkbenchSearch lightweight without importing preview scenes (first-screen / lazy chunk guard)", () => {
    const searchSrc = readFileSync(resolve(__dirname, "WorkbenchSearch.tsx"), "utf-8");
    expect(searchSrc).not.toMatch(/preview\/scenes\//);
    expect(searchSrc).not.toMatch(/InterfaceLayoutPreview/);
  });
});
