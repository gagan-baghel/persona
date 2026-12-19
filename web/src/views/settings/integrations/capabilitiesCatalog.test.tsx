// @vitest-environment jsdom
import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../../i18n";
import { setPairedToken } from "../../../lib/api";
import { MANAGER_HEADER, resetManagerChoice } from "../../../lib/manager-choice";
import { resetRoster, setRoster, type ManagerList } from "../../../lib/managers";
import type { IntegrationsRoute } from "../../../lib/settings-href";
import { applyCompleteSessions, reset } from "../../../lib/store";
import type { Session } from "../../../lib/types";
import { Integrations } from "../Integrations";
import { builtinModuleCopy, resolveCategoryIcon } from "./projectedCatalog";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const ALL_22_BUILTIN_MODULE_IDS = [
  "briefing",
  "cache-monitor",
  "computer-use",
  "engines-extra",
  "execution-pools",
  "github",
  "health",
  "imessage",
  "knowledge-history",
  "lark",
  "mail",
  "office",
  "personal-todos",
  "phone-extra",
  "recording",
  "screen-share",
  "second-opinion",
  "task-workspace",
  "voice",
  "volc",
  "web-publishing",
  "weekly-review",
] as const;

const RAW_ENGINEERING_NAMES = new Set(["Cache Monitor", "Engines Extra", "Volc"]);

const MIXED_ROSTER: ManagerList = {
  default: "assistant",
  managers: [
    { id: "assistant", name: "Home", online: true, capabilities_catalog_v1: true, integrations_projection_v1: true },
    { id: "work-v1", name: "Work v1", online: true, integrations_projection_v1: true },
    { id: "legacy-mgr", name: "Legacy", online: true },
  ],
};

function makeRichCatalog(manager = "assistant") {
  return {
    categories: [
      { id: "channels", label: "Channels & Messaging", order: 0, count: 1, icon: "channels" },
      { id: "data", label: "Services & Data", order: 1, count: 2, icon: "archive" },
      { id: "apps", label: "Apps & Workspaces", order: 2, count: 2, icon: "byApp" },
      { id: "skills_tools", label: "Skills & Tools", order: 3, count: 1, icon: "skills" },
      { id: "voice_media", label: "Voice & Media", order: 4, count: 1, icon: "recording" },
      { id: "models_engines", label: "Models & Engines", order: 5, count: 2, icon: "model" },
      { id: "appearance", label: "Themes & Appearance", order: 6, count: 0, icon: "lightMode" },
      { id: "devices_infra", label: "Devices & Infrastructure", order: 7, count: 0, icon: "machine" },
      { id: "governance_ops", label: "Governance & Ops", order: 8, count: 1, icon: "diagnostics" },
      { id: "study-notes", label: "Study notes", order: 9, count: 1, icon: "unregistered_cosmic_icon" },
    ],
    items: [
      {
        ref: { manager, kind: "service", id: "feishu-bot" },
        name: "Feishu / Lark",
        origin: "builtin_service",
        categories: ["channels"],
        tier: "featured",
        availability: { state: "available" },
        module_lifecycle: { module_id: "lark", enabled: true, loaded: true, compiled: true, restart_required: false, hot_reload: false },
      },
      {
        ref: { manager, kind: "service", id: "mail" },
        name: "Mail",
        origin: "builtin_service",
        categories: ["data"],
        tier: "featured",
        availability: { state: "module_off" },
        module_lifecycle: { module_id: "mail", enabled: false, loaded: false, compiled: true, restart_required: false, hot_reload: false },
      },
      {
        ref: { manager, kind: "extension", id: "example-notes" },
        name: "Example Notes",
        description: "Sync personal study notes into Persona.",
        origin: "installed_extension",
        categories: ["study-notes", "data"],
        tier: "featured",
        availability: { state: "available" },
      },
      {
        ref: { manager, kind: "builtin_module", id: "briefing" },
        name: "Daily briefing",
        origin: "builtin_module",
        categories: ["apps"],
        tier: "featured",
        availability: { state: "available" },
        module_lifecycle: { module_id: "briefing", enabled: true, loaded: true, compiled: true, restart_required: false, hot_reload: true },
      },
      {
        ref: { manager, kind: "builtin_module", id: "recording" },
        name: "Meeting recording",
        origin: "builtin_module",
        categories: ["apps"],
        tier: "featured",
        availability: { state: "needs_setup", reason: "not_configured" },
        module_lifecycle: { module_id: "recording", enabled: true, loaded: true, compiled: true, restart_required: false, hot_reload: false },
      },
      {
        ref: { manager, kind: "extension", id: "cache-monitor" },
        name: "Cache Monitor",
        origin: "builtin_extension",
        categories: ["governance_ops"],
        tier: "advanced",
        availability: { state: "available" },
        module_lifecycle: { module_id: "cache-monitor", enabled: true, loaded: true, compiled: true, restart_required: false, hot_reload: false },
      },
      {
        ref: { manager, kind: "extension", id: "volc" },
        name: "Volc",
        origin: "builtin_extension",
        categories: ["voice_media"],
        tier: "advanced",
        availability: { state: "disabled" },
        module_lifecycle: { module_id: "volc", enabled: true, loaded: true, compiled: true, restart_required: false, hot_reload: false },
      },
      {
        ref: { manager, kind: "builtin_module", id: "engines-extra" },
        name: "Engines Extra",
        origin: "builtin_module",
        categories: ["models_engines"],
        tier: "advanced",
        availability: { state: "module_off" },
        module_lifecycle: { module_id: "engines-extra", enabled: false, loaded: false, compiled: true, restart_required: false, hot_reload: false },
      },
      {
        ref: { manager, kind: "builtin_module", id: "execution-pools" },
        name: "Execution pools",
        origin: "builtin_module",
        categories: ["models_engines"],
        tier: "advanced",
        availability: { state: "module_off" },
        module_lifecycle: { module_id: "execution-pools", enabled: false, loaded: false, compiled: true, restart_required: false, hot_reload: false },
      },
      {
        ref: { manager, kind: "builtin_module", id: "second-opinion" },
        name: "Plan & decision second opinion",
        origin: "builtin_module",
        categories: ["skills_tools"],
        tier: "advanced",
        availability: { state: "available" },
        module_lifecycle: { module_id: "second-opinion", enabled: true, loaded: true, compiled: true, restart_required: false, hot_reload: true },
      },
    ],
    total: 10,
  };
}

let host: HTMLDivElement;
let root: Root;

const flush = () => act(async () => {
  await Promise.resolve();
  await Promise.resolve();
});

beforeEach(async () => {
  localStorage.clear();
  await initI18n("en");
  resetManagerChoice();
  setPairedToken("test-token");
  setRoster(structuredClone(MIXED_ROSTER));
  applyCompleteSessions([{ machine_id: "example-mac", session_id: "example-session" } as Session], [], {
    features: ["extensions", "extension_manager", "channels", "connectors"],
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetRoster();
  resetManagerChoice();
  localStorage.clear();
  vi.unstubAllGlobals();
});

describe("trilingual copy and icon resolution for capabilities catalog", () => {
  it.each(["en", "zh-Hans", "ja"] as const)("provides localized human-readable title and description for all 22 built-in modules in %s", async (lang) => {
    await initI18n(lang);
    for (const id of ALL_22_BUILTIN_MODULE_IDS) {
      const copy = builtinModuleCopy(id);
      expect(copy, `${lang}:${id}`).not.toBeNull();
      expect(copy!.title.trim().length, `${lang}:${id}:title`).toBeGreaterThan(0);
      expect(copy!.description.trim().length, `${lang}:${id}:desc`).toBeGreaterThan(0);
      expect(copy!.title.startsWith("settings-integrations."), `${lang}:${id}:title`).toBe(false);
      expect(copy!.description.startsWith("settings-integrations."), `${lang}:${id}:desc`).toBe(false);
      expect(RAW_ENGINEERING_NAMES.has(copy!.title), `${lang}:${id}:raw`).toBe(false);
    }
  });

  it("maps all 9 server category icon names and gracefully falls back on unknown icon names", () => {
    for (const icon of ["channels", "archive", "byApp", "skills", "recording", "model", "lightMode", "machine", "diagnostics"]) {
      expect(resolveCategoryIcon(icon)).not.toBe("tag");
    }
    expect(resolveCategoryIcon("unregistered_cosmic_icon")).toBe("tag");
    expect(resolveCategoryIcon(undefined)).toBe("tag");
  });
});

describe("Integrations capabilities catalog UI", () => {
  const defaultRoute: IntegrationsRoute = { scope: { kind: "current" }, view: { kind: "list" }, filter: "all" };

  function stubCapabilitiesHub(handler?: (url: string, manager: string | null) => Response | undefined) {
    const fetcher = vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, "http://hub.example.com");
      const manager = new Headers(init?.headers).get(MANAGER_HEADER);
      const custom = handler?.(url.pathname + url.search, manager);
      if (custom) return custom;
      if (url.pathname === "/api/v1/managers") return Response.json(MIXED_ROSTER);
      if (url.pathname === "/api/v1/assistant/capabilities") {
        return Response.json(makeRichCatalog(manager ?? "assistant"));
      }
      if (url.pathname.endsWith("/-/markets")) return Response.json({ markets: [{ id: "official" }] });
      return Response.json({});
    });
    vi.stubGlobal("fetch", fetcher);
    return fetcher;
  }

  it("hides zero-count categories, renders custom categories with unknown icon fallback, and folds advanced built-ins until expanded or filtered", async () => {
    stubCapabilitiesHub();
    const onOpen = vi.fn();
    await act(async () => root.render(<Integrations route={defaultRoute} onOpen={onOpen} onBack={() => {}} />));
    await flush();

    // Zero-count categories (`appearance`, `devices_infra`) must not appear in quick chips or Category Picker.
    expect(host.querySelector('[data-integration-category="appearance"]')).toBeNull();
    expect(host.querySelector('[data-integration-category="devices_infra"]')).toBeNull();

    // Open Category Picker and confirm custom category `study-notes` (with unknown icon) appears cleanly while zero-count categories stay hidden.
    const picker = host.querySelector<HTMLButtonElement>("[data-integrations-category-picker]")!;
    expect(picker).not.toBeNull();
    await act(async () => picker.click());
    const menu = host.querySelector("[data-integrations-category-menu]")!;
    expect(menu).not.toBeNull();
    expect(menu.querySelector('[data-category-option="appearance"]')).toBeNull();
    expect(menu.querySelector('[data-category-option="devices_infra"]')).toBeNull();
    const customOpt = menu.querySelector<HTMLButtonElement>('[data-category-option="study-notes"]')!;
    expect(customOpt).not.toBeNull();
    expect(customOpt.textContent).toContain("Study notes");

    // Close picker via Escape before verifying default anti-noise folding.
    await act(async () => {
      document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    });
    expect(host.querySelector("[data-integrations-category-menu]")).toBeNull();

    // Default All view places featured items inline and collapses the 5 advanced built-in items into bottom collapsible group.
    const flatIds = [...host.querySelectorAll<HTMLButtonElement>('[data-integration-group="flat"] [data-integration-row]')].map((r) => r.dataset.integrationId);
    expect(flatIds).toContain("feishu-bot");
    expect(flatIds).toContain("example-notes");
    expect(flatIds).toContain("briefing");
    expect(flatIds).toContain("mail");
    expect(flatIds).not.toContain("cache-monitor");
    expect(flatIds).not.toContain("volc");
    expect(flatIds).not.toContain("execution-pools");

    const advToggle = host.querySelector<HTMLButtonElement>("[data-integrations-advanced-toggle]")!;
    expect(advToggle).not.toBeNull();
    expect(advToggle.getAttribute("aria-expanded")).toBe("false");
    expect(advToggle.textContent).toContain("5");

    // Expanding the advanced group shows localized human-readable titles (not raw "Cache Monitor" / "Volc" / "Engines Extra").
    await act(async () => advToggle.click());
    expect(advToggle.getAttribute("aria-expanded")).toBe("true");
    const advGroup = host.querySelector('[data-integration-group="advanced-builtin"]')!;
    expect(advGroup.textContent).toContain(t("settings-integrations.module_cache_monitor_title"));
    expect(advGroup.textContent).toContain(t("settings-integrations.module_volc_title"));
    expect(advGroup.textContent).toContain(t("settings-integrations.module_engines_extra_title"));
    expect(advGroup.textContent).not.toContain("Cache Monitor");
    expect(advGroup.textContent).not.toContain("Engines Extra");

    // Collapse back, then verify switching to "Built-in" immediately reveals advanced items inline without folding.
    await act(async () => advToggle.click());
    expect(advToggle.getAttribute("aria-expanded")).toBe("false");
    await act(async () => host.querySelector<HTMLButtonElement>('[data-integration-source-filter="builtin"]')!.click());
    expect(host.querySelector('[data-integration-group="advanced-builtin"]')).toBeNull();
    expect(host.querySelector('[data-integration-group="flat"] [data-integration-id="execution-pools"]')).not.toBeNull();
    expect(host.querySelector('[data-integration-group="flat"] [data-integration-id="example-notes"]')).toBeNull();

    // Switch back to All, then verify selecting a category (`models_engines`) shows advanced items inline.
    await act(async () => host.querySelector<HTMLButtonElement>('[data-integration-source-filter="all"]')!.click());
    expect(host.querySelector("[data-integrations-advanced-toggle]")).not.toBeNull();
    await act(async () => host.querySelector<HTMLButtonElement>("[data-integrations-category-picker]")!.click());
    await act(async () => host.querySelector<HTMLButtonElement>('[data-category-option="models_engines"]')!.click());
    expect(host.querySelector('[data-integration-group="advanced-builtin"]')).toBeNull();
    expect([...host.querySelectorAll<HTMLButtonElement>("[data-integration-row]")].map((r) => r.dataset.integrationId).sort())
      .toEqual(["engines-extra", "execution-pools"]);

    // Clear category and search by raw module name ("volc") -> reveals Volcengine Speech inline without folding.
    await act(async () => host.querySelector<HTMLButtonElement>("[data-integrations-clear-category]")!.click());
    const searchInput = host.querySelector<HTMLInputElement>("[data-integrations-search] input")!;
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
      setter.call(searchInput, "volc");
      searchInput.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(host.querySelector('[data-integration-group="advanced-builtin"]')).toBeNull();
    expect([...host.querySelectorAll<HTMLButtonElement>("[data-integration-row]")].map((r) => r.dataset.integrationId)).toEqual(["volc"]);

    // Filter to custom category `study-notes` via Category Picker.
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
      setter.call(searchInput, "");
      searchInput.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => host.querySelector<HTMLButtonElement>("[data-integrations-category-picker]")!.click());
    await act(async () => host.querySelector<HTMLButtonElement>('[data-category-option="study-notes"]')!.click());
    expect([...host.querySelectorAll<HTMLButtonElement>("[data-integration-row]")].map((r) => r.dataset.integrationId)).toEqual(["example-notes"]);
  });

  it("displays all switched-off built-in modules with clear badges and clickable detail addresses even when every module is off", async () => {
    const allOff = {
      categories: [
        { id: "apps", label: "Apps & Workspaces", order: 0, count: 1, icon: "byApp" },
        { id: "models_engines", label: "Models & Engines", order: 1, count: 1, icon: "model" },
        { id: "data", label: "Services & Data", order: 2, count: 1, icon: "archive" },
      ],
      items: [
        {
          ref: { manager: "assistant", kind: "builtin_module", id: "briefing" },
          name: "Daily briefing",
          origin: "builtin_module",
          categories: ["apps"],
          tier: "featured",
          availability: { state: "module_off" },
          module_lifecycle: { module_id: "briefing", enabled: false, loaded: false, compiled: true, restart_required: false, hot_reload: true },
        },
        {
          ref: { manager: "assistant", kind: "service", id: "mail" },
          name: "Mail",
          origin: "builtin_service",
          categories: ["data"],
          tier: "featured",
          availability: { state: "module_off" },
          module_lifecycle: { module_id: "mail", enabled: false, loaded: false, compiled: true, restart_required: false, hot_reload: false },
        },
        {
          ref: { manager: "assistant", kind: "builtin_module", id: "execution-pools" },
          name: "Execution pools",
          origin: "builtin_module",
          categories: ["models_engines"],
          tier: "advanced",
          availability: { state: "module_off" },
          module_lifecycle: { module_id: "execution-pools", enabled: false, loaded: false, compiled: true, restart_required: false, hot_reload: false },
        },
      ],
      total: 3,
    };
    stubCapabilitiesHub((path) => path.startsWith("/api/v1/assistant/capabilities") ? Response.json(allOff) : undefined);

    const onOpen = vi.fn();
    await act(async () => root.render(<Integrations route={defaultRoute} onOpen={onOpen} onBack={() => {}} />));
    await flush();

    // Zero errors and zero false empty state when all modules are switched off.
    expect(host.querySelector('[role="alert"]')).toBeNull();
    expect(host.querySelector("[data-integrations-empty]")).toBeNull();

    const briefingRow = host.querySelector<HTMLButtonElement>('[data-integration-id="briefing"]')!;
    expect(briefingRow).not.toBeNull();
    expect(briefingRow.querySelector('[data-integration-state-badge="module_off"]')).not.toBeNull();

    // Clicking a switched-off built-in module navigates to its canonical builtin_module detail route.
    await act(async () => briefingRow.click());
    expect(onOpen).toHaveBeenCalledWith(
      { scope: { kind: "current" }, view: { kind: "builtin_module", id: "briefing" }, filter: "all" },
      "push",
    );
  });

  it("negotiates per-manager isolation and falls back cleanly for older v1 projection and legacy managers", async () => {
    const calls: { path: string; manager: string | null }[] = [];
    stubCapabilitiesHub((path, manager) => {
      calls.push({ path, manager });
      if (path.startsWith("/api/v1/assistant/capabilities")) {
        return Response.json(makeRichCatalog(manager ?? "assistant"));
      }
      if (path === "/api/v1/assistant/integrations") {
        return Response.json({
          items: [{
            ref: { manager: manager ?? "work-v1", kind: "extension", id: "work-only-ext" },
            name: "Work Only V1 Extension",
            origin: "installed_extension",
            capabilities: ["tools"],
            availability: { state: "available" },
          }],
          counts: { all: 1, channels: 0, data: 0, tools: 1 },
          availability: [],
        });
      }
      if (path === "/api/v1/assistant/modules") return Response.json({}, { status: 404 });
      if (path === "/api/v1/extensions" || path === "/api/v1/plugins") {
        return Response.json({
          extensions: [{
            id: "legacy-ext", name: "Legacy Extension", kind: "plugin", status: "running",
            enabled: true, source: "installed", manager: "legacy-mgr",
          }],
        });
      }
      return undefined;
    });

    function SwitchableHost() {
      const [owner, setOwner] = useState<string>("assistant");
      const route: IntegrationsRoute = { scope: { kind: "owned", manager: owner }, view: { kind: "list" }, filter: "all" };
      return <>
        <button data-switch="assistant" onClick={() => setOwner("assistant")}>Home</button>
        <button data-switch="work-v1" onClick={() => setOwner("work-v1")}>Work v1</button>
        <button data-switch="legacy-mgr" onClick={() => setOwner("legacy-mgr")}>Legacy</button>
        <Integrations route={route} onOpen={() => {}} onBack={() => {}} />
      </>;
    }

    await act(async () => root.render(<SwitchableHost />));
    await flush();
    expect(host.querySelector('[data-integration-id="example-notes"]')).not.toBeNull();
    expect(host.querySelector('[data-integration-id="work-only-ext"]')).toBeNull();

    // Switch to older v1-only manager -> uses /api/v1/assistant/integrations and never calls /capabilities for work-v1.
    await act(async () => host.querySelector<HTMLButtonElement>('[data-switch="work-v1"]')!.click());
    await vi.waitFor(() => expect(host.querySelector('[data-integration-id="work-only-ext"]')).not.toBeNull());
    expect(host.querySelector('[data-integration-id="example-notes"]')).toBeNull();
    expect(calls.some((c) => c.manager === "work-v1" && c.path.startsWith("/api/v1/assistant/capabilities"))).toBe(false);
    expect(calls.some((c) => c.manager === "work-v1" && c.path === "/api/v1/assistant/integrations")).toBe(true);

    // Switch to legacy manager -> uses legacy /extensions and never calls /capabilities or /integrations.
    await act(async () => host.querySelector<HTMLButtonElement>('[data-switch="legacy-mgr"]')!.click());
    await vi.waitFor(() => expect(host.querySelector('[data-integration-id="legacy-ext"]')).not.toBeNull());
    expect(calls.some((c) => c.manager === "legacy-mgr" && c.path.startsWith("/api/v1/assistant/integrations"))).toBe(false);
    expect(calls.some((c) => c.manager === "legacy-mgr" && c.path.startsWith("/api/v1/assistant/capabilities"))).toBe(false);
    expect(calls.some((c) => c.manager === "legacy-mgr" && c.path === "/api/v1/assistant/modules")).toBe(true);
  });

  it("rejects a foreign-manager capabilities response without falling back to v1 or legacy", async () => {
    const calls: { path: string; manager: string | null }[] = [];
    stubCapabilitiesHub((path, manager) => {
      calls.push({ path, manager });
      if (path.startsWith("/api/v1/assistant/capabilities")) {
        // Deliberately return items claiming ownership by work-v1 while requesting assistant.
        return Response.json(makeRichCatalog("work-v1"));
      }
      return undefined;
    });

    await act(async () => root.render(<Integrations route={defaultRoute} onOpen={() => {}} onBack={() => {}} />));
    await vi.waitFor(() => expect(host.querySelector('[role="alert"]')).not.toBeNull());
    expect(host.querySelector('[data-integration-id="example-notes"]')).toBeNull();
    expect(calls.some((c) => c.path.startsWith("/api/v1/assistant/integrations"))).toBe(false);
    expect(calls.some((c) => c.path === "/api/v1/extensions")).toBe(false);
  });

  it.each([403, 404, 503])("surfaces HTTP %i from /api/v1/assistant/capabilities without falling back to v1, legacy, or another manager", async (status) => {
    const calls: { path: string; manager: string | null }[] = [];
    stubCapabilitiesHub((path, manager) => {
      calls.push({ path, manager });
      if (path.startsWith("/api/v1/assistant/capabilities")) {
        return Response.json({ error: `HTTP ${status} failure`, code: status === 503 ? "unavailable" : "denied" }, { status });
      }
      return undefined;
    });

    await act(async () => root.render(<Integrations route={defaultRoute} onOpen={() => {}} onBack={() => {}} />));
    await flush();

    expect(host.querySelector('[role="alert"]')).not.toBeNull();
    expect(host.querySelector("[data-integrations-empty]")).toBeNull();
    expect(calls.some((c) => c.path.startsWith("/api/v1/assistant/integrations"))).toBe(false);
    expect(calls.some((c) => c.path === "/api/v1/extensions" || c.path === "/api/v1/channels")).toBe(false);
    expect(calls.filter((c) => c.path.startsWith("/api/v1/assistant/capabilities")).every((c) => c.manager === "assistant")).toBe(true);
  });
});
