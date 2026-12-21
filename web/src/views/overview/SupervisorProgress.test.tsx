// @vitest-environment jsdom
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { t } from "../../i18n";
import { normalizeTree, type DirectionTree, type SpaceSupervisor } from "../../lib/direction-tree";
import { supervisorProjectionID } from "../../lib/supervisor-projection-wire";
import { stateName } from "../../lib/state-labels";
import { SupervisorProgressView } from "./SupervisorProgress";

const counts = { working: 2, needs_you: 1, stuck: 3, review: 1, waiting: 2, planned: 4 };
const space = (over: Partial<SpaceSupervisor> = {}): SpaceSupervisor => ({
  id: supervisorProjectionID("lead-space-1"), name: "Travel planning", scope: "space", space_slug: "travel-space", running: true, counts,
  tasks: [{ id: "task-1", title: "Book train", state: "needs_you", agents: [{ machine_id: "computer-1", session_id: "session-1", title: "Compare tickets", state: "working", children: [{ machine_id: "computer-1", session_id: "child-1", title: "Check timetable", state: "working" }] }] }],
  progress: { reached: "Dates agreed", doing: "Finding routes", needs_you: "Choose departure", at: "2026-12-14T10:00:00Z", links: ["https://example.com/itinerary"] },
  ...over,
});
const tree = (rows: SpaceSupervisor[]): DirectionTree => ({ directions: [
  { id: "lead-dir-1", name: "Reading", running: false, counts: { working: 0, needs_you: 0, stuck: 0, review: 0 }, tasks: [{ id: "task-dir", title: "Choose books", state: "planned" }] },
], space_supervisors: rows });
const draw = (value: DirectionTree | null | undefined) => {
  const host = document.createElement("div");
  host.innerHTML = renderToStaticMarkup(<SupervisorProgressView tree={value} />);
  return host;
};

describe("global supervisor progress", () => {
  it("adds nothing for an older hub, an empty list or an unavailable tree", () => {
    for (const value of [undefined, null, { directions: [] }, normalizeTree({ directions: [] }), tree([])]) {
      expect(draw(value).innerHTML).toBe("");
    }
  });

  it("places Spaces after Directions and renders server counts, task/agent trees and latest progress", () => {
    const host = draw(tree([space()]));
    expect([...host.querySelectorAll("[data-supervisor-group]")].map((n) => n.getAttribute("data-supervisor-group"))).toEqual(["directions", "spaces"]);
    const group = host.querySelector('[data-supervisor-group="spaces"]')!;
    for (const text of [t("supervisor-progress.spaces"), "Travel planning", "travel-space", "Book train", "Compare tickets", "Check timetable", "Dates agreed", "Finding routes", "Choose departure"]) expect(group.textContent).toContain(text);
    expect(group.querySelector('[data-progress-count="working"]')?.textContent).toContain("2");
    expect(group.querySelector('[data-progress-count="needs_you"]')?.textContent).toContain("1");
    expect(group.querySelector('[data-progress-count="planned"]')?.textContent).toContain("4");
    expect(group.querySelector("dl")?.textContent).toContain(stateName("needs_you"));
    expect(group.querySelector('a[href="/todos?id=task-1"]')).not.toBeNull();
    expect(group.querySelector('a[href="/s/computer-1/child-1"]')).not.toBeNull();
    expect(group.querySelector('a[href="https://example.com/itinerary"]')).not.toBeNull();
    expect(group.querySelector("time")?.dateTime).toBe("2026-12-14T10:00:00Z");
  });

  it("shows space-only progress even with no directions", () => {
    const host = draw({ directions: [], space_supervisors: [space({ running: false })] });
    expect(host.querySelector('[data-supervisor-group="directions"]')).toBeNull();
    expect(host.textContent).toContain(t("supervisor-progress.idle"));
    expect(host.querySelector('[data-supervisor-group="spaces"]')).not.toBeNull();
  });

  it("shows private spaces as state-only even when accidental details reach the view", () => {
    const host = draw(tree([space({ private: true })]));
    const group = host.querySelector('[data-supervisor-group="spaces"]')!;
    expect(group.textContent).toContain(t("supervisor-progress.private_space"));
    expect(group.querySelector('[data-progress-count="stuck"]')?.textContent).toContain("3");
    for (const text of ["Travel planning", "travel-space", "Book train", "Compare tickets", "Check timetable", "Dates agreed", "Finding routes", "Choose departure", "https://example.com/itinerary"]) expect(group.textContent).not.toContain(text);
    expect(group.querySelector("ul")).toBeNull();
    expect(group.querySelector("dl")).toBeNull();
    expect(group.querySelectorAll("a")).toHaveLength(0);
    expect(group.querySelector("[data-space-progress]")).toBeNull();
    expect(group.innerHTML).not.toContain("travel-space");
    expect(group.innerHTML).not.toContain("lead-space-1");
  });
});
