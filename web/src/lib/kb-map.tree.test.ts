import { beforeAll, describe, expect, it } from "vitest";
import { initI18n } from "../i18n";
import { type KBDetail, type KBEntry } from "./kb";
import { type TopicPoint } from "./kb-points";
import { buildTopicMap, buildTopicTreeMap, pointsUnder, walk, type MapNode, type TopicData } from "./kb-map";

beforeAll(async () => {
  await initI18n("en");
});

const point = (id: string, path: string[] = []): TopicPoint => ({ id, path, kind: "fact", text: `Point ${id}` });
const topic = (id: string, points: TopicPoint[], parent?: string): TopicData => {
  const entry: KBEntry & { parent?: string } = { kind: "topics", id, name: `Topic ${id}`, relevance: 0, extra: String(points.length), ...(parent !== undefined && { parent }) };
  const detail: KBDetail = { kind: "topics", id, path: "", meta: { name: entry.name }, points, links: [] };
  return { entry, detail };
};
const find = (root: MapNode, id: string) => {
  let hit: MapNode | undefined;
  walk(root, (n) => { if (n.id === id) hit = n; });
  return hit!;
};

describe("buildTopicTreeMap (Labs, kb_topic_tree)", () => {
  const base = [
    topic("garden", []),
    topic("watering", [point("p1"), point("p2", ["Schedule"])], "garden"),
    topic("seeds", [point("p1", ["Sowing", "Spring", "Early", "Indoors"]), point("p2", ["Sowing"])], "garden"),
    topic("pests", [point("p1")], "seeds"),
    topic("recipes", [point("p1"), point("p2")]),
  ];

  it("puts topics under their parent topics, at any depth, and counts everything below", () => {
    const root = buildTopicTreeMap(base);
    expect(root.kids.map((k) => k.id)).toEqual(["t:garden", "t:recipes"]);
    const garden = find(root, "t:garden");
    expect(garden.kind).toBe("branch");
    expect(garden.meta).toBe("5"); // a group with no points of its own counts what is under it
    expect(garden.kids.map((k) => k.id)).toEqual(["t:seeds", "t:watering"]);
    const pests = find(root, "t:pests");
    expect(pests.kind).toBe("topic");
    expect(pests.open).toEqual({ kind: "topics", id: "pests" });
    expect(find(root, "t:seeds").meta).toBe("3");
    expect(pointsUnder(root)).toHaveLength(7); // 2 + 2 + 1 under the garden, 2 recipes
  });

  it("draws a topic's subtopics at every depth and hints past the suggested depth", () => {
    const root = buildTopicTreeMap(base);
    const early = find(root, "t:seeds/Sowing/Spring/Early");
    expect(early.deep).toBeUndefined();
    const indoors = find(root, "t:seeds/Sowing/Spring/Early/Indoors");
    expect(indoors.title).toBe("Indoors");
    expect(indoors.deep).toEqual({ levels: 4 });
    expect(indoors.kids.map((k) => k.title)).toEqual(["Point p1"]);
  });

  it("keeps a topic whose parent is missing or would close a cycle at the top", () => {
    const root = buildTopicTreeMap([
      topic("a", [point("p1")], "b"),
      topic("b", [point("p1")], "a"),
      topic("c", [point("p1")], "gone"),
    ]);
    const tops = root.kids.map((k) => k.id).sort();
    expect(tops).toContain("t:c");
    // one of a / b goes to the top, the other stays under it; neither is lost
    expect(pointsUnder(root)).toHaveLength(3);
    walk(root, (n, parent) => { if (n.id === "t:a" || n.id === "t:b") expect(parent).not.toBeNull(); });
  });

  it("gives the same map as the flat one when no topic has a parent", () => {
    const flat = [topic("x", [point("p1", ["A"]), point("p2")]), topic("y", [point("p1")])];
    const strip = (n: MapNode): unknown => ({ title: n.title, kind: n.kind, meta: n.meta, collapsed: n.collapsed, side: n.side, kids: n.kids.map(strip) });
    const a = strip(buildTopicMap(flat)) as { kids: unknown[] };
    const b = strip(buildTopicTreeMap(flat)) as { kids: unknown[] };
    expect(b.kids).toEqual(a.kids);
  });

  it("gives every node a stable id", () => {
    const one = buildTopicTreeMap(base), two = buildTopicTreeMap(base);
    const ids = (r: MapNode) => { const out: string[] = []; walk(r, (n) => out.push(n.id)); return out; };
    expect(ids(one)).toEqual(ids(two));
    expect(new Set(ids(one)).size).toBe(ids(one).length);
  });
});
