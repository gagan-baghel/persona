import { describe, expect, it } from "vitest";
import { emptyTaskIndex } from "../../lib/tasks";
import type { Session } from "../../lib/types";
import { collectOverviewSubagents } from "./overview-subagents";

// #33211: an Antigravity parent lists each subagent once. The node reports it both embedded in the parent
// ("<parent>@<uuid>") and as a standalone session ("agy-<uuid>", "agy2-<uuid>" or "desktop-agy-<uuid>"); the
// standalone copy folds into the embedded row. Other parents keep their standalone children.
const uuid = "0f1e2d3c-4b5a-4c6d-8e7f-a1b2c3d4e5f6";

function subagentRows(agent: string, standaloneId: string) {
  const parent: Session = {
    machine_id: "laptop",
    session_id: "p1",
    title: "Parent",
    cwd: "/code/app",
    agent,
    status: "working",
    state: "working",
    subagents: [{ id: uuid, session_id: `p1@${uuid}`, description: "Embedded subagent", running: true, started_at: "2026-12-16T01:00:00Z" }],
  };
  const standalone: Session = {
    machine_id: "laptop",
    session_id: standaloneId,
    title: "Standalone copy",
    cwd: "/code/app",
    agent,
    status: "working",
    state: "working",
    folded_under: "p1",
    is_subagent: true,
  };
  return collectOverviewSubagents({
    session: parent,
    children: [standalone],
    allSessions: [parent, standalone],
    interactions: [],
    items: [],
    tasks: emptyTaskIndex(),
    machines: [],
  }).map((item) => item.sid);
}

describe("collectOverviewSubagents: Antigravity subagents (#33211)", () => {
  it.each([
    ["agy", `agy-${uuid}`],
    ["agy2", `agy2-${uuid}`],
    ["antigravity-desktop", `desktop-agy-${uuid}`],
  ])("an %s parent folds the standalone copy into the embedded row", (agent, standaloneId) => {
    expect(subagentRows(agent, standaloneId)).toEqual([`p1@${uuid}`]);
  });

  it("a Claude parent keeps a standalone child even with that id shape", () => {
    expect(subagentRows("claude", `agy-${uuid}`)).toEqual([`p1@${uuid}`, `agy-${uuid}`]);
  });
});
