import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import type { ModelConfigurationBody, ModelPurposeBody } from "./model-config";
import { agentsOverride, catalogLists, followedCategory, larkAgentOverride, withPurposeAfter, withUsesAfterCategories } from "./model-config-execution";

const fixture = JSON.parse(readFileSync(new URL("../../../spec/fixtures/model-inheritance/catalogs.json", import.meta.url), "utf8")) as {
  legacy: ModelConfigurationBody;
  inheritance: ModelConfigurationBody;
  detail: ModelPurposeBody;
};

describe("model catalog rolling compatibility", () => {
  it("keeps the ordinary catalog usable by the original selectors", () => {
    const { legacy, inheritance, detail } = fixture;
    const categories = ["assistant", "agent.new", "kb", "inbox.triage", "agent.delegate", "translate"];
    expect(legacy.purposes.slice(0, 6).map((p) => p.id)).toEqual(categories);
    expect(legacy.purposes.slice(0, 6).every((p) => p.uses?.length && p.category_id === p.id && !("parent" in p))).toBe(true);
    expect(inheritance.purposes.slice(0, legacy.purposes.length).map(({ inheritance: _, ...row }) => row)).toEqual(legacy.purposes);
    const arranged = withUsesAfterCategories(withPurposeAfter(legacy, "assistant.supervise", "assistant"));
    expect(catalogLists(legacy, "assistant.supervise")).toBe(true);
    expect(arranged.purposes.filter((p) => p.id === "assistant.supervise")).toHaveLength(1);
    const byID = new Map(arranged.purposes.map((purpose) => [purpose.id, purpose]));
    expect(agentsOverride(byID.get("inbox.agent")!)).toBe(true);
    expect(larkAgentOverride(byID.get("lark.agent")!)).toBe(true);
    expect(followedCategory(byID.get("meeting.minutes")!, arranged.purposes)?.id).toBe("kb");
    expect(followedCategory(byID.get("translate")!, arranged.purposes)).toBeUndefined();
    expect(detail.purpose.category_id).toBe("inbox.triage");
    expect(detail.purpose.fields).toEqual([]);
  });

  it("announces the new layout while an old Manager is identifiable by omission", () => {
    const { legacy, inheritance } = fixture;
    expect(legacy.layout_version).toBeUndefined();
    expect(legacy.purposes.every((p) => p.inheritance === undefined)).toBe(true);
    expect(inheritance.layout_version).toBe(1);
    expect(inheritance.counts).toEqual({ total: 11, by_root: { assistant: 5, "agent.new": 1, kb: 5 }, plugins: 1 });
    const byID = new Map(inheritance.purposes.map((p) => [p.id, p.inheritance]));
    expect(byID.get("translate")?.reset).toMatchObject({
      target_id: "inbox.triage", effective_resolved: { model: "claude-haiku-custom" }, compatible: true,
    });
    expect(byID.get("meeting.room")?.reset?.compatible).toBe(false);
    expect(byID.get("inbox.agent")?.reset?.compatible).toBeNull();
  });
});
