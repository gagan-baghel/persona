import { beforeAll, describe, expect, it } from "vitest";
import { initI18n } from "../i18n";
import { ASK_MAX_CHARS, ASK_MAX_POINTS, groupAskContext, topicAskContext } from "./kb-map-ask";
import { groupPoints, type TopicPoint } from "./kb-points";

beforeAll(async () => {
  await initI18n("en");
});

const pt = (i: number, extra: Partial<TopicPoint> = {}): TopicPoint => ({ id: `p${i}`, kind: "fact", text: `Point ${i}`, ...extra });

describe("the context card of a topic", () => {
  it("names the way down, the one line and each point with its kind and reason", () => {
    const c = topicAskContext("garden", ["Garden", "Beds"], [pt(1), pt(2, { kind: "decision", why: "it drains well" })], "Plants and plots");
    expect(c.kind).toBe("context");
    expect(c.title).toBe("Topic: Beds");
    expect(c.url).toMatch(/\/kb\/topics\/garden$/);
    expect(c.text).toBe("Garden › Beds\nPlants and plots\n\n- [Fact] Point 1\n- [Decision] Point 2 (it drains well)");
  });

  it("carries at most ASK_MAX_POINTS points and says how many are left out", () => {
    const c = topicAskContext("garden", ["Garden"], Array.from({ length: ASK_MAX_POINTS + 5 }, (_, i) => pt(i)));
    expect(c.text.split("\n").filter((l) => l.startsWith("- "))).toHaveLength(ASK_MAX_POINTS);
    expect(c.text).toContain("…and 5 more points in this topic.");
  });

  it("stops at ASK_MAX_CHARS", () => {
    const c = topicAskContext("garden", ["Garden"], Array.from({ length: 25 }, (_, i) => pt(i, { text: "x".repeat(300) })));
    expect(c.text.length).toBeLessThanOrEqual(ASK_MAX_CHARS + 200);
    expect(c.text).toMatch(/more points in this topic\.$/);
  });

  it("holds a subtopic's points and its subtopics', under the topic's name", () => {
    const g = groupPoints([pt(1, { path: ["Sowing"] }), pt(2, { path: ["Sowing", "Spring"] })]).groups[0]!;
    const c = groupAskContext("garden", "Garden", g);
    expect(c.title).toBe("Topic: Sowing");
    expect(c.text).toBe("Garden › Sowing\n\n- [Fact] Point 1\n- [Fact] Point 2");
  });
});
