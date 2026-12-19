// ⌘K's "Open terminal on <computer>" (views/palette/TerminalPlaces.ts); tests run in zh-Hans.
import { describe, expect, it, vi } from "vitest";
import { placeHits, type MachinePanes } from "../../lib/palette";
import type { Machine } from "../../lib/types";
import { terminalCommands, terminalPlaces } from "./TerminalPlaces";

const machines = [
  { id: "a", name: "MacBook", online: true },
  { id: "b", name: "Server", online: true },
  { id: "c", name: "Studio", online: false },
  { id: "d", name: "Mini", online: true },
] as Machine[];

const read = (mid: string, homeSpace: boolean): MachinePanes => ({ mid, machine: mid, spaces: [], sessionIds: new Set(), homeSpace });

describe("Open terminal on a computer", () => {
  it("is found only by what is typed, for the online computers it matches", () => {
    expect(terminalPlaces(machines, [], "")).toEqual([]);
    expect(terminalPlaces(machines, [], "  ")).toEqual([]);
    expect(placeHits(terminalPlaces(machines, [], "macbook"), "macbook").map((h) => h.place.to)).toEqual([{ name: "shell", mid: "a" }]);
    expect(placeHits(terminalPlaces(machines, [], "studio"), "studio")).toEqual([]);
    // the page's words find every online computer's
    expect(placeHits(terminalPlaces(machines, [], "shell"), "shell").map((h) => h.key)).toEqual(["p:shell:a", "p:shell:b", "p:shell:d"]);
    expect(terminalPlaces(machines, [], "x")[0]!.title).toBe("在 MacBook 上打开终端");
  });

  it("leaves out a computer whose terminals were read and cannot keep My terminals", () => {
    // b's listing says no host keeps a home space; a's says one does; d's was not read: offered, the page says what it finds
    const panes = [read("a", true), read("b", false)];
    expect(placeHits(terminalPlaces(machines, panes, "shell"), "shell").map((h) => h.key)).toEqual(["p:shell:a", "p:shell:d"]);
    expect(terminalCommands(machines, panes, "全局", vi.fn()).map((c) => c.id)).toEqual(["app:open-terminal:a", "app:open-terminal:d"]);
  });

  it("is a command for each online computer", () => {
    const go = vi.fn();
    const cmds = terminalCommands(machines, [], "全局", go);
    expect(cmds.map((c) => c.id)).toEqual(["app:open-terminal:a", "app:open-terminal:b", "app:open-terminal:d"]);
    cmds[1]!.run();
    expect(go).toHaveBeenCalledWith({ name: "shell", mid: "b" });
  });
});
