// @vitest-environment jsdom
// The read-only Health archive route keeps a message link's ?at= (lib/health-archive.ts): the address a starred
// message or a copied `/s/…?at=` link is moved to while the module is off. The enabled module owns it unchanged.
import { afterEach, describe, expect, it } from "vitest";
// registers the feature modules, the health page among them (docs/web/web.md "Modules")
import { MODULES } from "../modules";
import { setModuleSwitchedOff } from "../core/module-switch";
import { parse, routePath } from "./router";

const HEALTH = MODULES.some((m) => m.id === "health");

afterEach(() => setModuleSwitchedOff("health", false));

describe("a space chat opened at a message", () => {
  it("keeps ?at= through the read-only Health archive route", () => {
    setModuleSwitchedOff("health", true);
    const r = parse("/tracks/health/c1", "?at=u1%230");
    expect(r).toEqual({ name: "track", slug: "health", sid: "c1", at: "u1#0" });
    expect(routePath(r)).toBe("/tracks/health/c1?at=u1%230");
    // the old /health alias is the same archive address
    expect(parse("/health/c1", "?at=u1%230")).toEqual(r);
    // the archive home takes no message target
    expect(parse("/tracks/health", "")).toEqual({ name: "track", slug: "health", fresh: true });
  });

  it.skipIf(!HEALTH)("leaves the enabled module route unchanged", () => {
    const r = parse("/health/c1", "?at=u1%230");
    expect(r).toEqual({ name: "module", module: "health", base: "health", path: ["c1"] });
    // HealthPage reads the still-present query itself; the generic module route does not copy it.
    expect(routePath(r)).toBe("/health/c1");
    expect(parse("/tracks/health/c1", "?at=u1%230")).toEqual(r);
  });
});
