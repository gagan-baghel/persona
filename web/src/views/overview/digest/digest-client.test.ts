// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { digestQuery } from "./digest-client";

describe("digestQuery", () => {
  it("encodes the axis and optional limit", () => {
    expect(digestQuery("category")).toBe("/assistant/overview-digest?axis=category");
    expect(digestQuery("direction", 5)).toBe("/assistant/overview-digest?axis=direction&limit=5");
    expect(digestQuery("project", 0)).toBe("/assistant/overview-digest?axis=project");
  });
});
