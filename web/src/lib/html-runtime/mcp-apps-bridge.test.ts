import { afterEach, describe, expect, it, vi } from "vitest";
import { createMcpAppsHostBridge, sanitizeToolInput, type McpHostContext } from "./mcp-apps-bridge";

const baseContext = (): McpHostContext => ({
  theme: "dark",
  themeVars: {},
  locale: "en",
  containerWidth: 480,
  displayMode: "inline",
  availableDisplayModes: ["inline", "side_panel", "fullscreen"],
  tier: "lane2b",
  networkBlocked: true,
});

afterEach(() => {
  vi.useRealTimers();
});

describe("mcp-apps-bridge hardening", () => {
  it("returns JSON-RPC -32603 instead of rejecting when onMessage or onOpenLink fails", async () => {
    const sent: Record<string, unknown>[] = [];
    const bridge = createMcpAppsHostBridge({
      nonce: "n1",
      getContext: baseContext,
      postToGuest: (m) => sent.push(m),
      onMessage: async () => { throw new Error("reply failed"); },
      onOpenLink: async () => { throw new Error("open failed"); },
    });

    await expect(
      bridge.handleGuestMessage({ jsonrpc: "2.0", id: 10, method: "ui/message", params: { text: "hello" }, n: "n1" }),
    ).resolves.toBe(true);
    expect(sent.at(-1)).toMatchObject({
      jsonrpc: "2.0",
      id: 10,
      n: "n1",
      error: { code: -32603 },
    });

    await expect(
      bridge.handleGuestMessage({ jsonrpc: "2.0", id: 11, method: "ui/open-link", params: { url: "https://example.com" }, n: "n1" }),
    ).resolves.toBe(true);
    expect(sent.at(-1)).toMatchObject({
      jsonrpc: "2.0",
      id: 11,
      n: "n1",
      error: { code: -32603 },
    });

    bridge.dispose();
  });

  it("strips __proto__, constructor, and prototype keys without mutating the output prototype chain", () => {
    const raw = JSON.parse(
      '{"__proto__":{"polluted":true},"constructor":"x","prototype":"y","ok":1,"nested":{"__proto__":{"nestedPolluted":true},"keep":2},"list":[{"__proto__":{"arrPolluted":true},"a":3}]}',
    ) as Record<string, unknown>;
    const clean = sanitizeToolInput(raw);

    expect(Object.getPrototypeOf(clean)).toBe(Object.prototype);
    expect("polluted" in clean).toBe(false);
    expect(Object.prototype.hasOwnProperty.call(clean, "constructor")).toBe(false);
    expect(Object.prototype.hasOwnProperty.call(clean, "prototype")).toBe(false);
    expect(clean.ok).toBe(1);

    const nested = clean.nested as Record<string, unknown>;
    expect(Object.getPrototypeOf(nested)).toBe(Object.prototype);
    expect("nestedPolluted" in nested).toBe(false);
    expect(nested.keep).toBe(2);

    const list = clean.list as Record<string, unknown>[];
    expect(Object.getPrototypeOf(list[0])).toBe(Object.prototype);
    expect("arrPolluted" in list[0]).toBe(false);
    expect(list[0].a).toBe(3);
  });

  it("falls back to the default throttle interval when partialIntervalMs is non-finite", () => {
    vi.useFakeTimers();
    const sent: Record<string, unknown>[] = [];
    const bridge = createMcpAppsHostBridge({
      nonce: "n1",
      getContext: baseContext,
      postToGuest: (m) => sent.push(m),
      onMessage: async () => true,
      onOpenLink: async () => true,
      partialIntervalMs: Number.NaN,
    });

    bridge.sendToolInputPartial({ step: 1 });
    expect(sent).toHaveLength(1);

    bridge.sendToolInputPartial({ step: 2 });
    vi.advanceTimersByTime(10);
    // Must stay throttled for MORPH_DEFAULT_MS (75 ms), not fire immediately on NaN delay.
    expect(sent).toHaveLength(1);

    vi.advanceTimersByTime(70);
    expect(sent).toHaveLength(2);
    expect(sent[1]).toMatchObject({
      method: "ui/notifications/tool-input-partial",
      params: { arguments: { step: 2 } },
    });

    bridge.dispose();
  });
});
