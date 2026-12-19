// The Terminal page's tab menu rules (lib/home-tabs.ts, #24422): what closing a tab stops (a plain shell closes at once,
// anything else asks), where the page goes when the tab on screen closes, the strip with the edits under way, and the
// name a rename sends.
import { describe, expect, it } from "vitest";
import {
  closeStops,
  isShellProgram,
  nextAfterClose,
  nextTabName,
  NO_EDITS,
  programName,
  stripShells,
  TAB_NAME_MAX,
  tabKey,
  tabTerminals,
} from "./home-tabs";
import type { HomeShell } from "./home-terminal";
import type { PaneDTO, PanesResponse } from "./terminals";

const pane = (n: number, tab: number, extra: Partial<PaneDTO> = {}): PaneDTO => ({
  pane: `w9:p${n}`, terminal: `pane:w9:p${n}`, tab_id: `w9:t${tab}`, workspace_id: "w9", title: "zsh", foreground: "zsh", ...extra,
});

function listing(panes: PaneDTO[]): PanesResponse {
  return {
    hosts: [{
      kind: "herdr", stream: true, control: true, new_tab: true, abilities: { rename: true, close_tab: true, home_space: true },
      workspaces: [{ id: "w1", label: "persona" }, { id: "w9", label: "Persona ~/", role: "home" }],
      tabs: [{ id: "w1:t1", workspace_id: "w1", label: "dev", number: 1 }, ...[1, 2, 3].map((n) => ({ id: `w9:t${n}`, workspace_id: "w9", label: `t${n}`, number: n }))],
      panes: [{ pane: "w1:p1", terminal: "pane:w1:p1", tab_id: "w9:t1", workspace_id: "w1", foreground: "vim" }, ...panes],
    }],
  };
}

const shell = (n: number, tab = n): HomeShell => ({ id: `pane:w9:p${n}`, tabId: `w9:t${tab}`, number: tab, label: `t${tab}`, title: "zsh" });

describe("what closing a tab stops", () => {
  it("knows a plain shell at its prompt by name, a login shell's and a path's too", () => {
    for (const fg of ["zsh", "bash", "fish", "sh", "-zsh", "/bin/bash", "/usr/local/bin/fish", " zsh "]) expect(isShellProgram(fg), fg).toBe(true);
    for (const fg of ["npm", "vim", "python3", "ssh", "zshell", "", undefined]) expect(isShellProgram(fg), String(fg)).toBe(false);
    expect(programName("/usr/bin/top -d 1")).toBe("top");
    expect(programName("-zsh")).toBe("zsh");
    expect(programName(undefined)).toBe("");
  });

  it("closes a tab of shells at once, and asks with the program's name otherwise", () => {
    expect(closeStops(listing([pane(1, 1)]), "w9:t1")).toBeNull();
    expect(closeStops(listing([pane(1, 1, { foreground: "npm" })]), "w9:t1")).toEqual({ program: "npm" });
    // a tab split in two: one pane busy is enough
    expect(closeStops(listing([pane(1, 1), pane(2, 1, { foreground: "/usr/bin/htop" })]), "w9:t1")).toEqual({ program: "htop" });
    // an Agent in the tab, and a pane that does not say what runs there: asked too
    expect(closeStops(listing([pane(1, 1), pane(2, 1, { agent: "claude", foreground: "node" })]), "w9:t1")).toEqual({ agent: "claude" });
    expect(closeStops(listing([pane(1, 1, { foreground: undefined })]), "w9:t1")).toEqual({ program: "" });
    // only the home space's panes count (w1's vim is another space's, under a tab id that looks alike)
    expect(closeStops(listing([pane(1, 1)]), "w9:t1")).toBeNull();
    // a tab the listing does not have, or no home space: nothing to stop
    expect(closeStops(listing([pane(1, 1)]), "w9:t7")).toBeNull();
    expect(closeStops({ hosts: [] }, "w9:t1")).toBeNull();
  });

  it("lists every terminal of a tab, a split one's both", () => {
    expect(tabTerminals(listing([pane(1, 1), pane(4, 1), pane(2, 2)]), "w9:t1")).toEqual(["pane:w9:p1", "pane:w9:p4"]);
    expect(tabTerminals(undefined, "w9:t1")).toEqual([]);
  });
});

describe("where the page goes when the tab on screen closes", () => {
  const shells = [shell(1), shell(2), shell(3)];
  it("moves to the next tab, the last one to the left at the end, and nowhere when none is left", () => {
    expect(nextAfterClose(shells, "w9:t1")).toBe("pane:w9:p2");
    expect(nextAfterClose(shells, "w9:t2")).toBe("pane:w9:p3");
    expect(nextAfterClose(shells, "w9:t3")).toBe("pane:w9:p2");
    expect(nextAfterClose([shell(1)], "w9:t1")).toBeUndefined();
    expect(nextAfterClose([], "w9:t1")).toBeUndefined();
  });
  it("skips the closed tab's other pane", () => {
    expect(nextAfterClose([shell(1), shell(4, 1), shell(2)], "w9:t1")).toBe("pane:w9:p2");
    expect(nextAfterClose([shell(2), shell(1), shell(4, 1)], "w9:t1")).toBe("pane:w9:p2");
  });
  it("picks the last one when the strip does not list the tab any more", () => {
    expect(nextAfterClose(shells, "w9:t9")).toBe("pane:w9:p3");
  });
});

describe("the strip with the edits under way", () => {
  const shells = [shell(1), shell(2), shell(3)];
  it("shows a name sent before the listing has it, marks a tab being closed, and leaves out the ones closed", () => {
    const edits = { names: { [tabKey("a", "w9:t1")]: "logs", [tabKey("b", "w9:t2")]: "other computer" }, closing: new Set([tabKey("a", "w9:t2")]) };
    const out = stripShells(shells, "a", edits, new Set(["a\npane:w9:p3"]));
    expect(out.map((s) => [s.label, Boolean(s.closing)])).toEqual([["logs", false], ["t2", true]]);
    expect(stripShells(shells, "a", NO_EDITS, new Set())).toEqual(shells);
    // another computer's edits do not touch this one's tabs
    expect(stripShells(shells, "b", edits, new Set(["a\npane:w9:p3"])).map((s) => s.label)).toEqual(["t1", "other computer", "t3"]);
  });
});

describe("the name a rename sends", () => {
  it("makes it one line as the computer keeps it, sends nothing for an empty or unchanged one, and keeps it within the computer's limit", () => {
    expect(nextTabName("  logs ", "shell")).toBe("logs");
    // the computer keeps runs of whitespace as one space: the name shown at once is the one the next listing says
    expect(nextTabName("my   logs", "shell")).toBe("my logs");
    expect(nextTabName("my\tlogs\n", "shell")).toBe("my logs");
    expect(nextTabName("my  logs", "my logs")).toBeNull();
    expect(nextTabName("", "shell")).toBeNull();
    expect(nextTabName("   ", "shell")).toBeNull();
    expect(nextTabName(null, "shell")).toBeNull();
    expect(nextTabName("shell ", "shell")).toBeNull();
    expect([...nextTabName("日".repeat(100), "shell")!].length).toBe(TAB_NAME_MAX);
    // cut at the limit where a space falls: no space left at its end
    expect(nextTabName(`${"a".repeat(79)} b`, "shell")).toBe("a".repeat(79));
  });
});
