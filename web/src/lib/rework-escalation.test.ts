import { describe, expect, it } from "vitest";
import {
  DEFAULT_LADDER,
  defaultConfig,
  isAction,
  ladderFor,
  normalizeLadder,
  parseConfig,
  toWire,
} from "./rework-escalation";

describe("rework escalation config", () => {
  it("defaults off with the 1/2/3+ ladder and the two non-fault kinds", () => {
    const c = defaultConfig();
    expect(c.enabled).toBe(false);
    expect(c.idle_failure).toBe(true);
    expect(c.top_action).toBe("retry_top");
    expect(c.excluded_kinds).toEqual(["external_input", "substantive_new"]);
    expect(ladderFor(c, "dev")).toEqual(["retry", "next", "stay"]);
  });

  it("normalizes ladder cells and rejects unknown or too-long ladders", () => {
    expect(normalizeLadder(["retry", "effort+", "next"])).toEqual(["retry", "effort+", "next"]);
    expect(normalizeLadder([])).toBeNull();
    expect(normalizeLadder(["nope"])).toBeNull();
    expect(normalizeLadder(Array(11).fill("stay"))).toBeNull();
    expect(isAction("next")).toBe(true);
  });

  it("parses a server document and falls back per field", () => {
    const c = parseConfig({
      enabled: true,
      top_action: "owner",
      excluded_kinds: ["external_input", "bogus"],
      ladders: { dev: ["effort+", "next"], bad: ["nope"] },
    });
    expect(c.enabled).toBe(true);
    expect(c.top_action).toBe("owner");
    expect(c.excluded_kinds).toEqual(["external_input"]);
    expect(c.ladders.dev).toEqual(["effort+", "next"]);
    expect(c.ladders.bad).toBeUndefined();
    expect(parseConfig(null).enabled).toBe(false);
  });

  it("omits default ladders from the wire document", () => {
    const c = defaultConfig();
    c.enabled = true;
    c.ladders.dev = [...DEFAULT_LADDER];
    const wire = toWire(c);
    expect(wire.ladders).toEqual({});
    expect(wire.enabled).toBe(true);
    expect(wire.excluded_kinds).toEqual(["external_input", "substantive_new"]);
  });
});
