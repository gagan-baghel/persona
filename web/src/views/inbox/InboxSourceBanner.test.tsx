// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { navigate } from "../../lib/router";
import { readIntegrationsAddress } from "../settings/integrations/compat/legacy-routes";
import { redirectLegacySettings } from "../settings/nav";
import { InboxSourceBanner } from "./InboxSourceBanner";

const hub = vi.hoisted(() => ({
  features: ["inbox_sources_graph", "inbox_sources", "source_subscriptions"],
  graph: {} as { sources?: unknown[]; reads?: unknown[]; extensions?: unknown[] },
  items: [] as unknown[],
  subscriptions: [] as unknown[],
  connectors: [] as unknown[],
  projected: true,
  events: new Map<string, () => void>(),
  request: vi.fn(),
}));

vi.mock("../../lib/router", async (load) => ({ ...await load<typeof import("../../lib/router")>(), navigate: vi.fn() }));
vi.mock("../../lib/mail", () => ({ useMailboxEnabled: () => false }));
vi.mock("../../lib/store", async (load) => ({
  ...await load<typeof import("../../lib/store")>(),
  useStore: (pick: (state: { features: string[] }) => unknown) => pick({ features: hub.features }),
  useLarkOn: () => false,
  onHubEvent: (event: string, listener: () => void) => {
    hub.events.set(event, listener);
    return () => hub.events.delete(event);
  },
}));
vi.mock("../../lib/useScopedAssistant", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/useScopedAssistant")>(),
  useScopedAssistant: () => ({
    client: scoped,
    roster: { managers: [{ id: "assistant", integrations_projection_v1: hub.projected }] },
  }),
}));

const scoped = { key: "assistant-fixture", managerId: "assistant", request: hub.request, read: (path: string) => hub.request(path) };
const source = (id: string, name: string, reading: boolean, to = ["inbox"], read = "d.persona") => ({
  id: `b.${id}`, name, kind: "builtin", reading, to, read,
});
const projected = (kind: string, id: string, name: string, state: string, count = 1) => ({
  ref: { kind, id, manager: "assistant" }, origin: kind === "extension" ? "installed_extension" : "standalone_subscription",
  name, capabilities: ["data"], availability: { state: "available" }, subscription_alert: { state, count },
});

let host: HTMLElement;
let root: Root;
const mount = () => act(async () => root.render(<InboxSourceBanner />));
const banner = () => host.querySelector("[data-inbox-source-banner]");
const press = (label: string) => act(() => {
  const button = [...host.querySelectorAll("button")].find((b) => b.textContent === label || b.getAttribute("aria-label") === label);
  expect(button).toBeDefined();
  button!.click();
});
const push = (event: string) => act(async () => {
  hub.events.get(event)?.();
  await vi.advanceTimersByTimeAsync(1_000);
});

beforeEach(async () => {
  await initI18n("en");
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  localStorage.setItem("persona.token", "fixture-token");
  hub.features = ["inbox_sources_graph", "inbox_sources", "source_subscriptions"];
  hub.graph = { sources: [], reads: [], extensions: [] };
  hub.items = [];
  hub.subscriptions = [];
  hub.connectors = [];
  hub.projected = true;
  hub.events.clear();
  vi.mocked(navigate).mockClear();
  hub.request.mockReset().mockImplementation(async (path: string) => {
    if (path === "/subscriptions/-/graph") return hub.graph;
    if (path === "/assistant/integrations") return { items: hub.items, availability: [], counts: {} };
    if (path === "/subscriptions") return { subscriptions: hub.subscriptions };
    if (path === "/connectors?all=1") return { connectors: hub.connectors };
    throw new Error(`Unexpected read: ${path}`);
  });
  vi.useFakeTimers();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  localStorage.clear();
  vi.useRealTimers();
});

describe("Inbox source recovery", () => {
  it("stays silent only for the precise never-configured state (needs_setup/not_configured)", async () => {
    hub.graph = {
      sources: [source("github", "GitHub", false, ["inbox"])],
      reads: [{ id: "d.persona", extension: "persona" }],
      extensions: [],
    };
    hub.items = [{
      ref: { kind: "connector", id: "github", manager: "assistant" },
      origin: "builtin_service", name: "GitHub", capabilities: ["data"],
      availability: { state: "needs_setup", reason: "not_configured" },
    }];
    await mount();
    expect(banner()).toBeNull();
  });

  it.each([
    ["configured computer offline", { state: "unavailable", reason: "not_connected" }, true],
    ["authorization revoked after setup", { state: "unavailable", reason: "signed_out" }, true],
    ["configured machine removed", { state: "unavailable", reason: "not_connected" }, true],
    ["missing permission", { state: "needs_setup", reason: "no_permission" }, true],
    ["legacy coarse needs_setup without a reason", { state: "needs_setup" }, true],
    ["never connected", { state: "needs_setup", reason: "not_configured" }, false],
  ])("GitHub %s -> banner %s", async (_name, availability, wantBanner) => {
    hub.graph = {
      sources: [source("github", "GitHub", false, ["inbox"])],
      reads: [{ id: "d.persona", extension: "persona" }],
      extensions: [],
    };
    hub.items = [{
      ref: { kind: "connector", id: "github", manager: "assistant" },
      origin: "builtin_service", name: "GitHub", capabilities: ["data"],
      availability,
    }];
    await mount();
    expect(Boolean(banner())).toBe(wantBanner);
    if (wantBanner) expect(banner()?.querySelector('[role="status"]')?.textContent).toBe("Can't read GitHub");
  });

  it("does not match a same-id item of another kind", async () => {
    hub.graph = {
      sources: [source("github", "GitHub", false, ["inbox"])],
      reads: [{ id: "d.persona", extension: "persona" }],
      extensions: [],
    };
    // Only an extension row shares the id; the connector itself is absent/unresolved, so fail safe and warn.
    hub.items = [{
      ref: { kind: "extension", id: "github", manager: "assistant" },
      origin: "installed_extension", name: "GitHub extension", capabilities: ["data"],
      availability: { state: "needs_setup", reason: "not_configured" },
    }];
    await mount();
    expect(banner()?.querySelector('[role="status"]')?.textContent).toBe("Can't read GitHub");
  });

  it("suppresses an extension-owned source from the parent's data capability never-configured state", async () => {
    hub.graph = {
      sources: [source("ghx", "GHX", false, ["inbox"], "d.myext-key")],
      reads: [{ id: "d.myext-key", extension: "myext-key" }],
      extensions: [{ id: "myext-key", extension: "myext" }],
    };
    hub.items = [{
      ref: { kind: "extension", id: "myext", manager: "assistant" },
      origin: "installed_extension", name: "My extension", capabilities: ["data"],
      availability: { state: "available" },
      capability_availability: [{ capability: "data", availability: { state: "needs_setup", reason: "not_configured" } }],
    }];
    await mount();
    expect(banner()).toBeNull();
  });

  it("warns when an extension parent's data capability fails even though the parent is available", async () => {
    hub.graph = {
      sources: [source("ghx", "GHX", false, ["inbox"], "d.myext")],
      reads: [{ id: "d.myext", extension: "myext" }],
      extensions: [{ id: "myext", extension: "myext" }],
    };
    hub.items = [{
      ref: { kind: "extension", id: "myext", manager: "assistant" },
      origin: "installed_extension", name: "My extension", capabilities: ["data"],
      availability: { state: "available" },
      capability_availability: [{ capability: "data", availability: { state: "unavailable", reason: "runtime_error" } }],
    }];
    await mount();
    expect(banner()?.querySelector('[role="status"]')?.textContent).toBe("Can't read GHX");
  });

  it("falls back to a same-id service alias for an extension-owned source without a data capability (gateway Lark)", async () => {
    hub.graph = {
      sources: [source("lark", "Lark", false, ["inbox"], "d.gateway")],
      reads: [{ id: "d.gateway", extension: "gateway" }],
      extensions: [{ id: "gateway", extension: "gateway" }],
    };
    hub.items = [
      {
        ref: { kind: "extension", id: "gateway", manager: "assistant" },
        origin: "installed_extension", name: "Lark gateway", capabilities: ["channels"],
        availability: { state: "available" },
      },
      {
        ref: { kind: "service", id: "lark", manager: "assistant" },
        origin: "builtin_service", name: "Lark", capabilities: ["data"],
        availability: { state: "needs_setup", reason: "not_configured" },
      },
    ];
    await mount();
    expect(banner()).toBeNull();
  });

  it("keeps the banner for a failing source when the parent data aggregate mixes multiple connectors", async () => {
    hub.graph = {
      sources: [
        source("alpha", "Alpha", false, ["inbox"], "d.myext"),
        source("beta", "Beta", false, ["inbox"], "d.myext"),
      ],
      reads: [{ id: "d.myext", extension: "myext" }],
      extensions: [{ id: "myext", extension: "myext" }],
    };
    // The single aggregate data capability is setup-only because of the never-configured sibling beta; alpha itself
    // is available but not reading. The web cannot attribute the aggregate, so it must not suppress alpha.
    hub.items = [{
      ref: { kind: "extension", id: "myext", manager: "assistant" },
      origin: "installed_extension", name: "My extension", capabilities: ["data"],
      availability: { state: "available" },
      capability_availability: [{ capability: "data", availability: { state: "needs_setup", reason: "not_configured" } }],
    }];
    await mount();
    expect(banner()?.querySelector('[role="status"]')?.textContent).toBe("Can't read Alpha");
  });

  it.each(["mail", "lark"])("resolves the %s graph source to the service catalog alias", async (id) => {
    hub.graph = {
      sources: [source(id, id[0].toUpperCase() + id.slice(1), false, ["inbox"])],
      reads: [{ id: "d.persona", extension: "persona" }],
      extensions: [],
    };
    hub.items = [{
      ref: { kind: "service", id, manager: "assistant" },
      origin: "builtin_service", name: id, capabilities: ["data"],
      availability: { state: "needs_setup", reason: "not_configured" },
    }];
    await mount();
    expect(banner()).toBeNull();
  });

  it("issues the graph and catalog requests together before either resolves", async () => {
    let resolveGraph: (v: unknown) => void = () => {};
    let resolveCatalog: (v: unknown) => void = () => {};
    const graphPending = new Promise((res) => { resolveGraph = res; });
    const catalogPending = new Promise((res) => { resolveCatalog = res; });
    const paths: string[] = [];
    hub.request.mockReset().mockImplementation(async (path: string) => {
      paths.push(path);
      if (path === "/subscriptions/-/graph") return graphPending;
      if (path === "/assistant/integrations") return catalogPending;
      return { items: [], availability: [], counts: {} };
    });
    await mount();
    expect(paths).toContain("/subscriptions/-/graph");
    expect(paths).toContain("/assistant/integrations");
    // Both are in flight; the UI has not produced a banner yet.
    expect(banner()).toBeNull();
    await act(async () => {
      resolveGraph({ sources: [], reads: [], extensions: [] });
      resolveCatalog({ items: [], availability: [], counts: {} });
      await Promise.resolve();
      await Promise.resolve();
    });
  });

  it("still warns when a configured built-in fails to read, even though its graph reading flag is false", async () => {
    hub.graph = {
      sources: [source("github", "GitHub", false, ["inbox"])],
      reads: [{ id: "d.persona", extension: "persona" }],
      extensions: [],
    };
    hub.items = [{
      ref: { kind: "connector", id: "github", manager: "assistant" },
      origin: "builtin_service", name: "GitHub", capabilities: ["data"],
      availability: { state: "unavailable", reason: "runtime_error" },
    }];
    await mount();
    expect(banner()?.querySelector('[role="status"]')?.textContent).toBe("Can't read GitHub");
  });

  it("ignores healthy and inactive sources, and opens the affected source's connection details in one click", async () => {
    hub.graph = {
      sources: [source("mail", "Mail", true), source("off", "Unused source", false, []), source("lark", "Feishu", false, ["inbox"], "d.feishu")],
      reads: [{ id: "d.feishu", extension: "feishu" }],
      extensions: [{ id: "feishu", extension: "feishu-connector" }],
    };
    await mount();
    expect(banner()?.querySelector('[role="status"]')?.textContent).toBe("Can't read Feishu");
    press("Reconnect");
    const href = vi.mocked(navigate).mock.calls[0]![0] as string;
    const query = new URL(href, location.origin).search;
    expect(readIntegrationsAddress(query)).toMatchObject({
      tab: "integrations", route: { scope: { kind: "owned", manager: "assistant" }, view: { kind: "extension", id: "feishu-connector" } },
    });
    expect(redirectLegacySettings(query, "")).toBeNull();
  });

  it("holds a dismissal while the outage persists and shows the source again after recovery and a new outage", async () => {
    hub.graph.sources = [source("mail", "Mail", false)];
    await mount();
    expect(banner()?.textContent).toContain("Can't read Mail");
    press("Dismiss source warning");
    expect(banner()).toBeNull();
    await push("inbox");
    expect(banner()).toBeNull();

    hub.graph.sources = [source("mail", "Mail", true)];
    await push("inbox");
    hub.graph.sources = [source("mail", "Mail", false)];
    await push("extension_auth");
    expect(banner()?.textContent).toContain("Can't read Mail");

    hub.graph.sources = [source("mail", "Mail", true)];
    await push("hello");
    expect(banner()).toBeNull();
  });

  it("uses the server's aggregated subscription alert and clears it when the subscription push reports recovery", async () => {
    hub.items = [projected("extension", "records", "Records", "not_connected", 2)];
    await mount();
    expect(banner()?.textContent).toContain("Can't read Records");
    press("Reconnect");
    const href = vi.mocked(navigate).mock.calls[0]![0] as string;
    expect(readIntegrationsAddress(new URL(href, location.origin).search)?.route.view).toEqual({ kind: "extension", id: "records" });
    expect(hub.request.mock.calls.some(([path]) => path === "/subscriptions")).toBe(false);

    hub.items = [];
    await push("subscription");
    expect(banner()).toBeNull();
  });

  it("uses the projected service status when authentication fails before the next Inbox pull", async () => {
    hub.graph.sources = [source("mail", "Mail", true)];
    const mail = {
      ref: { kind: "service", id: "mail", manager: "assistant" }, origin: "builtin_service", name: "Mail",
      capabilities: ["data"], availability: { state: "unavailable", reason: "runtime_error" },
    };
    hub.items = [mail];
    await mount();
    expect(banner()?.textContent).toContain("Can't read Mail");
    press("Reconnect");
    const href = vi.mocked(navigate).mock.calls[0]![0] as string;
    expect(readIntegrationsAddress(new URL(href, location.origin).search)?.route.view).toEqual({ kind: "builtin", id: "mail" });

    hub.items = [{ ...mail, availability: { state: "available" } }];
    await push("inbox");
    expect(banner()).toBeNull();
  });

  it("opens the exact subscription repair page for a standalone pull failure", async () => {
    hub.items = [projected("subscription", "daily-records", "Daily records", "failing")];
    await mount();
    expect(banner()?.textContent).toContain("Can't read Daily records");
    press("Reconnect");
    const href = vi.mocked(navigate).mock.calls[0]![0] as string;
    expect(readIntegrationsAddress(new URL(href, location.origin).search)?.route.view).toEqual({
      kind: "source", state: JSON.stringify({ p: "source", id: "daily-records" }),
    });
  });

  it("uses connection and subscription health on a hub without the projection or source graph", async () => {
    hub.features = ["source_subscriptions", "connectors"];
    hub.projected = false;
    hub.connectors = [
      { id: "off", name: "Disabled source", enabled: false, status: "not_signed_in" },
      { id: "new", name: "Unconfigured source", status: "not_configured" },
      { id: "messages", name: "Messages", inbox: true, status: "not_signed_in" },
    ];
    hub.subscriptions = [
      { id: "off", label: "Stopped subscription", state: "failing" },
      { id: "weekly", label: "Weekly records", state: "failing", to_inbox: true },
    ];
    await mount();
    expect(banner()?.textContent).toContain("Can't read Messages");
    hub.connectors = [];
    await push("hello");
    expect(banner()?.textContent).toContain("Can't read Weekly records");
  });
});
