// @vitest-environment jsdom
// ExtensionMarket & ExtensionPreview discovery enhancements (#31301, PR 1A.2):
// Zero-config badges & filter toggle, verified provenance tiers, client tier badges & filter,
// compatibility hints, and explicit #install consent flow without bypassing permissions preview.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { TaskOffer } from "../../lib/extension-discover";
import type { Catalog, CatalogItem, Market, MarketPreview } from "../../lib/extension-market";
import { PreviewBody } from "../../admin/pages/ExtensionPreview";
import type { ExtensionPreview } from "../../admin/types";

const state = vi.hoisted(() => ({
  catalog: null as Catalog | null,
  offers: [] as TaskOffer[],
  preview: vi.fn<(market: string, extension: string, manager?: string) => Promise<MarketPreview>>(),
  install: vi.fn(),
}));

vi.mock("../../lib/extension-market", async (original) => ({
  ...(await original<typeof import("../../lib/extension-market")>()),
  getCatalog: () => Promise.resolve(state.catalog),
  previewFromMarket: (market: string, extension: string, manager?: string) => state.preview(market, extension, manager),
  installPreview: (...args: unknown[]) => state.install(...args),
}));

vi.mock("../../lib/extension-discover", async (original) => ({
  ...(await original<typeof import("../../lib/extension-discover")>()),
  discoverExtensions: () => Promise.resolve(state.offers),
}));

import { MarketCatalog, MarketItem } from "./ExtensionMarket";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 8; i++) {
    await act(async () => {
      await new Promise((r) => setTimeout(r, 0));
    });
  }
};

const market = (id: string, extra: Partial<Market> = {}): Market => ({
  id,
  spec: `https://example.com/${id}`,
  name: id === "official" ? "Official extensions" : id,
  has_token: false,
  extensions: 3,
  official: id === "official",
  ...extra,
});

const catalogItem = (id: string, extra: Partial<CatalogItem> = {}): CatalogItem => ({
  market: "official",
  market_name: "Official extensions",
  id,
  name: id,
  version: "1.0.0",
  description: `Description for ${id}`,
  ...extra,
});

beforeEach(() => {
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent() {
      return false;
    },
  })) as typeof window.matchMedia;
  state.preview.mockReset();
  state.install.mockReset();
  history.replaceState(null, "", "/settings?tab=integrations&integration=-market");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  document.body.innerHTML = "";
  history.replaceState(null, "", "/");
});

describe("MarketCatalog discovery badges and filters", () => {
  const sampleCatalog = (): Catalog => ({
    markets: [market("official"), market("community", { official: false })],
    extensions: [
      catalogItem("weather", { name: "Weather", description: "Live local forecast", clients: ["web", "ios"] }),
      catalogItem("notes", {
        market: "community",
        market_name: "Community",
        name: "Team Notes",
        description: "Markdown workspace",
        clients: ["desktop", "web"],
      }),
      catalogItem("sync-daemon", {
        name: "Background Sync",
        description: "Headless sync helper",
        problem: "Requires a newer Persona version",
      }),
    ],
  });

  const sampleOffers = (): TaskOffer[] => [
    {
      id: "weather",
      name: "Weather",
      market_id: "official",
      market_name: "Official extensions",
      version: "1.0.0",
      provenance: "official_signed",
      install_state: "available",
      next_action: "install",
      client_tier: "web_bundle",
      clients: ["web", "ios"],
      zero_config: true,
    },
    {
      id: "notes",
      name: "Team Notes",
      market_id: "community",
      market_name: "Community",
      version: "1.0.0",
      provenance: "third_party_signed",
      install_state: "available",
      next_action: "install",
      client_tier: "declarative",
      clients: ["desktop", "web"],
      zero_config: false,
    },
    {
      id: "sync-daemon",
      name: "Background Sync",
      market_id: "official",
      market_name: "Official extensions",
      version: "1.0.0",
      provenance: "unsigned",
      install_state: "incompatible",
      problem: "Requires a newer Persona version",
      client_tier: "headless",
      zero_config: false,
    },
  ];

  it("renders provenance tiers, zero-config badges, client tiers, and problem hints, and filters by zero-config and tier", async () => {
    state.catalog = sampleCatalog();
    state.offers = sampleOffers();

    act(() => root.render(<MarketCatalog onBack={() => {}} onOpen={() => {}} onManageMarkets={() => {}} />));
    await flush();

    // All three provenance tiers, zero-config badge, and all three client tiers appear
    expect(host.querySelector('[data-offer-provenance="official"]')).not.toBeNull();
    expect(host.querySelector('[data-offer-provenance="third_party"]')).not.toBeNull();
    expect(host.querySelector('[data-offer-provenance="unsigned"]')).not.toBeNull();
    expect(host.querySelectorAll('[data-offer-zero-config="true"]')).toHaveLength(1);
    expect(host.querySelector('[data-offer-tier="web_bundle"]')).not.toBeNull();
    expect(host.querySelector('[data-offer-tier="declarative"]')).not.toBeNull();
    expect(host.querySelector('[data-offer-tier="headless"]')).not.toBeNull();
    expect(host.querySelector('[data-offer-problem]')?.textContent).toContain("Requires a newer Persona version");

    // Toggle Zero-config filter -> only Weather stays visible
    const zeroBtn = host.querySelector<HTMLButtonElement>('[data-testid="market-filter-zero-config"]')!;
    act(() => zeroBtn.click());
    expect(zeroBtn.getAttribute("aria-pressed")).toBe("true");
    expect(host.textContent).toContain("Weather");
    expect(host.textContent).not.toContain("Team Notes");
    expect(host.textContent).not.toContain("Background Sync");

    // Combine with Declarative tier -> filtered empty state with Reset button
    const declBtn = host.querySelector<HTMLButtonElement>('[data-testid="market-filter-tier-declarative"]')!;
    act(() => declBtn.click());
    expect(host.querySelector("[data-market-filter-empty]")).not.toBeNull();

    // Reset filters -> all 3 items return
    const resetBtn = host.querySelector<HTMLButtonElement>("[data-market-filter-empty] button")!;
    act(() => resetBtn.click());
    expect(zeroBtn.getAttribute("aria-pressed")).toBe("false");
    expect(host.textContent).toContain("Weather");
    expect(host.textContent).toContain("Team Notes");
    expect(host.textContent).toContain("Background Sync");
  });
});

describe("MarketItem discovery highlights and #install consent flow", () => {
  it("opens the explicit permission PreviewDialog on #install without silently installing, and renders offer metadata", async () => {
    state.catalog = {
      markets: [market("official")],
      extensions: [catalogItem("weather", { name: "Weather", description: "Forecasts", clients: ["web", "ios"] })],
    };
    state.offers = [
      {
        id: "weather",
        name: "Weather",
        market_id: "official",
        market_name: "Official extensions",
        version: "1.0.0",
        provenance: "official_signed",
        install_state: "available",
        next_action: "install",
        client_tier: "web_bundle",
        clients: ["web", "ios"],
        zero_config: true,
      },
    ];
    state.preview.mockResolvedValue({
      preview_id: "pv-1",
      manifest: { id: "weather", name: "Weather", version: "1.0.0", description: "Forecasts" },
      permissions: [{ key: "network", title: "Reach weather API" }],
      permissions_digest: "sha256:abc",
      expires_at: new Date(Date.now() + 300_000).toISOString(),
      market: "official",
    });

    history.replaceState(null, "", "/settings?tab=integrations&integration=-market%2Fofficial%2Fweather#install");
    act(() => root.render(<MarketItem market="official" id="weather" onBack={() => {}} onInstalled={() => {}} />));
    await flush();

    // Highlights card renders provenance, interface tier, and zero-config badge
    expect(host.querySelector("[data-market-item-offer-badges] [data-offer-provenance='official']")).not.toBeNull();
    expect(host.querySelector("[data-market-item-offer-badges] [data-offer-zero-config='true']")).not.toBeNull();
    expect(host.querySelector("[data-market-item-offer-badges] [data-offer-tier='web_bundle']")).not.toBeNull();

    // Explicit permission preview dialog opened automatically, hash cleared, and installPreview was NOT called silently
    expect(state.preview).toHaveBeenCalledWith("official", "weather", expect.any(String));
    expect(state.install).not.toHaveBeenCalled();
    expect(location.hash).toBe("");
    const dialog = document.querySelector('[role="dialog"]');
    expect(dialog).not.toBeNull();
    expect(dialog?.querySelector("[data-preview-offer-badges]")).not.toBeNull();
    expect(dialog?.textContent).toContain("Reach weather API");
  });
});

describe("Admin ExtensionPreview offer badges", () => {
  it("renders provenance, zero-config, and client tier tags in PreviewBody when offer metadata is provided", () => {
    const pv: ExtensionPreview = {
      preview_id: "pv-admin",
      manifest: { id: "weather", name: "Weather", version: "1.0.0", description: "Forecasts" },
      permissions: [],
      permissions_digest: "sha256:123",
      expires_at: new Date(Date.now() + 300_000).toISOString(),
    };
    act(() =>
      root.render(
        <PreviewBody
          pv={pv}
          offer={{ provenance: "official_signed", zero_config: true, client_tier: "web_bundle" }}
        />,
      ),
    );
    const badges = host.querySelector("[data-admin-preview-offer-badges]");
    expect(badges).not.toBeNull();
    expect(badges?.children).toHaveLength(3);
  });
});
