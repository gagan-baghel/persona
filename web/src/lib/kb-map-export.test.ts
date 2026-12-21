import { beforeAll, describe, expect, it } from "vitest";
import { initI18n } from "../i18n";
import { buildTopicTreeMap, type TopicData } from "./kb-map";
import { exportName, topicTreeMarkdown } from "./kb-map-export";

beforeAll(async () => {
  await initI18n("en");
});

const topic = (id: string, name: string, parent: string | undefined, points: unknown[], note = ""): TopicData => ({
  entry: { kind: "topics", id, name, one_line: note, relevance: 0, extra: String(points.length), ...(parent && { parent }) } as TopicData["entry"],
  detail: { kind: "topics", id, path: "", meta: { name }, links: [{ kind: "chats", id: "c1", name: "Seed swap chat", relevance: 0 }], points: points as never },
});
const pt = (id: string, path: string[], text: string, extra: object = {}) => ({ id, path, kind: "fact", text, ...extra });

describe("the topic tree as Markdown", () => {
  const build = () => buildTopicTreeMap([
    topic("garden", "Garden", undefined, [], "Plants and plots"),
    topic("beds", "Beds", "garden", [
      pt("p1", [], "Four raised beds"),
      pt("p2", ["Sowing"], "Sow after the last frost", { kind: "practice", why: "seedlings rot in cold soil", sources: [{ kind: "chats", id: "c1" }], when: "2026-11-20" }),
      pt("p3", ["Sowing", "Spring"], "Peas go in first"),
    ]),
    topic("cooking", "Cooking", undefined, [pt("p1", [], "Plan meals on Sunday")]),
  ]);

  it("writes topics, subtopics and points as headings and bullets, with kind, reason, source and day", () => {
    const md = topicTreeMarkdown(build());
    expect(md.startsWith("# Knowledge\n")).toBe(true);
    expect(md).toContain("## Garden\n\nPlants and plots\n\n### Beds\n\n- **Fact**: Four raised beds\n\n#### Sowing\n\n- **How to**: Sow after the last frost (reason: seedlings rot in cold soil; from Seed swap chat; confirmed ");
    expect(md).toContain("##### Spring\n\n- **Fact**: Peas go in first");
    expect(md).toContain("## Cooking\n\n- **Fact**: Plan meals on Sunday");
    expect(md.endsWith("\n")).toBe(true);
    expect(md).not.toContain("\n\n\n");
  });

  it("holds every point once, and never draws the map's closed Other bucket", () => {
    const many = Array.from({ length: 9 }, (_, i) => pt(`l${i}`, [], `Loose ${i}`));
    const big = buildTopicTreeMap([topic("t", "Topic", undefined, [...many, pt("s", ["Sub"], "In a subtopic")])]);
    const md = topicTreeMarkdown(big);
    expect((md.match(/Loose \d/g) ?? []).length).toBe(9);
    expect(md).not.toContain("Other");
    expect(md).toContain("### Sub\n\n- **Fact**: In a subtopic");
  });

  it("names the file by day", () => {
    expect(exportName(new Date(2026, 11, 5))).toBe("knowledge-topics-2026-12-05.md");
  });
});
