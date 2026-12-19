import { describe, expect, it } from "vitest";
import { discoveryOutcome, hasDiscoveryRules, parsePatterns, patternsText, withDiscoveryRules } from "./channel-discovery";

describe("channel discovery rules", () => {
  it("reads patterns one a line or comma separated, trimmed and without repeats", () => {
    expect(parsePatterns(" vendor/* \n\n*-region, *-region,other")).toEqual(["vendor/*", "*-region", "other"]);
    expect(patternsText(["a", "b"])).toBe("a\nb");
    expect(parsePatterns(patternsText(["a*", "b?"]))).toEqual(["a*", "b?"]);
  });

  it("writes only the rules that are set, keeping the rest of discover", () => {
    expect(withDiscoveryRules({ path: "/v1/models", refresh: "save", include: ["x"] }, { include: [], exclude: [], efforts: [], default_effort: "" }))
      .toEqual({ path: "/v1/models", refresh: "save" });
    expect(withDiscoveryRules(undefined, { include: ["v/*"], exclude: ["*-r"], efforts: ["low", "high"], default_effort: "high" }))
      .toEqual({ path: "/v1/models", include: ["v/*"], exclude: ["*-r"], efforts: ["low", "high"], default_effort: "high" });
    expect(withDiscoveryRules({ path: "/m" }, { include: [], exclude: [], efforts: ["low"], default_effort: "max" })).toEqual({ path: "/m", efforts: ["low"] });
  });

  it("says whether rules are set and how the last refresh went", () => {
    expect(hasDiscoveryRules({ path: "/v1/models" })).toBe(false);
    expect(hasDiscoveryRules({ path: "/v1/models", exclude: ["*-r"] })).toBe(true);
    expect(discoveryOutcome(undefined)).toBe("none");
    expect(discoveryOutcome({ listed: 10, kept: 10, limit: 256 })).toBe("ok");
    expect(discoveryOutcome({ listed: 264, kept: 256, over_limit: 8, limit: 256 })).toBe("over");
  });
});
