// @vitest-environment jsdom
// Task Workspace settings cover message task creation, direction notes with notes_at concurrency,
// and attention preferences without depending on workspace-profiles, including manager scoping
// and recovery on 404/503.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const toastMock = vi.hoisted(() => vi.fn());

vi.hoisted(() => {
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
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

vi.mock("../../ui/atoms", async (orig) => ({
  ...(await orig<typeof import("../../ui/atoms")>()),
  toast: (...args: unknown[]) => toastMock(...args),
}));

import { initI18n, t } from "../../i18n";
import { resetTodosV2StateForTest } from "../../lib/settings/task-attention";
import { chooseManager, MANAGER_HEADER, resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { getState, reset as resetStore } from "../../lib/store";
import { clearWorkspaceCache } from "./api";
import { TaskWorkspaceSettings } from "./TaskWorkspaceSettings";
import enTaskWorkspace from "./locales/en/task-workspace.json";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function json(body: unknown, status = 200) {
  return Promise.resolve(
    new Response(JSON.stringify(body), {
      status,
      headers: { "Content-Type": "application/json" },
    }),
  );
}

const flush = async () => {
  for (let i = 0; i < 10; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

function setControlValue(el: HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement, value: string) {
  const proto = el instanceof HTMLTextAreaElement
    ? HTMLTextAreaElement.prototype
    : el instanceof HTMLSelectElement
      ? HTMLSelectElement.prototype
      : HTMLInputElement.prototype;
  Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, value);
  el.dispatchEvent(new Event(el instanceof HTMLSelectElement ? "change" : "input", { bubbles: true }));
}

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  toastMock.mockReset();
  await initI18n("en", {
    en: async () => ({
      default: Object.fromEntries(Object.entries(enTaskWorkspace).map(([k, v]) => [`task-workspace.${k}`, v])),
      fallbacks: {},
    }),
  });
  localStorage.clear();
  resetStore();
  resetTodosV2StateForTest();
  resetManagerChoice();
  setRosterDefault("assistant");
  clearWorkspaceCache();
  Object.assign(getState(), {
    loaded: true,
    machines: [{ id: "m-dev", name: "Dev Mac", online: true }],
    assistant: { manager: "assistant", todos_v2: true, tasks_kernel: true },
  });
  history.replaceState(null, "", "/settings?tab=integrations&integration=builtin_module%3Atask-workspace");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  resetStore();
  resetTodosV2StateForTest();
  resetManagerChoice();
  clearWorkspaceCache();
  localStorage.clear();
  vi.unstubAllGlobals();
});

describe("TaskWorkspaceSettings (P4-8 / #25963)", () => {
  it("renders without requesting workspace-profiles, omits duplicate workspace controls, and updates directions and attention preferences", async () => {
    const calls: { method: string; path: string; manager: string | null; body?: unknown }[] = [];
    let notes = "Ship clean slices";
    let notesAt = "2026-12-01T10:00:00Z";
    let digestMinutes = 30;
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), "http://hub.example.com");
      const method = init?.method ?? "GET";
      const manager = new Headers(init?.headers).get(MANAGER_HEADER);
      const body = init?.body ? JSON.parse(String(init.body)) : undefined;
      calls.push({ method, path: url.pathname, manager, body });

      if (url.pathname === "/api/v1/modules/task-workspace/workspace-profiles") {
        throw new Error("TaskWorkspaceSettings must not call workspace-profiles");
      }
      if (url.pathname === "/api/v1/modules/task-workspace/directions") {
        return json({
          manager: manager ?? "assistant",
          directions: [
            { id: "dir_1", name: "Tasks Architecture", project: "Persona", notes, notes_at: notesAt },
            { id: "dir_ended", name: "Archived Dir", ended_at: "2026-11-01T00:00:00Z" },
          ],
        });
      }
      if (url.pathname === "/api/v1/modules/task-workspace/directions/dir_1/notes" && method === "PUT") {
        expect(body.notes_at).toBe(notesAt);
        notes = body.notes;
        notesAt = "2026-12-02T12:00:00Z";
        return json({ notes, notes_at: notesAt });
      }
      if (url.pathname === "/api/v1/modules/task-workspace/attention-prefs") {
        if (method === "PUT") digestMinutes = body.digest_window_minutes;
        return json({ manager: manager ?? "assistant", digest_window_minutes: digestMinutes });
      }
      if (url.pathname === "/api/v1/assistant") {
        if (method === "PUT") {
          return json({
            manager: manager ?? "assistant",
            todos_v2: true,
            todos_v2_auto_seen: body.todos_v2_auto_seen ?? "all_autonomous",
            todos_v2_digest_window_minutes: digestMinutes,
          });
        }
        return json({
          manager: manager ?? "assistant",
          machine_id: "m-dev",
          todos_v2: true,
          owner_words_triage_enabled: false,
          todos_v2_auto_seen: "all_autonomous",
          todos_v2_pending_review_sla_hours: 24,
          todos_v2_can_wait_sla_hours: 48,
          todos_v2_quiet_hours: "",
          todos_v2_digest_window_minutes: digestMinutes,
          todos_v2_fold_children: true,
        });
      }
      return json({});
    }));

    act(() => root.render(<TaskWorkspaceSettings tab="task-workspace" />));
    await flush();

    // 1. No workspace-profiles request and no duplicate preference/naming controls
    expect(calls.some((c) => c.path.includes("workspace-profiles"))).toBe(false);
    expect(host.querySelector('[data-settings-row="workspace-preference"]')).toBeNull();
    expect(host.querySelector("[data-workspace-naming]")).toBeNull();
    expect(host.querySelector(`select[aria-label="${t("settings-assistantsettings.workspace_preference")}"]`)).toBeNull();

    // 1b. Clean link navigates directly to Core workspace settings
    const coreLink = host.querySelector<HTMLButtonElement>('[data-settings-row="core-workspace-settings"]')!;
    expect(coreLink).not.toBeNull();
    expect(coreLink.textContent).toContain(enTaskWorkspace.settings_core_workspace_label);
    act(() => coreLink.click());
    expect(location.pathname + location.search + location.hash).toBe("/settings?tab=persona#workspace-preference");

    // 2. Directions list filters out ended directions and sends notes_at on save
    expect(host.querySelector('[data-direction="dir_1"]')).not.toBeNull();
    expect(host.querySelector('[data-direction="dir_ended"]')).toBeNull();
    const notesArea = host.querySelector<HTMLTextAreaElement>('[data-direction="dir_1"] textarea')!;
    act(() => setControlValue(notesArea, "Updated direction guidance"));
    await flush();
    const saveNotesBtn = [...host.querySelectorAll<HTMLButtonElement>('[data-direction="dir_1"] button')]
      .find((b) => b.textContent === t("common.save"))!;
    act(() => saveNotesBtn.click());
    await flush();
    expect(calls).toContainEqual(expect.objectContaining({
      method: "PUT",
      path: "/api/v1/modules/task-workspace/directions/dir_1/notes",
      body: { notes: "Updated direction guidance", notes_at: "2026-12-01T10:00:00Z" },
    }));

    // 3. Attention preferences: digest window routes to /attention-prefs; other prefs use /assistant
    const digestGroup = host.querySelector<HTMLElement>('[data-todos-v2-pref="todos_v2_digest_window_minutes"]')!;
    const digest60Btn = [...digestGroup.querySelectorAll<HTMLButtonElement>("button")]
      .find((b) => b.textContent === t("settings-labs.todos_v2_minutes", { minutes: 60 }))!;
    act(() => digest60Btn.click());
    await flush();
    expect(calls).toContainEqual(expect.objectContaining({
      method: "PUT",
      path: "/api/v1/modules/task-workspace/attention-prefs",
      manager: "assistant",
      body: { digest_window_minutes: 60 },
    }));

    const autoSeenGroup = host.querySelector<HTMLElement>('[data-todos-v2-pref="todos_v2_auto_seen"]')!;
    const offBtn = [...autoSeenGroup.querySelectorAll<HTMLButtonElement>("button")]
      .find((b) => b.textContent === t("settings-labs.todos_v2_auto_seen_off"))!;
    act(() => offBtn.click());
    await flush();
    expect(calls).toContainEqual(expect.objectContaining({
      method: "PUT",
      path: "/api/v1/assistant",
      manager: "assistant",
      body: { todos_v2_auto_seen: "off" },
    }));
  });

  it("preserves explicit manager when jumping to Core workspace settings", async () => {
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), "http://hub.example.com");
      const manager = new Headers(init?.headers).get(MANAGER_HEADER) ?? "work";
      if (url.pathname === "/api/v1/modules/task-workspace/directions") {
        return json({ manager, directions: [] });
      }
      if (url.pathname === "/api/v1/modules/task-workspace/attention-prefs") {
        return json({ manager, digest_window_minutes: 0 });
      }
      if (url.pathname === "/api/v1/assistant") {
        return json({ manager, todos_v2: true, owner_words_triage_enabled: false });
      }
      return json({});
    }));

    act(() => root.render(<TaskWorkspaceSettings tab="task-workspace" manager="work" />));
    await flush();

    const coreLink = host.querySelector<HTMLButtonElement>('[data-settings-row="core-workspace-settings"]')!;
    act(() => coreLink.click());
    expect(location.pathname + location.search + location.hash).toBe("/settings?tab=persona&manager=work#workspace-preference");
  });

  it("isolates state across Manager switches without cross-manager bleed", async () => {
    let resolveAssistantRead: ((r: Response) => void) | undefined;

    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), "http://hub.example.com");
      const manager = new Headers(init?.headers).get(MANAGER_HEADER);

      if (url.pathname === "/api/v1/modules/task-workspace/directions") {
        return json({
          manager,
          directions: [{ id: `dir_${manager}`, name: `Direction for ${manager}` }],
        });
      }
      if (url.pathname === "/api/v1/modules/task-workspace/attention-prefs") {
        if (manager === "assistant") {
          return new Promise<Response>((resolve) => {
            resolveAssistantRead = resolve;
          });
        }
        return json({ manager, digest_window_minutes: manager === "work" ? 120 : 0 });
      }
      if (url.pathname === "/api/v1/assistant") {
        return json({
          manager,
          todos_v2: true,
          owner_words_triage_enabled: manager === "work",
        });
      }
      return json({});
    }));

    act(() => root.render(<TaskWorkspaceSettings tab="task-workspace" />));
    await flush();

    // Switch to `work` while `assistant` read is still pending
    act(() => chooseManager("work"));
    await flush();

    // Late response from `assistant` must not overwrite `work`
    await act(async () => {
      resolveAssistantRead?.(new Response(JSON.stringify({
        manager: "assistant",
        digest_window_minutes: 0,
      })));
    });
    await flush();

    expect(host.querySelector('[data-task-workspace-settings]')?.getAttribute("data-manager")).toBe("work");
    const toggle = host.querySelector<HTMLButtonElement>('[data-settings-row="owner-words-triage"] button[role="switch"]')!;
    expect(toggle.getAttribute("aria-checked")).toBe("true");
    expect(host.querySelector('[data-direction="dir_work"]')).not.toBeNull();
    expect(host.querySelector('[data-direction="dir_assistant"]')).toBeNull();
  });

  it("renders graceful recovery UI on 404 (unavailable) and 503 (offline)", async () => {
    let status = 404;
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL) => {
      const url = new URL(String(input), "http://hub.example.com");
      if (url.pathname === "/api/v1/modules/task-workspace/attention-prefs") {
        return json({ error: status === 404 ? "not_found" : "offline" }, status);
      }
      return json({});
    }));

    act(() => root.render(<TaskWorkspaceSettings tab="task-workspace" manager="assistant" />));
    await flush();
    expect(host.querySelector('[data-state="unavailable"]')).not.toBeNull();
    expect(host.textContent).toContain(enTaskWorkspace.settings_unavailable_title);
    expect(host.textContent).toContain(enTaskWorkspace.settings_open_task_workspace);
    const openBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find(
      (b) => b.textContent === enTaskWorkspace.settings_open_task_workspace,
    )!;
    expect(openBtn).toBeDefined();
    act(() => openBtn.click());
    expect(`${location.pathname}${location.search}${location.hash}`).toBe("/settings?tab=integrations&manager=assistant&integration=builtin_module%3Atask-workspace%40assistant#module-switch");

    status = 503;
    act(() => root.render(<TaskWorkspaceSettings tab="task-workspace" manager="work" />));
    await flush();
    expect(host.querySelector('[data-state="offline"]')).not.toBeNull();
    expect(host.textContent).toContain(enTaskWorkspace.settings_offline_title);
  });

  it("toggles owner_words_triage_enabled via PATCH /assistant with default off, busy guard, and toasts", async () => {
    const calls: { method: string; path: string; manager: string | null; body?: unknown }[] = [];
    let triageEnabled = false;
    let resolvePendingPatch: ((res: Response) => void) | undefined;
    let holdNextPatch = true;

    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), "http://hub.example.com");
      const method = init?.method ?? "GET";
      const manager = new Headers(init?.headers).get(MANAGER_HEADER);
      const body = init?.body ? JSON.parse(String(init.body)) : undefined;
      calls.push({ method, path: url.pathname, manager, body });

      if (url.pathname === "/api/v1/modules/task-workspace/directions") {
        return json({ manager: manager ?? "assistant", directions: [] });
      }
      if (url.pathname === "/api/v1/modules/task-workspace/attention-prefs") {
        return json({ manager: manager ?? "assistant", digest_window_minutes: 0 });
      }
      if (url.pathname === "/api/v1/assistant") {
        if (method === "PATCH") {
          triageEnabled = body.owner_words_triage_enabled === true;
          const payload = {
            manager: manager ?? "assistant",
            todos_v2: true,
            owner_words_triage_enabled: triageEnabled,
          };
          if (holdNextPatch) {
            holdNextPatch = false;
            return new Promise<Response>((resolve) => {
              resolvePendingPatch = resolve;
            });
          }
          return json(payload);
        }
        return json({
          manager: manager ?? "assistant",
          todos_v2: true,
          owner_words_triage_enabled: triageEnabled,
        });
      }
      return json({});
    }));

    act(() => root.render(<TaskWorkspaceSettings tab="task-workspace" />));
    await flush();

    const toggle = host.querySelector<HTMLButtonElement>(
      `[data-settings-row="owner-words-triage"] button[role="switch"]`,
    )!;
    expect(toggle).not.toBeNull();
    expect(toggle.getAttribute("aria-checked")).toBe("false");
    expect(host.textContent).toContain(enTaskWorkspace.settings_owner_words_triage_label);
    expect(host.textContent).toContain(enTaskWorkspace.settings_owner_words_triage_hint);

    // Click to enable: optimistic update + busy disables duplicate PATCH while in flight
    act(() => toggle.click());
    await flush();
    expect(toggle.getAttribute("aria-checked")).toBe("true");
    expect(toggle.disabled).toBe(true);
    act(() => toggle.click());
    await flush();
    expect(calls.filter((c) => c.method === "PATCH" && c.path === "/api/v1/assistant")).toHaveLength(1);

    // Resolve first PATCH
    await act(async () => {
      resolvePendingPatch?.(new Response(JSON.stringify({
        manager: "assistant",
        todos_v2: true,
        owner_words_triage_enabled: true,
      }), { status: 200, headers: { "Content-Type": "application/json" } }));
    });
    await flush();

    expect(toggle.disabled).toBe(false);
    expect(toggle.getAttribute("aria-checked")).toBe("true");
    expect(calls).toContainEqual(expect.objectContaining({
      method: "PATCH",
      path: "/api/v1/assistant",
      manager: "assistant",
      body: { owner_words_triage_enabled: true },
    }));
    expect(toastMock).toHaveBeenCalledWith(enTaskWorkspace.settings_owner_words_triage_saved, "ok");

    // Click again to disable
    toastMock.mockClear();
    act(() => toggle.click());
    await flush();
    expect(toggle.getAttribute("aria-checked")).toBe("false");
    expect(calls).toContainEqual(expect.objectContaining({
      method: "PATCH",
      path: "/api/v1/assistant",
      manager: "assistant",
      body: { owner_words_triage_enabled: false },
    }));
    expect(toastMock).toHaveBeenCalledWith(enTaskWorkspace.settings_owner_words_triage_saved, "ok");
  });

  it("defaults owner_words_triage_enabled to off when omitted by an older Hub or when GET /assistant fails", async () => {
    let failAssistantGet = false;

    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), "http://hub.example.com");
      const manager = new Headers(init?.headers).get(MANAGER_HEADER);

      if (url.pathname === "/api/v1/modules/task-workspace/directions") {
        return json({ manager: manager ?? "assistant", directions: [{ id: "dir_1", name: "Core" }] });
      }
      if (url.pathname === "/api/v1/modules/task-workspace/attention-prefs") {
        return json({ manager: manager ?? "assistant", digest_window_minutes: 0 });
      }
      if (url.pathname === "/api/v1/assistant") {
        if (failAssistantGet) {
          return json({ error: "temporary_error" }, 500);
        }
        // Older Hub omits owner_words_triage_enabled
        return json({ manager: manager ?? "assistant", todos_v2: true });
      }
      return json({});
    }));

    act(() => root.render(<TaskWorkspaceSettings tab="task-workspace" manager="assistant" />));
    await flush();
    let toggle = host.querySelector<HTMLButtonElement>(
      `[data-settings-row="owner-words-triage"] button[role="switch"]`,
    )!;
    expect(toggle.getAttribute("aria-checked")).toBe("false");
    expect(toggle.disabled).toBe(false);

    // Failed GET /assistant safely defaults to off and keeps directions & attention prefs usable
    failAssistantGet = true;
    act(() => root.render(<TaskWorkspaceSettings tab="task-workspace" manager="work" />));
    await flush();
    toggle = host.querySelector<HTMLButtonElement>(
      `[data-settings-row="owner-words-triage"] button[role="switch"]`,
    )!;
    expect(toggle.getAttribute("aria-checked")).toBe("false");
    expect(toggle.disabled).toBe(true);
    expect(host.querySelector('[data-direction="dir_1"]')).not.toBeNull();
    expect(host.querySelector('[data-settings-group="attention-prefs"]')).not.toBeNull();
  });

  it("rolls back owner_words_triage_enabled and shows an error toast when PATCH /assistant fails", async () => {
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), "http://hub.example.com");
      const method = init?.method ?? "GET";
      const manager = new Headers(init?.headers).get(MANAGER_HEADER);

      if (url.pathname === "/api/v1/modules/task-workspace/directions") {
        return json({ manager: manager ?? "assistant", directions: [] });
      }
      if (url.pathname === "/api/v1/modules/task-workspace/attention-prefs") {
        return json({ manager: manager ?? "assistant", digest_window_minutes: 0 });
      }
      if (url.pathname === "/api/v1/assistant") {
        if (method === "PATCH") {
          return json({ error: "read-only role cannot change settings" }, 403);
        }
        return json({
          manager: manager ?? "assistant",
          todos_v2: true,
          owner_words_triage_enabled: false,
        });
      }
      return json({});
    }));

    act(() => root.render(<TaskWorkspaceSettings tab="task-workspace" />));
    await flush();

    const toggle = host.querySelector<HTMLButtonElement>(
      `[data-settings-row="owner-words-triage"] button[role="switch"]`,
    )!;
    expect(toggle.getAttribute("aria-checked")).toBe("false");

    act(() => toggle.click());
    await flush();

    expect(toggle.getAttribute("aria-checked")).toBe("false");
    expect(toggle.disabled).toBe(false);
    expect(toastMock).toHaveBeenCalledWith(
      expect.stringContaining("read-only role cannot change settings"),
      "error",
    );
  });

  it("isolates owner_words_triage_enabled across Manager switches and sends target X-Persona-Manager header", async () => {
    const calls: { method: string; path: string; manager: string | null; body?: unknown }[] = [];
    const triageByManager: Record<string, boolean> = {
      assistant: true,
      work: false,
    };

    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), "http://hub.example.com");
      const method = init?.method ?? "GET";
      const manager = new Headers(init?.headers).get(MANAGER_HEADER) ?? "assistant";
      const body = init?.body ? JSON.parse(String(init.body)) : undefined;
      calls.push({ method, path: url.pathname, manager, body });

      if (url.pathname === "/api/v1/modules/task-workspace/directions") {
        return json({ manager, directions: [] });
      }
      if (url.pathname === "/api/v1/modules/task-workspace/attention-prefs") {
        return json({ manager, digest_window_minutes: 0 });
      }
      if (url.pathname === "/api/v1/assistant") {
        if (method === "PATCH") {
          triageByManager[manager] = body.owner_words_triage_enabled === true;
        }
        return json({
          manager,
          todos_v2: true,
          owner_words_triage_enabled: triageByManager[manager],
        });
      }
      return json({});
    }));

    act(() => root.render(<TaskWorkspaceSettings tab="task-workspace" />));
    await flush();

    let toggle = host.querySelector<HTMLButtonElement>(
      `[data-settings-row="owner-words-triage"] button[role="switch"]`,
    )!;
    expect(toggle.getAttribute("aria-checked")).toBe("true");

    // Switch to `work`: must immediately reflect `work`'s false state without bleeding `assistant`'s true state
    act(() => chooseManager("work"));
    await flush();
    toggle = host.querySelector<HTMLButtonElement>(
      `[data-settings-row="owner-words-triage"] button[role="switch"]`,
    )!;
    expect(toggle.getAttribute("aria-checked")).toBe("false");

    // Toggle on for `work` and verify X-Persona-Manager: work
    act(() => toggle.click());
    await flush();
    expect(toggle.getAttribute("aria-checked")).toBe("true");
    expect(calls).toContainEqual(expect.objectContaining({
      method: "PATCH",
      path: "/api/v1/assistant",
      manager: "work",
      body: { owner_words_triage_enabled: true },
    }));

    // Switch back to `assistant` and verify its state stayed independent
    triageByManager.assistant = false;
    act(() => chooseManager("assistant"));
    await flush();
    toggle = host.querySelector<HTMLButtonElement>(
      `[data-settings-row="owner-words-triage"] button[role="switch"]`,
    )!;
    expect(toggle.getAttribute("aria-checked")).toBe("false");
  });

  it.each([undefined, false, true])("keeps repository management out of Task Workspace with a legacy preview value of %s", async (settingsV2) => {
    const calls: string[] = [];
    Object.assign(getState(), {
      assistant: { manager: "assistant", todos_v2: true, tasks_kernel: true, settings_v2: settingsV2 },
    });

    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), "http://hub.example.com");
      const manager = new Headers(init?.headers).get(MANAGER_HEADER) ?? "assistant";
      calls.push(url.pathname);

      if (url.pathname === "/api/v1/modules/task-workspace/directions") {
        return json({ manager, directions: [{ id: "dir_1", name: "Tasks Architecture" }] });
      }
      if (url.pathname === "/api/v1/modules/task-workspace/attention-prefs") {
        return json({ manager, digest_window_minutes: 30 });
      }
      if (url.pathname === "/api/v1/assistant") {
        return json({ manager, todos_v2: true, tasks_kernel: true, settings_v2: settingsV2 });
      }
      return json({});
    }));

    history.replaceState(null, "", "/settings?tab=repositories#repositories");
    act(() => root.render(<TaskWorkspaceSettings tab="task-workspace" />));
    await flush();

    // Task capture, Directions, and Attention Preferences stay rendered; workspace-profiles is never called
    expect(host.querySelector('[data-settings-group="task-capture"]')).not.toBeNull();
    expect(host.querySelector('[data-direction="dir_1"]')).not.toBeNull();
    expect(host.querySelector('[data-settings-group="attention-prefs"]')).not.toBeNull();

    expect(host.querySelector('[data-settings-chapter="repositories"]')).toBeNull();
    expect(host.querySelector('[data-settings-group="repositories"]')).toBeNull();
    expect(calls).not.toContainEqual(expect.stringMatching(/\/(?:repositories|workspace-profiles)(?:\/|$)/));
  });
});
