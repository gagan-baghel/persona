// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { PublicPlacements } from "../lib/ui-placements-client";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRegionID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementBucket,
  type UIPlacementVisibility,
} from "../lib/ui-placements-wire";

const placementsState = vi.hoisted(() => ({
  value: undefined as PublicPlacements | undefined,
  assistant: undefined as Record<string, unknown> | undefined,
}));

vi.mock("../lib/ui-placements-client", async (original) => ({
  ...(await original<typeof import("../lib/ui-placements-client")>()),
  usePublicUIPlacements: () => placementsState.value,
}));

vi.mock("../lib/store", async (original) => {
  const real = await original<typeof import("../lib/store")>();
  return {
    ...real,
    useStore: <T,>(sel: (s: ReturnType<typeof real.getState>) => T) =>
      real.useStore((s) =>
        sel({
          ...s,
          loaded: true,
          assistant: (placementsState.assistant ?? s.assistant) as never,
        }),
      ),
  };
});

import { initI18n } from "../i18n";
import { setMessagesHome } from "../lib/messages-home";
import { PhoneTabBar } from "./shell/navigation/PhoneTabBar";
import {
  MOBILE_TAB_BAR_REGION,
  PHONE_EXTERNAL_CHATS_TAB,
  PHONE_MESSAGES_TAB,
  projectMobileTabBar,
} from "./phone-tab-bar-placements";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const owner = {
  kind: "hub_public" as const,
  hub_scope: "hub-1",
  manager_id: uIPlacementManagerID("default"),
};

const webEntry = (id: string, visibility: UIPlacementVisibility) => ({
  id: uIPlacementID(id),
  visibility,
  binding: { hosts: ["web"] },
});

const defaultTabBarBucket: UIPlacementBucket = {
  scope: uIPlacementScope("global"),
  region_id: uIPlacementRegionID(MOBILE_TAB_BAR_REGION),
  limit: 4,
  entries: [
    webEntry(PHONE_MESSAGES_TAB, "hidden"),
    webEntry(PHONE_EXTERNAL_CHATS_TAB, "pinned"),
  ],
};

function makeSnapshot(overrides: UIPlacementBucket[] = []): PublicPlacements {
  return {
    layout: {
      owner,
      revision: uIPlacementRevision("rev-1"),
      baseline: [defaultTabBarBucket],
      overrides,
    },
    recommendation: {
      digest: "digest-1",
      baseline: [defaultTabBarBucket],
    },
  };
}

describe("projectMobileTabBar", () => {
  it("matches server defaults (Limit 4, phone-external-chats pinned, phone-messages hidden)", () => {
    const withExt = projectMobileTabBar(makeSnapshot(), { hasExternal: true, legacyMessagesHome: false });
    expect(withExt.optionalTabs).toEqual(["external"]);
    expect(withExt.allowMessagesRoute).toBe(false);

    const withoutExt = projectMobileTabBar(makeSnapshot(), { hasExternal: false, legacyMessagesHome: false });
    expect(withoutExt.optionalTabs).toEqual([]);
  });

  it("caps optional tabs by Limit (default 4 -> 1 optional, 3 -> 0 optional, 5 -> 2 optional) and honors order", () => {
    const bothPinnedDefaultLimit = makeSnapshot([
      {
        scope: uIPlacementScope("web:compact"),
        region_id: uIPlacementRegionID(MOBILE_TAB_BAR_REGION),
        entries: [{ id: uIPlacementID(PHONE_MESSAGES_TAB), visibility: "pinned" }],
      },
    ]);
    // Messages precedes external in default order, so Limit 4 keeps messages and drops external.
    expect(projectMobileTabBar(bothPinnedDefaultLimit, { hasExternal: true, legacyMessagesHome: false }).optionalTabs).toEqual(["messages"]);

    const bothPinnedLimit5Reordered = makeSnapshot([
      {
        scope: uIPlacementScope("web:compact"),
        region_id: uIPlacementRegionID(MOBILE_TAB_BAR_REGION),
        limit: 5,
        order: [uIPlacementID(PHONE_EXTERNAL_CHATS_TAB), uIPlacementID(PHONE_MESSAGES_TAB)],
        entries: [{ id: uIPlacementID(PHONE_MESSAGES_TAB), visibility: "pinned" }],
      },
    ]);
    expect(projectMobileTabBar(bothPinnedLimit5Reordered, { hasExternal: true, legacyMessagesHome: false }).optionalTabs).toEqual([
      "external",
      "messages",
    ]);

    const limit3 = makeSnapshot([
      {
        scope: uIPlacementScope("web:compact"),
        region_id: uIPlacementRegionID(MOBILE_TAB_BAR_REGION),
        limit: 3,
      },
    ]);
    expect(projectMobileTabBar(limit3, { hasExternal: true, legacyMessagesHome: false }).optionalTabs).toEqual([]);
  });
});

describe("PhoneTabBar runtime placement wiring", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(async () => {
    await initI18n("en");
    placementsState.value = undefined;
    placementsState.assistant = {
      machine_id: "m1",
      main: "main-chat",
      conversations: [
        { machine_id: "m1", session_id: "main-chat", title: "Persona", cwd: "/work", status: "idle", state: "idle", assistant: true },
        { machine_id: "m1", session_id: "ext-1", title: "Lark Group", cwd: "/work", status: "idle", state: "idle", assistant: true, origin: "lark_agent" },
      ],
    };
    setMessagesHome(false);
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(async () => {
    act(() => root.unmount());
    host.remove();
    document.body.innerHTML = "";
    placementsState.value = undefined;
    setMessagesHome(false);
    await initI18n("zh-Hans");
  });

  const renderedIds = () => [...host.querySelectorAll<HTMLElement>("a[data-ui-placement]")].map((el) => el.dataset.uiPlacement);

  it("renders default 4 tabs and always protects Assistant, Agents, and Settings", () => {
    placementsState.value = makeSnapshot();
    act(() => {
      root.render(<PhoneTabBar route={{ name: "persona" }} />);
    });
    expect(renderedIds()).toEqual([
      "protected/phone.assistant",
      "protected/phone.agents",
      PHONE_EXTERNAL_CHATS_TAB,
      "protected/phone.settings",
    ]);
    expect(host.querySelectorAll('a[data-ui-protected="true"]')).toHaveLength(3);
  });

  it("applies web:compact visibility, ordering, and Limit 5 / Limit 3 live", () => {
    placementsState.value = makeSnapshot([
      {
        scope: uIPlacementScope("web:compact"),
        region_id: uIPlacementRegionID(MOBILE_TAB_BAR_REGION),
        limit: 5,
        order: [uIPlacementID(PHONE_EXTERNAL_CHATS_TAB), uIPlacementID(PHONE_MESSAGES_TAB)],
        entries: [{ id: uIPlacementID(PHONE_MESSAGES_TAB), visibility: "pinned" }],
      },
    ]);
    act(() => {
      root.render(<PhoneTabBar route={{ name: "persona" }} />);
    });
    expect(renderedIds()).toEqual([
      "protected/phone.assistant",
      "protected/phone.agents",
      PHONE_EXTERNAL_CHATS_TAB,
      PHONE_MESSAGES_TAB,
      "protected/phone.settings",
    ]);

    // Explicit web:compact override hides messages even if legacy localStorage was enabled.
    setMessagesHome(true);
    placementsState.value = makeSnapshot([
      {
        scope: uIPlacementScope("web:compact"),
        region_id: uIPlacementRegionID(MOBILE_TAB_BAR_REGION),
        limit: 3,
        entries: [
          { id: uIPlacementID(PHONE_MESSAGES_TAB), visibility: "hidden" },
          { id: uIPlacementID(PHONE_EXTERNAL_CHATS_TAB), visibility: "hidden" },
        ],
      },
    ]);
    act(() => {
      root.render(<PhoneTabBar route={{ name: "persona" }} />);
    });
    expect(renderedIds()).toEqual([
      "protected/phone.assistant",
      "protected/phone.agents",
      "protected/phone.settings",
    ]);
  });
});
