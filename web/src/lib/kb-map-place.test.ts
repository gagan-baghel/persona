// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from "vitest";
import { buildTopicTreeMap, walk, type MapNode, type TopicData } from "./kb-map";
import { applyFolds, pickAgain, PLACE_MAX_FOLDS, PLACE_MAX_PATH, readPlace, wayTo, withFold, withPick, writePlace } from "./kb-map-place";
import { initI18n } from "../i18n";

const topic = (id: string, parent?: string, n = 1): TopicData => ({
  entry: { kind: "topics", id, name: `Topic ${id}`, relevance: 0, extra: String(n), ...(parent && { parent }) } as TopicData["entry"],
  detail: { kind: "topics", id, path: "", meta: { name: id }, links: [], points: Array.from({ length: n }, (_, i) => ({ id: `p${i}`, kind: "fact", text: `Point ${i} of ${id}` })) },
});
const tree = (extra: TopicData[] = []) => buildTopicTreeMap([topic("a"), topic("b", "a"), topic("c", "b"), topic("z"), ...extra]);
const parentsOf = (root: MapNode) => {
  const m = new Map<string, MapNode | null>();
  walk(root, (n, p) => m.set(n.id, p));
  return m;
};
const find = (root: MapNode, id: string) => {
  let hit: MapNode | undefined;
  walk(root, (n) => { if (n.id === id) hit = n; });
  return hit;
};

beforeEach(async () => {
  await initI18n("en");
  localStorage.clear();
});

describe("a kept place of the topic tree map", () => {
  it("is kept per assistant and read back", () => {
    writePlace("mgr-1", withPick(withFold({ folds: [], sel: [] }, "t:a", false), ["t:a", "t:b"]));
    expect(readPlace("mgr-1")).toEqual({ folds: [["t:a", false]], sel: ["t:a", "t:b"] });
    expect(readPlace("mgr-2")).toEqual({ folds: [], sel: [] });
  });

  it("holds only the latest change of a node, and at most PLACE_MAX_FOLDS of them, the oldest dropped", () => {
    let p = { folds: [] as [string, boolean][], sel: [] as string[] };
    p = withFold(withFold(p, "t:a", false), "t:a", true);
    expect(p.folds).toEqual([["t:a", true]]);
    for (let i = 0; i < PLACE_MAX_FOLDS + 20; i++) p = withFold(p, `t:n${i}`, false);
    expect(p.folds).toHaveLength(PLACE_MAX_FOLDS);
    expect(p.folds[0]![0]).toBe("t:n20");
    expect(withPick(p, Array.from({ length: 40 }, (_, i) => `t:${i}`)).sel).toHaveLength(PLACE_MAX_PATH);
  });

  it("reads damaged storage as nothing kept", () => {
    for (const bad of ["not json", "[]", '{"folds":"x","sel":5}', '{"folds":[[1,2],["t:a","x"]],"sel":[1,"t:a"]}']) {
      localStorage.setItem("persona.kbmap.place:s", bad);
      const p = readPlace("s");
      expect(p.folds).toEqual([]);
      expect(p.sel.every((x) => typeof x === "string")).toBe(true);
    }
  });

  it("draws the kept openings and closings on a fresh build, ignoring nodes that are gone", () => {
    const root = tree();
    expect(find(root, "t:a")!.collapsed).toBe(false); // first drawn as the map decides
    const by = applyFolds(root, { folds: [["t:a", true], ["t:b", false], ["t:gone", false]], sel: [] });
    expect(by.get("t:a")!.collapsed).toBe(true);
    expect(by.get("t:b")!.collapsed).toBe(false);
    expect(by.has("t:gone")).toBe(false);
  });

  it("picks the node again, or the nearest one above it that is still there", () => {
    const root = tree();
    const parents = parentsOf(root);
    const way = wayTo("t:c", parents);
    expect(way).toEqual(["t:a", "t:b", "t:c"]);
    const by = applyFolds(root, { folds: [], sel: way });
    find(root, "t:a")!.collapsed = true;
    find(root, "t:b")!.collapsed = true;
    expect(pickAgain(by, { folds: [], sel: way })).toBe("t:c");
    expect([find(root, "t:a")!.collapsed, find(root, "t:b")!.collapsed]).toEqual([false, false]); // opened, so it is drawn
    const without = buildTopicTreeMap([topic("a"), topic("b", "a"), topic("z")]);
    expect(pickAgain(applyFolds(without, { folds: [], sel: way }), { folds: [], sel: way })).toBe("t:b");
    const none = buildTopicTreeMap([topic("z")]);
    expect(pickAgain(applyFolds(none, { folds: [], sel: way }), { folds: [], sel: way })).toBe("");
  });
});
