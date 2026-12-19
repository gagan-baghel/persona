import { describe, expect, it } from "vitest";
import type { KBEntry } from "./kb";
import { supportOf } from "./kb-map-sources";

const e = (kind: string, id: string, name: string): KBEntry => ({ kind, id, name, relevance: 0 });
const links = [e("chats", "c1", "Seed swap chat"), e("chats", "c2", "Planting plan"), e("projects", "pr1", "Allotment")];
const p = (id: string, ...src: [string, string][]) => ({ id, kind: "fact", text: id, sources: src.map(([kind, id]) => ({ kind, id })) });

describe("what a topic stands on", () => {
  it("counts the points and each named source's share, the biggest first", () => {
    const s = supportOf([
      { point: p("a", ["chats", "c2"]), links },
      { point: p("b", ["chats", "c2"], ["chats", "c1"]), links },
      { point: p("c", ["projects", "pr1"]), links },
    ]);
    expect(s.points).toBe(3);
    expect(s.sources.map((x) => [x.entry.name, x.points])).toEqual([["Planting plan", 2], ["Allotment", 1], ["Seed swap chat", 1]]);
  });

  it("leaves out sources the topic does not name, and counts a source once per point", () => {
    const s = supportOf([{ point: p("a", ["chats", "c1"], ["chats", "c1"], ["chats", "zzz"]), links }, { point: p("b"), links }]);
    expect(s.points).toBe(2);
    expect(s.sources.map((x) => [x.entry.id, x.points])).toEqual([["c1", 1]]);
  });
});
