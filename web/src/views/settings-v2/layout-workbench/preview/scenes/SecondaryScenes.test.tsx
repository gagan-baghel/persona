// @vitest-environment jsdom
// Regression tests for the 5 lazy secondary preview scenes (#28869 Phase 12-7):
// Messages, Schedules, Devices, Spaces, and Web & Document Preview.
// Covers authoritative projection (pinned / more overflow / hidden X-Ray), zone & item selection,
// desktop + compact viewports, catalog scene mapping, toolbar switcher, and WorkbenchSearch auto-scene switching.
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

import { initI18n, t } from "../../../../../i18n";
import { loadPages } from "../../../../../lib/lazy-page";
import type { PublicPlacements } from "../../../../../lib/ui-placements-client";
import { webUIPlacementScope, type UIPlacementFormFactor } from "../../../../../lib/ui-placements-projection";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRegionID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementBucket,
  type UIPlacementVisibility,
} from "../../../../../lib/ui-placements-wire";
import {
  WORKBENCH_REGIONS,
  getWorkbenchRegion,
  type WorkbenchScene,
} from "../../../interface-layout-catalog";
import { InterfaceLayoutPreview } from "../../../InterfaceLayoutPreview";
import { createWorkbenchProjection, withNavigationPreferences } from "../../projection";
import { useWorkbenchController } from "../../useWorkbenchController";
import { WorkbenchToolbar } from "../../WorkbenchToolbar";
import { DevicesScene } from "./DevicesScene";
import { MessagesScene } from "./MessagesScene";
import { SchedulesScene } from "./SchedulesScene";
import { SpacesScene } from "./SpacesScene";
import { WebDocumentPreviewScene } from "./WebDocumentPreviewScene";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeAll(async () => {
  await initI18n("en");
  await loadPages();
}, 60_000);

beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => {
    root.unmount();
  });
  host.remove();
  vi.restoreAllMocks();
});

function buildRegions(
  regionId: string,
  entries: ReadonlyArray<{ id: string; visibility: UIPlacementVisibility }>,
  formFactor: UIPlacementFormFactor = "regular",
) {
  const baseline: UIPlacementBucket[] = [
    {
      region_id: uIPlacementRegionID(regionId),
      scope: uIPlacementScope("global"),
      entries: entries.map((e) => ({
        id: uIPlacementID(e.id),
        binding: { hosts: ["web"] },
        visibility: e.visibility,
      })),
    },
  ];
  const snapshot: PublicPlacements = {
    layout: {
      owner: { kind: "hub_public", hub_scope: "test", manager_id: uIPlacementManagerID("owner") },
      revision: uIPlacementRevision("rev-1"),
      baseline,
      overrides: [],
    },
    recommendation: { digest: "catalog", baseline },
  };
  const base = createWorkbenchProjection(snapshot)(webUIPlacementScope(formFactor), formFactor);
  return withNavigationPreferences(base, [], false).regionsById;
}

describe("Phase 12-7 secondary scene catalog & lazy coverage", () => {
  it("maps each of the 5 regions to its dedicated WorkbenchScene and keeps zero unmapped regions", () => {
    const expected: Record<string, WorkbenchScene> = {
      "core/messages.workspace-toolbar": "messages",
      "core/schedules.automation-toolbar": "schedules",
      "core/devices.actions": "devices",
      "core/projects.spaces-actions": "spaces",
      "core/web-and-document-preview.toolbar": "web_preview",
    };

    for (const [regionId, scene] of Object.entries(expected)) {
      const def = getWorkbenchRegion(regionId);
      expect(def?.scene).toBe(scene);
      expect(t(`settings-ui-layout.scene_${scene}`)).not.toBe(`settings-ui-layout.scene_${scene}`);
    }

    const validScenes = new Set<WorkbenchScene>([
      "chat",
      "files",
      "terminal",
      "inbox",
      "overview",
      "tasks",
      "agents",
      "messages",
      "schedules",
      "devices",
      "spaces",
      "web_preview",
    ]);
    for (const region of WORKBENCH_REGIONS) {
      expect(validScenes.has(region.scene)).toBe(true);
    }
  });
});

describe("Secondary scenes authoritative projection (pinned, more, hidden X-Ray, focus, selection)", () => {
  it("MessagesScene consumes pinned, more overflow menu, hidden X-Ray, and click callbacks without fetch", async () => {
    const fetchSpy = vi.fn();
    vi.stubGlobal("fetch", fetchSpy);
    const onSelectZone = vi.fn();
    const onSelectItem = vi.fn();

    const regionId = "core/messages.workspace-toolbar";
    const regionsById = buildRegions(regionId, [
      { id: "core/messages.pin", visibility: "pinned" },
      { id: "core/messages.refresh", visibility: "more" },
      { id: "core/messages.new-collaboration", visibility: "hidden" },
      { id: "core/messages.settings", visibility: "pinned" },
      { id: "core/messages.collaboration-mentions", visibility: "pinned" },
      { id: "core/messages.collaboration-quarantine", visibility: "hidden" },
    ]);

    act(() => {
      root.render(
        <MessagesScene
          formFactor="regular"
          regionsById={regionsById}
          activeRegionId={regionId}
          focusedItemId="core/messages.pin"
          showHidden={false}
          onSelectZone={onSelectZone}
          onSelectItem={onSelectItem}
        />,
      );
    });

    expect(host.querySelector('[data-ui-placement="core/messages.pin"][data-ui-focused="true"]')).not.toBeNull();
    expect(host.querySelector('[data-ui-placement="core/messages.collaboration-mentions"]')).not.toBeNull();
    expect(host.querySelector('[data-ui-placement="core/messages.refresh"]')).toBeNull();
    expect(host.querySelector('[data-ui-placement="core/messages.new-collaboration"]')).toBeNull();
    expect(host.querySelector('[data-ui-placement="core/messages.collaboration-quarantine"]')).toBeNull();

    const moreLabel = t("settings-ui-layout.item_header_more");
    // Open overflow menu and pick `core/messages.refresh`
    const moreBtn = host.querySelector<HTMLButtonElement>(`button[aria-label="${moreLabel}"]`)!;
    await act(async () => moreBtn.click());
    const menuItems = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')];
    expect(menuItems.length).toBe(1);
    await act(async () => menuItems[0]!.click());
    expect(onSelectItem).toHaveBeenCalledWith(regionId, "core/messages.refresh", moreBtn);

    // Enable X-Ray hidden reveal
    act(() => {
      root.render(
        <MessagesScene
          formFactor="compact"
          regionsById={regionsById}
          activeRegionId={regionId}
          focusedItemId={null}
          showHidden={true}
          onSelectZone={onSelectZone}
          onSelectItem={onSelectItem}
        />,
      );
    });

    const ghostBtn = host.querySelector<HTMLElement>('[data-ui-placement="core/messages.new-collaboration"][data-ui-ghost="true"]')!;
    expect(ghostBtn).not.toBeNull();
    expect(host.querySelector('[data-ui-placement="core/messages.collaboration-quarantine"][data-ui-ghost="true"]')).not.toBeNull();
    await act(async () => ghostBtn.click());
    expect(onSelectItem).toHaveBeenCalledWith(regionId, "core/messages.new-collaboration", ghostBtn);

    const zone = host.querySelector<HTMLElement>(`[data-uil-slot="${regionId}"]`)!;
    await act(async () => zone.click());
    expect(onSelectZone).toHaveBeenCalledWith(regionId, zone);
    expect(fetchSpy).not.toHaveBeenCalled();
  });

  it("SchedulesScene exposes pinned items, splits row vs header overflow menus, and ghosts hidden controls", async () => {
    const onSelectZone = vi.fn();
    const onSelectItem = vi.fn();
    const regionId = "core/schedules.automation-toolbar";
    const regionsById = buildRegions(regionId, [
      { id: "core/schedules.new-routine", visibility: "pinned" },
      { id: "core/schedules.run-routine", visibility: "pinned" },
      { id: "core/schedules.skip-next", visibility: "more" },
      { id: "core/schedules.edit-routine", visibility: "more" },
      { id: "core/schedules.delete-routine", visibility: "hidden" },
      { id: "core/schedules.remove-watch", visibility: "pinned" },
      { id: "core/schedules.refresh-subscriptions", visibility: "more" },
      { id: "core/schedules.filter-sources", visibility: "hidden" },
    ]);

    act(() => {
      root.render(
        <SchedulesScene
          formFactor="regular"
          regionsById={regionsById}
          activeRegionId={regionId}
          focusedItemId="core/schedules.run-routine"
          showHidden={false}
          onSelectZone={onSelectZone}
          onSelectItem={onSelectItem}
        />,
      );
    });

    expect(host.querySelector('[data-ui-placement="core/schedules.new-routine"]')).not.toBeNull();
    expect(host.querySelector('[data-ui-placement="core/schedules.run-routine"][data-ui-focused="true"]')).not.toBeNull();
    expect(host.querySelector('[data-ui-placement="core/schedules.remove-watch"]')).not.toBeNull();
    expect(host.querySelector('[data-ui-placement="core/schedules.delete-routine"]')).toBeNull();
    expect(host.querySelector('[data-ui-placement="core/schedules.filter-sources"]')).toBeNull();

    // Two overflow buttons: header overflow (refresh-subscriptions) + row overflow (skip-next, edit-routine)
    const moreLabel = t("settings-ui-layout.item_header_more");
    const moreBtns = [...host.querySelectorAll<HTMLButtonElement>(`button[aria-label="${moreLabel}"]`)];
    expect(moreBtns).toHaveLength(2);
    await act(async () => moreBtns[1]!.click());
    const rowMenuItems = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')];
    expect(rowMenuItems).toHaveLength(2);
    await act(async () => rowMenuItems[0]!.click());
    expect(onSelectItem).toHaveBeenCalledWith(regionId, "core/schedules.skip-next", moreBtns[1]);

    // X-Ray shows hidden controls
    act(() => {
      root.render(
        <SchedulesScene
          formFactor="compact"
          regionsById={regionsById}
          activeRegionId={regionId}
          focusedItemId={null}
          showHidden={true}
          onSelectZone={onSelectZone}
          onSelectItem={onSelectItem}
        />,
      );
    });
    expect(host.querySelector('[data-ui-placement="core/schedules.delete-routine"][data-ui-ghost="true"]')).not.toBeNull();
    expect(host.querySelector('[data-ui-placement="core/schedules.filter-sources"][data-ui-ghost="true"]')).not.toBeNull();
  });

  it("DevicesScene renders cards, view-mode, setup actions, footnote, overflow menu, and ghosted hidden controls", async () => {
    const onSelectZone = vi.fn();
    const onSelectItem = vi.fn();
    const regionId = "core/devices.actions";
    const regionsById = buildRegions(regionId, [
      { id: "core/devices.view-mode", visibility: "pinned" },
      { id: "core/devices.load-definition", visibility: "hidden" },
      { id: "core/devices.add-computer", visibility: "pinned" },
      { id: "core/devices.copy-setup", visibility: "pinned" },
      { id: "core/devices.share-setup", visibility: "more" },
      { id: "core/devices.connection-details", visibility: "pinned" },
      { id: "core/devices.paired-devices", visibility: "more" },
    ]);

    act(() => {
      root.render(
        <DevicesScene
          formFactor="regular"
          regionsById={regionsById}
          activeRegionId={regionId}
          focusedItemId="core/devices.view-mode"
          showHidden={false}
          onSelectZone={onSelectZone}
          onSelectItem={onSelectItem}
        />,
      );
    });

    expect(host.querySelector('[data-ui-placement="core/devices.view-mode"][data-ui-focused="true"]')).not.toBeNull();
    expect(host.querySelector('[data-ui-placement="core/devices.add-computer"]')).not.toBeNull();
    expect(host.querySelector('[data-ui-placement="core/devices.copy-setup"]')).not.toBeNull();
    expect(host.querySelector('[data-ui-placement="core/devices.load-definition"]')).toBeNull();

    const moreBtn = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("settings-ui-layout.item_header_more")}"]`)!;
    await act(async () => moreBtn.click());
    const items = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')];
    expect(items).toHaveLength(2);
    await act(async () => items[0]!.click());
    expect(onSelectItem).toHaveBeenCalledWith(regionId, "core/devices.share-setup", moreBtn);

    act(() => {
      root.render(
        <DevicesScene
          formFactor="compact"
          regionsById={regionsById}
          activeRegionId={regionId}
          focusedItemId={null}
          showHidden={true}
          onSelectZone={onSelectZone}
          onSelectItem={onSelectItem}
        />,
      );
    });
    expect(host.querySelector('[data-ui-placement="core/devices.load-definition"][data-ui-ghost="true"]')).not.toBeNull();
  });

  it("SpacesScene handles header actions, linked task controls, Space Notes edit button, overflow, and X-Ray", async () => {
    const onSelectZone = vi.fn();
    const onSelectItem = vi.fn();
    const regionId = "core/projects.spaces-actions";
    const regionsById = buildRegions(regionId, [
      { id: "core/projects.space-history", visibility: "pinned" },
      { id: "core/projects.space-new-chat", visibility: "pinned" },
      { id: "core/projects.space-refresh", visibility: "hidden" },
      { id: "core/projects.space-pin", visibility: "more" },
      { id: "core/projects.space-mute", visibility: "more" },
      { id: "core/projects.space-edit-readme", visibility: "pinned" },
      { id: "core/projects.space-archive", visibility: "more" },
      { id: "core/projects.space-link-todo", visibility: "pinned" },
      { id: "core/projects.space-unlink-todo", visibility: "hidden" },
    ]);

    act(() => {
      root.render(
        <SpacesScene
          formFactor="regular"
          regionsById={regionsById}
          activeRegionId={regionId}
          focusedItemId="core/projects.space-edit-readme"
          showHidden={false}
          onSelectZone={onSelectZone}
          onSelectItem={onSelectItem}
        />,
      );
    });

    expect(host.querySelector('[data-ui-placement="core/projects.space-history"]')).not.toBeNull();
    expect(host.querySelector('[data-ui-placement="core/projects.space-edit-readme"][data-ui-focused="true"]')).not.toBeNull();
    expect(host.querySelector('[data-ui-placement="core/projects.space-link-todo"]')).not.toBeNull();
    expect(host.querySelector('[data-ui-placement="core/projects.space-refresh"]')).toBeNull();

    const moreBtn = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("settings-ui-layout.item_header_more")}"]`)!;
    await act(async () => moreBtn.click());
    const items = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')];
    expect(items).toHaveLength(3);
    await act(async () => items[0]!.click());
    expect(onSelectItem).toHaveBeenCalledWith(regionId, "core/projects.space-pin", moreBtn);

    act(() => {
      root.render(
        <SpacesScene
          formFactor="compact"
          regionsById={regionsById}
          activeRegionId={regionId}
          focusedItemId={null}
          showHidden={true}
          onSelectZone={onSelectZone}
          onSelectItem={onSelectItem}
        />,
      );
    });
    expect(host.querySelector('[data-ui-placement="core/projects.space-refresh"][data-ui-ghost="true"]')).not.toBeNull();
    expect(host.querySelector('[data-ui-placement="core/projects.space-unlink-todo"][data-ui-ghost="true"]')).not.toBeNull();
  });

  it("WebDocumentPreviewScene mirrors PanelHeader toolbar projection in desktop and phone views", async () => {
    const onSelectZone = vi.fn();
    const onSelectItem = vi.fn();
    const regionId = "core/web-and-document-preview.toolbar";
    const regionsById = buildRegions(regionId, [
      { id: "core/web-and-document-preview.copy-link", visibility: "more" },
      { id: "core/web-and-document-preview.open-tab", visibility: "pinned" },
    ]);

    act(() => {
      root.render(
        <WebDocumentPreviewScene
          formFactor="regular"
          regionsById={regionsById}
          activeRegionId={regionId}
          focusedItemId="core/web-and-document-preview.open-tab"
          showHidden={false}
          onSelectZone={onSelectZone}
          onSelectItem={onSelectItem}
        />,
      );
    });

    const openTab = host.querySelector<HTMLElement>('[data-ui-placement="core/web-and-document-preview.open-tab"][data-ui-focused="true"]')!;
    expect(openTab).not.toBeNull();
    expect(host.querySelector('[data-ui-placement="core/web-and-document-preview.copy-link"]')).toBeNull();
    await act(async () => openTab.click());
    expect(onSelectItem).toHaveBeenCalledWith(regionId, "core/web-and-document-preview.open-tab", openTab);

    const moreBtn = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("settings-ui-layout.item_header_more")}"]`)!;
    await act(async () => moreBtn.click());
    const items = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')];
    expect(items).toHaveLength(1);
    await act(async () => items[0]!.click());
    expect(onSelectItem).toHaveBeenCalledWith(regionId, "core/web-and-document-preview.copy-link", moreBtn);

    // Hidden X-Ray in compact phone view
    const hiddenRegions = buildRegions(
      regionId,
      [
        { id: "core/web-and-document-preview.copy-link", visibility: "hidden" },
        { id: "core/web-and-document-preview.open-tab", visibility: "pinned" },
      ],
      "compact",
    );
    act(() => {
      root.render(
        <WebDocumentPreviewScene
          formFactor="compact"
          regionsById={hiddenRegions}
          activeRegionId={regionId}
          focusedItemId={null}
          showHidden={true}
          onSelectZone={onSelectZone}
          onSelectItem={onSelectItem}
        />,
      );
    });
    expect(host.querySelector('[data-ui-placement="core/web-and-document-preview.copy-link"][data-ui-ghost="true"]')).not.toBeNull();
  });
});

describe("WorkbenchToolbar & WorkbenchSearch secondary scene integration", () => {
  function Harness() {
    const controller = useWorkbenchController({});
    const { navigation, layout, sidebar } = controller;
    return (
      <div ref={navigation.workbenchRef}>
        <WorkbenchToolbar
          controller={controller}
          previewDark={false}
          effectiveScale={1}
          zoomPercent={100}
          isViewModified={false}
          onStepZoom={() => {}}
          onResetView={() => {}}
        />
        <div data-testid="active-scene">{navigation.scene}</div>
        <InterfaceLayoutPreview
          assistantName={layout.assistantName}
          formFactor={navigation.previewViewport}
          scene={navigation.scene}
          regionsById={layout.regionsById}
          navArrangement={sidebar.navArrangement}
          activeRegionId={navigation.activeRegionId}
          focusedItemId={navigation.focusedItemId}
          showHidden={navigation.showHidden}
          onSelectZone={navigation.handleSelectZone}
          onSelectItem={navigation.handleSelectItem}
        />
      </div>
    );
  }

  it("switches all 5 secondary scenes via the toolbar More menu and via WorkbenchSearch auto-scene navigation", async () => {
    await act(async () => {
      root.render(<Harness />);
    });

    // 1. Switch through the compact More scenes menu in WorkbenchToolbar
    const trigger = host.querySelector<HTMLButtonElement>('[data-testid="uil-scene-more-trigger"]')!;
    expect(trigger).not.toBeNull();

    const secondaryChecks: Array<{ scene: WorkbenchScene; testId: string }> = [
      { scene: "messages", testId: "uil-preview-messages" },
      { scene: "schedules", testId: "uil-preview-schedules" },
      { scene: "devices", testId: "uil-preview-devices" },
      { scene: "spaces", testId: "uil-preview-spaces" },
      { scene: "web_preview", testId: "uil-preview-web-preview" },
    ];

    for (const { scene, testId } of secondaryChecks) {
      await act(async () => trigger.click());
      const option = host.querySelector<HTMLButtonElement>(`[data-scene-btn="${scene}"]`)!;
      expect(option).not.toBeNull();
      await act(async () => option.click());
      expect(host.querySelector('[data-testid="active-scene"]')?.textContent).toBe(scene);
      expect(host.querySelector(`[data-testid="${testId}"]`)).not.toBeNull();
      expect(trigger.dataset.active).toBe("true");
    }

    // Return to Chat via primary tab rail
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-scene-btn="chat"]')!.click();
    });
    expect(host.querySelector('[data-testid="active-scene"]')?.textContent).toBe("chat");

    // 2. Selecting items from each of the 5 regions via WorkbenchSearch automatically switches to the true scene & highlights item
    const searchChecks: Array<{ query: string; itemId: string; expectedScene: WorkbenchScene; testId: string }> = [
      {
        query: t("settings-ui-layout.item_messages_new_collab"),
        itemId: "core/messages.new-collaboration",
        expectedScene: "messages",
        testId: "uil-preview-messages",
      },
      {
        query: t("settings-ui-layout.item_schedules_new_routine"),
        itemId: "core/schedules.new-routine",
        expectedScene: "schedules",
        testId: "uil-preview-schedules",
      },
      {
        query: t("settings-ui-layout.item_devices_add_computer"),
        itemId: "core/devices.add-computer",
        expectedScene: "devices",
        testId: "uil-preview-devices",
      },
      {
        query: t("settings-ui-layout.item_spaces_new_chat"),
        itemId: "core/projects.space-new-chat",
        expectedScene: "spaces",
        testId: "uil-preview-spaces",
      },
      {
        query: t("settings-ui-layout.item_web_preview_open_tab"),
        itemId: "core/web-and-document-preview.open-tab",
        expectedScene: "web_preview",
        testId: "uil-preview-web-preview",
      },
    ];

    const input = host.querySelector<HTMLInputElement>('[data-testid="uil-search-input"]')!;
    const setInputValue = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;

    for (const { query, itemId, expectedScene, testId } of searchChecks) {
      await act(async () => {
        input.focus();
        setInputValue.call(input, query);
        input.dispatchEvent(new Event("input", { bubbles: true }));
      });
      const resultBtn = host.querySelector<HTMLButtonElement>(`[data-search-result="${itemId}"]`)!;
      expect(resultBtn, `expected search result for ${itemId}`).not.toBeNull();
      await act(async () => resultBtn.click());
      expect(host.querySelector('[data-testid="active-scene"]')?.textContent).toBe(expectedScene);
      expect(host.querySelector(`[data-testid="${testId}"]`)).not.toBeNull();
      expect(host.querySelector(`[data-ui-placement="${itemId}"][data-ui-focused="true"]`)).not.toBeNull();
    }
  });
});
