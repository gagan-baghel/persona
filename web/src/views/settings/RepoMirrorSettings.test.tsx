// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
  })) as typeof window.matchMedia;
});

import { initI18n } from "../../i18n";
import { credentialOwner, setToken } from "../../lib/api";
import { MANAGER_HEADER, resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { getState, reset as resetStore } from "../../lib/store";
import { Toasts } from "../../ui/atoms";
import { Repositories } from "./Repositories";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

type RecordedCall = {
  path: string;
  method: string;
  manager: string | null;
  body?: unknown;
  answered?: boolean;
  answer: (body: unknown, status?: number) => void;
};

const CATALOG = "/assistant/repositories?include_references=true";
const PROVIDERS = "/assistant/repositories/providers";
const MIRROR_DEFAULTS = "/assistant/repositories/mirrors/defaults";
const MIRRORS = "/assistant/repositories/mirrors";

const sampleRepo = {
  id: "repo_demo",
  provider: "github",
  instance_url: "https://github.com",
  path: "example/demo",
  canonical_url: "https://github.com/example/demo",
  name: "Demo App",
  aliases: ["demo"],
  verified_at: "2026-12-01T10:00:00Z",
};

const builtins = [
  { id: "github", name: "GitHub", builtin: true, hosts: ["github.com"], state: "available", source_kind: "builtin" },
  { id: "gitlab", name: "GitLab", builtin: true, hosts: ["gitlab.com"], state: "available", source_kind: "builtin" },
];

let root: Root;
let host: HTMLDivElement;
let calls: RecordedCall[];

const text = () => document.body.textContent ?? "";
const pending = (path: string, method = "GET") =>
  [...calls].reverse().find((c) => c.path === path && c.method === method && !c.answered);
const answer = async (call: RecordedCall | undefined, body: unknown, status = 200) => {
  expect(call).toBeTruthy();
  call!.answered = true;
  await act(async () => {
    call!.answer(body, status);
  });
};

const setSelect = async (selector: string, value: string) => {
  const select = document.querySelector<HTMLSelectElement>(selector)!;
  expect(select, selector).toBeTruthy();
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value")!.set!.call(select, value);
    select.dispatchEvent(new Event("change", { bubbles: true }));
  });
};

const clickEl = async (selector: string) => {
  const el = document.querySelector<HTMLElement>(selector)!;
  expect(el, selector).toBeTruthy();
  await act(async () => {
    el.click();
  });
};

const clickDialogButton = async (label: string) => {
  const btn = [...document.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')].find(
    (b) => b.textContent?.trim() === label,
  )!;
  expect(btn, `dialog button ${label}`).toBeTruthy();
  await act(async () => {
    btn.click();
  });
};

const renderRepos = async ({
  manager = "assistant",
  defaultExpanded = true,
}: { manager?: string; defaultExpanded?: boolean } = {}) => {
  await act(async () => {
    root.render(
      <>
        <Repositories key={manager} manager={manager} owner={credentialOwner()} defaultExpanded={defaultExpanded} />
        <Toasts />
      </>,
    );
  });
};

const bootstrap = async ({
  manager = "assistant",
  defaultExpanded = true,
  repos = [sampleRepo],
  policy = { mode: "auto_sync", sync_interval_minutes: 30 } as unknown,
  policyStatus = 200,
  mirrors = [] as unknown[],
  mirrorsStatus = 200,
} = {}) => {
  await renderRepos({ manager, defaultExpanded });
  if (!defaultExpanded) {
    const manageBtn = [...document.querySelectorAll<HTMLButtonElement>("button")].find(
      (b) => b.textContent?.trim() === "Manage repositories",
    )!;
    await act(async () => manageBtn.click());
  }
  await answer(pending(CATALOG), { manager, catalog_revision: 1, repositories: repos, supports_repository_references: true });
  await answer(pending(PROVIDERS), { manager, providers: builtins });
  await answer(pending(MIRROR_DEFAULTS), policyStatus === 200 ? { manager, policy } : policy, policyStatus);
  await answer(pending(MIRRORS), mirrorsStatus === 200 ? { manager, mirrors } : mirrors, mirrorsStatus);
};

beforeEach(async () => {
  await initI18n("en");
  setToken("synthetic-mirror-token");
  setRosterDefault("assistant");
  calls = [];
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  Object.assign(getState(), {
    loaded: true,
    machines: [
      { id: "m-work", name: "Work Mac", online: true },
      { id: "m-linux", name: "Linux Box", online: true },
      { id: "m-home", name: "Home Desktop", online: false },
    ],
  });
  vi.stubGlobal(
    "fetch",
    vi.fn((url: RequestInfo | URL, init: RequestInit = {}) =>
      new Promise<Response>((resolve, reject) => {
        init.signal?.addEventListener("abort", () => reject(new DOMException("Aborted", "AbortError")), { once: true });
        const method = (init.method ?? "GET").toUpperCase();
        let body: unknown;
        if (typeof init.body === "string" && init.body) {
          try {
            body = JSON.parse(init.body);
          } catch {
            body = init.body;
          }
        }
        calls.push({
          path: String(url).split("/api/v1")[1],
          method,
          manager: new Headers(init.headers).get(MANAGER_HEADER),
          body,
          answer: (respBody, status = 200) =>
            resolve(new Response(JSON.stringify(respBody), { status, headers: { "Content-Type": "application/json" } })),
        });
      }),
    ),
  );
});

afterEach(async () => {
  act(() => {
    document.querySelectorAll<HTMLButtonElement>('[aria-live="polite"] button[aria-label]').forEach((b) => b.click());
  });
  act(() => root.unmount());
  host.remove();
  document.body.innerHTML = "";
  vi.unstubAllGlobals();
  setToken("");
  resetManagerChoice();
  resetStore();
  await initI18n("zh-Hans");
});

describe("Global default repository mirror policy", () => {
  it("loads defaults, hides interval outside auto_sync, saves changes, and rolls back on failure", async () => {
    await bootstrap({ defaultExpanded: true });

    const group = document.querySelector('[data-settings-group="repository-mirror-defaults"]')!;
    expect(group).toBeTruthy();
    expect(group.textContent).toContain("Applies only when a repository mirror is first activated on a computer");

    const modeSelect = document.querySelector<HTMLSelectElement>("[data-mirror-default-mode]")!;
    const intervalSelect = document.querySelector<HTMLSelectElement>("[data-mirror-default-interval]")!;
    expect(modeSelect.value).toBe("auto_sync");
    expect(intervalSelect.value).toBe("30");

    // Switch to on_demand: interval picker hides progressively.
    await setSelect("[data-mirror-default-mode]", "on_demand");
    expect(document.querySelector("[data-mirror-default-interval]")).toBeNull();
    const putOnDemand = pending(MIRROR_DEFAULTS, "PUT");
    expect(putOnDemand?.manager).toBe("assistant");
    expect(putOnDemand?.body).toEqual({ mode: "on_demand", sync_interval_minutes: 30 });
    await answer(putOnDemand, { manager: "assistant", policy: { mode: "on_demand", sync_interval_minutes: 30 } });
    expect(modeSelect.value).toBe("on_demand");
    expect(text()).toContain("Default mirror policy saved");

    // Switch to off, but server fails -> rolls back to on_demand and shows toast.
    await setSelect("[data-mirror-default-mode]", "off");
    expect(modeSelect.value).toBe("off");
    const putFail = pending(MIRROR_DEFAULTS, "PUT");
    await answer(putFail, { error: "store unavailable" }, 503);
    expect(modeSelect.value).toBe("on_demand");
    expect(text()).toContain("Could not save mirror setting:");
    expect(text()).toContain("store unavailable");

    // Switch back to auto_sync and verify interval returns, then change interval to 360 (6h).
    await setSelect("[data-mirror-default-mode]", "auto_sync");
    await answer(pending(MIRROR_DEFAULTS, "PUT"), {
      manager: "assistant",
      policy: { mode: "auto_sync", sync_interval_minutes: 30 },
    });
    await setSelect("[data-mirror-default-interval]", "360");
    const put6h = pending(MIRROR_DEFAULTS, "PUT");
    expect(put6h?.body).toEqual({ mode: "auto_sync", sync_interval_minutes: 360 });
    await answer(put6h, { manager: "assistant", policy: { mode: "auto_sync", sync_interval_minutes: 360 } });
    expect(document.querySelector<HTMLSelectElement>("[data-mirror-default-interval]")!.value).toBe("360");
  });

  it("preserves non-preset custom 15–1440m values and allows saving a custom interval", async () => {
    await bootstrap({
      defaultExpanded: false,
      policy: { mode: "auto_sync", sync_interval_minutes: 45 },
    });

    const intervalSelect = document.querySelector<HTMLSelectElement>("[data-mirror-default-interval]")!;
    expect(intervalSelect.value).toBe("45");
    expect(intervalSelect.selectedOptions[0].textContent).toBe("Every 45 minutes (custom)");

    // Open custom input and enter 90 minutes.
    await setSelect("[data-mirror-default-interval]", "__custom__");
    const numInput = document.querySelector<HTMLInputElement>('input[type="number"]')!;
    expect(numInput.value).toBe("45");
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(numInput, "90");
      numInput.dispatchEvent(new Event("input", { bubbles: true }));
    });
    const saveBtn = [...document.querySelectorAll<HTMLButtonElement>('[data-mirror-default-interval] button')].find(
      (b) => b.textContent?.trim() === "Save",
    )!;
    await act(async () => saveBtn.click());
    const putCustom = pending(MIRROR_DEFAULTS, "PUT");
    expect(putCustom?.body).toEqual({ mode: "auto_sync", sync_interval_minutes: 90 });
    await answer(putCustom, { manager: "assistant", policy: { mode: "auto_sync", sync_interval_minutes: 90 } });
    expect(document.querySelector<HTMLSelectElement>("[data-mirror-default-interval]")!.value).toBe("90");
  });

  it("gracefully hides mirror UI on older managers returning 404", async () => {
    await bootstrap({
      policyStatus: 404,
      policy: { error: "not found" },
      mirrorsStatus: 404,
      mirrors: { error: "not found" } as unknown as unknown[],
    });

    expect(document.querySelector('[data-settings-group="repository-mirror-defaults"]')).toBeNull();
    expect(document.querySelector('[data-repo-mirrors-toggle="repo_demo"]')).toBeNull();
    expect(document.querySelector('[data-repository="repo_demo"]')).not.toBeNull();
  });
});

describe("Per-repository per-machine local mirror panel", () => {
  it("expands per-machine details showing synced, error, offline, disabled, and unconfigured states + live refresh", async () => {
    await bootstrap({
      mirrors: [
        {
          machine_id: "m-work",
          repo_id: "repo_demo",
          enabled: true,
          auto_sync: true,
          manual_only: false,
          sync_interval_minutes: 30,
          last_synced_at: "2026-12-08T11:30:00Z",
          last_head_commit: "a1b2c3d4e5f60708090a",
          last_default_ref: "refs/heads/main",
          disk_bytes: 52_428_800,
          consecutive_failures: 0,
        },
        {
          machine_id: "m-linux",
          repo_id: "repo_demo",
          enabled: true,
          auto_sync: false,
          manual_only: true,
          sync_interval_minutes: 60,
          last_error: "authentication required for remote",
          disk_bytes: 0,
          consecutive_failures: 2,
        },
        {
          machine_id: "m-home",
          repo_id: "repo_demo",
          enabled: false,
          auto_sync: false,
          manual_only: false,
          sync_interval_minutes: 30,
          disk_bytes: 0,
          consecutive_failures: 0,
        },
      ],
    });

    // Collapsed by default, showing compact summary pills.
    expect(document.querySelector('[data-repo-mirrors-panel="repo_demo"]')).toBeNull();
    const toggle = document.querySelector('[data-repo-mirrors-toggle="repo_demo"]')!;
    expect(toggle.textContent).toContain("1 failed");
    expect(toggle.textContent).toContain("1 synced");
    expect(toggle.textContent).toContain("50.0 MB");

    await clickEl('[data-repo-mirrors-toggle="repo_demo"]');
    expect(document.querySelector('[data-repo-mirrors-panel="repo_demo"]')).not.toBeNull();

    const workCard = document.querySelector('[data-mirror-machine="m-work"]')!;
    expect(workCard.querySelector('[data-mirror-status="synced"]')).not.toBeNull();
    expect(workCard.textContent).toContain("50.0 MB");
    expect(workCard.querySelector("[data-mirror-ref]")!.textContent).toBe("main · a1b2c3d");
    expect(workCard.querySelector<HTMLSelectElement>('[data-mirror-mode="m-work"]')!.value).toBe("auto_sync");

    const linuxCard = document.querySelector('[data-mirror-machine="m-linux"]')!;
    expect(linuxCard.querySelector('[data-mirror-status="error"]')).not.toBeNull();
    expect(linuxCard.querySelector("[data-mirror-error]")!.textContent).toBe("authentication required for remote");
    expect(linuxCard.querySelector<HTMLSelectElement>('[data-mirror-mode="m-linux"]')!.value).toBe("manual_only");

    const homeCard = document.querySelector('[data-mirror-machine="m-home"]')!;
    expect(homeCard.querySelector('[data-mirror-status="disabled"]')).not.toBeNull();
    expect(homeCard.querySelector("[data-mirror-offline-badge]")).not.toBeNull();
    expect(homeCard.querySelector<HTMLButtonElement>('[data-mirror-sync="m-home"]')!.disabled).toBe(true);

    // Click live refresh for m-work (?live=1).
    await clickEl('[data-mirror-live-btn="m-work"]');
    const liveCall = pending("/assistant/repositories/repo_demo/mirrors/m-work?live=1", "GET");
    expect(liveCall?.manager).toBe("assistant");
    await answer(liveCall, {
      manager: "assistant",
      configured: true,
      mirror: {
        machine_id: "m-work",
        repo_id: "repo_demo",
        enabled: true,
        auto_sync: true,
        sync_interval_minutes: 30,
        last_synced_at: "2026-12-08T11:40:00Z",
        last_head_commit: "f9e8d7c6b5a4",
        last_default_ref: "refs/heads/develop",
        disk_bytes: 62_914_560,
        consecutive_failures: 0,
      },
      live: {
        repo_id: "repo_demo",
        exists: true,
        default_ref: "refs/heads/develop",
        head_commit: "f9e8d7c6b5a4",
        disk_bytes: 62_914_560,
        last_synced_at: "2026-12-08T11:40:00Z",
      },
    });
    expect(workCard.textContent).toContain("60.0 MB");
    expect(workCard.querySelector("[data-mirror-ref]")!.textContent).toBe("develop · f9e8d7c");
  });

  it("switches between manual_only, auto_sync, and disabled with rollback on error", async () => {
    await bootstrap({ mirrors: [] });
    await clickEl('[data-repo-mirrors-toggle="repo_demo"]');

    const workCard = document.querySelector('[data-mirror-machine="m-work"]')!;
    expect(workCard.querySelector('[data-mirror-status="not_enabled"]')).not.toBeNull();
    expect(workCard.querySelector<HTMLSelectElement>('[data-mirror-mode="m-work"]')!.value).toBe("unconfigured");

    // Switch unconfigured -> manual_only.
    await setSelect('[data-mirror-mode="m-work"]', "manual_only");
    const putManual = pending("/assistant/repositories/repo_demo/mirrors/m-work", "PUT");
    expect(putManual?.body).toEqual({
      enabled: true,
      auto_sync: false,
      manual_only: true,
      sync_interval_minutes: 30,
    });
    await answer(putManual, {
      manager: "assistant",
      mirror: {
        machine_id: "m-work",
        repo_id: "repo_demo",
        enabled: true,
        auto_sync: false,
        manual_only: true,
        sync_interval_minutes: 30,
        disk_bytes: 0,
        consecutive_failures: 0,
      },
    });
    expect(workCard.querySelector<HTMLSelectElement>('[data-mirror-mode="m-work"]')!.value).toBe("manual_only");
    expect(workCard.querySelector('[data-mirror-interval="m-work"]')).toBeNull();

    // Switch manual_only -> auto_sync (shows interval picker).
    await setSelect('[data-mirror-mode="m-work"]', "auto_sync");
    const putAuto = pending("/assistant/repositories/repo_demo/mirrors/m-work", "PUT");
    expect(putAuto?.body).toEqual({
      enabled: true,
      auto_sync: true,
      sync_interval_minutes: 30,
    });
    await answer(putAuto, {
      manager: "assistant",
      mirror: {
        machine_id: "m-work",
        repo_id: "repo_demo",
        enabled: true,
        auto_sync: true,
        manual_only: false,
        sync_interval_minutes: 30,
        disk_bytes: 0,
        consecutive_failures: 0,
      },
    });
    expect(workCard.querySelector<HTMLSelectElement>('[data-mirror-interval="m-work"]')!.value).toBe("30");

    // Failed interval change rolls back to 30m.
    await setSelect('[data-mirror-interval="m-work"]', "60");
    await answer(pending("/assistant/repositories/repo_demo/mirrors/m-work", "PUT"), { error: "busy" }, 409);
    expect(workCard.querySelector<HTMLSelectElement>('[data-mirror-interval="m-work"]')!.value).toBe("30");
    expect(text()).toContain("Could not save mirror setting: busy");
  });

  it("supports immediate sync and pre-warm (explicitly enabling first when default is off)", async () => {
    await bootstrap({
      policy: { mode: "off", sync_interval_minutes: 30 },
      mirrors: [],
    });
    await clickEl('[data-repo-mirrors-toggle="repo_demo"]');

    // Unconfigured + global default off -> clicking Initialize & sync calls PUT enabled=true then POST /sync.
    const syncBtn = document.querySelector<HTMLButtonElement>('[data-mirror-sync="m-work"]')!;
    expect(syncBtn.textContent?.trim()).toBe("Initialize & sync");
    await clickEl('[data-mirror-sync="m-work"]');

    // While in-flight, status shows Syncing…
    expect(document.querySelector('[data-mirror-machine="m-work"] [data-mirror-status="syncing"]')).not.toBeNull();

    const enablePut = pending("/assistant/repositories/repo_demo/mirrors/m-work", "PUT");
    expect(enablePut?.body).toEqual({ enabled: true, auto_sync: false, sync_interval_minutes: 30 });
    await answer(enablePut, {
      manager: "assistant",
      mirror: {
        machine_id: "m-work",
        repo_id: "repo_demo",
        enabled: true,
        auto_sync: false,
        sync_interval_minutes: 30,
        disk_bytes: 0,
        consecutive_failures: 0,
      },
    });

    const syncPost = pending("/assistant/repositories/repo_demo/mirrors/m-work/sync", "POST");
    expect(syncPost?.body).toEqual({ force: true });
    await answer(syncPost, {
      manager: "assistant",
      mirror: {
        machine_id: "m-work",
        repo_id: "repo_demo",
        enabled: true,
        auto_sync: false,
        sync_interval_minutes: 30,
        last_synced_at: "2026-12-08T11:45:00Z",
        last_head_commit: "1234567890abcdef",
        last_default_ref: "refs/heads/main",
        disk_bytes: 10_485_760,
        consecutive_failures: 0,
      },
      live: {
        repo_id: "repo_demo",
        exists: true,
        default_ref: "refs/heads/main",
        head_commit: "1234567890abcdef",
        disk_bytes: 10_485_760,
        last_synced_at: "2026-12-08T11:45:00Z",
      },
    });

    const workCard = document.querySelector('[data-mirror-machine="m-work"]')!;
    expect(workCard.querySelector('[data-mirror-status="synced"]')).not.toBeNull();
    expect(workCard.querySelector('[data-mirror-sync="m-work"]')!.textContent?.trim()).toBe("Sync now");
    expect(workCard.textContent).toContain("10.0 MB");
    expect(text()).toContain("Local mirror synced");
  });

  it("distinguishes Clear cache, Free space & disable, and offline Remove record only truthfully", async () => {
    await bootstrap({
      mirrors: [
        {
          machine_id: "m-work",
          repo_id: "repo_demo",
          enabled: true,
          auto_sync: true,
          sync_interval_minutes: 30,
          last_synced_at: "2026-12-08T11:00:00Z",
          last_head_commit: "aaaa1111",
          last_default_ref: "refs/heads/main",
          disk_bytes: 52_428_800,
          consecutive_failures: 0,
        },
        {
          machine_id: "m-linux",
          repo_id: "repo_demo",
          enabled: true,
          auto_sync: false,
          sync_interval_minutes: 30,
          last_synced_at: "2026-12-08T11:00:00Z",
          last_head_commit: "bbbb2222",
          last_default_ref: "refs/heads/main",
          disk_bytes: 104_857_600,
          consecutive_failures: 0,
        },
        {
          machine_id: "m-home",
          repo_id: "repo_demo",
          enabled: true,
          auto_sync: true,
          sync_interval_minutes: 30,
          last_synced_at: "2026-12-07T11:00:00Z",
          disk_bytes: 83_886_080,
          consecutive_failures: 0,
        },
      ],
    });
    await clickEl('[data-repo-mirrors-toggle="repo_demo"]');

    // 1. Online Clear cache -> DELETE (no query params) -> cache_deleted.
    await clickEl('[data-mirror-clear="m-work"]');
    expect(document.querySelector('[role="dialog"]')!.textContent).toContain("can be rebuilt automatically");
    await clickDialogButton("Clear cache");
    const delCache = pending("/assistant/repositories/repo_demo/mirrors/m-work", "DELETE");
    await answer(delCache, {
      manager: "assistant",
      outcome: "cache_deleted",
      removed: true,
      freed_bytes: 52_428_800,
    });
    expect(text()).toContain("Local cache cleared (50.0 MB freed). It can rebuild automatically on next use.");
    expect(document.querySelector('[data-mirror-machine="m-work"] [data-mirror-status="not_enabled"]')).not.toBeNull();

    // 2. Online Free space & disable -> DELETE ?disable=1 -> disabled (record stays with enabled=false).
    await clickEl('[data-mirror-disable="m-linux"]');
    expect(document.querySelector('[role="dialog"]')!.textContent).toContain("will not recreate it automatically");
    await clickDialogButton("Free space & disable");
    const delDisable = pending("/assistant/repositories/repo_demo/mirrors/m-linux?disable=1", "DELETE");
    await answer(delDisable, {
      manager: "assistant",
      outcome: "disabled",
      removed: true,
      freed_bytes: 104_857_600,
    });
    expect(text()).toContain("Local cache removed (100 MB freed) and mirror disabled for this computer.");
    expect(document.querySelector('[data-mirror-machine="m-linux"] [data-mirror-status="disabled"]')).not.toBeNull();

    // 3. Offline computer -> ONLY offers Remove record only (?force=1), NEVER claims disk freed!
    const homeCard = document.querySelector('[data-mirror-machine="m-home"]')!;
    expect(homeCard.querySelector('[data-mirror-clear="m-home"]')).toBeNull();
    expect(homeCard.querySelector('[data-mirror-disable="m-home"]')).toBeNull();
    expect(homeCard.querySelector('[data-mirror-forget="m-home"]')).not.toBeNull();

    await clickEl('[data-mirror-forget="m-home"]');
    expect(document.querySelector('[role="dialog"]')!.textContent).toContain("does not free disk space on the offline computer");
    await clickDialogButton("Remove record");
    const delForce = pending("/assistant/repositories/repo_demo/mirrors/m-home?force=1", "DELETE");
    await answer(delForce, {
      manager: "assistant",
      outcome: "forgotten",
      removed: false,
      freed_bytes: 0,
    });
    expect(text()).toContain("Configuration record removed from the Manager. No disk space was freed on the offline computer.");
    expect(homeCard.querySelector('[data-mirror-forget="m-home"]')).toBeNull();
  });

  it("scopes mirror reads/writes to the active manager and fences late responses across manager switches", async () => {
    Object.assign(getState(), {
      loaded: true,
      machines: [
        { id: "m-personal", name: "Personal Mac", manager: "assistant", online: true },
        { id: "m-work", name: "Work Linux", manager: "work", online: true },
      ],
    });

    await renderRepos({ manager: "assistant", defaultExpanded: true });
    const oldDefaults = pending(MIRROR_DEFAULTS);
    const oldMirrors = pending(MIRRORS);
    expect(oldDefaults?.manager).toBe("assistant");
    expect(oldMirrors?.manager).toBe("assistant");

    // Switch manager to "work" before old responses arrive.
    await renderRepos({ manager: "work", defaultExpanded: true });
    const workCatalog = pending(CATALOG);
    const workProviders = pending(PROVIDERS);
    const workDefaults = pending(MIRROR_DEFAULTS);
    const workMirrors = pending(MIRRORS);
    expect(workDefaults?.manager).toBe("work");
    expect(workMirrors?.manager).toBe("work");

    await answer(workCatalog, { manager: "work", catalog_revision: 1, repositories: [sampleRepo] });
    await answer(workProviders, { manager: "work", providers: builtins });
    await answer(workDefaults, { manager: "work", policy: { mode: "on_demand", sync_interval_minutes: 60 } });
    await answer(workMirrors, { manager: "work", mirrors: [] });

    // Late responses from "assistant" must be ignored.
    await answer(oldDefaults, { manager: "assistant", policy: { mode: "off", sync_interval_minutes: 15 } });
    await answer(oldMirrors, {
      manager: "assistant",
      mirrors: [
        {
          machine_id: "m-personal",
          repo_id: "repo_demo",
          enabled: true,
          auto_sync: true,
          sync_interval_minutes: 30,
          disk_bytes: 1024,
          consecutive_failures: 0,
        },
      ],
    });

    expect(document.querySelector<HTMLSelectElement>("[data-mirror-default-mode]")!.value).toBe("on_demand");
    await clickEl('[data-repo-mirrors-toggle="repo_demo"]');
    expect(document.querySelector('[data-mirror-machine="m-work"]')).not.toBeNull();
    expect(document.querySelector('[data-mirror-machine="m-personal"]')).toBeNull();
  });

  it("pre-warms directly via POST /sync when global default allows enrollment, and refreshes persisted error on sync failure", async () => {
    await bootstrap({
      policy: { mode: "auto_sync", sync_interval_minutes: 30 },
      mirrors: [],
    });
    await clickEl('[data-repo-mirrors-toggle="repo_demo"]');

    // Direct POST /sync (no preceding PUT) so backend enrolls using global default policy.
    await clickEl('[data-mirror-sync="m-work"]');
    expect(pending("/assistant/repositories/repo_demo/mirrors/m-work", "PUT")).toBeUndefined();
    const syncPost = pending("/assistant/repositories/repo_demo/mirrors/m-work/sync", "POST");
    expect(syncPost?.body).toEqual({ force: true });
    await answer(syncPost, { code: "repo_mirror_sync_failed", error: "remote unreachable" }, 502);

    expect(text()).toContain("Mirror sync failed:");
    // Refreshes persisted single record to surface server-recorded last_error.
    const statusRead = pending("/assistant/repositories/repo_demo/mirrors/m-work", "GET");
    await answer(statusRead, {
      manager: "assistant",
      configured: true,
      mirror: {
        machine_id: "m-work",
        repo_id: "repo_demo",
        enabled: true,
        auto_sync: true,
        sync_interval_minutes: 30,
        last_error: "fatal: unable to access remote",
        disk_bytes: 0,
        consecutive_failures: 1,
      },
    });
    expect(document.querySelector('[data-mirror-machine="m-work"] [data-mirror-status="error"]')).not.toBeNull();
    expect(document.querySelector('[data-mirror-machine="m-work"] [data-mirror-error]')!.textContent).toBe(
      "fatal: unable to access remote",
    );
  });

  it("refreshes live status across all online machines and removes records reported as unconfigured", async () => {
    await bootstrap({
      mirrors: [
        {
          machine_id: "m-work",
          repo_id: "repo_demo",
          enabled: true,
          auto_sync: true,
          sync_interval_minutes: 30,
          disk_bytes: 20_971_520,
          consecutive_failures: 0,
        },
      ],
    });
    await clickEl('[data-repo-mirrors-toggle="repo_demo"]');
    await clickEl('[data-repo-mirrors-refresh="repo_demo"]');

    const workLive = pending("/assistant/repositories/repo_demo/mirrors/m-work?live=1", "GET");
    const linuxLive = pending("/assistant/repositories/repo_demo/mirrors/m-linux?live=1", "GET");
    // Offline machine m-home is skipped for live refresh.
    expect(pending("/assistant/repositories/repo_demo/mirrors/m-home?live=1", "GET")).toBeUndefined();

    // Server reports m-work is no longer configured -> local stale record is dropped.
    await answer(workLive, {
      manager: "assistant",
      configured: false,
      mirror: {
        machine_id: "m-work",
        repo_id: "repo_demo",
        enabled: false,
        auto_sync: false,
        sync_interval_minutes: 30,
        disk_bytes: 0,
        consecutive_failures: 0,
      },
    });
    await answer(linuxLive, {
      manager: "assistant",
      configured: false,
      mirror: {
        machine_id: "m-linux",
        repo_id: "repo_demo",
        enabled: false,
        auto_sync: false,
        sync_interval_minutes: 30,
        disk_bytes: 0,
        consecutive_failures: 0,
      },
    });

    expect(document.querySelector('[data-mirror-machine="m-work"] [data-mirror-status="not_enabled"]')).not.toBeNull();
  });
});
