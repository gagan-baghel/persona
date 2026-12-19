import { describe, expect, it } from "vitest";
import type { ModelProvider, ModelPurpose, PurposeModelHealth } from "./model-config";
import { failureRateText, failureTone, hidesUnverified, liveHealth, suggestsLowerEffort } from "./model-purpose-health";

const circuit = (over: Partial<PurposeModelHealth> = {}): PurposeModelHealth => ({
  purpose: "inbox.triage", provider: "api.main", state: "closed", window_calls: 6, window_failures: 0, failure_rate: 0,
  total_calls: 100, total_failures: 3, ...over,
});
const purpose = (over: Partial<ModelPurpose> = {}): ModelPurpose => ({
  id: "inbox.triage", name: "Inbox triage", group: "Background", kind: "api", revision: 1, override: {},
  effective: { provider: "api.main", model: "m" }, ...over,
});

describe("failureTone (#20353)", () => {
  it("reads a rate under 2% as noise, up to 10% as a warning and above that as an outage", () => {
    expect(failureTone(0, 100)).toBe("muted");
    expect(failureTone(12, 1234)).toBe("muted"); // 0.97%
    expect(failureTone(2, 100)).toBe("warn");
    expect(failureTone(1045, 17840)).toBe("warn"); // 5.9%
    expect(failureTone(10, 100)).toBe("warn");
    expect(failureTone(773, 6183)).toBe("red"); // 12.5%
    expect(failureTone(5, 5)).toBe("red");
  });

  it("has no tone without calls", () => {
    expect(failureTone(3, 0)).toBe("muted");
  });
});

describe("failureRateText (#20353)", () => {
  it("shows one decimal at most and never a rate of 0% for a failure", () => {
    expect(failureRateText(773, 6183)).toBe("12.5%");
    expect(failureRateText(12, 1234)).toBe("1%");
    expect(failureRateText(1, 5000)).toBe("<0.1%");
    expect(failureRateText(0, 0)).toBe("0%");
  });
});

describe("liveHealth (#20353)", () => {
  it("tells a clean live window, a failing one and a tripped circuit apart", () => {
    expect(liveHealth(undefined)).toBe("none");
    expect(liveHealth(circuit({ window_calls: 0 }))).toBe("none");
    expect(liveHealth(circuit())).toBe("clean");
    expect(liveHealth(circuit({ window_failures: 2 }))).toBe("failing");
    expect(liveHealth(circuit({ state: "open", window_failures: 4 }))).toBe("tripped");
    expect(liveHealth(circuit({ state: "half_open", window_calls: 0 }))).toBe("tripped");
  });
});

describe("suggestsLowerEffort (#20353)", () => {
  it("suggests a lower effort only for the highest efforts and a timeout or an empty reply", () => {
    expect(suggestsLowerEffort("timeout", "max")).toBe(true);
    expect(suggestsLowerEffort("truncated", "xhigh")).toBe(true);
    expect(suggestsLowerEffort("timeout", "high")).toBe(false);
    expect(suggestsLowerEffort("timeout", undefined)).toBe(false);
    expect(suggestsLowerEffort("rate_limit", "max")).toBe(false);
  });
});

describe("hidesUnverified (#20353)", () => {
  const api: ModelProvider = { id: "api.main", name: "API", kind: "api", api: "messages" };
  const gateway: ModelProvider = { id: "launcher.gw", name: "Gateway", kind: "launcher", source: "persona", api: "messages" };
  const cli: ModelProvider = { id: "launcher.cli", name: "CLI", kind: "launcher", source: "path" };

  it("hides it for a purpose that calls a direct API connection or a managed launcher's Messages gateway", () => {
    expect(hidesUnverified(purpose(), api)).toBe(true);
    expect(hidesUnverified(purpose({ effective: { provider: "launcher.gw" } }), gateway)).toBe(true);
  });

  it("keeps it for a launcher's CLI with no call yet, and hides it once one went through", () => {
    const run = purpose({ effective: { provider: "launcher.cli" } });
    expect(hidesUnverified(run, cli)).toBe(false);
    expect(hidesUnverified({ ...run, usage: { calls: 4, failures: 4, input_tokens: 0, output_tokens: 0, cache_read_input_tokens: 0, cache_creation_input_tokens: 0 } }, cli)).toBe(false);
    expect(hidesUnverified({ ...run, usage: { calls: 4, failures: 1, input_tokens: 0, output_tokens: 0, cache_read_input_tokens: 0, cache_creation_input_tokens: 0 } }, cli)).toBe(true);
    expect(hidesUnverified({ ...run, circuit: circuit({ total_calls: 2, total_failures: 0 }) }, cli)).toBe(true);
    const main = purpose({ id: "assistant", kind: "launcher", effective: { provider: "launcher.cli" } });
    expect(hidesUnverified(main, cli)).toBe(false);
  });
});
