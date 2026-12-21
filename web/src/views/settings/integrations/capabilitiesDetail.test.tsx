// @vitest-environment jsdom
// Integration tests for PR 3 (#28451): unified capability detail lifecycle (hot/cold/off/uncompiled/official),
// migrated voice/recording/weekly-review/task-workspace/execution-pools settings, read-only Feature Contributions,
// and per-browser display preference (`persona.modules.off`, same-tab & cross-tab sync).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  connectModuleHub, enabledNavItems, MODULES_FEATURE, moduleFeature, registerModule, resetModulesForTest,
  type ModuleDescriptor,
} from "../../../core/module-host";
import { forgetModuleSettingsPages } from "../../../core/ModuleSettingsPage";
import { forgetModuleSwitches, MODULE_SWITCH_KEY, moduleSwitchedOff } from "../../../core/module-switch";
import { initI18n, t } from "../../../i18n";
import { setPairedToken } from "../../../lib/api";
import { getDictationConfig } from "../../../lib/dictation-config";
import { loadPages } from "../../../lib/lazy-page";
import { MANAGER_HEADER, resetManagerChoice, setRosterDefault } from "../../../lib/manager-choice";
import { resetRoster, setRoster, type ManagerList } from "../../../lib/managers";
import type { IntegrationsRoute } from "../../../lib/settings-href";
import { adoptSidebarPrefs, arrangePages, getSidebarPrefs } from "../../../lib/sidebar-pages";
import { applyCompleteSessions, getState, reset, subscribe } from "../../../lib/store";
import type { Session } from "../../../lib/types";
import { buildSidebarPages } from "../../SidebarParts";
import { Integrations } from "../Integrations";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const settle = async (ticks = 6) => {
  await act(async () => {
    await vi.dynamicImportSettled();
  });
  for (let i = 0; i < ticks; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

function makeRoster(managers: ManagerList["managers"], defaultId = "assistant"): ManagerList {
  return { default: defaultId, managers };
}

function syntheticWebModule(id: string, over: Partial<ModuleDescriptor> = {}): ModuleDescriptor {
  return {
    id,
    feature: moduleFeature(id),
    title: () => id,
    description: () => `${id} description`,
    load: async () => ({}),
    ...over,
  };
}

beforeEach(async () => {
  await loadPages();
  localStorage.clear();
  forgetModuleSwitches();
  forgetModuleSettingsPages();
  adoptSidebarPrefs(null);
  await initI18n("en");
  resetManagerChoice();
  setRosterDefault("assistant");
  setPairedToken("tok-owner-1");
  resetModulesForTest();
  connectModuleHub(getState, subscribe, {
    read: (id = "assistant") => {
      const m = rosterRef.current?.managers.find((entry) => entry.id === id);
      return m?.online ? m.module_features : undefined;
    },
    subscribe: (listener) => {
      rosterListeners.add(listener);
      return () => rosterListeners.delete(listener);
    },
  });
  applyCompleteSessions([{ machine_id: "mac-1", session_id: "s-1" } as Session], [], {
    features: ["extensions", "extension_manager", "channels", "connectors", MODULES_FEATURE],
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

const rosterRef: { current: ManagerList | null } = { current: null };
const rosterListeners = new Set<() => void>();

function installRoster(next: ManagerList) {
  rosterRef.current = next;
  setRoster(next);
  rosterListeners.forEach((l) => l());
}

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetRoster();
  resetManagerChoice();
  resetModulesForTest();
  forgetModuleSettingsPages();
  forgetModuleSwitches();
  adoptSidebarPrefs(null);
  rosterRef.current = null;
  rosterListeners.clear();
  localStorage.clear();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("Unified capability detail lifecycle, migrated configs, contributions & browser display", () => {
  it.each([200, 503])("re-enables a hot built-in module and renders declared contributions when the catalog returns %s", async (catalogStatus) => {
    const roster = makeRoster([
      { id: "assistant", name: "Home", online: true, capabilities_catalog_v1: true, integrations_projection_v1: true, module_features: [MODULES_FEATURE] },
    ]);
    installRoster(roster);

    let enabled = false;
    let loaded = false;
    const puts: { manager: string | null; body: unknown }[] = [];
    const capDetailCalls: string[] = [];

    vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, "http://hub.example.com");
      const manager = new Headers(init?.headers).get(MANAGER_HEADER);
      if (url.pathname === "/api/v1/managers") return Response.json(roster);
      if (url.pathname === "/api/v1/assistant/capabilities") {
        return catalogStatus === 200 ? Response.json({ categories: [], items: [], total: 0 })
          : Response.json({ error: "Unavailable", code: "unavailable" }, { status: catalogStatus });
      }
      if (url.pathname === "/api/v1/assistant/capabilities/builtin_module/second-opinion") {
        capDetailCalls.push(url.pathname + url.search);
        return Response.json({
          item: {
            ref: { manager: manager ?? "assistant", kind: "builtin_module", id: "second-opinion" },
            name: "Second Opinion",
            origin: "builtin_module",
            categories: ["skills_tools"],
            tier: "advanced",
            availability: { state: loaded ? "available" : "module_off" },
            module_lifecycle: {
              module_id: "second-opinion",
              enabled,
              loaded,
              compiled: true,
              restart_required: false,
              hot_reload: true,
            },
            contributions: [
              { point: "mcp_tools", count: 2, names: ["second_opinion_ask", "second_opinion_review"] },
              { point: "hub_routes", count: 1, names: ["POST /api/v1/second-opinion"] },
            ],
          },
          sections: [],
        });
      }
      if (url.pathname === "/api/v1/assistant/modules" && init?.method === "PUT") {
        const body = JSON.parse(String(init.body)) as { module: string; state: string };
        puts.push({ manager, body });
        enabled = body.state === "enabled";
        loaded = enabled;
        return Response.json({
          enabled: enabled ? ["second-opinion"] : [],
          disabled: enabled ? [] : ["second-opinion"],
          opt_in: [],
          loaded: loaded ? ["second-opinion"] : [],
          restart_required: false,
        });
      }
      return Response.json({});
    }));

    const route: IntegrationsRoute = {
      scope: { kind: "current" },
      view: { kind: "builtin_module", id: "second-opinion" },
      filter: "all",
    };

    await act(async () => root.render(<Integrations route={route} onOpen={() => {}} onBack={() => {}} />));
    await settle();

    expect(capDetailCalls.length).toBeGreaterThan(0);
    // Switched-off state: Hero switch off, calm hot-off notice, declared-inactive contributions, NO browser display toggle.
    const heroSwitch = host.querySelector<HTMLButtonElement>('[data-integration-hero-control] [role="switch"]')!;
    expect(heroSwitch).not.toBeNull();
    expect(heroSwitch.getAttribute("aria-checked")).toBe("false");
    expect(host.querySelector("[data-module-off-notice]")?.textContent).toContain(t("settings-integrations.module_off_hot_notice"));
    expect(host.querySelector("[data-module-restart-banner]")).toBeNull();
    expect(host.querySelector("[data-browser-display-preference]")).toBeNull();

    const contribs = host.querySelector("[data-capability-contributions]")!;
    expect(contribs).not.toBeNull();
    expect(contribs.textContent).toContain("second_opinion_ask");
    expect(contribs.textContent).toContain(t("settings-integrations.feature_contributions_inactive_hint"));

    // Toggle ON -> hot applies immediately without restart banner.
    await act(async () => heroSwitch.click());
    await settle();

    expect(puts).toEqual([{ manager: "assistant", body: { module: "second-opinion", state: "enabled" } }]);
    expect(host.querySelector<HTMLButtonElement>('[data-integration-hero-control] [role="switch"]')?.getAttribute("aria-checked")).toBe("true");
    expect(host.querySelector("[data-module-restart-banner]")).toBeNull();
    expect(host.querySelector("[data-capability-contributions]")?.textContent).toContain(t("settings-integrations.feature_contributions_declared_hint"));
  });

  it("re-enables a dormant cold service in place with accurate restart prompt, and never shows restart for uncompiled official extensions", async () => {
    registerModule(syntheticWebModule("mail", {
      navItems: [{ key: "mail", path: "/mail", icon: "mail", label: () => "Mail", after: "inbox" }],
    }));

    const roster = makeRoster([
      { id: "assistant", name: "Home", online: true, capabilities_catalog_v1: true, integrations_projection_v1: true },
    ]);
    installRoster(roster);

    let mailEnabled = false;
    const requestedUrls: string[] = [];

    vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, "http://hub.example.com");
      requestedUrls.push(url.pathname);
      if (url.pathname === "/api/v1/managers") return Response.json(roster);
      if (url.pathname === "/api/v1/assistant/capabilities") return Response.json({ categories: [], items: [], total: 0 });
      if (url.pathname === "/api/v1/assistant/capabilities/service/mail") {
        return Response.json({
          item: {
            ref: { manager: "assistant", kind: "service", id: "mail" },
            name: "Mail",
            origin: "builtin_service",
            categories: ["data"],
            tier: "featured",
            availability: { state: "module_off" },
            module_lifecycle: {
              module_id: "mail",
              enabled: mailEnabled,
              loaded: false,
              compiled: true,
              restart_required: mailEnabled,
              hot_reload: false,
            },
            contributions: [{ point: "connectors", count: 1, names: ["mail"] }],
          },
          sections: [],
        });
      }
      if (url.pathname === "/api/v1/assistant/capabilities/extension/imessage") {
        return Response.json({
          item: {
            ref: { manager: "assistant", kind: "extension", id: "imessage" },
            name: "Official Messages",
            origin: "installed_extension",
            categories: ["channels"],
            tier: "featured",
            availability: { state: "available" },
            module_lifecycle: {
              module_id: "imessage",
              enabled: false,
              loaded: true,
              compiled: false,
              restart_required: false,
              hot_reload: false,
              reason: "Provided by an installed extension.",
            },
          },
          sections: [{ kind: "configuration", ref: { manager: "assistant", kind: "extension", id: "imessage" }, availability: { state: "available" }, edit: "settings" }],
        });
      }
      if (url.pathname === "/api/v1/extensions/imessage/-/" || url.pathname === "/api/v1/plugins/imessage/-/") {
        return Response.json({
          id: "imessage",
          name: "Official Messages",
          kind: "process",
          source: "installed",
          status: "running",
          version: "1.2.0",
          enabled: true,
          origin: "market:official/imessage",
        });
      }
      if (url.pathname === "/api/v1/assistant/modules" && init?.method === "PUT") {
        mailEnabled = true;
        return Response.json({
          enabled: ["mail"],
          disabled: [],
          opt_in: [],
          loaded: [],
          restart_required: true,
        });
      }
      return Response.json({});
    }));

    // 1. Dormant cold `service:mail` opens without dead /mail/accounts call and re-enables with pending-restart prompt.
    await act(async () => root.render(
      <Integrations
        route={{ scope: { kind: "current" }, view: { kind: "builtin", id: "mail" }, filter: "all" }}
        onOpen={() => {}}
        onBack={() => {}}
      />,
    ));
    await settle();

    expect(requestedUrls.some((p) => p.includes("/mail/accounts"))).toBe(false);
    expect(host.querySelector('[data-browser-display-preference="mail"]')).not.toBeNull();
    const mailSwitch = host.querySelector<HTMLButtonElement>('[data-integration-hero-control] [role="switch"]')!;
    await act(async () => mailSwitch.click());
    await settle();

    const restartBanner = host.querySelector("[data-module-restart-banner]")!;
    expect(restartBanner).not.toBeNull();
    expect(restartBanner.getAttribute("data-restart-required")).toBe("true");
    expect(host.querySelector('[data-testid="detail-module-restart-button"]')).not.toBeNull();

    // 2. Official installed extension with compiled === false keeps actual origin badge, uninstall button, and NEVER shows restart prompt.
    await act(async () => root.render(
      <Integrations
        route={{ scope: { kind: "current" }, view: { kind: "extension", id: "imessage" }, filter: "all" }}
        onOpen={() => {}}
        onBack={() => {}}
      />,
    ));
    await settle();

    expect(host.querySelector("[data-module-restart-banner]")).toBeNull();
    expect(host.querySelector("[data-integration-hero]")?.textContent).toContain(t("settings-integrations.extension_badge"));
    expect(host.querySelector("[data-integration-danger]")?.textContent).toContain(t("settings-extensions.uninstall"));
    const lifecycleRow = host.querySelector('[data-module-lifecycle-row="imessage"]')!;
    expect(lifecycleRow.textContent).toContain("Provided by an installed extension.");
    expect(lifecycleRow.querySelector('[role="switch"]')).toBeNull();
  });

  it("splits voice dictation into voice detail and recording/meetings into recording detail with manager receipt verification and default-only local dictation apply", async () => {
    const roster = makeRoster([
      { id: "assistant", name: "Home", online: true, capabilities_catalog_v1: true },
      { id: "work", name: "Work", online: true, capabilities_catalog_v1: true },
    ], "assistant");
    installRoster(roster);

    let putBehavior: "ok" | "wrong-manager" = "ok";
    const assistantPuts: { manager: string | null; body: Record<string, unknown> }[] = [];
    const profiles: Record<string, Record<string, unknown>> = {
      assistant: {
        manager: "assistant",
        dictation_transcription_mode: "auto",
        dictation_transcription_extension: "",
        dictation_transcription_ready: true,
        meeting_attendance_default: "listener",
        meeting_transcription_extension: "",
        meeting_glossary: ["Persona"],
        meeting_quiet_minutes: 20,
        meeting_limit_minutes: 120,
        meeting_quiet_auto_end: false,
        recording_audio_days: 14,
        recording_text_days: 30,
        minutes_days: 90,
      },
      work: {
        manager: "work",
        dictation_transcription_mode: "auto",
        dictation_transcription_extension: "",
        dictation_transcription_ready: true,
        recording_days: 30,
        minutes_days: 60,
      },
    };

    vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, "http://hub.example.com");
      const manager = new Headers(init?.headers).get(MANAGER_HEADER) ?? "assistant";
      const voice = {
        ref: { manager, kind: "extension", id: "talk" },
        name: "Custom Voice",
        origin: "builtin_extension",
        categories: ["voice_media"],
        tier: "featured",
        availability: { state: "available" },
        module_lifecycle: { module_id: "voice", enabled: true, loaded: true, compiled: true, restart_required: false, hot_reload: false },
      };
      if (url.pathname === "/api/v1/managers") return Response.json(roster);
      if (url.pathname === "/api/v1/assistant/capabilities") return Response.json({ categories: [], items: [voice], total: 1 });
      if (url.pathname === "/api/v1/assistant/capabilities/extension/talk") {
        return Response.json({
          item: voice,
          sections: [{ kind: "configuration", ref: { manager, kind: "extension", id: "talk" }, availability: { state: "available" }, edit: "settings" }],
        });
      }
      if (url.pathname === "/api/v1/extensions/talk/-/" || url.pathname === "/api/v1/plugins/talk/-/") {
        return Response.json({ id: "talk", name: "Custom Voice", kind: "builtin", source: "builtin", status: "running", enabled: true });
      }
      if (url.pathname === "/api/v1/assistant/capabilities/builtin_module/recording") {
        return Response.json({
          item: {
            ref: { manager, kind: "builtin_module", id: "recording" },
            name: "Meeting Recording",
            origin: "builtin_module",
            categories: ["apps", "voice_media"],
            tier: "featured",
            availability: { state: "available" },
            module_lifecycle: { module_id: "recording", enabled: true, loaded: true, compiled: true, restart_required: false, hot_reload: false },
          },
          sections: [],
        });
      }
      if (url.pathname === "/api/v1/extensions") return Response.json({ extensions: [] });
      if (url.pathname === "/api/v1/assistant") {
        if (init?.method === "PUT") {
          const patch = JSON.parse(String(init.body)) as Record<string, unknown>;
          assistantPuts.push({ manager, body: patch });
          if (putBehavior === "wrong-manager") {
            return Response.json({ ...profiles[manager], ...patch, manager: "someone-else" });
          }
          profiles[manager] = { ...profiles[manager], ...patch };
        }
        return Response.json(profiles[manager]);
      }
      return Response.json({});
    }));

    // 1. Custom-ID voice extension on non-default manager (`work`) shows ONLY dictation, does NOT apply to local browser dictation config.
    await act(async () => root.render(
      <Integrations
        route={{ scope: { kind: "owned", manager: "work" }, view: { kind: "builtin_module", id: "voice" }, filter: "all" }}
        onOpen={() => {}}
        onBack={() => {}}
      />,
    ));
    await settle();

    expect(host.querySelector('[data-integration-detail="talk"] [data-settings-group="voice-dictation"]')).not.toBeNull();
    expect(host.querySelector('[data-settings-group="meetings"]')).toBeNull();
    expect(host.querySelector('[data-settings-group="recordings"]')).toBeNull();

    const workDictationSelect = host.querySelector<HTMLSelectElement>('[data-settings-group="voice-dictation"] select')!;
    await act(async () => {
      workDictationSelect.value = "device";
      workDictationSelect.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await settle();
    expect(assistantPuts[0]).toEqual({ manager: "work", body: { dictation_transcription_mode: "device" } });
    // Non-default manager must NOT overwrite local dictation config.
    expect(getDictationConfig().mode).not.toBe("device");

    // 2. Default manager (`assistant`) voice dictation DOES apply to local dictation config, and rejects owner-mismatch receipt.
    await act(async () => root.render(
      <Integrations
        route={{ scope: { kind: "current" }, view: { kind: "extension", id: "talk" }, filter: "all" }}
        onOpen={() => {}}
        onBack={() => {}}
      />,
    ));
    await settle();

    const homeDictationSelect = host.querySelector<HTMLSelectElement>('[data-settings-group="voice-dictation"] select')!;
    putBehavior = "wrong-manager";
    await act(async () => {
      homeDictationSelect.value = "device";
      homeDictationSelect.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await settle();
    // Rejected receipt leaves saved value unchanged ("auto").
    expect(homeDictationSelect.value).toBe("auto");

    putBehavior = "ok";
    await act(async () => {
      homeDictationSelect.value = "hub";
      homeDictationSelect.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await settle();
    expect(homeDictationSelect.value).toBe("hub");
    expect(getDictationConfig().mode).toBe("hub");

    // 3. `recording` detail shows ONLY meetings, reminders, and split retention (never dictation).
    await act(async () => root.render(
      <Integrations
        route={{ scope: { kind: "current" }, view: { kind: "builtin_module", id: "recording" }, filter: "all" }}
        onOpen={() => {}}
        onBack={() => {}}
      />,
    ));
    await settle();

    expect(host.querySelector('[data-settings-group="voice-dictation"]')).toBeNull();
    expect(host.querySelector('[data-settings-group="meetings"]')).not.toBeNull();
    expect(host.querySelector('[data-settings-group="meeting-reminders"]')).not.toBeNull();
    expect(host.querySelector('[data-settings-group="recordings"]')).not.toBeNull();

    // 4. `recording` on `work` (which only reports legacy `recording_days`) preserves legacy retention UI.
    await act(async () => root.render(
      <Integrations
        route={{ scope: { kind: "owned", manager: "work" }, view: { kind: "builtin_module", id: "recording" }, filter: "all" }}
        onOpen={() => {}}
        onBack={() => {}}
      />,
    ));
    await settle();
    const legacyGroup = host.querySelector('[data-settings-group="recordings"]')!;
    expect(legacyGroup.textContent).toContain(t("settings-assistantsettings.recording_days"));
  });

  it.each([true, false])("opens and enables a missing built-in from the older catalog (projection = %s)", async (projection) => {
    let roster = makeRoster([
      { id: "assistant", name: "Home", online: true, capabilities_catalog_v1: true },
      { id: "work", name: "Work", online: true, since: "2026-12-10T10:00:00Z", integrations_projection_v1: projection },
    ]);
    installRoster(roster);
    let enabled = false;
    let loaded = false;
    const writes: unknown[] = [];
    const calls: { path: string; owner: string | null }[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
      const path = new URL(input, "http://hub.example.com").pathname;
      const owner = new Headers(init?.headers).get(MANAGER_HEADER);
      calls.push({ path, owner });
      if (path === "/api/v1/managers") return Response.json(roster);
      if (path === "/api/v1/assistant/integrations") return Response.json({ items: [], availability: [], counts: { all: 0, channels: 0, data: 0, tools: 0 } });
      if (path === "/api/v1/managers/work/restart" && init?.method === "POST") {
        loaded = true;
        roster = makeRoster(roster.managers.map((m) => m.id === "work" ? { ...m, since: "2026-12-10T10:01:00Z" } : m));
        installRoster(roster);
        return Response.json({ ok: true, manager: "work" });
      }
      if (path === "/api/v1/assistant/modules") {
        if (init?.method === "PUT") {
          const body = JSON.parse(String(init.body));
          writes.push(body);
          enabled = body.state === "enabled";
        }
        return Response.json({
          opt_in: ["engines-extra"], enabled: enabled ? ["engines-extra"] : [], disabled: [],
          loaded: loaded ? ["engines-extra"] : [], restart_required: enabled !== loaded,
        });
      }
      return Response.json({});
    }));
    const renderRoute = (route: IntegrationsRoute) => root.render(
      <Integrations route={route} onOpen={renderRoute} onBack={() => {}} />,
    );
    await act(async () => renderRoute({ scope: { kind: "owned", manager: "work" }, view: { kind: "list" }, filter: "all" }));
    await settle();
    await act(async () => host.querySelector<HTMLButtonElement>('[data-integration-id="engines-extra"]')!.click());
    await settle();
    const toggle = host.querySelector<HTMLButtonElement>('[data-integration-hero-control] [role="switch"]')!;
    expect(toggle.getAttribute("aria-checked")).toBe("false");
    await act(async () => toggle.click());
    await settle();
    expect(writes).toEqual([{ module: "engines-extra", state: "enabled" }]);
    expect(host.querySelector("[data-module-restart-banner]")?.getAttribute("data-restart-required")).toBe("true");

    await act(async () => host.querySelector<HTMLButtonElement>('[data-testid="detail-module-restart-button"]')!.click());
    await act(async () => host.querySelector<HTMLButtonElement>('[data-testid="detail-module-restart-confirm"]')!.click());
    await settle();
    expect(host.querySelector("[data-module-restart-banner]")?.getAttribute("data-restart-phase")).toBe("restarted");
    expect(calls.filter(({ path }) => path === "/api/v1/assistant/modules").every(({ owner }) => owner === "work")).toBe(true);
    expect(calls.some(({ path }) => path.includes("/assistant/capabilities"))).toBe(false);
  });

  it("scopes ModuleSettingsPage to the explicit target manager for task-workspace & weekly-review, and routes execution-pools with target manager", async () => {
    const taskSettingsLoaded = vi.fn();
    const reviewSettingsLoaded = vi.fn();
    registerModule(syntheticWebModule("task-workspace", {
      settingsTabs: [{
        key: "task-workspace", group: "assistant", icon: "workflow",
        label: () => "Task Workspace", hint: () => "Task Workspace settings",
      }],
      load: async () => ({
        settings: {
          "task-workspace": ({ manager }) => {
            taskSettingsLoaded(manager);
            return <div data-testid="mock-tw-settings">TW:{manager}</div>;
          },
        },
      }),
    }));
    registerModule(syntheticWebModule("weekly-review", {
      keepsHistory: true,
      settingsTabs: [{
        key: "weekly-review", group: "assistant", icon: "history",
        label: () => "Weekly Review", hint: () => "Weekly Review settings",
      }],
      load: async () => ({
        settings: {
          "weekly-review": ({ manager }) => {
            reviewSettingsLoaded(manager);
            return <div data-testid="mock-wr-settings">WR:{manager}</div>;
          },
        },
      }),
    }));
    registerModule(syntheticWebModule("execution-pools"));

    // Global selected manager (`assistant`) does NOT have task-workspace; target manager (`work`) DOES.
    const roster = makeRoster([
      { id: "assistant", name: "Home", online: true, capabilities_catalog_v1: true, module_features: [MODULES_FEATURE] },
      {
        id: "work", name: "Work", online: true, capabilities_catalog_v1: true,
        module_features: [MODULES_FEATURE, "module.task-workspace", "module.weekly-review", "module.execution-pools"],
      },
    ], "assistant");
    installRoster(roster);

    vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, "http://hub.example.com");
      const manager = new Headers(init?.headers).get(MANAGER_HEADER) ?? "assistant";
      if (url.pathname === "/api/v1/managers") return Response.json(roster);
      if (url.pathname === "/api/v1/assistant/capabilities") return Response.json({ categories: [], items: [], total: 0 });
      const match = /^\/api\/v1\/assistant\/capabilities\/builtin_module\/([^/]+)$/.exec(url.pathname);
      if (match) {
        const modId = match[1]!;
        const on = manager === "work";
        return Response.json({
          item: {
            ref: { manager, kind: "builtin_module", id: modId },
            name: modId,
            origin: "builtin_module",
            categories: ["apps"],
            tier: "featured",
            availability: { state: on ? "available" : "module_off" },
            module_lifecycle: { module_id: modId, enabled: on, loaded: on, compiled: true, restart_required: false, hot_reload: modId !== "execution-pools" },
          },
          sections: [],
        });
      }
      return Response.json({});
    }));

    // Opening task-workspace on `work` while `assistant` has it off MUST load & render `work`'s tab!
    await act(async () => root.render(
      <Integrations
        route={{ scope: { kind: "owned", manager: "work" }, view: { kind: "builtin_module", id: "task-workspace" }, filter: "all" }}
        onOpen={() => {}}
        onBack={() => {}}
      />,
    ));
    await settle(10);

    expect(host.querySelector('[data-testid="mock-tw-settings"]')?.textContent).toBe("TW:work");
    expect(taskSettingsLoaded).toHaveBeenCalledWith("work");

    // Opening weekly-review on `work` renders WR:work.
    await act(async () => root.render(
      <Integrations
        route={{ scope: { kind: "owned", manager: "work" }, view: { kind: "builtin_module", id: "weekly-review" }, filter: "all" }}
        onOpen={() => {}}
        onBack={() => {}}
      />,
    ));
    await settle(10);
    expect(host.querySelector('[data-testid="mock-wr-settings"]')?.textContent).toBe("WR:work");
    expect(reviewSettingsLoaded).toHaveBeenCalledWith("work");

    // Opening execution-pools on `work` renders both target-manager links to Models › Pools and Models › Computers.
    const onSettings = vi.fn();
    await act(async () => root.render(
      <Integrations
        route={{ scope: { kind: "owned", manager: "work" }, view: { kind: "builtin_module", id: "execution-pools" }, filter: "all" }}
        onOpen={() => {}}
        onBack={() => {}}
        onSettings={onSettings}
      />,
    ));
    await settle();

    const poolsRow = host.querySelector<HTMLElement>('[data-settings-row="execution-pools-open-pools"]')!;
    const zonesRow = host.querySelector<HTMLElement>('[data-settings-row="execution-pools-open-zones"]')!;
    expect(poolsRow).not.toBeNull();
    expect(zonesRow).not.toBeNull();
    await act(async () => poolsRow.click());
    await act(async () => zonesRow.click());
    expect(onSettings).toHaveBeenNthCalledWith(1, "settings/models#settings-execution-pools", "work");
    expect(onSettings).toHaveBeenNthCalledWith(2, "settings/models#settings-execution-zones", "work");
  });

  it("syncs per-browser visibility across tabs, keeps detail reachable, and restores the module without writing shared navigation", async () => {
    registerModule(syntheticWebModule("screen-share", { standalonePages: ["screen"] }));
    registerModule(syntheticWebModule("health", {
      navItems: [{ key: "health", path: "/health", icon: "heart", label: () => "Health", after: "inbox" }],
    }));

    const roster = makeRoster([
      { id: "assistant", name: "Home", online: true, capabilities_catalog_v1: true, module_features: [MODULES_FEATURE, "module.screen-share", "module.health"] },
    ]);
    installRoster(roster);

    const navigationWrites: unknown[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, "http://hub.example.com");
      if (url.pathname === "/api/v1/navigation" && init?.method === "PUT") {
        navigationWrites.push(JSON.parse(String(init.body)));
      }
      if (url.pathname === "/api/v1/managers") return Response.json(roster);
      if (url.pathname === "/api/v1/assistant/capabilities") return Response.json({ categories: [], items: [], total: 0 });
      const match = /^\/api\/v1\/assistant\/capabilities\/builtin_module\/([^/]+)$/.exec(url.pathname);
      if (match) {
        const modId = match[1]!;
        return Response.json({
          item: {
            ref: { manager: "assistant", kind: "builtin_module", id: modId },
            name: modId,
            origin: "builtin_module",
            categories: ["apps"],
            tier: "featured",
            availability: { state: "available" },
            module_lifecycle: { module_id: modId, enabled: true, loaded: true, compiled: true, restart_required: false, hot_reload: false },
          },
          sections: [],
        });
      }
      return Response.json({});
    }));

    // 1. Standalone `screen-share` shows the browser display toggle and syncs across tabs.
    await act(async () => root.render(
      <Integrations
        route={{ scope: { kind: "current" }, view: { kind: "builtin_module", id: "screen-share" }, filter: "all" }}
        onOpen={() => {}}
        onBack={() => {}}
      />,
    ));
    await settle();

    const browserToggle = host.querySelector<HTMLButtonElement>('[data-browser-display-preference="screen-share"] [role="switch"]')!;
    expect(browserToggle).not.toBeNull();
    expect(browserToggle.getAttribute("aria-checked")).toBe("false");

    // Toggle hide ON -> writes persona.modules.off and detail remains reachable!
    await act(async () => browserToggle.click());
    expect(moduleSwitchedOff("screen-share")).toBe(true);
    expect(JSON.parse(localStorage.getItem(MODULE_SWITCH_KEY) ?? "[]")).toEqual(["screen-share"]);
    expect(host.querySelector('[data-integration-detail="screen-share"]')).not.toBeNull();
    expect(host.querySelector<HTMLButtonElement>('[data-browser-display-preference="screen-share"] [role="switch"]')?.getAttribute("aria-checked")).toBe("true");

    // Cross-tab storage event clears persona.modules.off -> switch updates to false automatically!
    localStorage.removeItem(MODULE_SWITCH_KEY);
    await act(async () => {
      window.dispatchEvent(new StorageEvent("storage", { key: MODULE_SWITCH_KEY, newValue: null }));
    });
    expect(host.querySelector<HTMLButtonElement>('[data-browser-display-preference="screen-share"] [role="switch"]')?.getAttribute("aria-checked")).toBe("false");

    // Storage write failure shows inline alert and preserves switch state.
    const setItemSpy = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("QuotaExceededError");
    });
    await act(async () => host.querySelector<HTMLButtonElement>('[data-browser-display-preference="screen-share"] [role="switch"]')!.click());
    expect(host.querySelector('[data-browser-display-preference="screen-share"] [role="alert"]')?.textContent).toContain(t("settings-labs.save_failed"));
    expect(moduleSwitchedOff("screen-share")).toBe(false);
    setItemSpy.mockRestore();

    // Restoring Health makes it available at its existing place under More.
    await import("../../../lib/start-page");
    const layout = { order: ["home", "health"], shown: [], hidden: ["inbox"] };
    adoptSidebarPrefs(layout);
    await act(async () => root.render(
      <Integrations
        route={{ scope: { kind: "current" }, view: { kind: "builtin_module", id: "health" }, filter: "all" }}
        onOpen={() => {}}
        onBack={() => {}}
      />,
    ));
    await settle();

    await act(async () => host.querySelector<HTMLButtonElement>('[data-browser-display-preference="health"] [role="switch"]')!.click());
    expect(moduleSwitchedOff("health")).toBe(true);
    expect(enabledNavItems().some((page) => page.key === "health")).toBe(false);
    await act(async () => host.querySelector<HTMLButtonElement>('[data-browser-display-preference="health"] [role="switch"]')!.click());
    expect(moduleSwitchedOff("health")).toBe(false);
    expect(localStorage.getItem(MODULE_SWITCH_KEY)).toBeNull();
    expect(navigationWrites).toEqual([]);
    expect(getSidebarPrefs()).toEqual(layout);
    const available = buildSidebarPages({
      modules: enabledNavItems(),
      extensionPages: [],
      colored: false,
      split: false,
      todosSupported: false,
      messagesHome: false,
      stars: null,
      board: false,
      artifactsEnabled: false,
    });
    expect(arrangePages(available, getSidebarPrefs()).more.map(({ k }) => k)).toContain("health");
  });

  it("handles dual-manager interleaving, credential switching, older manager fallback, and 403/404/503/foreign-manager detail errors without cross-manager fallback", async () => {
    const roster = makeRoster([
      { id: "assistant", name: "Home", online: true, capabilities_catalog_v1: true, integrations_projection_v1: true },
      { id: "work", name: "Work", online: true, capabilities_catalog_v1: true, integrations_projection_v1: true },
      { id: "old-v1", name: "Old V1", online: true, integrations_projection_v1: true },
    ], "assistant");
    installRoster(roster);

    const calls: { method: string; path: string; manager: string | null }[] = [];
    let detailStatus = 200;
    let foreignOwner = false;

    vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, "http://hub.example.com");
      const method = init?.method ?? "GET";
      const manager = new Headers(init?.headers).get(MANAGER_HEADER);
      calls.push({ method, path: url.pathname, manager });
      if (url.pathname === "/api/v1/managers") return Response.json(roster);
      if (url.pathname === "/api/v1/assistant/capabilities") return Response.json({ categories: [], items: [], total: 0 });
      if (url.pathname === "/api/v1/assistant/capabilities/builtin_module/briefing") {
        if (detailStatus !== 200) {
          return Response.json({ error: `HTTP ${detailStatus}`, code: detailStatus === 503 ? "unavailable" : "denied" }, { status: detailStatus });
        }
        const owner = foreignOwner ? "assistant" : (manager ?? "assistant");
        return Response.json({
          item: {
            ref: { manager: owner, kind: "builtin_module", id: "briefing" },
            name: `Briefing (${owner})`,
            origin: "builtin_module",
            categories: ["apps"],
            tier: "featured",
            availability: { state: "available" },
            module_lifecycle: { module_id: "briefing", enabled: true, loaded: true, compiled: true, restart_required: false, hot_reload: true },
          },
          sections: [],
        });
      }
      if (url.pathname === "/api/v1/assistant/integrations/service/feishu-bot") {
        return Response.json({
          item: {
            ref: { manager: "old-v1", kind: "service", id: "feishu-bot" },
            name: "Old V1 Feishu",
            origin: "builtin_service",
            capabilities: ["channels"],
            availability: { state: "module_off" },
          },
          sections: [],
          availability: [],
        });
      }
      return Response.json({});
    }));

    // 1. Foreign-manager detail response on `work` fails cleanly without falling back to v1 or `assistant`.
    foreignOwner = true;
    await act(async () => root.render(
      <Integrations
        route={{ scope: { kind: "owned", manager: "work" }, view: { kind: "builtin_module", id: "briefing" }, filter: "all" }}
        onOpen={() => {}}
        onBack={() => {}}
      />,
    ));
    await settle();
    expect(host.querySelector('[role="alert"]')).not.toBeNull();
    expect(calls.some((c) => c.manager === "work" && c.path.startsWith("/api/v1/assistant/integrations"))).toBe(false);

    // 2. Explicit 403 / 404 / 503 surface without cross-manager fallback.
    foreignOwner = false;
    for (const status of [403, 404, 503] as const) {
      detailStatus = status;
      setPairedToken(`tok-status-${status}`);
      installRoster(roster);
      await act(async () => root.render(
        <Integrations
          route={{ scope: { kind: "owned", manager: "work" }, view: { kind: "builtin_module", id: "briefing" }, filter: "all" }}
          onOpen={() => {}}
          onBack={() => {}}
        />,
      ));
      await settle();
      expect(host.querySelector('[role="alert"]'), `HTTP ${status}`).not.toBeNull();
      expect(calls.some((c) => c.path === "/api/v1/assistant/capabilities/builtin_module/briefing" && c.manager === "assistant")).toBe(false);
    }

    // 3. Older v1-only manager (`old-v1`) falls back cleanly to /api/v1/assistant/integrations/{kind}/{id} without calling /capabilities.
    detailStatus = 200;
    setPairedToken("tok-old-v1");
    installRoster(roster);
    await act(async () => root.render(
      <Integrations
        route={{ scope: { kind: "owned", manager: "old-v1" }, view: { kind: "builtin", id: "feishu-bot" }, filter: "all" }}
        onOpen={() => {}}
        onBack={() => {}}
      />,
    ));
    await settle();
    expect(host.textContent).toContain(t("settings-integrations.feishu_module_off"));
    expect(calls.some((c) => c.manager === "old-v1" && c.path.startsWith("/api/v1/assistant/capabilities"))).toBe(false);
    expect(calls.some((c) => c.manager === "old-v1" && c.path === "/api/v1/assistant/integrations/service/feishu-bot")).toBe(true);
  });
});
