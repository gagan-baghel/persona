// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../../../i18n";
import { loadPages } from "../../../../lib/lazy-page";
import type { PublicPlacements } from "../../../../lib/ui-placements-client";
import { webUIPlacementScope, type UIPlacementFormFactor } from "../../../../lib/ui-placements-projection";
import {
  uIPlacementID, uIPlacementManagerID, uIPlacementRegionID, uIPlacementRevision, uIPlacementScope,
  type UIPlacementBucket,
} from "../../../../lib/ui-placements-wire";
import { COMPOSER_ACTIONS_ENTRY_IDS } from "../../../chat/composer-actions-placements";
import {
  CONVERSATION_FILES, CONVERSATION_FIND, CONVERSATION_HEADER_REGION, CONVERSATION_SHARE, CONVERSATION_TASKS,
  conversationHeaderPlacementBinding, projectConversationHeaderPlacements, resolveConversationHeaderPlacements,
  type PlacementID,
} from "../../../chat/conversation-header-placements";
import {
  NAV_CONVERSATION_CREATE as create, NAV_CONVERSATION_DISPLAY as display,
  NAV_CONVERSATION_PINNED_SECTION as pinned, NAV_CONVERSATION_TAG_GROUPS as tags,
  NAV_CONVERSATION_WAITING_SECTION as waiting, NAV_CONVERSATION_RECENT_SECTION as recent,
  SIDEBAR_CONVERSATIONS_REGION, projectSidebarConversations, sidebarConversationsPlacementBinding,
} from "../../../sidebar-placements";
import { InterfaceLayoutPreview } from "../../InterfaceLayoutPreview";
import type { WorkbenchScene } from "../../interface-layout-catalog";
import { createWorkbenchProjection, withNavigationPreferences } from "../projection";
import { PreviewSidebar } from "./PreviewSidebar";
import { ChatScene } from "./scenes/ChatScene";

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

function buildEmptyRegions() {
  const project = createWorkbenchProjection(undefined);
  const base = project(uIPlacementScope("web:regular"), "regular");
  return withNavigationPreferences(base, [], false).regionsById;
}

function renderChat(
  baseline: UIPlacementBucket[], overrides: UIPlacementBucket[], formFactor: UIPlacementFormFactor, width: number, showHidden = false,
) {
  const snapshot: PublicPlacements = {
    layout: {
      owner: { kind: "hub_public", hub_scope: "test", manager_id: uIPlacementManagerID("owner") },
      revision: uIPlacementRevision("first"), baseline, overrides,
    },
    recommendation: { digest: "catalog", baseline },
  };
  const regions = createWorkbenchProjection(snapshot)(webUIPlacementScope(formFactor), formFactor);
  const regionsById = withNavigationPreferences(regions, [], false).regionsById;
  const onSelectItem = vi.fn();
  act(() => root.render(
    <ChatScene formFactor={formFactor} chatLogicalWidth={width} regionsById={regionsById}
      activeRegionId={CONVERSATION_HEADER_REGION} focusedItemId={null} showHidden={showHidden}
      onSelectZone={vi.fn()} onSelectItem={onSelectItem} />,
  ));
  return { snapshot, onSelectItem };
}

describe("sidebar conversation placement fidelity", () => {
  const all = Object.keys(sidebarConversationsPlacementBinding.entries);
  const region_id = uIPlacementRegionID(SIDEBAR_CONVERSATIONS_REGION);
  const scope = webUIPlacementScope("regular");
  const bucket = (ids: string[]): UIPlacementBucket => ({
    region_id, scope: uIPlacementScope("global"),
    entries: ids.map((id) => ({ id: uIPlacementID(id), binding: { hosts: ["web"] }, visibility: "pinned" })),
  });

  it.each([
    { name: "old baseline", adopted: [display, create], order: [], sections: [pinned, tags, waiting, recent] },
    { name: "partial adoption", adopted: [display, create, waiting, recent],
      order: [recent, waiting, create, display], sections: [pinned, tags, recent, waiting] },
    { name: "Recent dragged before Pinned", adopted: [display, create, waiting, recent, pinned],
      order: [recent, create, pinned, display, waiting], sections: [recent, tags, pinned, waiting] },
    { name: "hidden entries", adopted: [display, create, waiting, recent], hidden: [create, recent],
      order: [recent, waiting, create, display], sections: [pinned, tags, waiting] },
    { name: "full baseline", adopted: all, order: [recent, create, waiting, display, tags, pinned],
      sections: [recent, waiting, tags, pinned] },
  ])("keeps the canvas and quick-edit rows in runtime order: $name", ({ adopted, order, sections, hidden = [] }) => {
    const snapshot: PublicPlacements = {
      layout: {
        owner: { kind: "hub_public", hub_scope: "test", manager_id: uIPlacementManagerID("owner") },
        revision: uIPlacementRevision("first"), baseline: [bucket(adopted)],
        overrides: [{ region_id, scope, order: order.map(uIPlacementID),
          entries: hidden.map((id) => ({ id: uIPlacementID(id), visibility: "hidden" })),
        }],
      },
      recommendation: { digest: "catalog", baseline: [bucket(all)] },
    };
    const regions = createWorkbenchProjection(snapshot)(scope, "regular");
    const { regionsById } = withNavigationPreferences(regions, [], false);
    const rows = regionsById.get(region_id)!.items;
    const runtime = projectSidebarConversations(snapshot, "regular");
    expect(runtime.actions).toEqual(hidden.length ? [display] : order.length ? [create, display] : [display, create]);
    expect(runtime.sectionOrder).toEqual(sections);
    expect(rows.filter(({ source }) => source === "adoptable").map(({ item }) => item.id))
      .toEqual(all.filter((id) => !adopted.includes(id)));
    expect(rows.filter(({ visibility }) => visibility !== "hidden").map(({ item }) => item.id)).toEqual([
      "protected/sidebar.main-chat", ...runtime.actions, ...all.slice(2, 5), ...runtime.sectionOrder, ...all.slice(9),
    ]);

    act(() => root.render(
      <PreviewSidebar assistantName="Persona" regionsById={regionsById}
        navArrangement={{ top: [], groups: [], more: [], ids: [], keys: [] }}
        activeRegionId={region_id} focusedItemId={null} showHidden={false}
        onSelectZone={vi.fn()} onSelectItem={vi.fn()} />,
    ));
    const orderedIds = new Set<string>([display, create, pinned, tags, waiting, recent]);
    const placements = host.querySelectorAll<HTMLElement>("[data-ui-placement]");
    expect(Array.from(placements, (node) => node.dataset.uiPlacement!).filter((id) => orderedIds.has(id)))
      .toEqual([...runtime.actions, ...runtime.sectionOrder]);
  });
});

describe("chat placement fidelity", () => {
  it.each([
    ["regular", 996, 0], ["compact", 390, 1], ["regular", 552, 1], ["regular", 996, undefined],
  ] as const)("matches the live %s header at %ipx with limit %s", (factor, width, limit) => {
    const region_id = uIPlacementRegionID(CONVERSATION_HEADER_REGION);
    const ids = Object.keys(conversationHeaderPlacementBinding.entries) as PlacementID[];
    const entries: UIPlacementBucket["entries"] = ids.map((id) => ({
      id: uIPlacementID(id), binding: { hosts: ["web"] },
      visibility: id === CONVERSATION_SHARE ? "more" : id === CONVERSATION_FIND ? "hidden" : "pinned",
    }));
    const { snapshot } = renderChat([{ region_id, scope: uIPlacementScope("global"), entries }], [{
      region_id, scope: webUIPlacementScope(width < 640 ? "compact" : "regular"), limit,
      order: [CONVERSATION_FILES, CONVERSATION_TASKS].map(uIPlacementID),
    }], factor, width);
    const header = host.querySelector<HTMLElement>('[data-testid="uil-preview-chat-header"]')!;
    const offered = ids.filter((id) => factor === "regular" || id !== "core/conversation.locate-in-sidebar");
    const live = resolveConversationHeaderPlacements(width, offered.map((id) => ({ id, onSelect: vi.fn() })),
      projectConversationHeaderPlacements(snapshot.layout, snapshot.recommendation));
    expect(header.dataset.headerExposedIds).toBe(live.toolbar.map((action) => action.key).join(","));
    expect(header.dataset.headerOverflowIds).toBe(live.overflow.map((action) => action.key).join(","));
    expect(header.querySelector('[data-ui-placement="protected/header.more"] button')).not.toBeNull();
    expect(header.querySelector(`[data-ui-placement="${CONVERSATION_TASKS}"]`) !== null).toBe(limit === undefined);
    expect(header.querySelector(`[data-ui-placement="${CONVERSATION_FILES}"]`) !== null).toBe(limit !== 0);
  });

  it.each(["regular", "compact"] as const)("routes reply More rows to their own editor on %s screens", async (factor) => {
    const region = "core/message.more";
    const { onSelectItem } = renderChat([{
      region_id: uIPlacementRegionID(region), scope: uIPlacementScope("global"),
      entries: [
        { id: uIPlacementID("core/message.publish-review"), binding: { hosts: ["web"] }, visibility: "hidden" },
        { id: uIPlacementID("core/message.read-side-threads"), binding: { hosts: ["web"] }, visibility: "more" },
      ],
    }], [], factor, factor === "regular" ? 996 : 390);
    const inline = host.querySelector('[data-ui-placement="core/message.send-to-parent"]');
    expect(Boolean(inline)).toBe(factor === "regular");
    const more = host.querySelector<HTMLButtonElement>(`[data-uil-slot="${region}"] button[aria-label="${t("settings-ui-layout.item_header_more")}"]`)!;
    await act(async () => more.click());
    const rows = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')];
    expect(rows.some(row => row.textContent === t("settings-ui-layout.item_msg_publish_review"))).toBe(false);
    const read = rows.find(row => row.textContent === t("settings-ui-layout.item_msg_read_side_threads"))!;
    await act(async () => read.click());
    expect(onSelectItem).toHaveBeenCalledWith(region, "core/message.read-side-threads", more);
  });

  it("keeps bundled Share in More and hidden previews out of a zero-capacity toolbar", async () => {
    const { onSelectItem } = renderChat([{
      region_id: uIPlacementRegionID(CONVERSATION_HEADER_REGION), scope: uIPlacementScope("global"), limit: 0,
      entries: [
        { id: uIPlacementID(CONVERSATION_TASKS), visibility: "pinned", binding: { hosts: ["web"] } },
        { id: uIPlacementID(CONVERSATION_FILES), visibility: "hidden", binding: { hosts: ["web"] } },
      ],
    }], [], "regular", 996, true);
    const header = host.querySelector<HTMLElement>('[data-testid="uil-preview-chat-header"]')!;
    expect(header.dataset.headerExposedIds?.split(",")).not.toContain(CONVERSATION_SHARE);
    expect(header.dataset.headerOverflowIds?.split(",").slice(0, 2)).toEqual([CONVERSATION_TASKS, CONVERSATION_SHARE]);
    expect(header.querySelector(`[data-ui-placement="${CONVERSATION_FILES}"][data-ui-ghost]`)).not.toBeNull();
    expect(header.dataset.headerExposedIds).not.toContain(CONVERSATION_FILES);
    const more = header.querySelector<HTMLButtonElement>('[data-ui-placement="protected/header.more"] button')!;
    await act(async () => more.click());
    await act(async () => document.querySelector<HTMLElement>('[role="menuitem"]')!.click());
    expect(onSelectItem).toHaveBeenCalledWith(CONVERSATION_HEADER_REGION, CONVERSATION_TASKS, more);
  });

  it.each(["core/composer.model", "core/composer.permission-mode"])("offers %s only through + with all other actions hidden", async (control) => {
    const { onSelectItem } = renderChat([{
      region_id: uIPlacementRegionID("core/composer.actions"), scope: uIPlacementScope("global"),
      entries: COMPOSER_ACTIONS_ENTRY_IDS.map((id) => ({
        id: uIPlacementID(id), binding: { hosts: ["web"] }, visibility: id === control ? "more" : "hidden",
      })),
    }], [], "regular", 996);
    expect(host.querySelector(`[data-ui-placement="${control}"]`)).toBeNull();
    const plus = host.querySelector<HTMLButtonElement>('[data-ui-placement="core/composer.open-attachments"] button')!;
    await act(async () => plus.click());
    const rows = document.querySelectorAll<HTMLElement>('[role="menuitem"]');
    expect(rows).toHaveLength(1);
    await act(async () => rows[0]!.click());
    expect(onSelectItem).toHaveBeenCalledWith("core/composer.actions", control, plus);
  });
});

describe("InterfaceLayoutPreview modular lazy scenes", () => {
  it("renders every lazy business scene cleanly and forwards zone/item selection without side effects", async () => {
    const fetchSpy = vi.fn(() => Promise.resolve(Response.json({})));
    vi.stubGlobal("fetch", fetchSpy);

    const regionsById = buildEmptyRegions();
    const onSelectZone = vi.fn();
    const onSelectItem = vi.fn();
    const navArrangement = { top: [], groups: [], more: [], ids: [], keys: [] };

    const renderScene = async (scene: WorkbenchScene, activeRegionId = "core/conversation.header") => {
      await act(async () => {
        root.render(
          <InterfaceLayoutPreview
            assistantName="Persona"
            formFactor="regular"
            scene={scene}
            regionsById={regionsById}
            navArrangement={navArrangement}
            activeRegionId={activeRegionId}
            focusedItemId={null}
            showHidden={false}
            onSelectZone={onSelectZone}
            onSelectItem={onSelectItem}
          />,
        );
      });
    };

    const sceneChecks: Array<{ scene: WorkbenchScene; testId: string; regionId?: string }> = [
      { scene: "chat", testId: "uil-preview-chat-header" },
      { scene: "files", testId: "uil-real-file-sidepanel" },
      { scene: "terminal", testId: "uil-preview-terminal" },
      { scene: "inbox", testId: "uil-preview-inbox" },
      { scene: "overview", testId: "uil-preview-overview" },
      { scene: "tasks", testId: "uil-preview-tasks" },
      { scene: "agents", testId: "uil-preview-agents" },
      { scene: "messages", testId: "uil-preview-messages", regionId: "core/messages.workspace-toolbar" },
      { scene: "schedules", testId: "uil-preview-schedules", regionId: "core/schedules.automation-toolbar" },
      { scene: "devices", testId: "uil-preview-devices", regionId: "core/devices.actions" },
      { scene: "spaces", testId: "uil-preview-spaces", regionId: "core/projects.spaces-actions" },
      { scene: "web_preview", testId: "uil-preview-web-preview", regionId: "core/web-and-document-preview.toolbar" },
    ];

    for (const { scene, testId, regionId } of sceneChecks) {
      await renderScene(scene, regionId);
      expect(host.querySelector(`[data-testid="${testId}"]`)).not.toBeNull();
      if (regionId) {
        expect(host.querySelector(`[data-uil-slot="${regionId}"]`)).not.toBeNull();
      }
    }

    // Sidebar overlay only mounts on Chat scene when one of the 3 overlay regions is active.
    await renderScene("chat", "core/navigation.sidebar-hover-card");
    expect(host.querySelector('[data-testid="uil-preview-hover-card"]')).not.toBeNull();
    await renderScene("inbox", "core/navigation.sidebar-hover-card");
    expect(host.querySelector('[data-testid="uil-preview-hover-card"]')).toBeNull();

    // Selecting a zone forwards regionId to parent callback.
    const inboxZone = host.querySelector<HTMLElement>('[data-uil-slot="core/inbox.list-toolbar"]')!;
    await act(async () => {
      inboxZone.click();
    });
    expect(onSelectZone).toHaveBeenCalledWith("core/inbox.list-toolbar", inboxZone);
    expect(fetchSpy).not.toHaveBeenCalled();
  });
});
