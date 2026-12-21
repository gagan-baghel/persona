// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from "vitest";
import {
  buildPrefScopeRequest, defaultPrefScopeConfig, isPrefScopeDriftResponse, isPrefScopeResolveResponse,
  prefScopeStorageKey, readPrefScopeConfig, writePrefScopeConfig,
} from "./pref-scope";

beforeEach(() => {
  localStorage.clear();
  localStorage.setItem("persona.token", "synthetic-pref-scope-token");
});

describe("pref-scope wire validation and storage", () => {
  it("validates resolve and drift payloads strictly against closed sets", () => {
    expect(isPrefScopeResolveResponse({
      items: [
        { key: "device.theme", effective_value: "dark", source: "account", reason: "account_device_conflict" },
        { key: "device.language", effective_value: "", source: "none", reason: "no_value" },
      ],
    })).toBe(true);
    expect(isPrefScopeResolveResponse({})).toBe(false);
    expect(isPrefScopeResolveResponse({
      items: [{ key: "device.theme", effective_value: "invalid", source: "account", reason: "account_only" }],
    })).toBe(false);
    expect(isPrefScopeDriftResponse({
      items: [{ key: "device.theme", effective_value: "dark", source: "account", reason: "account_device_conflict", account_value: "dark", device_value: "light" }],
    })).toBe(true);
    expect(isPrefScopeDriftResponse({
      items: [{ key: "device.theme", effective_value: "dark", source: "account", reason: "account_device_conflict", account_value: "", device_value: "light" }],
    })).toBe(false);
  });

  it("isolates persisted config per assistant and clears storage on default reset", () => {
    const configA = {
      ...defaultPrefScopeConfig(),
      enabled: true,
      policies: { ...defaultPrefScopeConfig().policies, "device.theme": "follow-account" as const },
      accountValues: { "device.theme": "dark" as const },
    };
    writePrefScopeConfig("assistant-a", configA);
    expect(readPrefScopeConfig("assistant-a")).toEqual(configA);
    expect(readPrefScopeConfig("assistant-b")).toEqual(defaultPrefScopeConfig());
    writePrefScopeConfig("assistant-a", defaultPrefScopeConfig());
    expect(localStorage.getItem(prefScopeStorageKey("assistant-a")!)).toBeNull();
  });

  it("does not reuse persisted values after the sign-in changes", () => {
    const firstToken = "synthetic-scope-token-a";
    localStorage.setItem("persona.token", firstToken);
    writePrefScopeConfig("assistant-a", {
      ...defaultPrefScopeConfig(),
      enabled: true,
      accountValues: { "device.theme": "dark" },
    });
    const storedKey = prefScopeStorageKey("assistant-a");
    expect(storedKey).not.toContain(firstToken);

    localStorage.setItem("persona.token", "synthetic-scope-token-b");
    expect(readPrefScopeConfig("assistant-a")).toEqual(defaultPrefScopeConfig());
  });

  it("recovers safely from corrupted storage and omits empty account values in requests", () => {
    localStorage.setItem(prefScopeStorageKey("assistant-a")!, "{bad-json");
    expect(readPrefScopeConfig("assistant-a")).toEqual(defaultPrefScopeConfig());
    const req = buildPrefScopeRequest(
      defaultPrefScopeConfig(),
      { "device.theme": "light", "device.language": "en", "device.text_size": "large", "device.settings_scroll_mode": "on" },
      "zh-Hans",
    );
    expect(req.preferences).toEqual([
      { key: "device.theme", policy: "device-only", device_value: "light", default_value: "system" },
      { key: "device.language", policy: "device-only", account_value: "zh-Hans", device_value: "en", default_value: "system" },
      { key: "device.text_size", policy: "device-only", device_value: "large", default_value: "standard" },
      { key: "device.settings_scroll_mode", policy: "device-only", device_value: "on", default_value: "off" },
    ]);
  });

  it("preserves an explicitly cleared account language without seeding it again", () => {
    const config = {
      ...defaultPrefScopeConfig(),
      enabled: true,
      accountValues: { "device.language": null },
    };
    writePrefScopeConfig("a", config);
    expect(readPrefScopeConfig("a")).toEqual(config);

    const deviceValues = { "device.theme": "light", "device.language": "en", "device.text_size": "large", "device.settings_scroll_mode": "on" } as const;
    const cleared = buildPrefScopeRequest(config, deviceValues, "ja");
    expect(cleared.preferences.find((p) => p.key === "device.language")).not.toHaveProperty("account_value");

    const untouched = buildPrefScopeRequest(defaultPrefScopeConfig(), deviceValues, "ja");
    expect(untouched.preferences.find((p) => p.key === "device.language")?.account_value).toBe("ja");
  });
});
