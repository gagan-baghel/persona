import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { modelContextSize, modelDisplayName, sameModelId } from "./model-display";

// How every client names a model (spec/fixtures/model-names, #26534): the hub checks the same file.
const fixture = JSON.parse(readFileSync(new URL("../../../spec/fixtures/model-names/names.json", import.meta.url), "utf8")) as {
  display: [string, string, string][];
  same: [string, string, boolean][];
};

describe("model names (shared fixture)", () => {
  it.each(fixture.display)("names %j", (id, name, context) => {
    expect(modelDisplayName(id)).toBe(name);
    expect(modelContextSize(id)).toBe(context);
  });

  it.each(fixture.same)("compares %j with %j", (picked, answered, same) => {
    expect(sameModelId(picked, answered)).toBe(same);
  });

  it("never keeps a route or a window marker", () => {
    for (const id of ["a/b/c-d[1m]", "x/y", "route/seed-lite[200k]", "/", "a/"]) {
      const name = modelDisplayName(id);
      expect(name).not.toContain("/");
      expect(name).not.toMatch(/\[\d+[km]\]/i);
    }
  });
});
