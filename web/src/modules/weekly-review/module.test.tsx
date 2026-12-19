// @vitest-environment jsdom
// The weekly review keeps its history pages when the live module is off.
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { connectModuleHub, loadModule, MODULES_FEATURE, moduleRouteAt, moduleState, registerModule, resetModulesForTest } from "../../core/module-host";
import { enabledSettingsTabs } from "../../core/module-settings";
import { getState, reset, subscribe } from "../../lib/store";
import { weeklyReview } from "./module";

beforeEach(() => {
  connectModuleHub(getState, subscribe);
  resetModulesForTest();
  registerModule(weeklyReview);
});
afterEach(() => reset());

describe("the weekly review module", () => {
  it("has no sidebar entry: it lives in Settings and at /reviews", () => {
    expect(weeklyReview.navItems).toBeUndefined();
    expect(weeklyReview.routes?.map((r) => r.base)).toEqual(["reviews"]);
    expect(weeklyReview.i18nNamespaces).toEqual(["weekly-review"]);
  });

  it("keeps the Settings category and review links when the live module is off", async () => {
    Object.assign(getState(), { loaded: true, features: [] }); // an older hub: no flags published, on
    expect(enabledSettingsTabs().map((x) => x.key)).toEqual(["weekly-review"]);
    Object.assign(getState(), { loaded: true, features: [MODULES_FEATURE, "module.weekly-review"] });
    expect(enabledSettingsTabs().map((x) => x.key)).toEqual(["weekly-review"]);
    Object.assign(getState(), { loaded: true, features: [MODULES_FEATURE] });
    expect(moduleState(weeklyReview)).toBe("off");
    expect(enabledSettingsTabs().map((x) => x.key)).toEqual(["weekly-review"]);
    expect(moduleRouteAt(["reviews", "2026-W49"])).toMatchObject({ module: "weekly-review", path: ["2026-W49"] });
    expect((await loadModule("weekly-review")).Page).toBeTypeOf("function");
  });

  it("loads the page and the Settings category it names", async () => {
    const code = await weeklyReview.load();
    expect(code.Page).toBeTypeOf("function");
    expect(Object.keys(code.settings ?? {})).toEqual(["weekly-review"]);
  });
});
