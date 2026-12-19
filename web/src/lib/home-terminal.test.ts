import { describe, expect, it } from "vitest";
import {
  byRecency,
  forgetShell,
  homeHost,
  homeShells,
  homeUnavailable,
  inHomeSpace,
  isPlainShell,
  listsTerminal,
  machineShellTarget,
  noteShown,
  openFailure,
  parseRecency,
  pruneOpenings,
  readRecency,
  recencyKey,
  resolveHome,
  retryReuse,
  settledListing,
  terminalKey,
  writeRecency,
  MAX_RECENT_COMPUTERS,
  type HomeOpening,
  type HomeRecency,
  type ResolveInput,
} from "./home-terminal";
import { buildTerminalTree, type PaneHostDTO, type PanesResponse } from "./terminals";
import { termSpaceNode } from "./node-menu-model";

/** A computer's listing whose herdr keeps a home space (role home, labelled "Persona ~/" by the node) holding a shell tab,
 *  an agent tab, a second shell tab and a stopped Agent's terminal, beside an ordinary workspace and one herdr itself
 *  labels "~" (started in the home folder), which is an ordinary one too. */
function listing(o: { home?: boolean; ability?: boolean; shells?: boolean } = {}): PanesResponse {
  const { home = true, ability = true, shells = true } = o;
  const host: PaneHostDTO = {
    kind: "herdr",
    stream: true,
    control: true,
    new_tab: true,
    ...(ability && { abilities: { home_space: true } }),
    workspaces: [
      { id: "w1", label: "~", number: 1 },
      { id: "w2", label: "persona", number: 2 },
      ...(home ? [{ id: "w9", label: "Persona ~/", number: 3, role: "home" }] : []),
    ],
    tabs: [
      { id: "w1:t1", workspace_id: "w1", label: "shell", number: 1 },
      { id: "w2:t1", workspace_id: "w2", label: "shell", number: 1 },
      ...(home && shells
        ? [
            { id: "w9:t3", workspace_id: "w9", label: "logs", number: 3 },
            { id: "w9:t1", workspace_id: "w9", label: "shell", number: 1 },
            { id: "w9:t2", workspace_id: "w9", label: "claude", number: 2 },
            { id: "w9:t4", workspace_id: "w9", label: "old", number: 4 },
          ]
        : []),
    ],
    panes: [
      { pane: "w1:p1", terminal: "pane:w1:p1", tab_id: "w1:t1", workspace_id: "w1", title: "zsh" },
      { pane: "w2:p1", terminal: "pane:w2:p1", tab_id: "w2:t1", workspace_id: "w2", title: "zsh" },
      ...(home && shells
        ? [
            { pane: "w9:p5", terminal: "pane:w9:p5", tab_id: "w9:t3", workspace_id: "w9", title: "tail", foreground: "tail" },
            { pane: "w9:p1", terminal: "pane:w9:p1", tab_id: "w9:t1", workspace_id: "w9", title: "zsh", foreground: "zsh" },
            { pane: "w9:p2", terminal: "pane:w9:p2", tab_id: "w9:t2", workspace_id: "w9", agent: "claude", session_id: "sid-9" },
            { pane: "w9:p3", terminal: "pane:w9:p3", tab_id: "w9:t4", workspace_id: "w9", agent_session: "sid-old" },
          ]
        : []),
    ],
  };
  return { hosts: [host] };
}

/** A computer whose only terminal app opening tabs is `kind` (Orca, herdr-core, tmux…): no home space there, ever. */
function otherEngine(kind: string): PanesResponse {
  return { hosts: [{ kind, stream: true, control: true, new_tab: true, abilities: { rename: true }, workspaces: [], tabs: [], panes: [] }] };
}

const empty: HomeRecency = { order: [], pane: {} };
const on = (id: string) => ({ id, online: true });
const off = (id: string) => ({ id, online: false });

function input(o: Partial<ResolveInput>): ResolveInput {
  return { hub: true, computers: [on("a")], recency: empty, listings: { a: { data: listing() } }, ...o };
}

describe("the home space in a listing", () => {
  it("finds the host that keeps it and its plain shells in tab order", () => {
    const l = listing();
    expect(homeHost(l)?.kind).toBe("herdr");
    expect(homeShells(l)).toEqual([
      { id: "pane:w9:p1", tabId: "w9:t1", number: 1, label: "shell", title: "zsh" },
      { id: "pane:w9:p5", tabId: "w9:t3", number: 3, label: "logs", title: "tail" },
    ]);
  });

  it("keeps Agents and stopped Agents' terminals out of My terminals", () => {
    expect(isPlainShell({ agent: "claude" })).toBe(false);
    expect(isPlainShell({ session_id: "s" })).toBe(false);
    expect(isPlainShell({ agent_session: "s" })).toBe(false);
    expect(isPlainShell({})).toBe(true);
    expect(homeShells(listing()).map((s) => s.id)).not.toContain("pane:w9:p2");
  });

  it("tells a home-space terminal from the others", () => {
    expect(inHomeSpace(listing(), "pane:w9:p1")).toBe(true);
    expect(inHomeSpace(listing(), "sid-9")).toBe(true);
    expect(inHomeSpace(listing(), "pane:w1:p1")).toBe(false);
    expect(listsTerminal(listing(), "pane:w1:p1")).toBe(true);
    expect(listsTerminal(listing(), "pane:w9:p8")).toBe(false);
  });

  it("has no home space before the first shell, and none on a listing that does not mark it", () => {
    expect(homeShells(listing({ home: false }))).toEqual([]);
    expect(homeHost(listing({ home: false }))?.kind).toBe("herdr");
    expect(homeUnavailable(listing({ home: false }))).toBeNull();
    expect(homeUnavailable(listing({ ability: false }))).toBe("outdated");
    expect(homeUnavailable({ hosts: [] })).toBe("no_engine");
    expect(homeUnavailable(undefined)).toBe("no_engine");
  });

  it("asks for a Persona update only where one helps: the node's classic herdr keeps the home space, no other app", () => {
    for (const kind of ["orca", "herdr-core", "tmux", "tern"]) expect(homeUnavailable(otherEngine(kind))).toBe("other_engine");
    // an older node's herdr beside another app: the update helps; an older node that leaves out the kind means herdr
    const old = listing({ home: false, ability: false });
    expect(homeUnavailable({ hosts: [...otherEngine("orca").hosts, ...old.hosts] })).toBe("outdated");
    expect(homeUnavailable({ hosts: old.hosts.map((h) => ({ ...h, kind: "" })) })).toBe("outdated");
    // a herdr that opens no tabs is no terminal app for this page
    expect(homeUnavailable({ hosts: old.hosts.map((h) => ({ ...h, new_tab: false })) })).toBe("no_engine");
  });

  it("never names the space by the node's own label, and never renames it (the node knows it by that name)", () => {
    const [tilde, other, home] = buildTerminalTree({ hosts: [{ ...listing().hosts[0]!, abilities: { home_space: true, rename: true } }] }, []);
    expect(home.home).toBe(true);
    expect(home.label).toBe("我的终端");
    expect(termSpaceNode("a", home, true).abilities?.rename).toBe(false);
    expect(termSpaceNode("a", other, true).abilities?.rename).toBe(true);
    // herdr's own "~" (a workspace started in the home folder) is known by no role: an ordinary space, renamed as any
    expect([tilde.label, tilde.home, termSpaceNode("a", tilde, true).abilities?.rename]).toEqual(["~", undefined, true]);
    expect(homeShells(listing()).map((s) => s.id)).not.toContain("pane:w1:p1");
    expect(inHomeSpace(listing(), "pane:w1:p1")).toBe(false);
  });

  it("sends a computer's page to the Terminal page only where that computer keeps My terminals", () => {
    expect(machineShellTarget(true, listing())).toBe("shell");
    expect(machineShellTarget(true, listing({ home: false }))).toBe("shell"); // the space comes with the first shell
    // before its listing is read, on an older node, with only other terminal apps, or none: its shells, as before
    expect(machineShellTarget(true, undefined)).toBe("shells");
    expect(machineShellTarget(true, listing({ ability: false }))).toBe("shells");
    expect(machineShellTarget(true, otherEngine("orca"))).toBe("shells");
    expect(machineShellTarget(true, { hosts: [] })).toBe("shells");
    // an older hub opens no home-space shells, whatever the node says
    expect(machineShellTarget(false, listing())).toBe("shells");
  });
});

describe("this browser's recency", () => {
  it("puts the last computer first and remembers its shell", () => {
    let r = noteShown(empty, "a", "pane:1");
    r = noteShown(r, "b", "pane:2");
    r = noteShown(r, "a", "pane:3");
    expect(r).toEqual({ order: ["a", "b"], pane: { a: "pane:3", b: "pane:2" } });
    expect(noteShown(r, "a", "pane:3")).toBe(r);
  });

  it("forgets a gone shell but keeps the computer's place", () => {
    const r = noteShown(noteShown(empty, "b", "pane:2"), "a", "pane:1");
    expect(forgetShell(r, "a", "pane:1")).toEqual({ order: ["a", "b"], pane: { b: "pane:2" } });
    expect(forgetShell(r, "a", "pane:9")).toBe(r);
  });

  it("keeps a bounded list", () => {
    let r = empty;
    for (let i = 0; i < MAX_RECENT_COMPUTERS + 5; i++) r = noteShown(r, `m${i}`, `pane:${i}`);
    expect(r.order).toHaveLength(MAX_RECENT_COMPUTERS);
    expect(Object.keys(r.pane)).toHaveLength(MAX_RECENT_COMPUTERS);
    expect(r.order[0]).toBe(`m${MAX_RECENT_COMPUTERS + 4}`);
  });

  it("reads whatever was stored defensively", () => {
    expect(parseRecency(null)).toEqual(empty);
    expect(parseRecency("{")).toEqual(empty);
    expect(parseRecency("[1]")).toEqual(empty);
    expect(parseRecency(JSON.stringify({ order: ["a", "a", 3, "", "b"], pane: { a: "pane:1", c: "pane:2", b: 4 } }))).toEqual({
      order: ["a", "b"],
      pane: { a: "pane:1" },
    });
  });

  it("stores one list per hub", () => {
    expect(recencyKey("")).toBe("persona.terminal.home");
    expect(recencyKey("/persona")).toBe("persona.terminal.home./persona");
    const map = new Map<string, string>();
    const store = { getItem: (k: string) => map.get(k) ?? null, setItem: (k: string, v: string) => void map.set(k, v) } as Storage;
    writeRecency({ order: ["a"], pane: { a: "pane:1" } }, store);
    expect(readRecency(store)).toEqual({ order: ["a"], pane: { a: "pane:1" } });
  });

  it("lists the computers used here first", () => {
    const rec = { order: ["c", "a"], pane: {} };
    expect(byRecency([{ id: "a" }, { id: "b" }, { id: "c" }, { id: "d" }], rec).map((c) => c.id)).toEqual(["c", "a", "b", "d"]);
  });
});

describe("what /shell opens", () => {
  it("says the hub is older and offers nothing (hub without pane_home_space)", () => {
    expect(resolveHome(input({ hub: false }))).toEqual({ kind: "hub_outdated" });
  });

  it("explains an empty or offline fleet", () => {
    expect(resolveHome(input({ computers: [] }))).toEqual({ kind: "no_computers" });
    expect(resolveHome(input({ computers: [off("a"), off("b")] }))).toEqual({ kind: "none_online" });
  });

  it("waits for every online computer before choosing for a first visit", () => {
    expect(resolveHome(input({ computers: [on("a"), on("b")], listings: { a: { data: listing() } } }))).toEqual({ kind: "reading" });
  });

  it("opens the only computer that can, asks when several can, says when none can", () => {
    const old = { data: listing({ home: false, ability: false }) };
    expect(resolveHome(input({ computers: [on("a"), on("b")], listings: { a: { data: listing() }, b: old } }))).toEqual({
      kind: "create",
      mid: "a",
    });
    expect(resolveHome(input({ computers: [on("a"), on("b")], listings: { a: { data: listing() }, b: { data: listing() } } }))).toEqual({
      kind: "pick",
    });
    expect(resolveHome(input({ computers: [on("a"), on("b")], listings: { a: old, b: old } }))).toEqual({ kind: "none_capable" });
    expect(resolveHome(input({ computers: [on("a"), on("b")], listings: { a: { data: { hosts: [] } }, b: { error: "boom" } } }))).toEqual({
      kind: "none_capable",
    });
  });

  it("names the only computer an update would make able (new hub, older node), never asking it for a shell", () => {
    const old = { data: listing({ home: false, ability: false }) };
    const none = { data: { hosts: [] } };
    expect(resolveHome(input({ computers: [on("a"), on("b"), off("c")], listings: { a: old, b: none } }))).toEqual({
      kind: "unsupported",
      mid: "a",
      why: "outdated",
    });
    expect(resolveHome(input({ computers: [on("a"), on("b")], listings: { a: old, b: { error: "boom" } } }))).toEqual({
      kind: "unsupported",
      mid: "a",
      why: "outdated",
    });
    // a computer with Orca alone is not the one an update makes able: none can
    expect(resolveHome(input({ computers: [on("a"), on("b")], listings: { a: { data: otherEngine("orca") }, b: none } }))).toEqual({ kind: "none_capable" });
    expect(resolveHome(input({ computers: [on("a"), on("b")], listings: { a: { data: otherEngine("orca") }, b: old } }))).toEqual({
      kind: "unsupported",
      mid: "b",
      why: "outdated",
    });
  });

  it("returns to the computer used last, and says when it is offline instead of moving", () => {
    const rec = { order: ["b", "a"], pane: { b: "pane:w9:p1" } };
    const listings = { a: { data: listing() }, b: { data: listing() } };
    expect(resolveHome(input({ computers: [on("a"), on("b")], recency: rec, listings }))).toEqual({
      kind: "show",
      mid: "b",
      id: "pane:w9:p1",
      replace: true,
    });
    expect(resolveHome(input({ computers: [on("a"), off("b")], recency: rec, listings }))).toEqual({ kind: "offline", mid: "b" });
  });

  it("skips a remembered computer the hub no longer lists", () => {
    const rec = { order: ["gone", "a"], pane: {} };
    expect(resolveHome(input({ recency: rec }))).toEqual({ kind: "create", mid: "a" });
  });

  it("asks the hub when the remembered shell left My terminals", () => {
    const rec = { order: ["a"], pane: { a: "pane:w1:p1" } };
    expect(resolveHome(input({ recency: rec }))).toEqual({ kind: "create", mid: "a" });
    const gone = new Set([terminalKey("a", "pane:w9:p1")]);
    expect(resolveHome(input({ recency: { order: ["a"], pane: { a: "pane:w9:p1" } }, gone }))).toEqual({ kind: "create", mid: "a" });
  });

  it("opens what the address names, on that computer only", () => {
    expect(resolveHome(input({ mid: "a", id: "pane:w9:p5" }))).toEqual({ kind: "show", mid: "a", id: "pane:w9:p5", replace: false });
    expect(resolveHome(input({ mid: "x" }))).toEqual({ kind: "unknown", mid: "x" });
    expect(resolveHome(input({ mid: "a", computers: [off("a"), on("b")] }))).toEqual({ kind: "offline", mid: "a" });
    expect(resolveHome(input({ mid: "a", listings: {} }))).toEqual({ kind: "loading", mid: "a" });
    expect(resolveHome(input({ mid: "a", listings: { a: { error: "boom" } } }))).toEqual({ kind: "error", mid: "a", error: "boom" });
  });

  it("moves to the space's last shell when the named one is gone, else offers a new one", () => {
    const gone = new Set([terminalKey("a", "pane:w9:p1")]);
    expect(resolveHome(input({ mid: "a", id: "pane:w9:p1", gone }))).toEqual({ kind: "show", mid: "a", id: "pane:w9:p5", replace: true });
    const all = new Set([terminalKey("a", "pane:w9:p1"), terminalKey("a", "pane:w9:p5")]);
    expect(resolveHome(input({ mid: "a", id: "pane:w9:p1", gone: all }))).toEqual({ kind: "closed", mid: "a" });
  });

  it("disables a computer whose node is older (listing without the ability) or has no engine", () => {
    expect(resolveHome(input({ mid: "a", listings: { a: { data: listing({ home: false, ability: false }) } } }))).toEqual({
      kind: "unsupported",
      mid: "a",
      why: "outdated",
    });
    expect(resolveHome(input({ mid: "a", listings: { a: { data: { hosts: [] } } } }))).toEqual({ kind: "unsupported", mid: "a", why: "no_engine" });
    expect(resolveHome(input({ mid: "a", listings: { a: { data: otherEngine("orca") } } }))).toEqual({ kind: "unsupported", mid: "a", why: "other_engine" });
  });

  it("keeps a failed \"+\" where it happened, and an answer until its shell is on screen", () => {
    const failed: HomeOpening = { attempt: 2, reuse: false, at: "pane:w9:p1", error: { kind: "other", text: "boom" } };
    const out: HomeOpening = { attempt: 3, reuse: false, at: "pane:w9:p1" };
    const opened: HomeOpening = { attempt: 4, reuse: true, opened: "pane:w9:p5" };
    // said over the shell it was asked from, and kept while a state stands where a shell was (Retry asks the same again)
    const o = { a: failed };
    expect(pruneOpenings(o, "a", "pane:w9:p1")).toBe(o);
    expect(pruneOpenings(o, "a", undefined)).toBe(o);
    // another tab of the strip, or another computer: it goes
    expect(pruneOpenings(o, "a", "pane:w9:p5")).toEqual({});
    expect(pruneOpenings(o, "b", "pane:w1:p1")).toEqual({});
    expect(pruneOpenings(o, undefined, undefined)).toBe(o);
    // one still out stays wherever the page is; an answer goes once a shell of its computer is on screen, and waits for
    // the page's return when it came for another computer
    const many = { a: out, b: opened };
    expect(pruneOpenings(many, "a", "pane:w9:p5")).toBe(many);
    expect(pruneOpenings(many, "b", undefined)).toBe(many);
    expect(pruneOpenings(many, "b", "pane:w9:p5")).toEqual({ a: out });
  });

  it("retries a failed request as it was, and a slow one for the last shell, so a slow \"+\" leaves one new tab", () => {
    expect(retryReuse({ reuse: false, error: { kind: "other", text: "x" } })).toBe(false);
    expect(retryReuse({ reuse: true, error: { kind: "other", text: "x" } })).toBe(true);
    expect(retryReuse({ reuse: false })).toBe(true);
    expect(retryReuse({ reuse: true })).toBe(true);
  });

  it("knows which computers' listings are still out", () => {
    expect(settledListing(undefined)).toBe(false);
    expect(settledListing({})).toBe(false);
    expect(settledListing({ error: "offline" })).toBe(true);
    expect(settledListing({ data: listing() })).toBe(true);
  });

  it("names the failures of opening a shell", () => {
    expect(openFailure(409, "node_outdated")).toBe("outdated");
    expect(openFailure(409, undefined)).toBe("other");
    expect(openFailure(403, undefined)).toBe("forbidden");
    expect(openFailure(502, undefined)).toBe("other");
  });
});
