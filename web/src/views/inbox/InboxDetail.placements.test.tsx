// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { InboxItem } from "../../lib/inbox";
import type { PublicPlacements } from "../../lib/ui-placements-client";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRegionID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementBucket,
  type UIPlacementVisibility,
} from "../../lib/ui-placements-wire";

const placementsState = vi.hoisted(() => ({
  value: undefined as PublicPlacements | undefined,
  narrow: false,
}));

vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({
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

vi.mock("../../lib/ui-placements-client", async (original) => ({
  ...(await original<typeof import("../../lib/ui-placements-client")>()),
  usePublicUIPlacements: () => placementsState.value,
}));

vi.mock("../../lib/viewport", async (original) => ({
  ...(await original<typeof import("../../lib/viewport")>()),
  useMedia: () => placementsState.narrow,
}));

vi.mock("../../lib/extension-slots", () => ({ useInboxItemPlace: () => undefined }));
vi.mock("../../lib/translate", () => ({ useTranslatePrefs: () => ({ enabled: false }), hubTranslation: () => undefined }));
vi.mock("./ConnectorThread", async (original) => ({
  ...(await original<typeof import("./ConnectorThread")>()),
  ConnectorBody: () => null,
}));

import { initI18n, t } from "../../i18n";
import { settleRosterDefault } from "../../lib/manager-choice";
import { InboxDetail } from "./InboxDetail";
import { DraftCard, StatusMenu } from "./InboxParts";
import {
  INBOX_CREATE_TODO,
  INBOX_DETAIL_STATUS,
  INBOX_DETAIL_TOOLBAR_REGION,
  INBOX_HAND_OFF,
  INBOX_HANDOFF_IMAGES,
  INBOX_LINK_TASK,
  INBOX_OPEN_SOURCE,
  INBOX_REPLY_QUOTE,
  projectInboxDetailToolbar,
} from "./inbox-detail-toolbar-placements";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
settleRosterDefault();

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

const defaultGlobalBucket: UIPlacementBucket = {
  scope: uIPlacementScope("global"),
  region_id: uIPlacementRegionID(INBOX_DETAIL_TOOLBAR_REGION),
  entries: [
    webEntry(INBOX_LINK_TASK, "pinned"),
    webEntry(INBOX_CREATE_TODO, "pinned"),
    webEntry(INBOX_OPEN_SOURCE, "more"),
    webEntry(INBOX_HAND_OFF, "more"),
    webEntry(INBOX_DETAIL_STATUS, "pinned"),
    webEntry(INBOX_REPLY_QUOTE, "pinned"),
    webEntry(INBOX_HANDOFF_IMAGES, "hidden"),
  ],
};

const defaultCompactBucket: UIPlacementBucket = {
  scope: uIPlacementScope("web:compact"),
  region_id: uIPlacementRegionID(INBOX_DETAIL_TOOLBAR_REGION),
  entries: [
    webEntry(INBOX_LINK_TASK, "more"),
    webEntry(INBOX_CREATE_TODO, "more"),
  ],
};

function makeSnapshot(overrides: UIPlacementBucket[] = []): PublicPlacements {
  return {
    layout: {
      owner,
      revision: uIPlacementRevision("rev-1"),
      baseline: [defaultGlobalBucket, defaultCompactBucket],
      overrides,
    },
    recommendation: {
      digest: "digest-1",
      baseline: [defaultGlobalBucket, defaultCompactBucket],
    },
  };
}

const sampleItem: InboxItem = {
  id: "larkcli:example",
  source: "larkcli",
  kind: "dm",
  account: "larkcli",
  account_name: "Feishu",
  preview: "Synthetic message",
  title: "Example conversation",
  count: 1,
  tier: "action",
  connector: {
    thread: "larkcli:chat:oc_example",
    can_reply: true,
    open_url: "https://applink.larksuite.com/client/chat/open?openChatId=oc_example",
  },
};

describe("projectInboxDetailToolbar", () => {
  it("matches bundled desktop and phone defaults and honors overrides and unadopted baselines", () => {
    const regularBundled = projectInboxDetailToolbar(undefined, "regular");
    expect(regularBundled.pinnedHeader).toEqual([INBOX_LINK_TASK, INBOX_CREATE_TODO]);
    expect(regularBundled.moreHeader).toEqual([INBOX_OPEN_SOURCE, INBOX_HAND_OFF]);
    expect(regularBundled.showDetailStatus).toBe(true);
    expect(regularBundled.showReplyQuote).toBe(true);
    expect(regularBundled.showHandoffImages).toBe(false);

    const compactBundled = projectInboxDetailToolbar(undefined, "compact");
    expect(compactBundled.pinnedHeader).toEqual([]);
    expect(compactBundled.moreHeader).toEqual([INBOX_LINK_TASK, INBOX_CREATE_TODO, INBOX_OPEN_SOURCE, INBOX_HAND_OFF]);

    const snapshot = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(INBOX_DETAIL_TOOLBAR_REGION),
        entries: [
          { id: uIPlacementID(INBOX_OPEN_SOURCE), visibility: "pinned" },
          { id: uIPlacementID(INBOX_HAND_OFF), visibility: "pinned" },
          { id: uIPlacementID(INBOX_DETAIL_STATUS), visibility: "hidden" },
          { id: uIPlacementID(INBOX_REPLY_QUOTE), visibility: "hidden" },
          { id: uIPlacementID(INBOX_HANDOFF_IMAGES), visibility: "pinned" },
        ],
      },
    ]);

    const projected = projectInboxDetailToolbar(snapshot, "regular");
    expect(projected.pinnedHeader).toEqual([INBOX_LINK_TASK, INBOX_CREATE_TODO, INBOX_OPEN_SOURCE, INBOX_HAND_OFF]);
    expect(projected.moreHeader).toEqual([]);
    expect(projected.showDetailStatus).toBe(false);
    expect(projected.showReplyQuote).toBe(false);
    expect(projected.showHandoffImages).toBe(true);
  });
});

describe("InboxDetail runtime placement wiring", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(async () => {
    await initI18n("en");
    placementsState.value = undefined;
    placementsState.narrow = false;
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(async () => {
    act(() => root.unmount());
    host.remove();
    document.body.innerHTML = "";
    placementsState.value = undefined;
    placementsState.narrow = false;
    vi.restoreAllMocks();
    await initI18n("zh-Hans");
  });

  it("pins open-source and hand-off into the header when promoted while keeping Done and More host-protected", async () => {
    placementsState.value = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(INBOX_DETAIL_TOOLBAR_REGION),
        entries: [
          { id: uIPlacementID(INBOX_OPEN_SOURCE), visibility: "pinned" },
          { id: uIPlacementID(INBOX_HAND_OFF), visibility: "pinned" },
        ],
      },
    ]);

    await act(async () => {
      root.render(<InboxDetail item={sampleItem} loaded />);
    });

    expect(host.querySelector(`[data-ui-placement="${INBOX_OPEN_SOURCE}"]`)).not.toBeNull();
    expect(host.querySelector(`[data-ui-placement="${INBOX_HAND_OFF}"]`)).not.toBeNull();
    expect(host.querySelector('[data-ui-protected="true"]')).not.toBeNull();
    expect(host.querySelector(`button[aria-label="${t("inbox-inboxdetail.more")}"]`)).not.toBeNull();
  });

  it("hides StatusMenu when core/inbox.detail-status is hidden and keeps DraftCard send host-protected", async () => {
    const draftItem: InboxItem = {
      ...sampleItem,
      agent: { state: "drafted", draft: "Ready reply" },
    };
    const docRow = { ref: "row-1", id: "row-1", title: "Release row", cells: {} };
    const docStatus = { field: "status", name: "Status", value: "Open", options: [{ name: "Open", color: "#22c55e" }] };

    await act(async () => {
      root.render(
        <div>
          <StatusMenu it={draftItem} row={docRow} status={docStatus} />
          <DraftCard it={draftItem} onEdit={() => {}} onSend={() => {}} />
        </div>,
      );
    });
    expect(host.querySelector(`[data-ui-placement="${INBOX_DETAIL_STATUS}"]`)).not.toBeNull();
    expect(host.querySelector('[data-ui-protected="true"]')).not.toBeNull();

    placementsState.value = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(INBOX_DETAIL_TOOLBAR_REGION),
        entries: [{ id: uIPlacementID(INBOX_DETAIL_STATUS), visibility: "hidden" }],
      },
    ]);

    await act(async () => {
      root.render(
        <div>
          <StatusMenu it={draftItem} row={docRow} status={docStatus} />
          <DraftCard it={draftItem} onEdit={() => {}} onSend={() => {}} />
        </div>,
      );
    });

    expect(host.querySelector(`[data-ui-placement="${INBOX_DETAIL_STATUS}"]`)).toBeNull();
    expect(host.querySelector('[data-ui-protected="true"]')).not.toBeNull();
  });
});
