// @vitest-environment node
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  createDebouncedDiscover,
  discoverExtensions,
  discoverQuery,
  findCatalogOffer,
  offerActionBadge,
  offerClientTierBadge,
  offerKey,
  offerProvenanceBadge,
  offerTarget,
  type DiscoverExtensionsParams,
  type TaskOffer,
} from "./extension-discover";
import * as apiMod from "./api";
import * as extApiMod from "./extension-api";

const offer = (overrides: Partial<TaskOffer> = {}): TaskOffer => ({
  id: "weather",
  name: "Weather",
  description: "Forecasts and local alerts",
  market_id: "official",
  market_name: "Official extensions",
  version: "1.2.0",
  provenance: "official_signed",
  install_state: "available",
  next_action: "install",
  client_tier: "web_bundle",
  zero_config: true,
  ...overrides,
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
});

describe("discoverQuery", () => {
  it("builds empty string when no parameters are provided", () => {
    expect(discoverQuery()).toBe("");
    expect(discoverQuery({ q: "   " })).toBe("");
  });

  it("serializes all supported discovery filters cleanly", () => {
    expect(
      discoverQuery({
        q: "  weather ",
        kind: "tool",
        category: "productivity",
        state: "installed",
        client: "web",
        zeroConfig: true,
        limit: 6,
      }),
    ).toBe("?q=weather&kind=tool&category=productivity&state=installed&client=web&zero_config=true&limit=6");
  });

  it("serializes zeroConfig=false and drops invalid limit values", () => {
    expect(discoverQuery({ zeroConfig: false, limit: 0 })).toBe("?zero_config=false");
    expect(discoverQuery({ limit: -3 })).toBe("");
    expect(discoverQuery({ limit: 4.9 })).toBe("?limit=4");
  });
});

describe("discoverExtensions", () => {
  it("calls GET /extensions/-/discover with stampedHeaders and AbortSignal", async () => {
    vi.spyOn(extApiMod, "extRoot").mockReturnValue("/extensions");
    const spy = vi.spyOn(apiMod, "api").mockResolvedValue({ offers: [offer()] });
    const ctrl = new AbortController();

    const result = await discoverExtensions({ q: "weather", limit: 6, manager: "work", signal: ctrl.signal });
    expect(result).toHaveLength(1);
    expect(result[0]?.id).toBe("weather");
    expect(spy).toHaveBeenCalledWith(
      "/extensions/-/discover?q=weather&limit=6",
      expect.objectContaining({
        signal: ctrl.signal,
        headers: expect.objectContaining({ "X-Persona-Manager": "work" }),
      }),
    );
  });

  it("delegates to ScopedAssistantClient.read when clientApi is provided", async () => {
    vi.spyOn(extApiMod, "extRoot").mockReturnValue("/extensions");
    const read = vi.fn(async () => ({ offers: [offer({ id: "notes" })] }));
    const ctrl = new AbortController();

    const result = await discoverExtensions({
      q: "notes",
      clientApi: { read } as unknown as DiscoverExtensionsParams["clientApi"],
      signal: ctrl.signal,
    });
    expect(result.map((o) => o.id)).toEqual(["notes"]);
    expect(read).toHaveBeenCalledWith("/extensions/-/discover?q=notes", { signal: ctrl.signal });
  });

  it("returns an empty array when offers is missing or malformed", async () => {
    vi.spyOn(extApiMod, "extRoot").mockReturnValue("/extensions");
    vi.spyOn(apiMod, "api").mockResolvedValue({} as never);
    expect(await discoverExtensions({ q: "anything" })).toEqual([]);
  });
});

describe("createDebouncedDiscover", () => {
  it("debounces rapid typing, aborts previous in-flight requests, and drops stale responses", async () => {
    vi.useFakeTimers();
    const signals: AbortSignal[] = [];
    const resolvers: Array<(offers: TaskOffer[]) => void> = [];
    const fetcher = vi.fn(
      (params: { signal?: AbortSignal }) =>
        new Promise<TaskOffer[]>((resolve) => {
          if (params.signal) signals.push(params.signal);
          resolvers.push(resolve);
        }),
    );
    const runner = createDebouncedDiscover(150, fetcher);
    const onResult = vi.fn();

    runner.run({ q: "w" }, onResult);
    vi.advanceTimersByTime(100);
    runner.run({ q: "wea" }, onResult);
    vi.advanceTimersByTime(150);
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect(signals[0]?.aborted).toBe(false);

    // Start a newer query while the first request is still in-flight
    runner.run({ q: "weather" }, onResult);
    expect(signals[0]?.aborted).toBe(true);
    vi.advanceTimersByTime(150);
    expect(fetcher).toHaveBeenCalledTimes(2);

    // Resolve stale first request -> ignored
    resolvers[0]?.([offer({ id: "stale" })]);
    await Promise.resolve();
    expect(onResult).not.toHaveBeenCalled();

    // Resolve latest request -> delivered
    resolvers[1]?.([offer({ id: "weather" })]);
    await Promise.resolve();
    expect(onResult).toHaveBeenCalledWith([expect.objectContaining({ id: "weather" })]);

    runner.cancel();
  });
});

describe("offerTarget & catalog matching", () => {
  it("routes open/use with UI to the extension page route", () => {
    const target = offerTarget(
      offer({
        id: "weather",
        install_state: "installed_enabled",
        next_action: "open",
        contributes: { ui: ["forecast"], web_bundle: ["forecast"] },
      }),
    );
    expect(target).toEqual({ kind: "route", route: { name: "extension", extension: "weather", ui: "forecast" } });
  });

  it("routes headless use, load, and configure to extension settings", () => {
    for (const next_action of ["use", "load", "configure"] as const) {
      const target = offerTarget(
        offer({ id: "github-tools", install_state: "installed_disabled", next_action, contributes: { mcp_tools: ["search"] } }),
        "work",
      );
      expect(target).toEqual({
        kind: "path",
        path: "/settings?tab=integrations&manager=work&integration=ext%3Agithub-tools%40work",
      });
    }
  });

  it("routes installable candidates to market item preview with #install consent trigger", () => {
    const target = offerTarget(offer({ id: "weather", market_id: "official", install_state: "available", next_action: "install" }));
    expect(target).toEqual({
      kind: "path",
      path: "/settings?tab=integrations&integration=-market%2Fofficial%2Fweather#install",
    });
  });

  it("routes incompatible market candidates to market item detail without auto-install", () => {
    const target = offerTarget(
      offer({ id: "legacy", market_id: "official", install_state: "incompatible", next_action: undefined, problem: "Needs newer Persona" }),
    );
    expect(target).toEqual({
      kind: "path",
      path: "/settings?tab=integrations&integration=-market%2Fofficial%2Flegacy",
    });
  });

  it("never borrows provenance across different markets when matching catalog items", () => {
    const offers = [
      offer({ id: "notes", market_id: "official", provenance: "official_signed", install_state: "available" }),
      offer({ id: "notes", market_id: "community", provenance: "unsigned", install_state: "available" }),
    ];
    expect(findCatalogOffer(offers, { market: "community", id: "notes" })?.provenance).toBe("unsigned");
    expect(findCatalogOffer(offers, { market: "other", id: "notes" })).toBeUndefined();
    expect(offerKey(offers[0]!)).toBe("official:notes");
  });

  it("returns consistent provenance, client tier, and action badges", () => {
    expect(offerProvenanceBadge("official_signed")?.tier).toBe("official");
    expect(offerProvenanceBadge("third_party_signed")?.tier).toBe("third_party");
    expect(offerProvenanceBadge("unsigned")?.tier).toBe("unsigned");
    expect(offerProvenanceBadge(undefined)).toBeNull();
    expect(offerClientTierBadge("web_bundle").tier).toBe("web_bundle");
    expect(offerClientTierBadge("declarative").tier).toBe("declarative");
    expect(offerClientTierBadge("headless").tier).toBe("headless");
    expect(offerActionBadge({ install_state: "available", next_action: "install" }).labelKey).toBe("extension-discover.action_install");
    expect(offerActionBadge({ install_state: "incompatible" }).labelKey).toBe("extension-discover.action_incompatible");
  });
});
