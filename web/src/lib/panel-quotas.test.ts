import { describe, expect, it } from "vitest";
import { localLauncherProvider, localSubscriptionQuota, quotaFetchSkipped } from "./panel-quotas";
import { weeklyQuota } from "./quota";
import type { UsageAccount } from "./usage-windows";

describe("localSubscriptionQuota", () => {
  const now = new Date(Date.now() - 60_000).toISOString();
  const future = new Date(Date.now() + 3 * 86400_000).toISOString();
  const sample: UsageAccount = {
    id: "codex-1",
    provider: "codex",
    name: "Codex Pro",
    plan: "pro",
    local: true,
    machines: ["MacBook"],
    sampled_at: now,
    windows: [{ label: "7d", window_minutes: 10080, used_percent: 75, resets_at: future }],
  };

  it("maps an unambiguous local subscription window to the model panel rail's weekly quota", () => {
    const q = localSubscriptionQuota([sample], "codex", "MacBook");
    expect(q?.quota?.gateway_name).toBe("Codex Pro");
    const w = weeklyQuota(q);
    expect(w).toMatchObject({ remaining: 25, tone: "orange" });
    expect(w?.window.label).toBe("7d");
  });

  it("matches named local launchers via their agent or agent_type", () => {
    const claude: UsageAccount = { ...sample, id: "claude-1", provider: "claude", name: "Claude Max" };
    const provider = localLauncherProvider("claude-work", { name: "claude-work", agent: "claude" });
    expect(provider).toBe("claude");
    expect(localSubscriptionQuota([claude], provider, "MacBook")?.quota?.gateway_name).toBe("Claude Max");
    expect(localLauncherProvider("work-codex", { name: "work-codex", agent_type: "Codex" })).toBe("codex");
  });

  it("refuses to guess when two local accounts match or the machine differs", () => {
    expect(localSubscriptionQuota([sample], "codex", "OtherMac")).toBeUndefined();
    expect(localSubscriptionQuota([sample, { ...sample, id: "codex-2" }], "codex", "MacBook")).toBeUndefined();
    expect(localSubscriptionQuota([{ ...sample, stale: true }], "codex", "MacBook")).toBeUndefined();
  });

  it("uses the selected model pool and preserves weekly figures for both families", () => {
    const account: UsageAccount = { ...sample, provider: "agy", windows: [
      { label: "7d", window_minutes: 10080, model: "Claude and GPT models", used_percent: 20 },
      { label: "7d", window_minutes: 10080, model: "Gemini Models", used_percent: 97 },
      { label: "5h", window_minutes: 300, model: "Gemini Models", used_percent: 10 },
    ] };
    const quota = (model: string) => localSubscriptionQuota([account], "agy", "MacBook", { model });
    expect(weeklyQuota(quota("gemini-4-neon-high"))?.remaining).toBe(3);
    expect(weeklyQuota(quota("claude-sonnet"))?.remaining).toBe(80);
    expect(weeklyQuota(quota("unknown"))?.remaining).toBe(80);
    expect(quota("gemini-4-neon-high")?.quota?.pool_summaries?.map((p) => p.remaining)).toEqual([80, 3]);
  });

  it("matches Antigravity accounts across agy/antigravity aliases and selects the healthiest per-model pool", () => {
    const agyGroupsOnly: UsageAccount = {
      ...sample,
      id: "agy-1",
      provider: "agy",
      name: "Antigravity Pro",
      windows: [
        { label: "5h", window_minutes: 300, used_percent: 100, resets_at: future, model: "Gemini Models" },
        { label: "7d", window_minutes: 10080, used_percent: 100, resets_at: future, model: "Gemini Models" },
        { label: "5h", window_minutes: 300, used_percent: 20, resets_at: future, model: "Claude and GPT models" },
        { label: "7d", window_minutes: 10080, used_percent: 35, resets_at: future, model: "Claude and GPT models" },
      ],
    };
    for (const provider of ["agy", "antigravity", "antigravity-desktop"]) {
      const q = localSubscriptionQuota([agyGroupsOnly], provider, "MacBook");
      expect(q?.quota?.gateway_name).toBe("Antigravity Pro");
      expect(weeklyQuota(q)).toMatchObject({ remaining: 65, tone: "accent", window: { label: "7d" } });
    }
    const legacyAntigravity: UsageAccount = {
      ...sample,
      id: "antigravity-1",
      provider: "antigravity",
      name: "Antigravity Plan",
      windows: [
        { label: "5h", window_minutes: 300, used_percent: 95, resets_at: future, model: "Third party" },
        { label: "7d", window_minutes: 10080, used_percent: 30, resets_at: future },
      ],
    };
    expect(weeklyQuota(localSubscriptionQuota([legacyAntigravity], "agy", "MacBook"))).toMatchObject({ remaining: 70, tone: "accent" });
    // Refuses to guess when both agy and antigravity local accounts exist on the same machine.
    expect(localSubscriptionQuota([agyGroupsOnly, legacyAntigravity], "agy", "MacBook")).toBeUndefined();
  });

  it("prefers the pool with higher headroom when another pool is blocked on a shorter window", () => {
    const blockedShort: UsageAccount = {
      ...sample,
      id: "agy-2",
      provider: "agy",
      name: "Antigravity",
      windows: [
        { label: "5h", window_minutes: 300, used_percent: 100, resets_at: future, model: "Gemini Models" },
        { label: "7d", window_minutes: 10080, used_percent: 10, resets_at: future, model: "Gemini Models" },
        { label: "5h", window_minutes: 300, used_percent: 15, resets_at: future, model: "Claude and GPT models" },
        { label: "7d", window_minutes: 10080, used_percent: 40, resets_at: future, model: "Claude and GPT models" },
      ],
    };
    expect(weeklyQuota(localSubscriptionQuota([blockedShort], "agy", "MacBook"))).toMatchObject({ remaining: 60, tone: "accent" });
  });

  it("resolves per-launcher Antigravity quota via machine_launchers when multiple accounts exist on one machine", () => {
    const acctA: UsageAccount = {
      ...sample,
      id: "agy-a",
      provider: "antigravity",
      name: "Account A",
      machine_launchers: { box1: ["agy", "agy-acct-a"] },
      windows: [{ label: "7d", window_minutes: 10080, used_percent: 36, resets_at: future, model: "Gemini Models" }],
    };
    const acctB: UsageAccount = {
      ...sample,
      id: "agy-b",
      provider: "antigravity",
      name: "Account B",
      machine_launchers: { box1: ["agy-acct-b"] },
      windows: [{ label: "7d", window_minutes: 10080, used_percent: 99, resets_at: future, model: "Gemini Models" }],
    };
    const all = [acctA, acctB];

    expect(weeklyQuota(localSubscriptionQuota(all, "agy", "MacBook", { machineId: "box1", launcherName: "agy" }))).toMatchObject({ remaining: 64, tone: "accent" });
    expect(weeklyQuota(localSubscriptionQuota(all, "agy", "MacBook", { machineId: "box1", launcherName: "agy-acct-a" }))).toMatchObject({ remaining: 64, tone: "accent" });
    expect(weeklyQuota(localSubscriptionQuota(all, "agy", "MacBook", { machineId: "box1", launcherName: "agy-acct-b" }))).toMatchObject({ remaining: 1, tone: "red" });

    // Unbound launcher or duplicate binding stays fail-closed (never guesses across accounts).
    expect(localSubscriptionQuota(all, "agy", "MacBook", { machineId: "box1", launcherName: "agy-other" })).toBeUndefined();
    expect(localSubscriptionQuota(all, "agy", "MacBook", { machineId: "box2", launcherName: "agy-acct-a" })).toBeUndefined();
    const dup: UsageAccount = { ...acctB, id: "agy-dup", machine_launchers: { box1: ["agy-acct-a"] } };
    expect(localSubscriptionQuota([acctA, dup], "agy", "MacBook", { machineId: "box1", launcherName: "agy-acct-a" })).toBeUndefined();
  });

  it("never borrows another native account's quota if the matching row is missing", () => {
    const account = { ...sample, provider: "antigravity", machine_launchers: { box1: ["agy@work"] } };
    const options = { machineId: "box1" };
    expect(localSubscriptionQuota([account], "agy", "MacBook", { ...options, launcherName: "agy@work" })).toBeDefined();
    expect(localSubscriptionQuota([account], "agy", "MacBook", { ...options, launcherName: "agy@personal" })).toBeUndefined();
    expect(localSubscriptionQuota([account], "agy", "MacBook", { ...options, launcherName: "agy" })).toBeUndefined();
    expect(localLauncherProvider("agy@work")).toBe("agy");
  });
});

describe("quotaFetchSkipped", () => {
  it("skips the Orca bridge launchers (source orca, no gateway) so no 502 poll is sent", () => {
    expect(quotaFetchSkipped("orca-claude", { name: "orca-claude", source: "orca", agent_type: "claude", base_url: "" })).toBe(true);
    expect(quotaFetchSkipped("orca-codex", { name: "orca-codex", source: "orca", agent: "codex", base_url: "" })).toBe(true);
    expect(quotaFetchSkipped("orca-antigravity", { name: "orca-antigravity", source: "orca", agent: "antigravity" })).toBe(true);
  });

  it("queries a known plain claude entry without a known gatewayless source", () => {
    expect(quotaFetchSkipped("claude", { name: "claude", source: "zshrc", agent_type: "claude", base_url: "" })).toBe(false);
    expect(quotaFetchSkipped("claude", { name: "claude" })).toBe(false);
  });

  it("skips plain claude before its launcher list entry is available", () => {
    expect(quotaFetchSkipped("claude", null)).toBe(true);
    expect(quotaFetchSkipped("claude")).toBe(true);
  });

  it("still skips the built-in claude without a base url", () => {
    expect(quotaFetchSkipped("claude", { name: "claude", source: "builtin" })).toBe(true);
  });

  it("skips other gatewayless runtime/desktop/external sources and gatewayless agy wrappers", () => {
    for (const source of ["builtin", "external", "claude_desktop", "codex_app", "agy", "agy-remote", "antigravity-desktop"]) {
      expect(quotaFetchSkipped(`launcher-${source}`, { name: `launcher-${source}`, source })).toBe(true);
    }
    expect(quotaFetchSkipped("agy-acct-a", { name: "agy-acct-a", source: "path", agent: "agy" })).toBe(true);
    expect(quotaFetchSkipped("agy-acct-b", { name: "agy-acct-b", source: "zshrc", agent_type: "antigravity" })).toBe(true);
    expect(quotaFetchSkipped("agy-gw", { name: "agy-gw", source: "path", agent: "agy", base_url: "https://gw.example.com" })).toBe(false);
  });

  it("still queries launchers that advertise a gateway, even on a gatewayless-looking source", () => {
    expect(quotaFetchSkipped("orca-claude", { name: "orca-claude", source: "orca", base_url: "http://127.0.0.1:8321" })).toBe(false);
    expect(quotaFetchSkipped("agy", { name: "agy", source: "agy", base_url: "https://gw.example.com" })).toBe(false);
    expect(quotaFetchSkipped("claude", { name: "claude", source: "zshrc", base_url: "https://gw.example.com" })).toBe(false);
    expect(quotaFetchSkipped("work-gw", { name: "work-gw", source: "zshrc", base_url: "https://gw.example.com" })).toBe(false);
    expect(quotaFetchSkipped("managed-api", { name: "managed-api", source: "persona", kind: "api", base_url: "https://api.example.com" })).toBe(false);
  });

  it("keeps querying ordinary zshrc/path launchers without a known gatewayless source", () => {
    expect(quotaFetchSkipped("my-alias", { name: "my-alias", source: "zshrc" })).toBe(false);
    expect(quotaFetchSkipped("wrap-script", { name: "wrap-script", source: "path" })).toBe(false);
    expect(quotaFetchSkipped("unknown-source", { name: "unknown-source", source: "weird-runtime" })).toBe(false);
    expect(quotaFetchSkipped("plain-name")).toBe(false);
  });

  it("still maps orca-claude/orca-codex to the local subscription fallback provider", () => {
    // The skip only removes the network poll; the rail's existing local-account fallback keys off agent/agent_type.
    expect(localLauncherProvider("orca-claude", { name: "orca-claude", agent_type: "claude" })).toBe("claude");
    expect(localLauncherProvider("orca-codex", { name: "orca-codex", agent: "codex" })).toBe("codex");
  });

  it("always skips synthetic execution:<channel>:<runtime> provider IDs so no 502 quota poll is sent", () => {
    expect(quotaFetchSkipped("execution:gw:claude")).toBe(true);
    expect(quotaFetchSkipped("execution:native%3Aclaude:claude", { name: "execution:native%3Aclaude:claude", base_url: "https://gw.example.com" })).toBe(true);
    expect(quotaFetchSkipped("")).toBe(true);
  });
});
