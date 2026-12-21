import { describe, expect, it } from "vitest";
import { t } from "../i18n";
import { accountUseLine, popoverResetLabel } from "./usage-popover";

const NOW = new Date(2026, 11, 18, 9, 0, 0).getTime();
const at = (ms: number) => new Date(NOW + ms).toISOString();

describe("accountUseLine", () => {
  it("names the computers an account works on", () => {
    expect(accountUseLine({ state: "active", active_on: ["Desk", "Laptop"] }, 2, NOW)).toEqual({
      state: "active",
      text: t("usage.use_active", { machines: "Desk, Laptop" }),
    });
  });

  it("says when a used-up account comes back, working or not", () => {
    const until = at(40 * 60_000);
    const reset = popoverResetLabel(until, NOW);
    expect(accountUseLine({ state: "cooling", cooling_until: until }, 2, NOW)).toEqual({
      state: "cooling",
      text: t("usage.use_cooling", { reset }),
    });
    expect(accountUseLine({ state: "active", active_on: ["Desk"], cooling_until: until }, 1, NOW)?.text).toBe(
      t("usage.use_active_cooling", { machines: "Desk", reset }),
    );
  });

  it("says an account waits only when another one is listed with it", () => {
    expect(accountUseLine({ state: "standby" }, 1, NOW)).toBeUndefined();
    expect(accountUseLine({ state: "standby" }, 2, NOW)).toEqual({ state: "standby", text: t("usage.use_standby") });
  });

  it("stays quiet for what it cannot say", () => {
    expect(accountUseLine(undefined, 3, NOW)).toBeUndefined();
    expect(accountUseLine({ state: "active" }, 3, NOW)).toBeUndefined();
    expect(accountUseLine({ state: "cooling" }, 3, NOW)).toBeUndefined();
    expect(accountUseLine({ state: "rebalancing" }, 3, NOW)).toBeUndefined();
  });
});
