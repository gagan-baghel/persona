// @vitest-environment jsdom
// Phase 12-8C regression tests (#28869):
// - Trilingual (en / zh-Hans / ja) plain-language variant labels for all 4 regions / 13 newly negotiated entries
// - 1:1 Studio canvas previews in ChatScene (turn-usage, 6 conversation header actions + overflow menu)
//   and PreviewSidebar (4 sidebar header actions incl. rail mode & theme pinned+icon-label, sidebar-spaces, sidebar-usage)
// - End-to-end variant & visibility switching across ControlFloatBar, WorkbenchFeed, Fullscreen WorkbenchInspector,
//   and RegionQuickPopover, plus optimistic preview, failure/conflict rollback, and single-edit undo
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
  uIPlacementVariantID,
  type UIPlacementBucket,
  type UIPlacementEntry,
  type UIPlacementEntryChoices,
  type UIPlacementVisibility,
} from "../../../lib/ui-placements-wire";
import { InterfaceLayoutPage } from "../InterfaceLayoutPage";
import { layoutHistoryStore } from "../interface-layout-history";
import { applyOptimisticPlacementEdits } from "../interface-layout-model";
import { entryVariantLabelFor } from "./EntryPresentationControls";
import { createWorkbenchProjection, withNavigationPreferences } from "./projection";
import { PreviewSidebar } from "./preview/PreviewSidebar";
import { ChatScene } from "./preview/scenes/ChatScene";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const OWNER = {
  kind: "hub_public" as const,
  hub_scope: "hub-test",
  manager_id: uIPlacementManagerID("m-owner"),
};

const GLOBAL_SCOPE = uIPlacementScope("global");
const REGULAR_SCOPE = uIPlacementScope("web:regular");
const COMPACT_SCOPE = uIPlacementScope("web:compact");

const FOOTER_REGION = uIPlacementRegionID("core/message.footer");
const HEADER_REGION = uIPlacementRegionID("core/conversation.header");
const SIDEBAR_HEADER_REGION = uIPlacementRegionID("core/navigation.sidebar-header");
const SIDEBAR_FOOTER_REGION = uIPlacementRegionID("core/navigation.sidebar-footer");

const HEADER_VARIANT_IDS = [
  "core/conversation.tasks",
  "core/conversation.locate-in-sidebar",
  "core/conversation.session-overview",
  "core/conversation.files",
  "core/conversation.new-chat",
  "core/conversation.terminal",
] as const;

const SIDEBAR_HEADER_VARIANT_IDS = [
  "core/navigation.search-chats",
  "core/navigation.open-split",
  "core/navigation.theme",
  "core/navigation.fullscreen",
] as const;

const ALL_THIRTEEN_DECLARATIONS: readonly {
  region: ReturnType<typeof uIPlacementRegionID>;
  id: string;
  visibilities: readonly UIPlacementVisibility[];
  variants: readonly string[];
}[] = [
  { region: FOOTER_REGION, id: "core/message.turn-usage", visibilities: ["pinned", "more", "hidden"], variants: ["summary", "compact"] },
  ...HEADER_VARIANT_IDS.map((id) => ({
    region: HEADER_REGION,
    id,
    visibilities: ["pinned", "more", "hidden"] as const,
    variants: ["icon", "icon-label"] as const,
  })),
  { region: SIDEBAR_HEADER_REGION, id: "core/navigation.search-chats", visibilities: ["pinned", "hidden"], variants: ["icon", "icon-label"] },
  { region: SIDEBAR_HEADER_REGION, id: "core/navigation.open-split", visibilities: ["pinned", "hidden"], variants: ["icon", "icon-label"] },
  { region: SIDEBAR_HEADER_REGION, id: "core/navigation.theme", visibilities: ["pinned", "more", "hidden"], variants: ["icon", "icon-label"] },
  { region: SIDEBAR_HEADER_REGION, id: "core/navigation.fullscreen", visibilities: ["pinned", "more", "hidden"], variants: ["icon", "icon-label"] },
  { region: SIDEBAR_FOOTER_REGION, id: "core/navigation.sidebar-spaces", visibilities: ["pinned", "hidden"], variants: ["icon-label", "icon", "icon-badge"] },
  { region: SIDEBAR_FOOTER_REGION, id: "core/navigation.sidebar-usage", visibilities: ["pinned", "hidden"], variants: ["summary", "compact", "icon"] },
];

const webEntry = (
  id: string,
  visibility: UIPlacementVisibility,
  extra?: Partial<UIPlacementEntry>,
): UIPlacementEntry => ({
  id: uIPlacementID(id),
  binding: { hosts: ["web"] },
  visibility,
  ...extra,
});

function makePhase128Snapshot(opts?: {
  overrides?: UIPlacementBucket[];
  headerLimit?: number;
  sidebarHeaderRegionVariant?: string;
  revision?: string;
}): client.PublicPlacements {
  const footerEntries: UIPlacementEntry[] = [
    webEntry("core/message.copy", "pinned"),
    webEntry("core/message.fork", "pinned"),
    webEntry("core/message.quote", "pinned"),
    webEntry("core/message.turn-usage", "pinned", { variant: uIPlacementEntryVariantID("summary") }),
  ];
  const headerEntries: UIPlacementEntry[] = [
    webEntry("core/conversation.tasks", "pinned", { variant: uIPlacementEntryVariantID("icon") }),
    webEntry("core/conversation.locate-in-sidebar", "pinned", { variant: uIPlacementEntryVariantID("icon") }),
    webEntry("core/conversation.session-overview", "pinned", { variant: uIPlacementEntryVariantID("icon") }),
    webEntry("core/conversation.files", "pinned", { variant: uIPlacementEntryVariantID("icon") }),
    webEntry("core/conversation.new-chat", "pinned", { variant: uIPlacementEntryVariantID("icon") }),
    webEntry("core/conversation.terminal", "more", { variant: uIPlacementEntryVariantID("icon") }),
  ];
  const sidebarHeaderEntries: UIPlacementEntry[] = [
    webEntry("core/navigation.search-chats", "pinned", { variant: uIPlacementEntryVariantID("icon") }),
    webEntry("core/navigation.open-split", "pinned", { variant: uIPlacementEntryVariantID("icon") }),
    webEntry("core/navigation.theme", "pinned", { variant: uIPlacementEntryVariantID("icon") }),
    webEntry("core/navigation.fullscreen", "hidden", { variant: uIPlacementEntryVariantID("icon") }),
  ];
  const sidebarFooterEntries: UIPlacementEntry[] = [
    webEntry("core/navigation.sidebar-spaces", "pinned", { variant: uIPlacementEntryVariantID("icon-label") }),
    webEntry("core/navigation.sidebar-usage", "pinned", { variant: uIPlacementEntryVariantID("summary") }),
  ];

  const entryChoices: UIPlacementEntryChoices[] = [];
  for (const scope of [REGULAR_SCOPE, COMPACT_SCOPE]) {
    for (const decl of ALL_THIRTEEN_DECLARATIONS) {
      entryChoices.push({
        scope,
        region_id: decl.region,
        id: uIPlacementID(decl.id),
        variants: decl.variants.map((v) => uIPlacementEntryVariantID(v)),
        visibilities: [...decl.visibilities],
      });
    }
  }

  const baseBuckets: UIPlacementBucket[] = [
    { scope: GLOBAL_SCOPE, region_id: FOOTER_REGION, entries: footerEntries },
    { scope: GLOBAL_SCOPE, region_id: HEADER_REGION, limit: opts?.headerLimit ?? 4, entries: headerEntries },
    {
      scope: GLOBAL_SCOPE,
      region_id: SIDEBAR_HEADER_REGION,
      variant: opts?.sidebarHeaderRegionVariant ? uIPlacementVariantID(opts.sidebarHeaderRegionVariant) : undefined,
      entries: sidebarHeaderEntries,
    },
    { scope: GLOBAL_SCOPE, region_id: SIDEBAR_FOOTER_REGION, entries: sidebarFooterEntries },
  ];

  const overrides = opts?.overrides ?? [];
  const mergeScope = (scope: ReturnType<typeof uIPlacementScope>): UIPlacementBucket[] =>
    baseBuckets.map((bucket) => {
      const ov = overrides.find((b) => b.region_id === bucket.region_id && b.scope === scope);
      const entries = (bucket.entries ?? []).map((entry) => {
        const entryOv = ov?.entries?.find((e) => e.id === entry.id);
        return entryOv ? { ...entry, ...entryOv } : { ...entry };
      });
      return {
        ...bucket,
        scope,
        ...(ov?.limit !== undefined ? { limit: ov.limit } : {}),
        ...(ov?.variant !== undefined ? { variant: ov.variant } : {}),
        entries,
      };
    });

  return {
    layout: {
      owner: OWNER,
      revision: uIPlacementRevision(opts?.revision ?? "rev-128c-1"),
      baseline: baseBuckets,
      overrides,
    },
    recommendation: {
      digest: "digest-128c",
      baseline: baseBuckets,
      entry_choices: entryChoices,
    },
    effective: [...mergeScope(REGULAR_SCOPE), ...mergeScope(COMPACT_SCOPE)],
  };
}

async function flush(turns = 3) {
  for (let i = 0; i < turns; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
}

describe("Phase 12-8C: Trilingual plain-language labels for all 13 entry variants", () => {
  afterEach(async () => {
    await initI18n("en");
  });

  it.each(["en", "zh-Hans", "ja"] as const)(
    "maps every server-declared variant across all 4 regions / 13 entries to non-raw localized labels in %s",
    async (locale) => {
      await initI18n(locale);
      const seenLabels = new Map<string, string[]>();
      for (const decl of ALL_THIRTEEN_DECLARATIONS) {
        const labels = decl.variants.map((variantId) => {
          const label = entryVariantLabelFor(decl.id, variantId);
          expect(label.trim().length).toBeGreaterThan(0);
          expect(label).not.toBe(variantId);
          expect(label).not.toContain("settings-ui-layout.");
          expect(label).not.toMatch(/icon-label|icon-badge/);
          return label;
        });
        // Every variant option within the same control must be distinguishable.
        expect(new Set(labels).size).toBe(decl.variants.length);
        seenLabels.set(decl.id, labels);
      }

      if (locale === "zh-Hans") {
        expect(seenLabels.get("core/message.turn-usage")).toEqual(["完整摘要", "精简数值"]);
        expect(seenLabels.get("core/conversation.tasks")).toEqual(["仅图标", "图标与文字"]);
        expect(seenLabels.get("core/navigation.sidebar-spaces")).toEqual(["图标与文字", "仅图标", "图标与数量"]);
        expect(seenLabels.get("core/navigation.sidebar-usage")).toEqual(["完整摘要", "精简单行", "仅图标"]);
      } else if (locale === "ja") {
        expect(seenLabels.get("core/message.turn-usage")).toEqual(["要約", "コンパクト"]);
        expect(seenLabels.get("core/conversation.tasks")).toEqual(["アイコンのみ", "アイコンと文字"]);
        expect(seenLabels.get("core/navigation.sidebar-spaces")).toEqual(["アイコンと文字", "アイコンのみ", "アイコンと件数"]);
        expect(seenLabels.get("core/navigation.sidebar-usage")).toEqual(["要約", "コンパクト", "アイコンのみ"]);
      } else {
        expect(seenLabels.get("core/message.turn-usage")).toEqual(["Summary", "Compact"]);
        expect(seenLabels.get("core/conversation.tasks")).toEqual(["Icon only", "Icon & label"]);
        expect(seenLabels.get("core/navigation.sidebar-spaces")).toEqual(["Icon & label", "Icon only", "Icon & count"]);
        expect(seenLabels.get("core/navigation.sidebar-usage")).toEqual(["Summary", "Compact", "Icon only"]);
      }
    },
  );
});

describe("Phase 12-8C: 1:1 Studio canvas previews in ChatScene & PreviewSidebar", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeAll(async () => {
    await initI18n("en");
  });

  beforeEach(() => {
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.restoreAllMocks();
  });

  it("switches ChatScene turn-usage between summary and compact pill and renders conversation header icon-label with native overflow rows", async () => {
    const summarySnap = makePhase128Snapshot({ headerLimit: 4 });
    const renderChatWith = (snap: client.PublicPlacements) => {
      const projected = createWorkbenchProjection(snap)(REGULAR_SCOPE, "regular");
      const { regionsById } = withNavigationPreferences(projected, [], false);
      act(() => {
        root.render(
          <ChatScene
            formFactor="regular"
            chatLogicalWidth={996}
            regionsById={regionsById}
            activeRegionId={HEADER_REGION}
            focusedItemId={null}
            showHidden={false}
            onSelectZone={vi.fn()}
            onSelectItem={vi.fn()}
          />,
        );
      });
    };

    // Default: turn-usage is summary ("Worth $0.04"), header actions are icon-only.
    renderChatWith(summarySnap);
    const usageDefault = host.querySelector<HTMLElement>('[data-ui-placement="core/message.turn-usage"]')!;
    expect(usageDefault.getAttribute("data-turn-usage-variant")).toBe("summary");
    expect(usageDefault.textContent).toBe("Worth $0.04");
    expect(host.querySelector("[data-header-action-label]")).toBeNull();
    // Header container carries @container for 1:1 responsive parity with runtime ChatHeaderActions.
    expect(host.querySelector('[data-testid="uil-preview-chat-header"]')?.className).toContain("@container");

    // Switch turn-usage to compact and all 6 header entries to icon-label (with limit=4 so new-chat spills and terminal stays in more).
    const variantSnap = makePhase128Snapshot({
      headerLimit: 4,
      overrides: [
        {
          scope: REGULAR_SCOPE,
          region_id: FOOTER_REGION,
          entries: [{ id: uIPlacementID("core/message.turn-usage"), variant: uIPlacementEntryVariantID("compact") }],
        },
        {
          scope: REGULAR_SCOPE,
          region_id: HEADER_REGION,
          entries: HEADER_VARIANT_IDS.map((id) => ({
            id: uIPlacementID(id),
            variant: uIPlacementEntryVariantID("icon-label"),
          })),
        },
      ],
    });
    renderChatWith(variantSnap);

    const usageCompact = host.querySelector<HTMLElement>('[data-ui-placement="core/message.turn-usage"]')!;
    expect(usageCompact.getAttribute("data-turn-usage-variant")).toBe("compact");
    expect(usageCompact.textContent).toBe("$0.04");
    expect(usageCompact.getAttribute("aria-label")).toBe("Worth $0.04");

    // Exposed toolbar items render real ChatHeaderActions icon-label buttons with visible label spans.
    const exposedLabels = [...host.querySelectorAll<HTMLElement>('[data-testid="uil-preview-chat-header"] [data-header-action-label]')];
    expect(exposedLabels.length).toBe(4);
    expect(host.querySelector('[data-ui-placement="core/conversation.tasks"] [data-header-action-label]')?.textContent).toBe("Tasks");
    expect(host.querySelector('[data-ui-placement="core/conversation.files"] [data-header-action-label]')?.textContent).toBe("Workspace Files");

    // Overflowed items (new-chat spilled by limit + terminal in more) stay native menu rows inside More menu.
    const moreBtn = host.querySelector<HTMLButtonElement>('[data-ui-placement="protected/header.more"] button')!;
    await act(async () => moreBtn.click());
    const menuItems = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')];
    expect(menuItems.some((el) => el.textContent?.includes("New Chat"))).toBe(true);
    expect(menuItems.some((el) => el.textContent?.includes("Terminal"))).toBe(true);
    expect(document.querySelector('[role="menu"] [data-header-action-label]')).toBeNull();
  });

  it("renders PreviewSidebar header variants (incl. theme pinned+icon-label & rail compact fallback) and sidebar footer spaces/usage variants", () => {
    const emptyNav = { top: [], groups: [], more: [], ids: [], keys: [] };
    const renderSidebarWith = (snap: client.PublicPlacements) => {
      const projected = createWorkbenchProjection(snap)(REGULAR_SCOPE, "regular");
      const { regionsById } = withNavigationPreferences(projected, [], false);
      act(() => {
        root.render(
          <PreviewSidebar
            assistantName="Persona"
            regionsById={regionsById}
            navArrangement={emptyNav}
            activeRegionId={SIDEBAR_HEADER_REGION}
            focusedItemId={null}
            showHidden={false}
            onSelectZone={vi.fn()}
            onSelectItem={vi.fn()}
          />,
        );
      });
    };

    // 1. Default: search/split are icon-only; theme (pinned + icon) stays in Assistant menu (matches projectSidebarHeader);
    //    spaces is icon-label row; usage is summary two-account strip.
    renderSidebarWith(makePhase128Snapshot());
    expect(host.querySelector('[data-ui-placement="core/navigation.search-chats"]')?.getAttribute("data-ui-variant")).toBe("icon");
    expect(host.querySelector('[data-ui-placement="core/navigation.open-split"]')?.getAttribute("data-ui-variant")).toBe("icon");
    expect(host.querySelector('[data-ui-placement="core/navigation.theme"]')).toBeNull();
    expect(host.querySelector('[data-ui-placement="core/navigation.fullscreen"]')).toBeNull();
    expect(host.querySelector("[data-sidebar-header-label]")).toBeNull();

    const spacesDefault = host.querySelector<HTMLElement>('[data-ui-placement="core/navigation.sidebar-spaces"]')!;
    expect(spacesDefault.getAttribute("data-ui-variant")).toBe("icon-label");
    expect(spacesDefault.className).toContain("uil-preview-nav-row");

    const usageDefault = host.querySelector<HTMLElement>('[data-ui-placement="core/navigation.sidebar-usage"]')!;
    expect(usageDefault.getAttribute("data-usage-variant")).toBe("summary");
    expect(usageDefault.textContent).toContain("Codex");
    expect(usageDefault.textContent).toContain("Antigravity");

    // 2. Non-rail icon-label on all 4 sidebar header entries + spaces=icon-badge + usage=compact.
    renderSidebarWith(
      makePhase128Snapshot({
        overrides: [
          {
            scope: REGULAR_SCOPE,
            region_id: SIDEBAR_HEADER_REGION,
            entries: [
              { id: uIPlacementID("core/navigation.search-chats"), variant: uIPlacementEntryVariantID("icon-label") },
              { id: uIPlacementID("core/navigation.open-split"), variant: uIPlacementEntryVariantID("icon-label") },
              { id: uIPlacementID("core/navigation.theme"), visibility: "pinned", variant: uIPlacementEntryVariantID("icon-label") },
              { id: uIPlacementID("core/navigation.fullscreen"), visibility: "pinned", variant: uIPlacementEntryVariantID("icon-label") },
            ],
          },
          {
            scope: REGULAR_SCOPE,
            region_id: SIDEBAR_FOOTER_REGION,
            entries: [
              { id: uIPlacementID("core/navigation.sidebar-spaces"), variant: uIPlacementEntryVariantID("icon-badge") },
              { id: uIPlacementID("core/navigation.sidebar-usage"), variant: uIPlacementEntryVariantID("compact") },
            ],
          },
        ],
      }),
    );

    for (const id of SIDEBAR_HEADER_VARIANT_IDS) {
      const btn = host.querySelector<HTMLElement>(`[data-ui-placement="${id}"]`);
      expect(btn, `expected ${id} in sidebar header`).not.toBeNull();
      expect(btn?.getAttribute("data-ui-variant")).toBe("icon-label");
      expect(btn?.querySelector("[data-sidebar-header-label]")?.textContent?.trim().length).toBeGreaterThan(0);
    }

    const spacesBadge = host.querySelector<HTMLElement>('[data-ui-placement="core/navigation.sidebar-spaces"]')!;
    expect(spacesBadge.getAttribute("data-ui-variant")).toBe("icon-badge");
    expect(spacesBadge.querySelector("[data-spaces-badge]")?.textContent).toBe("2");

    const usageCompact = host.querySelector<HTMLElement>('[data-ui-placement="core/navigation.sidebar-usage"]')!;
    expect(usageCompact.getAttribute("data-usage-variant")).toBe("compact");
    expect(usageCompact.textContent).toContain("50%");
    expect(usageCompact.textContent).toContain("+1");
    expect(usageCompact.textContent).not.toContain("Antigravity");

    // 3. spaces=icon + usage=icon.
    renderSidebarWith(
      makePhase128Snapshot({
        overrides: [
          {
            scope: REGULAR_SCOPE,
            region_id: SIDEBAR_FOOTER_REGION,
            entries: [
              { id: uIPlacementID("core/navigation.sidebar-spaces"), variant: uIPlacementEntryVariantID("icon") },
              { id: uIPlacementID("core/navigation.sidebar-usage"), variant: uIPlacementEntryVariantID("icon") },
            ],
          },
        ],
      }),
    );
    const spacesIcon = host.querySelector<HTMLElement>('[data-ui-placement="core/navigation.sidebar-spaces"]')!;
    expect(spacesIcon.getAttribute("data-ui-variant")).toBe("icon");
    expect(spacesIcon.querySelector("[data-spaces-badge]")).toBeNull();

    const usageIcon = host.querySelector<HTMLElement>('[data-ui-placement="core/navigation.sidebar-usage"]')!;
    expect(usageIcon.getAttribute("data-usage-variant")).toBe("icon");
    expect(usageIcon.textContent?.trim()).toBe("");

    // 4. Rail mode keeps compact icon buttons with zero text labels so the 58px rail never misaligns.
    renderSidebarWith(
      makePhase128Snapshot({
        sidebarHeaderRegionVariant: "rail",
        overrides: [
          {
            scope: REGULAR_SCOPE,
            region_id: SIDEBAR_HEADER_REGION,
            entries: [
              { id: uIPlacementID("core/navigation.search-chats"), variant: uIPlacementEntryVariantID("icon-label") },
              { id: uIPlacementID("core/navigation.theme"), visibility: "pinned", variant: uIPlacementEntryVariantID("icon-label") },
            ],
          },
        ],
      }),
    );
    expect(host.querySelector('[data-testid="uil-preview-rail"]')).not.toBeNull();
    expect(host.querySelector("[data-sidebar-header-label]")).toBeNull();
    expect(host.querySelector('[data-ui-placement="core/navigation.search-chats"]')?.getAttribute("data-ui-variant")).toBe("icon");
  });
});

describe("Phase 12-8C: End-to-end Studio controls, optimistic preview, rollback & undo", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeAll(async () => {
    await initI18n("en");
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

  it("switches variants & visibility smoothly across ControlFloatBar, RegionQuickPopover, Feed & Fullscreen Inspector and supports single-edit undo", async () => {
    let currentSnap = makePhase128Snapshot();
    vi.spyOn(client, "usePublicUIPlacements").mockImplementation(() => currentSnap);
    const patchSpy = vi.spyOn(client, "patchPublicUIPlacements").mockImplementation(async ({ operations }) => {
      const next = applyOptimisticPlacementEdits(currentSnap, REGULAR_SCOPE, operations);
      currentSnap = {
        ...next,
        layout: { ...next.layout, revision: uIPlacementRevision(`rev-128c-${patchSpy.mock.calls.length + 1}`) },
      };
      return { status: "saved", revision: currentSnap.layout.revision };
    });

    await act(async () => {
      root.render(<InterfaceLayoutPage />);
    });
    await act(async () => {
      await vi.dynamicImportSettled();
    });
    await flush(3);

    // 1. ControlFloatBar on core/message.turn-usage exposes BOTH visibility switcher and Summary/Compact variant buttons (no broken composer step arrows).
    const turnUsageEl = host.querySelector<HTMLElement>('[data-ui-placement="core/message.turn-usage"]')!;
    expect(turnUsageEl.textContent).toBe("Worth $0.04");
    await act(async () => turnUsageEl.click());
    await flush(3);

    const floatBar = document.body.querySelector<HTMLElement>('[data-uil-float-rich="true"]')!;
    expect(floatBar).not.toBeNull();
    expect(floatBar.querySelector('[data-popover-vis="pinned"]')?.getAttribute("aria-pressed")).toBe("true");
    expect(floatBar.querySelector('[data-popover-vis="more"]')).not.toBeNull();
    expect(floatBar.querySelector('[data-popover-vis="hidden"]')).not.toBeNull();
    expect(floatBar.querySelector("[data-popover-step]")).toBeNull();
    expect(floatBar.querySelector('[data-popover-entry-variant="summary"]')?.textContent).toBe("Summary");
    expect(floatBar.querySelector('[data-popover-entry-variant="compact"]')?.textContent).toBe("Compact");

    await act(async () => {
      floatBar.querySelector<HTMLButtonElement>('[data-popover-entry-variant="compact"]')!.click();
    });
    await flush(4);
    expect(patchSpy.mock.calls.at(-1)![0].operations).toEqual([
      { op: "set_entry_variant", target: { region_id: FOOTER_REGION, id: "core/message.turn-usage" }, variant: "compact" },
    ]);
    expect(host.querySelector('[data-ui-placement="core/message.turn-usage"]')?.textContent).toBe("$0.04");

    // Single-edit Undo toast reverts core/message.turn-usage cleanly back to summary.
    const undoBtn = document.body.querySelector<HTMLButtonElement>('[data-testid="uil-undo-action"]');
    expect(undoBtn).not.toBeNull();
    await act(async () => undoBtn!.click());
    await flush(4);
    expect(host.querySelector('[data-ui-placement="core/message.turn-usage"]')?.textContent).toBe("Worth $0.04");

    // 2. RegionQuickPopover on core/navigation.sidebar-footer exposes visibility + spaces/usage variant controls.
    const footerZone = host.querySelector<HTMLElement>('[data-uil-slot="core/navigation.sidebar-footer"]')!;
    await act(async () => footerZone.click());
    await flush(3);
    const regionPop = document.body.querySelector<HTMLElement>('[data-testid="uil-region-popover"]')!;
    expect(regionPop.dataset.popoverRegion).toBe("core/navigation.sidebar-footer");
    expect(regionPop.querySelector('[data-rpop-vis="core/navigation.sidebar-spaces:hidden"]')).not.toBeNull();
    expect(regionPop.querySelector('[data-rpop-entry-variant="core/navigation.sidebar-spaces:icon-badge"]')?.textContent).toBe("Icon & count");

    await act(async () => {
      regionPop.querySelector<HTMLButtonElement>('[data-rpop-entry-variant="core/navigation.sidebar-spaces:icon-badge"]')!.click();
    });
    await flush(4);
    expect(host.querySelector('[data-ui-placement="core/navigation.sidebar-spaces"]')?.getAttribute("data-ui-variant")).toBe("icon-badge");

    // 3. WorkbenchFeed exposes visibility + variant buttons for sidebar-header theme (pinned/more/hidden + Icon only/Icon & label).
    const sidebarHeaderFeed = host.querySelector<HTMLElement>('[data-feed-slot="core/navigation.sidebar-header"]')!;
    expect(sidebarHeaderFeed.querySelector('[data-vis-btn="core/navigation.theme:more"]')).not.toBeNull();
    expect(sidebarHeaderFeed.querySelector('[data-entry-variant-btn="core/navigation.theme:icon-label"]')?.textContent).toBe("Icon & label");
    await act(async () => {
      sidebarHeaderFeed.querySelector<HTMLButtonElement>('[data-entry-variant-btn="core/navigation.theme:icon-label"]')!.click();
    });
    await flush(4);
    expect(host.querySelector('[data-ui-placement="core/navigation.theme"]')?.getAttribute("data-ui-variant")).toBe("icon-label");

    // 4. Fullscreen WorkbenchInspector exposes the same visibility + variant controls for conversation.header.
    const fullscreenBtn = host.querySelector<HTMLButtonElement>('[data-testid="uil-fullscreen-toggle"]')!;
    await act(async () => fullscreenBtn.click());
    await flush(3);
    const headerZone = document.body.querySelector<HTMLElement>('[data-uil-slot="core/conversation.header"]')!;
    await act(async () => headerZone.click());
    await flush(3);
    const inspector = document.body.querySelector<HTMLElement>('[data-testid="uil-control-deck"]')!;
    expect(inspector.querySelector('[data-entry-variant-btn="core/conversation.tasks:icon-label"]')?.textContent).toBe("Icon & label");
    await act(async () => {
      inspector.querySelector<HTMLButtonElement>('[data-entry-variant-btn="core/conversation.tasks:icon-label"]')!.click();
    });
    await flush(4);
    expect(document.body.querySelector('[data-ui-placement="core/conversation.tasks"] [data-header-action-label]')?.textContent).toBe("Tasks");
  }, 15_000);

  it("shows optimistic canvas preview during in-flight variant PATCH and rolls back cleanly on save failure or 409 conflict", async () => {
    const authoritative = makePhase128Snapshot();
    vi.spyOn(client, "usePublicUIPlacements").mockReturnValue(authoritative);

    let rejectFirst!: (err: unknown) => void;
    const firstPending = new Promise<client.PublicPlacementPatchResult>((_, reject) => {
      rejectFirst = reject;
    });
    const patchSpy = vi
      .spyOn(client, "patchPublicUIPlacements")
      .mockReturnValueOnce(firstPending)
      .mockResolvedValueOnce({ status: "conflict", reason: "revision_conflict" });

    await act(async () => {
      root.render(<InterfaceLayoutPage />);
    });
    await act(async () => {
      await vi.dynamicImportSettled();
    });
    await flush(3);

    // Trigger optimistic variant change on sidebar-usage -> icon.
    const feedUsageIconBtn = host.querySelector<HTMLButtonElement>(
      '[data-entry-variant-btn="core/navigation.sidebar-usage:icon"]',
    )!;
    await act(async () => feedUsageIconBtn.click());
    await flush(1);

    // Immediately reflects optimistic icon preview on canvas while PATCH is in flight.
    expect(
      host.querySelector('[data-ui-placement="core/navigation.sidebar-usage"]')?.getAttribute("data-usage-variant"),
    ).toBe("icon");

    // Server returns 500 error -> rolls back cleanly to authoritative "summary".
    await act(async () => rejectFirst(new ApiError(500, "internal error", {})));
    await flush(4);
    expect(
      host.querySelector('[data-ui-placement="core/navigation.sidebar-usage"]')?.getAttribute("data-usage-variant"),
    ).toBe("summary");
    expect(host.querySelector('[data-testid="uil-conflict-banner"]')).not.toBeNull();
    expect(feedUsageIconBtn.disabled).toBe(false);

    // Second attempt returns 409 conflict -> also rolls back cleanly to authoritative "summary".
    await act(async () => feedUsageIconBtn.click());
    await flush(4);
    expect(patchSpy).toHaveBeenCalledTimes(2);
    expect(
      host.querySelector('[data-ui-placement="core/navigation.sidebar-usage"]')?.getAttribute("data-usage-variant"),
    ).toBe("summary");
    expect(host.querySelector('[data-testid="uil-conflict-banner"]')?.textContent).toContain("refreshed");
  });
});
