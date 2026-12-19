// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { closePanel, getPanel, getPanelHistory, openPanel, panelOpener, type Panel } from "./panel";
import { navigate } from "./router";
import { clearedSessionRoute, navigateClearedSession } from "./session-clear";

vi.mock("./router", async (importOriginal) => ({
  ...await importOriginal<typeof import("./router")>(),
  navigate: vi.fn(),
}));

afterEach(() => {
  closePanel();
  vi.clearAllMocks();
});

describe("following the replacement after Clear Context", () => {
  it("keeps the Agent open in Messages when it is on the page instead of in the side panel", () => {
    expect(clearedSessionRoute("box", "old", "fresh", { name: "messages", path: ["coding", "box", "old"] }))
      .toEqual({ name: "messages", path: ["coding", "box", "fresh"] });
  });

  it("keeps the to-do panel and selects the new Agent before its task link arrives", () => {
    const previous: Panel = { kind: "link", url: "https://example.com" };
    openPanel(previous);
    openPanel({ kind: "task", todo: "todo-1" }, { push: true });

    navigateClearedSession("box", "old", "fresh", getPanel());

    expect(getPanel()).toEqual({ kind: "task", todo: "todo-1", agent: { mid: "box", sid: "fresh", awaitingLink: true } });
    expect(getPanelHistory()).toEqual([previous]);
    expect(navigate).not.toHaveBeenCalled();
  });

  it("keeps the subagent's parent, launch call and return focus", () => {
    const source: Panel = { kind: "subagent", mid: "box", sid: "old", parentMid: "parent-box", parentSid: "parent", call: "call-1", from: "overview" };
    const launch = document.createElement("button");
    const clear = document.createElement("button");
    document.body.append(launch, clear);
    try {
      launch.focus();
      openPanel(source);
      clear.focus();

      navigateClearedSession("box", "old", "fresh", source);

      expect(getPanel()).toEqual({ ...source, sid: "fresh" });
      expect(panelOpener()).toBe(launch);
      expect(navigate).not.toHaveBeenCalled();
    } finally {
      launch.remove();
      clear.remove();
    }
  });

  const memberPanels: Array<[Panel, Panel]> = [
    [{ kind: "team", mid: "box", sid: "lead" }, { kind: "team", mid: "box", sid: "lead", worker: "fresh" }],
    [{ kind: "sides", mid: "box", sid: "parent" }, { kind: "sides", mid: "box", sid: "parent", side: "fresh" }],
  ];
  it.each(memberPanels)("follows a panel's implicitly selected chat (%j)", (source, expected) => {
    openPanel(source);
    navigateClearedSession("box", "old", "fresh", source);

    expect(getPanel()).toEqual(expected);
    expect(navigate).not.toHaveBeenCalled();
  });

  it("leaves a different Agent selected by the user while the clear was pending", () => {
    openPanel({ kind: "task", todo: "todo-1", agent: { mid: "box", sid: "old" } });
    const source = getPanel();
    const selected: Panel = { kind: "task", todo: "todo-1", agent: { mid: "box", sid: "other" } };
    openPanel(selected, { replace: true });

    navigateClearedSession("box", "old", "fresh", source);

    expect(getPanel()).toBe(selected);
    expect(navigate).not.toHaveBeenCalled();
  });

  it("does not reopen a panel closed while the clear was pending", () => {
    const source: Panel = { kind: "subagent", mid: "box", sid: "old" };
    openPanel(source);
    closePanel();

    navigateClearedSession("box", "old", "fresh", source);

    expect(getPanel()).toBeNull();
    expect(navigate).not.toHaveBeenCalled();
  });
});
