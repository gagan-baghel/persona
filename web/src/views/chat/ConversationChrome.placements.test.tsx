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
import { Composer } from "../shell/chat/Composer";
import {
  CONVERSATION_CHROME_REGION,
  CONVERSATION_GOAL_BAR,
  CONVERSATION_LEADER_TIMELINE,
  CONVERSATION_NAV_RAIL,
  CONVERSATION_PINNED_ANCHOR_BAR,
  CONVERSATION_QUEUE_STRIP,
  CONVERSATION_RELATION_BAR,
  CONVERSATION_RUNNING_STATUS_BAR,
  CONVERSATION_TOPICS_BAR,
  DEFAULT_CONVERSATION_CHROME,
  projectConversationChrome,
} from "./conversation-chrome-placements";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const owner = { kind: "hub_public" as const, hub_scope: "test-hub", manager_id: uIPlacementManagerID("assistant") };

function webEntry(id: string, visibility: UIPlacementVisibility): UIPlacementEntry {
  return { id: uIPlacementID(id), visibility, binding: { hosts: ["web"] } };
}

function makeChromeSnapshot(
  overrides: UIPlacementEntry[] = [],
  opts: { includeLeaderTimeline?: boolean; leaderDefault?: UIPlacementVisibility } = {},
): PublicPlacements {
  const baselineEntries = [
    webEntry(CONVERSATION_NAV_RAIL, "pinned"),
    webEntry(CONVERSATION_RELATION_BAR, "pinned"),
    webEntry(CONVERSATION_TOPICS_BAR, "pinned"),
    webEntry(CONVERSATION_PINNED_ANCHOR_BAR, "pinned"),
    webEntry(CONVERSATION_GOAL_BAR, "pinned"),
    webEntry(CONVERSATION_RUNNING_STATUS_BAR, "pinned"),
    webEntry(CONVERSATION_QUEUE_STRIP, "pinned"),
    ...(opts.includeLeaderTimeline !== false
      ? [webEntry(CONVERSATION_LEADER_TIMELINE, opts.leaderDefault ?? "hidden")]
      : []),
  ];
  const region_id = uIPlacementRegionID(CONVERSATION_CHROME_REGION);
  return {
    layout: {
      owner,
      revision: uIPlacementRevision("rev-chrome-1"),
      baseline: [{ scope: uIPlacementScope("global"), region_id, entries: baselineEntries }],
      overrides: overrides.length
        ? [{ scope: uIPlacementScope("web:regular"), region_id, entries: overrides }]
        : [],
    },
    recommendation: {
      digest: "digest-chrome",
      baseline: [{ scope: uIPlacementScope("global"), region_id, entries: baselineEntries }],
    },
  };
}

describe("core/conversation.chrome placements (#28869 Phase 8-2)", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
  });

  it("defaults existing 7 chrome slots to shown and leader-timeline to hidden across cold start, new install, upgrade, and old hub", () => {
    const expected = {
      showNavRail: true,
      showRelationBar: true,
      showTopicsBar: true,
      showPinnedAnchorBar: true,
      showGoalBar: true,
      showRunningStatusBar: true,
      showQueueStrip: true,
      showLeaderTimeline: false,
    };
    expect(DEFAULT_CONVERSATION_CHROME).toEqual(expected);
    // Cold start / placements not fetched yet
    expect(projectConversationChrome(undefined, "regular")).toEqual(expected);
    // Fresh install (leader-timeline registered as hidden)
    expect(projectConversationChrome(makeChromeSnapshot(), "regular")).toEqual(expected);
    // Upgrade from older accepted layout without leader-timeline entry
    expect(projectConversationChrome(makeChromeSnapshot([], { includeLeaderTimeline: false }), "regular")).toEqual(expected);
    // Older Hub with empty chrome region
    const emptyHub: PublicPlacements = {
      layout: { owner, revision: uIPlacementRevision("rev-old"), baseline: [], overrides: [] },
      recommendation: { digest: "digest-old", baseline: [] },
    };
    expect(projectConversationChrome(emptyHub, "regular")).toEqual(expected);
  });

  it("enables leader-timeline when explicitly pinned even if zero other chrome entries are hidden (#33369)", () => {
    const snap = makeChromeSnapshot([{ id: uIPlacementID(CONVERSATION_LEADER_TIMELINE), visibility: "pinned" }]);
    expect(projectConversationChrome(snap, "regular")).toEqual({
      ...DEFAULT_CONVERSATION_CHROME,
      showLeaderTimeline: true,
    });
    // Compact scope remains hidden until opted in on compact
    expect(projectConversationChrome(snap, "compact")).toEqual(DEFAULT_CONVERSATION_CHROME);
  });

  it("keeps leader-timeline false when binding is missing, non-web, or visibility is not pinned", () => {
    const region_id = uIPlacementRegionID(CONVERSATION_CHROME_REGION);
    const makeSingle = (entry: UIPlacementEntry): PublicPlacements => ({
      layout: {
        owner,
        revision: uIPlacementRevision("rev-binding"),
        baseline: [{ scope: uIPlacementScope("global"), region_id, entries: [entry] }],
        overrides: [],
      },
      recommendation: { digest: "digest-binding", baseline: [] },
    });
    // Missing binding
    expect(projectConversationChrome(makeSingle({ id: uIPlacementID(CONVERSATION_LEADER_TIMELINE), visibility: "pinned" }), "regular").showLeaderTimeline).toBe(false);
    // Non-web binding
    expect(projectConversationChrome(makeSingle({ id: uIPlacementID(CONVERSATION_LEADER_TIMELINE), visibility: "pinned", binding: { hosts: ["ios"] } }), "regular").showLeaderTimeline).toBe(false);
    // Non-pinned visibility ("more")
    expect(projectConversationChrome(makeSingle(webEntry(CONVERSATION_LEADER_TIMELINE, "more")), "regular").showLeaderTimeline).toBe(false);
  });

  it("hides each of the 7 existing chrome slots independently when overridden to hidden without enabling leader-timeline", () => {
    const snap = makeChromeSnapshot([
      { id: uIPlacementID(CONVERSATION_NAV_RAIL), visibility: "hidden" },
      { id: uIPlacementID(CONVERSATION_RELATION_BAR), visibility: "hidden" },
      { id: uIPlacementID(CONVERSATION_TOPICS_BAR), visibility: "hidden" },
      { id: uIPlacementID(CONVERSATION_PINNED_ANCHOR_BAR), visibility: "hidden" },
      { id: uIPlacementID(CONVERSATION_GOAL_BAR), visibility: "hidden" },
      { id: uIPlacementID(CONVERSATION_RUNNING_STATUS_BAR), visibility: "hidden" },
      { id: uIPlacementID(CONVERSATION_QUEUE_STRIP), visibility: "hidden" },
    ]);
    expect(projectConversationChrome(snap, "regular")).toEqual({
      showNavRail: false,
      showRelationBar: false,
      showTopicsBar: false,
      showPinnedAnchorBar: false,
      showGoalBar: false,
      showRunningStatusBar: false,
      showQueueStrip: false,
      showLeaderTimeline: false,
    });
    expect(projectConversationChrome(snap, "compact")).toEqual(DEFAULT_CONVERSATION_CHROME);
  });

  it("keeps Composer's own Stop button rendered and clickable when RunningStatusBar is hidden", async () => {
    const chrome = projectConversationChrome(
      makeChromeSnapshot([{ id: uIPlacementID(CONVERSATION_RUNNING_STATUS_BAR), visibility: "hidden" }]),
      "regular",
    );
    expect(chrome.showRunningStatusBar).toBe(false);

    const onStop = vi.fn();
    await act(async () => {
      root.render(
        <Composer
          draftKey="m1/s-stop"
          placeholder="Message…"
          working
          onStop={onStop}
          onSend={async () => true}
        />,
      );
    });

    const stopBtn = host.querySelector<HTMLButtonElement>('[data-testid="composer-stop"]');
    expect(stopBtn).not.toBeNull();
    act(() => stopBtn!.click());
    expect(onStop).toHaveBeenCalledTimes(1);
  });
});
