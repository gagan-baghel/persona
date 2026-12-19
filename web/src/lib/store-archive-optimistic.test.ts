import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { getState, reset, setConversationArchived, upsertSession } from "./store";
import { sidebarConversations } from "../views/SidebarDirections";
import type { Session } from "./types";

const conv = (o: Partial<Session> = {}): Session =>
  ({ machine_id: "hub", session_id: "c1", title: "周报", status: "idle", assistant: true, archived: false, ...o }) as Session;

beforeEach(() => reset());
afterEach(() => reset());

describe("optimistic archive state (#26006)", () => {
  it("marks the live session row archived and restores it on unarchive", () => {
    upsertSession(conv());
    expect(getState().sessions.hub?.[0]?.archived).toBe(false);

    setConversationArchived("hub", "c1", true);
    expect(getState().sessions.hub?.[0]?.archived).toBe(true);

    setConversationArchived("hub", "c1", false);
    expect(getState().sessions.hub?.[0]?.archived).toBe(false);
  });

  it("is a no-op when the machine has no such live row", () => {
    expect(() => setConversationArchived("hub", "missing", true)).not.toThrow();
    expect(getState().sessions.hub ?? []).toHaveLength(0);
  });

  it("keeps a just-archived conversation out of Recent even when the fresher assistant snapshot dropped it and the WS live row is stale", () => {
    // The WS sessions list still carries the pre-archive row (archived unset),
    // exactly the transient state in #26006 before the next sessions push.
    upsertSession(conv());
    const staleLive = getState().sessions.hub!;
    expect(staleLive[0]?.archived).toBe(false);

    // GET /api/v1/assistant with withArchived=false no longer lists c1, so the
    // sidebar's `listed` (assistant conversations) is empty for it.
    const listed: Session[] = [];

    // Before the optimistic flag, sidebarConversations re-injects the stale live row.
    expect(sidebarConversations(listed, staleLive)).toHaveLength(1);

    // The archive menu action records the optimistic flag on the live row.
    setConversationArchived("hub", "c1", true);
    const flaggedLive = getState().sessions.hub!;
    const recent = sidebarConversations(listed, flaggedLive);
    expect(recent).toHaveLength(0);

    // Undo clears the flag and the row returns to Recent.
    setConversationArchived("hub", "c1", false);
    expect(sidebarConversations(listed, getState().sessions.hub!)).toHaveLength(1);
  });
});
