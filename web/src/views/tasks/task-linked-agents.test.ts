// Which linked Agent the Tasks page's session pane shows (#30043).
import { describe, expect, it } from "vitest";
import type { TodoAgent } from "../../lib/todos";
import { agentRefOf, latestHistoryAgent, paneAgentOf, paneDotState, primaryActiveAgent, type LinkedAgents } from "./task-linked-agents";

const agent = (sid: string, linked_at = "2026-12-01T00:00:00Z"): TodoAgent => ({ machine_id: "m1", session_id: sid, linked_at });

describe("the session pane's Agent", () => {
  const linked: LinkedAgents = {
    activeAgents: [{ agent: agent("a"), state: "idle" }, { agent: agent("b"), state: "working" }],
    historyAgents: [{ agent: agent("old", "2026-11-01T00:00:00Z"), pillLabel: "" }, { agent: agent("late", "2026-11-20T00:00:00Z"), pillLabel: "" }],
  };

  it("is the primary active one: the one that most needs a look", () => {
    expect(primaryActiveAgent(linked.activeAgents)?.session_id).toBe("b");
    expect(paneAgentOf(linked, undefined)?.session_id).toBe("b");
  });

  it("is the one picked with Show here while it is still linked", () => {
    expect(paneAgentOf(linked, agentRefOf(agent("a")))?.session_id).toBe("a");
    expect(paneAgentOf(linked, agentRefOf(agent("old")))?.session_id).toBe("old");
    expect(paneAgentOf(linked, "m1/gone")?.session_id).toBe("b");
  });

  it("is the latest past one when none is active, and none when nothing was linked", () => {
    expect(latestHistoryAgent(linked.historyAgents)?.session_id).toBe("late");
    expect(paneAgentOf({ activeAgents: [], historyAgents: linked.historyAgents }, undefined)?.session_id).toBe("late");
    expect(paneAgentOf({ activeAgents: [], historyAgents: [] }, undefined)).toBeUndefined();
  });

  it("marks a folded pane's toggle only for needs you, working and finished unseen", () => {
    expect(paneDotState("needs_you")).toBe("needs_you");
    expect(paneDotState("working")).toBe("working");
    expect(paneDotState("unread")).toBe("unread");
    expect(paneDotState("idle")).toBeUndefined();
    expect(paneDotState(undefined)).toBeUndefined();
  });
});
