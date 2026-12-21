import { describe, expect, it } from "vitest";
import { upgradeRiskOf, type HubUpgradeCheck, type HubUpgradeRisk } from "./hub-update";
import { hubUpgradeEpoch } from "./hub-upgrade-wire";

const snapshot = { epoch: hubUpgradeEpoch("1".repeat(32)), revision: 1 };
const blocking: HubUpgradeCheck = {
  category: "db", severity: "blocking", code: "database_incompatible", next_step: "check_backup",
};

describe("upgradeRiskOf", () => {
  it.each([
    ["future_database_lock", "hard_block"],
    [" client_compat_warning ", "hard_block"],
    ["hard_block", "hard_block"],
    ["client_compat_warning", "client_compat_warning"],
  ] as const)("classifies %j without blocking checks", (risk, expected) => {
    // A newer Hub can send strings outside the generated union.
    expect(upgradeRiskOf({ ...snapshot, risk: risk as HubUpgradeRisk })).toBe(expected);
  });

  it.each([undefined, "", " \t\n"])("falls back to checks for a legacy risk of %j", (raw) => {
    const risk = raw as HubUpgradeRisk | undefined;
    expect(upgradeRiskOf({ ...snapshot, risk })).toBeNull();
    expect(upgradeRiskOf({ ...snapshot, risk, checks: [blocking] })).toBe("hard_block");
  });

  it("gives blocked recovery precedence over a client warning", () => {
    expect(upgradeRiskOf({
      ...snapshot, risk: "client_compat_warning", attempt: { phase: "recovery_blocked" },
    })).toBe("hard_block");
  });
});
