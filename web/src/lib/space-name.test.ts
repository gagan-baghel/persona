import { beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../i18n";
import { homeSession, homeSpacesVersion, knownHomeSpace, noteHomeListing, noteHomeRows, resetHomeSpaces, spaceGroupLabel, spaceLabel, subscribeHomeSpaces } from "./space-name";
import type { PanesResponse } from "./terminals";

// docs/integrations/terminal.md §19: the hub marks the home space's sessions; the web never tells it by a label
describe("a session's space as the web draws it", () => {
  it("says My terminals for the home space, whatever the node calls it", () => {
    const home = { space_name: "Persona ~/", space_role: "home" };
    expect(homeSession(home)).toBe(true);
    expect(spaceLabel(home)).toBe(t("lib-terminals.my_terminals"));
    expect(spaceGroupLabel({ name: "Persona ~/", sessions: [home] })).toBe(t("lib-terminals.my_terminals"));
  });

  it("leaves every other space its host's name: herdr's own \"~\", an unknown role, an older hub", () => {
    for (const s of [{ space_name: "~" }, { space_name: "app", space_role: "future" }, { space_name: "Persona ~/" }]) {
      expect(homeSession(s)).toBe(false);
      expect(spaceLabel(s)).toBe(s.space_name);
      expect(spaceGroupLabel({ name: s.space_name, sessions: [s] })).toBe(s.space_name);
    }
    expect(spaceLabel({})).toBeUndefined();
  });
});

// The hub's catalog names a space by its node's label and carries no role: the page learns which space is the home
// space from the rows and listings it reads, the last read winning.
describe("which space is each computer's home space", () => {
  beforeEach(() => resetHomeSpaces());
  const listing = (workspaces: { id: string; label: string; role?: string }[]): PanesResponse => ({
    hosts: [{ kind: "herdr", stream: true, control: true, new_tab: true, workspaces, tabs: [], panes: [] }],
  });

  it("learns it from a row that says space_role home, and only for that computer", () => {
    const heard = vi.fn();
    const off = subscribeHomeSpaces(heard);
    const at = homeSpacesVersion();
    noteHomeRows([
      { machine_id: "mac", space_id: "w9", space_role: "home" },
      { machine_id: "mac", space_id: "w18" }, // herdr's own "~": an ordinary space
    ]);
    expect(knownHomeSpace("mac", "w9")).toBe(true);
    expect(knownHomeSpace("mac", "w18")).toBe(false);
    expect(knownHomeSpace("pc", "w9")).toBe(false);
    expect(homeSpacesVersion()).toBe(at + 1);
    expect(heard).toHaveBeenCalledTimes(1);
    // the same again changes nothing and wakes nobody
    noteHomeRows([{ machine_id: "mac", space_id: "w9", space_role: "home" }]);
    expect(heard).toHaveBeenCalledTimes(1);
    off();
  });

  it("forgets it when a later row of that space has no role, or a listing has no home workspace", () => {
    noteHomeRows([{ machine_id: "mac", workspace_id: "w9", space_role: "home" }]);
    expect(knownHomeSpace("mac", "w9")).toBe(true);
    noteHomeRows([{ machine_id: "mac", space_id: "w9" }]);
    expect(knownHomeSpace("mac", "w9")).toBe(false);
    noteHomeListing("mac", listing([{ id: "w18", label: "~" }, { id: "w9", label: "Persona ~/", role: "home" }]));
    expect(knownHomeSpace("mac", "w9")).toBe(true);
    expect(knownHomeSpace("mac", "w18")).toBe(false);
    noteHomeListing("mac", undefined); // a failed read says nothing
    noteHomeListing("mac", {} as PanesResponse); // nor a broken one
    expect(knownHomeSpace("mac", "w9")).toBe(true);
    noteHomeListing("mac", listing([{ id: "w18", label: "~" }, { id: "w9", label: "Persona ~/" }]));
    expect(knownHomeSpace("mac", "w9")).toBe(false);
  });

  it("never takes a label for it", () => {
    noteHomeRows([{ machine_id: "mac", space_id: "w9", space_name: "Persona ~/" } as never, { machine_id: "mac", space_id: "w18", space_name: "~" } as never]);
    noteHomeListing("pc", listing([{ id: "w1", label: "Persona ~/" }, { id: "w2", label: "~" }]));
    for (const [mid, id] of [["mac", "w9"], ["mac", "w18"], ["pc", "w1"], ["pc", "w2"]]) expect(knownHomeSpace(mid, id)).toBe(false);
    expect(knownHomeSpace("mac", "")).toBe(false);
  });
});
