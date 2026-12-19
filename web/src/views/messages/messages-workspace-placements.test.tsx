// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { PublicPlacements } from "../../lib/ui-placements-client";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRegionID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementEntry,
  type UIPlacementVisibility,
} from "../../lib/ui-placements-wire";
import {
  MESSAGES_COLLABORATION_MENTIONS,
  MESSAGES_COLLABORATION_QUARANTINE,
  MESSAGES_NEW_COLLABORATION,
  MESSAGES_PIN,
  MESSAGES_REFRESH,
  MESSAGES_SETTINGS,
  MESSAGES_WORKSPACE_TOOLBAR_REGION,
  projectMessagesWorkspaceToolbar,
} from "./messages-workspace-placements";

const placementsState = vi.hoisted(() => ({ value: undefined as PublicPlacements | undefined }));
const narrowState = vi.hoisted(() => ({ value: false }));
const collabDetailMock = vi.hoisted(() => vi.fn());

vi.mock("../../lib/ui-placements-client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../lib/ui-placements-client")>();
  return {
    ...actual,
    usePublicUIPlacements: () => placementsState.value,
  };
});

vi.mock("../../ui/media-query", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../ui/media-query")>();
  return {
    ...actual,
    useMedia: (query: string) => (query === actual.NARROW ? narrowState.value : false),
  };
});

vi.mock("../../lib/collab", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../lib/collab")>();
  return {
    ...actual,
    collabGroup: collabDetailMock,
  };
});

import { initI18n } from "../../i18n";
import { resolveMessagingCapabilities, type MessagingSourceProvider } from "../../lib/messaging-sources";
import { CollabThread } from "./CollabThread";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const OWNER = {
  kind: "hub_public" as const,
  hub_scope: "hub-test",
  manager_id: uIPlacementManagerID("m-owner"),
};

const webEntry = (id: string, visibility: UIPlacementVisibility): UIPlacementEntry => ({
  id: uIPlacementID(id),
  visibility,
  binding: { hosts: ["web"] },
});

const RECOMMENDED_ENTRIES: UIPlacementEntry[] = [
  webEntry(MESSAGES_PIN, "pinned"),
  webEntry(MESSAGES_REFRESH, "pinned"),
  webEntry(MESSAGES_NEW_COLLABORATION, "pinned"),
  webEntry(MESSAGES_SETTINGS, "pinned"),
  webEntry(MESSAGES_COLLABORATION_MENTIONS, "pinned"),
  webEntry(MESSAGES_COLLABORATION_QUARANTINE, "pinned"),
];

function makePlacements(opts?: {
  adopted?: boolean;
  overrides?: PublicPlacements["layout"]["overrides"];
  limit?: number;
}): PublicPlacements {
  const bucket = {
    scope: uIPlacementScope("global"),
    region_id: uIPlacementRegionID(MESSAGES_WORKSPACE_TOOLBAR_REGION),
    entries: RECOMMENDED_ENTRIES,
    ...(opts?.limit !== undefined ? { limit: opts.limit } : {}),
  };
  return {
    layout: {
      owner: OWNER,
      revision: uIPlacementRevision("rev-1"),
      baseline: opts?.adopted === false ? [] : [bucket],
      overrides: opts?.overrides ?? [],
    },
    recommendation: {
      digest: "digest-msg-1",
      baseline: [bucket],
    },
  };
}

describe("core/messages.workspace-toolbar projection & runtime wiring", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(async () => {
    placementsState.value = undefined;
    narrowState.value = false;
    collabDetailMock.mockReset();
    await initI18n("en");
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.restoreAllMocks();
  });

  it("matches bundled defaults on legacy Hub, unadopted baseline, and Phase 5-0 baseline", () => {
    const legacy = projectMessagesWorkspaceToolbar(undefined, "regular");
    const unadopted = projectMessagesWorkspaceToolbar(makePlacements({ adopted: false }), "regular");
    const adopted = projectMessagesWorkspaceToolbar(makePlacements(), "regular");

    for (const res of [legacy, unadopted, adopted]) {
      expect(res.headerPinned).toEqual([
        MESSAGES_PIN,
        MESSAGES_REFRESH,
        MESSAGES_NEW_COLLABORATION,
        MESSAGES_SETTINGS,
      ]);
      expect(res.headerMore).toEqual([]);
      expect(res.visibility[MESSAGES_COLLABORATION_MENTIONS]).toBe("pinned");
      expect(res.visibility[MESSAGES_COLLABORATION_QUARANTINE]).toBe("pinned");
    }
  });

  it("reorders and tucks header actions and applies limit overflow", () => {
    const snapshot = makePlacements({
      limit: 2,
      overrides: [{
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(MESSAGES_WORKSPACE_TOOLBAR_REGION),
        entries: [{ id: uIPlacementID(MESSAGES_SETTINGS), visibility: "more" }],
        order: [uIPlacementID(MESSAGES_REFRESH), uIPlacementID(MESSAGES_PIN)],
      }],
    });
    const res = projectMessagesWorkspaceToolbar(snapshot, "regular");
    expect(res.headerPinned).toEqual([MESSAGES_REFRESH, MESSAGES_PIN]);
    expect(res.headerMore).toEqual([MESSAGES_NEW_COLLABORATION, MESSAGES_SETTINGS]);
  });

  it("wires CollabThread quick mentions and late-replies quarantine tray to live placements", async () => {
    collabDetailMock.mockResolvedValue({
      group: { id: "g1", title: "Release Group" },
      members: [
        { participant_id: "alice", display_name: "Alice", kind: "agent", role: "member" },
      ],
      messages: [
        {
          id: "m1",
          position: 1,
          sender_id: "alice",
          sender_kind: "agent",
          kind: "message",
          text: "Late reply",
          revision: 1,
          created_at: new Date().toISOString(),
          returned_after_takeover: true,
        },
      ],
    });
    const source = { id: "collab", extension: "collaboration", name: "Collab", capabilities: ["send"] };
    const provider: MessagingSourceProvider = {
      source,
      capabilities: resolveMessagingCapabilities(source),
      status: vi.fn(),
      conversations: vi.fn(),
      messages: vi.fn(),
      send: vi.fn(),
      mediaUrl: vi.fn(() => ""),
    };

    await act(async () => {
      root.render(<CollabThread provider={provider} conversationId="g1" />);
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(host.querySelector(`[data-ui-placement="${MESSAGES_COLLABORATION_MENTIONS}"]`)).not.toBeNull();
    expect(host.querySelector(`[data-ui-placement="${MESSAGES_COLLABORATION_QUARANTINE}"]`)).not.toBeNull();

    placementsState.value = makePlacements({
      overrides: [{
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(MESSAGES_WORKSPACE_TOOLBAR_REGION),
        entries: [
          { id: uIPlacementID(MESSAGES_COLLABORATION_MENTIONS), visibility: "hidden" },
          { id: uIPlacementID(MESSAGES_COLLABORATION_QUARANTINE), visibility: "hidden" },
        ],
      }],
    });
    await act(async () => {
      root.render(<CollabThread provider={provider} conversationId="g1" />);
      await Promise.resolve();
    });
    expect(host.querySelector(`[data-ui-placement="${MESSAGES_COLLABORATION_MENTIONS}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${MESSAGES_COLLABORATION_QUARANTINE}"]`)).toBeNull();
  });
});
