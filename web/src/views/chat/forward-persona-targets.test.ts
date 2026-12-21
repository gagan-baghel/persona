import { describe, expect, it } from "vitest";
import { groupPreview } from "../../lib/conversation-groups";
import type { AssistantInfo, Session } from "../../lib/types";
import { personaChatOrder } from "../sidebar-persona-order";
import {
  DEFAULT_SIDEBAR_CONVERSATIONS,
  NAV_CONVERSATION_PINNED_SECTION,
  NAV_CONVERSATION_RECENT_SECTION,
  NAV_CONVERSATION_TAG_GROUPS,
  NAV_CONVERSATION_WAITING_SECTION,
  type SidebarConversationSectionEntryID,
} from "../sidebar-placements";
import { personaTargetGroups } from "./forward-persona-targets";

const EMPTY_MUTES = { spaces: [], sessions: [] };

const at = (minutesAgo: number) => new Date(Date.UTC(2026, 11, 10, 12, 0) - minutesAgo * 60_000).toISOString();

const chat = (id: string, minutesAgo: number, extra: Partial<Session> = {}): Session =>
  ({
    machine_id: "hub",
    session_id: id,
    title: `Chat ${id}`,
    cwd: "/persona",
    status: "idle",
    state: "idle",
    assistant: true,
    origin: "user",
    updated_at: at(minutesAgo),
    ...extra,
  }) as Session;

function buildFixture() {
  const conversations = [
    chat("main", 0),
    chat("dir-1", 40),
    chat("pin-1", 90),
    chat("pin-2", 100),
    chat("tag-1", 10, { tags: ["Work"] }),
    chat("wait-1", 15, { status: "blocked", state: "needs_you" }),
    chat("r1", 1),
    chat("r2", 2),
    chat("r3", 3),
  ];
  const assistant: AssistantInfo = {
    machine_id: "hub",
    main: "main",
    leaders: ["dir-1"],
    conversation_groups: [{ tag: "Work", color: "blue" }],
    pinned_conversations: [
      { conversation_id: "pin-1", machine_id: "hub" },
      { conversation_id: "pin-2", machine_id: "hub" },
    ],
    conversations,
  };
  return { assistant, conversations };
}

describe("personaTargetGroups (#31269)", () => {
  it("lists Directions and Pinned as separate groups ahead of tag groups, waiting, and recent without duplicates", () => {
    const { assistant, conversations } = buildFixture();
    const order = personaChatOrder({
      assistant,
      conversations,
      preview: groupPreview(assistant),
      recentCount: 2,
      mutes: EMPTY_MUTES,
      alwaysOpen: true,
      sections: DEFAULT_SIDEBAR_CONVERSATIONS,
    });
    const { groups, rest } = personaTargetGroups(order, DEFAULT_SIDEBAR_CONVERSATIONS);

    expect(groups.map((g) => g.id)).toEqual(["directions", "pinned", "tag:Work", "waiting", "recent"]);
    expect(groups.find((g) => g.id === "directions")?.sessions.map((s) => s.session_id)).toEqual(["dir-1"]);
    expect(groups.find((g) => g.id === "pinned")?.sessions.map((s) => s.session_id)).toEqual(["pin-1", "pin-2"]);
    expect(groups.find((g) => g.id === "recent")?.sessions.map((s) => s.session_id)).toEqual(["r1", "r2"]);
    expect(rest.map((s) => s.session_id)).toEqual(["r3"]);
  });

  it("moves hidden sidebar sections into rest without losing or duplicating targets", () => {
    const { assistant, conversations } = buildFixture();
    // Simulate projectSidebarConversations omitting hidden section IDs from sectionOrder.
    const placement = {
      showPinnedSection: false,
      showTagGroups: false,
      showWaitingSection: true,
      showRecentSection: false,
      sectionOrder: [NAV_CONVERSATION_WAITING_SECTION] as readonly SidebarConversationSectionEntryID[],
    };
    const order = personaChatOrder({
      assistant,
      conversations,
      preview: groupPreview(assistant),
      recentCount: 2,
      mutes: EMPTY_MUTES,
      alwaysOpen: true,
      sections: placement,
    });
    const { groups, rest } = personaTargetGroups(order, placement);

    expect(groups.map((g) => g.id)).toEqual(["waiting"]);
    expect(groups[0].sessions.map((s) => s.session_id)).toEqual(["wait-1"]);
    const allIds = [...groups.flatMap((g) => g.sessions), ...rest].map((s) => s.session_id);
    // Every non-main conversation is preserved exactly once.
    expect(new Set(allIds).size).toBe(allIds.length);
    expect(allIds.sort()).toEqual(["dir-1", "pin-1", "pin-2", "r1", "r2", "r3", "tag-1", "wait-1"]);
  });

  it("falls pinned chats into visible Recent when Directions & Pinned is hidden, keeping directions in rest without duplicating pins", () => {
    const { assistant, conversations } = buildFixture();
    const placement = {
      showPinnedSection: false,
      showTagGroups: true,
      showWaitingSection: true,
      showRecentSection: true,
      sectionOrder: [NAV_CONVERSATION_TAG_GROUPS, NAV_CONVERSATION_WAITING_SECTION, NAV_CONVERSATION_RECENT_SECTION] as readonly SidebarConversationSectionEntryID[],
    };
    const order = personaChatOrder({
      assistant,
      conversations,
      preview: groupPreview(assistant),
      recentCount: 5,
      mutes: EMPTY_MUTES,
      alwaysOpen: true,
      sections: placement,
    });
    const { groups, rest } = personaTargetGroups(order, placement);

    const recentIds = groups.find((g) => g.id === "recent")?.sessions.map((s) => s.session_id) ?? [];
    expect(recentIds).toEqual(expect.arrayContaining(["pin-1", "pin-2", "r1", "r2", "r3"]));
    expect(rest.map((s) => s.session_id)).toEqual(["dir-1"]);
    expect(groups.some((g) => g.id === NAV_CONVERSATION_PINNED_SECTION || g.id === "pinned" || g.id === "directions")).toBe(false);
  });

  it("merges Directions and Pinned into a single Pinned group in orthogonal mode and places unpinned directions in Recent (#32533)", () => {
    const conversations = [
      chat("main", 0),
      chat("dir-pinned", 40),
      chat("dir-unpinned", 2),
      chat("pin-plain", 90),
      chat("r1", 1),
    ];
    const assistant: AssistantInfo = {
      machine_id: "hub",
      main: "main",
      leaders: ["dir-pinned", "dir-unpinned"],
      pinned_conversations: [
        { conversation_id: "dir-pinned", machine_id: "hub" },
        { conversation_id: "pin-plain", machine_id: "hub" },
      ],
      conversation_pins_supported: true,
      conversation_pins_orthogonal: true,
      conversations,
    };
    const order = personaChatOrder({
      assistant,
      conversations,
      preview: groupPreview(assistant),
      recentCount: 5,
      mutes: EMPTY_MUTES,
      alwaysOpen: true,
      sections: DEFAULT_SIDEBAR_CONVERSATIONS,
    });
    const { groups, rest } = personaTargetGroups(order, DEFAULT_SIDEBAR_CONVERSATIONS);

    expect(groups.map((g) => g.id)).toEqual(["pinned", "waiting", "recent"]);
    expect(groups.find((g) => g.id === "pinned")?.sessions.map((s) => s.session_id)).toEqual(["dir-pinned", "pin-plain"]);
    expect(groups.find((g) => g.id === "recent")?.sessions.map((s) => s.session_id)).toEqual(["r1", "dir-unpinned"]);
    expect(rest).toEqual([]);
  });
});
