// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import enPrefScope from "../../i18n/locales/en/settings-pref-scope.json";
import jaPrefScope from "../../i18n/locales/ja/settings-pref-scope.json";
import zhPrefScope from "../../i18n/locales/zh-Hans/settings-pref-scope.json";
import { startupMatcher } from "../../i18n/startup-keys";
import startupNamespaces from "../../i18n/startup-namespaces.json";
import { setToken } from "../../lib/api";
import { chooseManager, MANAGER_HEADER, resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import {
  PREF_SCOPE_DRIFT_PATH, PREF_SCOPE_RESOLVE_PATH, readPrefScopeConfig,
  type PrefScopeDriftEntry, type PrefScopePreference, type PrefScopeResolution,
} from "../../lib/pref-scope";
import { setTheme } from "../theme";
import { PreferenceScopeControls } from "./PreferenceScopeControls";

vi.hoisted(() => {
  window.matchMedia = ((query: string) => ({
    matches: false, media: query, onchange: null,
    addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: vi.fn() }));
import { toast } from "../../ui/atoms";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const RESOLVE_URL = `/api/v1${PREF_SCOPE_RESOLVE_PATH}`;
const DRIFT_URL = `/api/v1${PREF_SCOPE_DRIFT_PATH}`;
const ACCOUNT_LANG_URL = "/api/v1/settings/account-language";
const effectiveText = (value: string) => enPrefScope.effective_label.replace("{value}", value);
const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

async function flush(times = 8) {
  for (let i = 0; i < times; i++) await act(async () => { await Promise.resolve(); });
}

function resolveSnapshot(pref: PrefScopePreference): PrefScopeResolution {
  const policy = pref.policy ?? "device-only";
  if (policy === "account-only") {
    return pref.account_value
      ? { key: pref.key, effective_value: pref.account_value, source: "account", reason: "account_only" }
      : { key: pref.key, effective_value: pref.default_value ?? "", source: pref.default_value ? "default" : "none", reason: pref.default_value ? "account_only_default" : "no_value" };
  }
  if (policy === "follow-account") {
    if (pref.account_value) {
      const conflict = Boolean(pref.device_value && pref.device_value !== pref.account_value);
      return { key: pref.key, effective_value: pref.account_value, source: "account", reason: conflict ? "account_device_conflict" : "follow_account" };
    }
    if (pref.device_value) return { key: pref.key, effective_value: pref.device_value, source: "device", reason: "follow_account_device_fallback" };
    return { key: pref.key, effective_value: pref.default_value ?? "", source: pref.default_value ? "default" : "none", reason: pref.default_value ? "follow_account_default" : "no_value" };
  }
  if (pref.device_value) return { key: pref.key, effective_value: pref.device_value, source: "device", reason: "device_only" };
  return { key: pref.key, effective_value: pref.default_value ?? "", source: pref.default_value ? "default" : "none", reason: pref.default_value ? "device_only_default" : "no_value" };
}

const driftSnapshot = (prefs: PrefScopePreference[]): PrefScopeDriftEntry[] =>
  prefs
    .filter((p) => p.account_value && p.device_value && p.account_value !== p.device_value)
    .map((p) => ({ ...resolveSnapshot(p), account_value: p.account_value!, device_value: p.device_value! }));

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  localStorage.clear();
  resetManagerChoice();
  setRosterDefault("assistant-a");
  setTheme("light");
  await initI18n("en");
  setToken("user-a");
  vi.mocked(toast).mockClear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  setToken("");
  resetManagerChoice();
  localStorage.clear();
  vi.unstubAllGlobals();
});

const toggleSwitch = (): HTMLButtonElement => {
  const el = host.querySelector<HTMLButtonElement>('[data-settings-row="preference-scope-toggle"] [role="switch"]');
  if (!el) throw new Error("Missing preference-scope toggle");
  return el;
};

describe("PreferenceScopeControls", () => {
  it("starts off, resolves and reports read-only drift on toggle, updates policies, and restores defaults", async () => {
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input.toString();
      if (url === ACCOUNT_LANG_URL) return json({ locale: "ja", configured: true });
      if (url === RESOLVE_URL || url === DRIFT_URL) {
        const body = JSON.parse(String(init?.body ?? "{}")) as { preferences: PrefScopePreference[] };
        return json({ items: url === RESOLVE_URL ? body.preferences.map(resolveSnapshot) : driftSnapshot(body.preferences) });
      }
      return json({}, 404);
    }));

    await act(async () => root.render(<PreferenceScopeControls />));
    await flush();
    expect(toggleSwitch().getAttribute("aria-checked")).toBe("false");
    expect(host.querySelector('[data-testid="pref-scope-drift"]')).toBeNull();

    await act(async () => toggleSwitch().click());
    await flush();
    expect(toggleSwitch().getAttribute("aria-checked")).toBe("true");
    expect(readPrefScopeConfig("assistant-a").enabled).toBe(true);
    expect(host.querySelector('[data-pref-scope-drift="device.language"]')).not.toBeNull();

    const [policySelect, accountSelect] = host.querySelector('[data-settings-row="pref-scope-device-theme"]')!.querySelectorAll<HTMLSelectElement>("select");
    await act(async () => { policySelect.value = "follow-account"; policySelect.dispatchEvent(new Event("change", { bubbles: true })); });
    await flush();
    await act(async () => { accountSelect.value = "dark"; accountSelect.dispatchEvent(new Event("change", { bubbles: true })); });
    await flush();

    expect(host.querySelector('[data-pref-scope-drift="device.theme"]')?.textContent).toContain("Dark");
    expect(host.querySelector('[data-pref-scope-reason="device.theme"]')?.textContent).toContain(enPrefScope.reason_account_device_conflict);
    expect(localStorage.getItem("persona.theme")).toBe("light");

    // Changing local theme live to dark clears theme drift without manual refresh.
    await act(async () => setTheme("dark"));
    await flush();
    expect(host.querySelector('[data-pref-scope-drift="device.theme"]')).toBeNull();
    expect(host.querySelector('[data-pref-scope-reason="device.theme"]')?.textContent).toContain(enPrefScope.reason_follow_account);

    await act(async () => host.querySelector<HTMLButtonElement>('[data-testid="pref-scope-restore"]')!.click());
    await flush();
    expect(toggleSwitch().getAttribute("aria-checked")).toBe("false");
    expect(host.querySelector('[data-testid="pref-scope-drift"]')).toBeNull();
    expect(readPrefScopeConfig("assistant-a").enabled).toBe(false);
  });

  it("keeps an explicitly cleared account language unset", async () => {
    const requests: PrefScopePreference[][] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input.toString();
      if (url === ACCOUNT_LANG_URL) return json({ locale: "ja", configured: true });
      if (url === RESOLVE_URL || url === DRIFT_URL) {
        const body = JSON.parse(String(init?.body ?? "{}")) as { preferences: PrefScopePreference[] };
        if (url === RESOLVE_URL && body.preferences.length > 0) requests.push(body.preferences);
        return json({ items: url === RESOLVE_URL ? body.preferences.map(resolveSnapshot) : driftSnapshot(body.preferences) });
      }
      return json({}, 404);
    }));

    await act(async () => root.render(<PreferenceScopeControls />));
    await flush();
    await act(async () => toggleSwitch().click());
    await flush();

    const accountSelect = host.querySelector('[data-settings-row="pref-scope-device-language"]')!.querySelectorAll<HTMLSelectElement>("select")[1];
    expect(accountSelect.value).toBe("ja");
    await act(async () => { accountSelect.value = ""; accountSelect.dispatchEvent(new Event("change", { bubbles: true })); });
    await flush();

    expect(accountSelect.value).toBe("");
    expect(requests.at(-1)?.find((p) => p.key === "device.language")).not.toHaveProperty("account_value");
    expect(readPrefScopeConfig("assistant-a").accountValues["device.language"]).toBeNull();
  });

  it("refreshes the account language on Check again", async () => {
    let locale = "en";
    let reads = 0;
    const requests: PrefScopePreference[][] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input.toString();
      if (url === ACCOUNT_LANG_URL) {
        reads += 1;
        return json({ locale, configured: true });
      }
      if (url === RESOLVE_URL || url === DRIFT_URL) {
        const body = JSON.parse(String(init?.body ?? "{}")) as { preferences: PrefScopePreference[] };
        if (url === RESOLVE_URL && body.preferences.length > 0) requests.push(body.preferences);
        return json({ items: url === RESOLVE_URL ? body.preferences.map(resolveSnapshot) : driftSnapshot(body.preferences) });
      }
      return json({}, 404);
    }));

    await act(async () => root.render(<PreferenceScopeControls />));
    await flush();
    await act(async () => toggleSwitch().click());
    await flush();
    expect(reads).toBe(1);

    locale = "ja";
    await act(async () => host.querySelector<HTMLButtonElement>('[data-testid="pref-scope-refresh"]')!.click());
    await flush();

    expect(reads).toBe(2);
    const accountSelect = host.querySelector('[data-settings-row="pref-scope-device-language"]')!.querySelectorAll<HTMLSelectElement>("select")[1];
    expect(accountSelect.value).toBe("ja");
    expect(requests.at(-1)?.find((p) => p.key === "device.language")?.account_value).toBe("ja");
  });

  it("quietly hides on 404 and shows honest read-only state on 403", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response("", { status: 404 })));
    await act(async () => root.render(<PreferenceScopeControls />));
    await flush();
    expect(host.innerHTML).toBe("");

    vi.stubGlobal("fetch", vi.fn(async () => json({ error: "answer-only" }, 403)));
    await act(async () => root.render(<PreferenceScopeControls manager="assistant-b" />));
    await flush();
    expect(host.querySelector('[data-testid="pref-scope-readonly"]')?.textContent).toContain(enPrefScope.read_only_unavailable);
    expect(host.querySelector('[role="switch"]')).toBeNull();
  });

  it("rolls back on server error, degrades on mid-session 404, and locks read-only on mid-session 403", async () => {
    let mode: "probe" | "fail" | "missing" | "forbid" = "probe";
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input.toString();
      if (url === ACCOUNT_LANG_URL) return json({}, 404);
      if (url === RESOLVE_URL || url === DRIFT_URL) {
        const body = JSON.parse(String(init?.body ?? "{}")) as { preferences: PrefScopePreference[] };
        if (body.preferences.length === 0) return json({ items: [] });
        if (mode === "fail") return json({ error: "server error" }, 500);
        if (mode === "missing") return new Response("", { status: 404 });
        if (mode === "forbid") return json({ error: "answer-only" }, 403);
        return json({ items: [] });
      }
      return json({}, 404);
    }));

    await act(async () => root.render(<PreferenceScopeControls />));
    await flush();

    mode = "fail";
    await act(async () => toggleSwitch().click());
    await flush();
    expect(toggleSwitch().getAttribute("aria-checked")).toBe("false");
    expect(readPrefScopeConfig("assistant-a").enabled).toBe(false);
    expect(toast).toHaveBeenCalledWith(expect.stringContaining("Couldn’t update preference scope check"), "error");

    mode = "forbid";
    await act(async () => toggleSwitch().click());
    await flush();
    expect(toggleSwitch().disabled).toBe(true);
    expect(host.querySelector('[data-testid="pref-scope-readonly-notice"]')).not.toBeNull();

    // Fresh assistant whose server flag turns off mid-session quietly degrades to empty DOM.
    mode = "probe";
    await act(async () => chooseManager("assistant-b"));
    await flush();
    mode = "missing";
    await act(async () => toggleSwitch().click());
    await flush();
    expect(host.innerHTML).toBe("");
    expect(readPrefScopeConfig("assistant-b").enabled).toBe(false);
  });

  it("aborts in-flight requests, clears state, and prevents ABA cross-assistant or cross-credential leaks", async () => {
    const signals: { manager: string | null; signal?: AbortSignal }[] = [];
    let releaseStaleA!: () => void;
    const staleA = new Promise<void>((resolve) => { releaseStaleA = resolve; });

    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input.toString();
      const mgr = new Headers(init?.headers).get(MANAGER_HEADER);
      if (url === ACCOUNT_LANG_URL) return json({}, 404);
      if (url === RESOLVE_URL || url === DRIFT_URL) {
        const body = JSON.parse(String(init?.body ?? "{}")) as { preferences: PrefScopePreference[] };
        if (body.preferences.length === 0) return json({ items: [] });
        signals.push({ manager: mgr, signal: init?.signal ?? undefined });
        if (mgr === null) await staleA;
        return json({ items: url === RESOLVE_URL ? body.preferences.map(resolveSnapshot) : driftSnapshot(body.preferences) });
      }
      return json({}, 404);
    }));

    await act(async () => root.render(<PreferenceScopeControls />));
    await flush();

    act(() => toggleSwitch().click());
    await flush(2);
    expect(signals.some((s) => s.manager === null)).toBe(true);

    await act(async () => chooseManager("assistant-b"));
    await flush();
    expect(signals.filter((s) => s.manager === null).every((s) => s.signal?.aborted)).toBe(true);

    releaseStaleA();
    await flush();
    expect(toggleSwitch().getAttribute("aria-checked")).toBe("false");
    expect(readPrefScopeConfig("assistant-a").enabled).toBe(false);
    expect(readPrefScopeConfig("assistant-b").enabled).toBe(false);

    await act(async () => toggleSwitch().click());
    await flush();
    expect(signals.some((s) => s.manager === "assistant-b")).toBe(true);
    expect(readPrefScopeConfig("assistant-b").enabled).toBe(true);
    expect(readPrefScopeConfig("assistant-a").enabled).toBe(false);

    await act(async () => chooseManager("assistant-a"));
    await flush();
    expect(toggleSwitch().getAttribute("aria-checked")).toBe("false");
    expect(host.querySelector('[data-testid="pref-scope-drift"]')).toBeNull();

    await act(async () => setToken("user-b"));
    await flush();
    expect(toggleSwitch().getAttribute("aria-checked")).toBe("false");
  });

  it("re-evaluates a device change that happens while enabling", async () => {
    let releaseFirst!: () => void;
    const first = new Promise<void>((resolve) => { releaseFirst = resolve; });
    const resolveRequests: PrefScopePreference[][] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input.toString();
      if (url === ACCOUNT_LANG_URL) return json({}, 404);
      if (url === RESOLVE_URL || url === DRIFT_URL) {
        const body = JSON.parse(String(init?.body ?? "{}")) as { preferences: PrefScopePreference[] };
        if (url === RESOLVE_URL && body.preferences.length > 0) {
          resolveRequests.push(body.preferences);
          if (resolveRequests.length === 1) await first;
        }
        return json({ items: url === RESOLVE_URL ? body.preferences.map(resolveSnapshot) : driftSnapshot(body.preferences) });
      }
      return json({}, 404);
    }));

    await act(async () => root.render(<PreferenceScopeControls />));
    await flush();
    act(() => toggleSwitch().click());
    await flush();
    expect(resolveRequests).toHaveLength(1);

    await act(async () => setTheme("dark"));
    await flush();
    releaseFirst();
    await flush(12);

    expect(resolveRequests.length).toBeGreaterThan(1);
    expect(resolveRequests.at(-1)?.find((p) => p.key === "device.theme")?.device_value).toBe("dark");
    expect(host.querySelector('[data-settings-row="pref-scope-device-theme"]')?.textContent).toContain(effectiveText(enPrefScope.val_dark));
  });

  it("does not claim to be in sync before the first check finishes", async () => {
    let release!: () => void;
    const pending = new Promise<void>((resolve) => { release = resolve; });
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input.toString();
      if (url === ACCOUNT_LANG_URL) return json({}, 404);
      if (url === RESOLVE_URL || url === DRIFT_URL) {
        const body = JSON.parse(String(init?.body ?? "{}")) as { preferences: PrefScopePreference[] };
        if (url === RESOLVE_URL && body.preferences.length > 0) await pending;
        return json({ items: url === RESOLVE_URL ? body.preferences.map(resolveSnapshot) : driftSnapshot(body.preferences) });
      }
      return json({}, 404);
    }));

    await act(async () => root.render(<PreferenceScopeControls />));
    await flush();
    act(() => toggleSwitch().click());
    await flush();
    expect(host.textContent).not.toContain(enPrefScope.badge_in_sync);
    release();
    await flush();
    expect(host.textContent).toContain(enPrefScope.badge_in_sync);
  });

  it("fails the check instead of treating an account-language read failure as an unset value", async () => {
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input.toString();
      if (url === ACCOUNT_LANG_URL) return json({ error: "temporarily unavailable" }, 503);
      if (url === RESOLVE_URL || url === DRIFT_URL) {
        const body = JSON.parse(String(init?.body ?? "{}")) as { preferences: PrefScopePreference[] };
        return json({ items: url === RESOLVE_URL ? body.preferences.map(resolveSnapshot) : driftSnapshot(body.preferences) });
      }
      return json({}, 404);
    }));

    await act(async () => root.render(<PreferenceScopeControls />));
    await flush();
    await act(async () => toggleSwitch().click());
    await flush();

    expect(toggleSwitch().getAttribute("aria-checked")).toBe("false");
    expect(readPrefScopeConfig("assistant-a").enabled).toBe(false);
    expect(toast).toHaveBeenCalledWith(expect.stringContaining("Couldn’t update preference scope check"), "error");
  });

  it("drops stale results and offers retry when an automatic refresh fails", async () => {
    let fail = false;
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input.toString();
      if (url === ACCOUNT_LANG_URL) return json({}, 404);
      if (url === RESOLVE_URL || url === DRIFT_URL) {
        const body = JSON.parse(String(init?.body ?? "{}")) as { preferences: PrefScopePreference[] };
        if (body.preferences.length > 0 && fail) return json({ error: "temporarily unavailable" }, 503);
        return json({ items: url === RESOLVE_URL ? body.preferences.map(resolveSnapshot) : driftSnapshot(body.preferences) });
      }
      return json({}, 404);
    }));

    await act(async () => root.render(<PreferenceScopeControls />));
    await flush();
    await act(async () => toggleSwitch().click());
    await flush();
    expect(host.querySelector('[data-settings-row="pref-scope-device-theme"]')?.textContent).toContain(effectiveText(enPrefScope.val_light));

    fail = true;
    await act(async () => setTheme("dark"));
    await flush();
    expect(host.querySelector('[data-settings-row="pref-scope-device-theme"]')).toBeNull();
    expect(host.textContent).toContain(enPrefScope.load_failed);

    fail = false;
    const retry = [...host.querySelectorAll("button")].find((button) => button.textContent === enPrefScope.retry);
    expect(retry).toBeDefined();
    await act(async () => retry!.click());
    await flush();
    expect(host.querySelector('[data-settings-row="pref-scope-device-theme"]')?.textContent).toContain(effectiveText(enPrefScope.val_dark));
  });

  it("aborts an in-flight check when credentials change", async () => {
    let releaseStale!: () => void;
    const stale = new Promise<void>((resolve) => { releaseStale = resolve; });
    const signals: AbortSignal[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input.toString();
      if (url === ACCOUNT_LANG_URL) return json({}, 404);
      if (url === RESOLVE_URL || url === DRIFT_URL) {
        const body = JSON.parse(String(init?.body ?? "{}")) as { preferences: PrefScopePreference[] };
        if (body.preferences.length > 0) {
          if (init?.signal) signals.push(init.signal);
          await stale;
        }
        return json({ items: url === RESOLVE_URL ? body.preferences.map(resolveSnapshot) : driftSnapshot(body.preferences) });
      }
      return json({}, 404);
    }));

    await act(async () => root.render(<PreferenceScopeControls />));
    await flush();
    act(() => toggleSwitch().click());
    await flush();
    expect(signals.length).toBeGreaterThan(0);

    await act(async () => setToken("user-b"));
    await flush();
    expect(signals.every((signal) => signal.aborted)).toBe(true);
    expect(toggleSwitch().getAttribute("aria-checked")).toBe("false");
    releaseStale();
    await flush();
    expect(readPrefScopeConfig("assistant-a").enabled).toBe(false);
  });

  it("ships complete trilingual lazy i18n keys outside the startup bundle", () => {
    const enKeys = Object.keys(enPrefScope).sort();
    expect(Object.keys(jaPrefScope).sort()).toEqual(enKeys);
    expect(Object.keys(zhPrefScope).sort()).toEqual(enKeys);
    const isStartup = startupMatcher(startupNamespaces);
    for (const key of enKeys) expect(isStartup(`settings-pref-scope.${key}`)).toBe(false);
  });
});
