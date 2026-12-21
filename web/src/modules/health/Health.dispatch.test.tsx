// @vitest-environment jsdom
// Health space model selection and space-level default dispatch (#28721):
// - /health landing page renders AssistantModelPill and passes launcher/model/effort/runtime/channel/service_tier on start
// - Health space default dispatch updates the pill when no temporary pick is active and falls back to global default when cleared
// - Existing Health conversations stay "own" (never mislabeled as following default)
// - Default dispatch editor is gated strictly by Track.dispatch_editable === true (zero PUTs on legacy hubs)
// - Save, reset (dispatch: null), 409 conflict auto-refresh, 400/403 error feedback, external adapter filtering, and async fencing
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../lib/api";

interface Deferred<T> {
  promise: Promise<T>;
  resolve: (value: T) => void;
  reject: (reason?: unknown) => void;
}

function deferred<T>(): Deferred<T> {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

const mockHub = vi.hoisted(() => ({
  features: ["assistant_model_pick", "assistant_start_service_tier"] as string[],
  assistant: { machine_id: "mac-default", main: "main-1", launcher: "claude" } as { machine_id: string; main: string; launcher?: string } | null,
  calls: [] as { path: string; method: string; json?: unknown }[],
  starts: [] as Record<string, unknown>[],
  failStart: false,
  handler: null as ((path: string, init: { method?: string; json?: unknown }) => Promise<unknown>) | null,
  listeners: new Map<string, Set<() => void>>(),
}));

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
});

vi.mock("../../lib/api", async (orig) => {
  const real = await orig<typeof import("../../lib/api")>();
  return {
    ...real,
    api: async (path: string, init: { method?: string; json?: unknown } = {}) => {
      mockHub.calls.push({ path, method: init.method ?? "GET", json: init.json });
      if (mockHub.handler) return mockHub.handler(path, init);
      return {};
    },
  };
});

vi.mock("../../lib/store", async (orig) => {
  const real = await orig<typeof import("../../lib/store")>();
  return {
    ...real,
    useStore: <T,>(select: (s: ReturnType<typeof real.getState>) => T): T =>
      select({
        ...real.getState(),
        features: mockHub.features,
        assistant: mockHub.assistant,
      } as ReturnType<typeof real.getState>),
    onHubEvent: (type: string, l: () => void) => {
      mockHub.listeners.set(type, (mockHub.listeners.get(type) ?? new Set()).add(l));
      return () => void mockHub.listeners.get(type)?.delete(l);
    },
  };
});

vi.mock("./reports", async (orig) => {
  const real = await orig<typeof import("./reports")>();
  return {
    ...real,
    startHealthConversation: vi.fn(async (body: Record<string, unknown>) => {
      mockHub.starts.push(body);
      if (mockHub.failStart) throw new Error("start rejected");
      return { session: { session_id: "health-new-1", machine_id: "mac-default", space: "health" } };
    }),
  };
});

vi.mock("../../views/shell/chat/ChatView", () => ({ ChatView: () => <div data-chat /> }));

import { registerModule } from "../../core/module-host";
import { t } from "../../i18n";
import {
  dropPick,
  NEW_CONVERSATION,
  pickedEffort,
  pickedExecutionRoute,
  pickedLauncher,
  pickedModel,
  pickedServiceTier,
  pickEffort,
  pickExecutionRoute,
  pickLauncher,
  pickModel,
  pickServiceTier,
} from "../../lib/assistant-chat";
import { assistantSetup } from "../../lib/assistant-models";
import { openFirstScreenGateForRoute } from "../../lib/first-screen-gate";
import { resetManagerChoice, setRosterDefault, settleRosterDefault } from "../../lib/manager-choice";
import { resetModelListsForTests } from "../../lib/session-models";
import { noteTrack, resetTracksForTest, type Track } from "../../lib/tracks";
import type { Session } from "../../lib/types";
import { PickStrip } from "../../views/chat/AssistantModelPanel";
import { healthRoute } from "./Health";
import { HealthWorkspace as Health } from "./HealthWorkspace";
import { buildHealthDispatchPayload, HealthDispatchDialog } from "./HealthDispatchDialog";
import { health } from "./module";

registerModule(health);
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const EXTERNAL_LAUNCHER_NAME = "persona_ext_0123456789abcdef0123456789abcdef";

function makeHealthTrack(overrides: Partial<Track> = {}): Track {
  return {
    slug: "health",
    kind: "health",
    title: "Health",
    icon: "heart",
    description: "",
    default_categories: ["health"],
    template: "health",
    config: {
      schema: 1,
      template: "health",
      context: "",
      default_categories: ["health"],
      tag_focus: [],
      rhythms: [],
      attention: { push_cap: "P2", deep_default: "quick", enter_mode: "none" },
      supervision: "",
      usage: [],
      assembly: "",
      capture_target: false,
      channels: [],
      sidebar: {},
      ...(overrides.config ?? {}),
    },
    builtin: true,
    archived: false,
    revision: 1,
    ...overrides,
  };
}

const defaultLaunchersPayload = {
  launchers: [
    { name: "claude", display_name: "Claude Code", agent: "claude", source: "builtin", assistant: true },
    { name: "codex", display_name: "Codex", agent: "codex", source: "builtin", assistant: true },
    { name: EXTERNAL_LAUNCHER_NAME, display_name: "External Bot", agent: "claude", source: "external", assistant: true },
    { name: "third-ext", display_name: "Source External", agent: "claude", source: "external", assistant: true },
  ],
  default: { provider: "claude", model: "claude-opus-4-6", effort: "medium" },
  unavailable: [],
};

const claudeModelsPayload = {
  agent: "claude",
  models: [
    { id: "default", name: "Default", resolved: "claude-opus-4-6", default: true, efforts: ["low", "medium", "high"] },
    { id: "claude-opus-4-6", name: "Claude Opus 4.6", efforts: ["low", "medium", "high"] },
    { id: "claude-sonnet-4-6", name: "Claude Sonnet 4.6", efforts: ["low", "medium"] },
  ],
};

const codexModelsPayload = {
  agent: "codex",
  models: [
    { id: "gpt-5.4", name: "GPT-5.4", default: true, efforts: ["low", "medium", "high"], service_tiers: [{ id: "default" }, { id: "priority" }] },
    { id: "gpt-5.4-mini", name: "GPT-5.4 Mini", efforts: ["low"] },
  ],
};

let host: HTMLDivElement;
let root: Root;

const flush = async (n = 8) => {
  for (let i = 0; i < n; i++) await act(async () => { await Promise.resolve(); });
};

beforeEach(() => {
  openFirstScreenGateForRoute(healthRoute());
  resetManagerChoice();
  setRosterDefault("m-default");
  settleRosterDefault();
  resetTracksForTest();
  resetModelListsForTests();
  dropPick(NEW_CONVERSATION);
  localStorage.clear();
  mockHub.features = ["assistant_model_pick", "assistant_start_service_tier"];
  mockHub.assistant = { machine_id: "mac-default", main: "main-1", launcher: "claude" };
  mockHub.calls = [];
  mockHub.starts = [];
  mockHub.failStart = false;
  mockHub.listeners.clear();
  mockHub.handler = async (path) => {
    if (path.startsWith("/assistant?space=health")) return { machine_id: "mac-default", conversations: [] };
    if (path.startsWith("/assistant/tracks")) return { tracks: [makeHealthTrack({ dispatch_editable: true })] };
    if (path.includes("/launchers/claude/models")) return claudeModelsPayload;
    if (path.includes("/launchers/codex/models")) return codexModelsPayload;
    if (path.includes("/launchers")) return defaultLaunchersPayload;
    return {};
  };
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  dropPick(NEW_CONVERSATION);
  resetTracksForTest();
  resetModelListsForTests();
  resetManagerChoice();
});

describe("Health landing page model pill and launch parameter passthrough", () => {
  it("renders AssistantModelPill on /health and forwards launcher, model, effort and service_tier on start, clearing draft picks on success", async () => {
    localStorage.setItem("draft:health-new", "How is my sleep trend?");
    pickLauncher(NEW_CONVERSATION, "codex");
    pickModel(NEW_CONVERSATION, "gpt-5.4");
    pickEffort(NEW_CONVERSATION, "high");
    pickServiceTier("priority");

    act(() => root.render(<Health fresh onToggleSidebar={() => {}} />));
    await flush();

    const pill = host.querySelector<HTMLButtonElement>("[data-model-pill]");
    expect(pill).not.toBeNull();
    expect(pill?.textContent).toContain("GPT-5.4");
    expect(pill?.textContent).toContain("High");

    const send = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("chat-composer.send")}"]`)!;
    await act(async () => send.click());
    await flush();

    expect(mockHub.starts).toHaveLength(1);
    expect(mockHub.starts[0]).toMatchObject({
      prompt: "How is my sleep trend?",
      launcher: "codex",
      model: "gpt-5.4",
      effort: "high",
      service_tier: "priority",
    });
    expect(pickedLauncher(NEW_CONVERSATION)).toBeUndefined();
    expect(pickedModel(NEW_CONVERSATION)).toBeUndefined();
    expect(pickedEffort(NEW_CONVERSATION)).toBeUndefined();
    expect(pickedServiceTier()).toBeUndefined();
  });

  it("forwards runtime and channel route overrides and omits service_tier when hub lacks the feature", async () => {
    mockHub.features = ["assistant_model_pick"];
    localStorage.setItem("draft:health-new", "Check my heart rate");
    pickExecutionRoute(NEW_CONVERSATION, { runtime: "claude", channel: "direct-gw" });
    pickModel(NEW_CONVERSATION, "claude-sonnet-4-6");
    pickEffort(NEW_CONVERSATION, "medium");
    pickServiceTier("fast");

    act(() => root.render(<Health fresh onToggleSidebar={() => {}} />));
    await flush();

    const send = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("chat-composer.send")}"]`)!;
    await act(async () => send.click());
    await flush();

    expect(mockHub.starts).toHaveLength(1);
    expect(mockHub.starts[0]).toMatchObject({
      prompt: "Check my heart rate",
      runtime: "claude",
      channel: "direct-gw",
      model: "claude-sonnet-4-6",
      effort: "medium",
    });
    expect(mockHub.starts[0].service_tier).toBeUndefined();
    expect(pickedExecutionRoute(NEW_CONVERSATION)).toBeUndefined();
  });

  it("keeps draft picks intact when starting a Health conversation fails", async () => {
    mockHub.failStart = true;
    localStorage.setItem("draft:health-new", "Log weight");
    pickLauncher(NEW_CONVERSATION, "codex");
    pickModel(NEW_CONVERSATION, "gpt-5.4");
    pickEffort(NEW_CONVERSATION, "low");

    act(() => root.render(<Health fresh onToggleSidebar={() => {}} />));
    await flush();

    const send = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("chat-composer.send")}"]`)!;
    await act(async () => send.click());
    await flush();

    expect(pickedLauncher(NEW_CONVERSATION)).toBe("codex");
    expect(pickedModel(NEW_CONVERSATION)).toBe("gpt-5.4");
    expect(pickedEffort(NEW_CONVERSATION)).toBe("low");
  });

  it("displays Health track config.dispatch on the pill when no draft pick is set and falls back to global default when cleared", async () => {
    const healthWithDispatch = makeHealthTrack({
      dispatch_editable: true,
      config: {
        ...makeHealthTrack().config,
        dispatch: { launcher: "codex", model: "gpt-5.4", effort: "high" },
      },
    });
    mockHub.handler = async (path) => {
      if (path.startsWith("/assistant?space=health")) return { machine_id: "mac-default", conversations: [] };
      if (path.startsWith("/assistant/tracks")) return { tracks: [healthWithDispatch] };
      if (path.includes("/launchers/claude/models")) return claudeModelsPayload;
      if (path.includes("/launchers/codex/models")) return codexModelsPayload;
      if (path.includes("/launchers")) return defaultLaunchersPayload;
      return {};
    };

    act(() => root.render(<Health fresh onToggleSidebar={() => {}} />));
    await flush(12);

    const pill = host.querySelector<HTMLButtonElement>("[data-model-pill]")!;
    expect(pill).not.toBeNull();
    expect(pill.textContent).toContain("GPT-5.4");
    expect(pill.textContent).toContain("High");
    expect(pill.getAttribute("title")).toContain("Codex");

    // Clear the Health track dispatch override: pill falls back to global assistant default (Claude Opus 4.6).
    act(() => {
      noteTrack(makeHealthTrack({ dispatch_editable: true, revision: 2, config: { ...makeHealthTrack().config, dispatch: null } }));
    });
    await flush(12);

    const updatedPill = host.querySelector<HTMLButtonElement>("[data-model-pill]")!;
    expect(updatedPill.textContent).toContain("Claude Opus 4.6");
  });
});

describe("existing Health conversations keep source 'own'", () => {
  it("never labels an existing Health conversation without model_pick as following default", () => {
    const existingHealth: Session = {
      session_id: "health-old-1",
      machine_id: "mac-default",
      space: "health",
      launcher: "claude",
      model: "claude-sonnet-4-6",
      requested_model: "claude-sonnet-4-6",
      effort: "medium",
    } as Session;
    const chat = { session: existingHealth, isMain: false, followsDefault: false, kept: true, config: "claude" };
    const setup = assistantSetup(chat, {
      launchers: defaultLaunchersPayload.launchers.slice(0, 2),
      def: { provider: "codex", model: "gpt-5.4", effort: "high" },
      unavailable: [],
    });
    expect(setup.source).toBe("own");
    expect(setup.provider).toBe("claude");
    expect(setup.model).toBe("claude-sonnet-4-6");

    act(() => root.render(<PickStrip chat={chat} setup={setup} named="Claude Code · Sonnet 4.6" onBack={() => {}} />));
    expect(host.querySelector("[data-pick-strip]")?.getAttribute("data-pick-strip")).toBe("own");
    expect(host.textContent).toContain(t("chat-modelpill.header_own", { setup: "Claude Code · Sonnet 4.6" }));
    expect(host.textContent).not.toContain(t("chat-modelpill.follow_default"));

    // With an explicit model_pick, the reset action says "Undo pick", never "Follow default".
    const pickedChat = {
      ...chat,
      session: { ...existingHealth, model_pick: { launcher: "codex", model: "gpt-5.4" } },
    };
    const pickedSetup = assistantSetup(pickedChat, undefined);
    expect(pickedSetup.source).toBe("pick");
    act(() => root.render(<PickStrip chat={pickedChat} setup={pickedSetup} named="Codex · GPT-5.4" onBack={() => {}} />));
    expect(host.textContent).toContain(t("chat-modelpill.undo_pick"));
    expect(host.textContent).not.toContain(t("chat-modelpill.follow_default"));
  });
});

describe("dispatch_editable gating on Health home", () => {
  const openManagement = async () => {
    const button = [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("health.manage"))!;
    await act(async () => button.click());
    await flush();
    return [...document.querySelectorAll<HTMLElement>("[role^=menuitem]")].find((row) => row.textContent?.trim() === t("health.dispatch_edit")) ?? null;
  };

  it("hides the default-model entry and sends zero PUT requests when dispatch_editable is absent (older hub)", async () => {
    const legacyTrack = makeHealthTrack();
    delete legacyTrack.dispatch_editable;
    mockHub.handler = async (path) => {
      if (path.startsWith("/assistant?space=health")) return { machine_id: "mac-default", conversations: [] };
      if (path.startsWith("/assistant/tracks")) return { tracks: [legacyTrack] };
      if (path.includes("/launchers")) return defaultLaunchersPayload;
      return {};
    };

    act(() => root.render(<Health fresh onToggleSidebar={() => {}} />));
    await flush();

    expect(await openManagement()).toBeNull();
    expect(mockHub.calls.filter((c) => c.method === "PUT")).toHaveLength(0);
  });

  it("hides the default-model entry when dispatch_editable is false", async () => {
    mockHub.handler = async (path) => {
      if (path.startsWith("/assistant?space=health")) return { machine_id: "mac-default", conversations: [] };
      if (path.startsWith("/assistant/tracks")) return { tracks: [makeHealthTrack({ dispatch_editable: false })] };
      if (path.includes("/launchers")) return defaultLaunchersPayload;
      return {};
    };

    act(() => root.render(<Health fresh onToggleSidebar={() => {}} />));
    await flush();

    expect(await openManagement()).toBeNull();
  });

  it("shows the default-model entry when dispatch_editable is true", async () => {
    act(() => root.render(<Health fresh onToggleSidebar={() => {}} />));
    await flush();

    expect(await openManagement()).not.toBeNull();
  });
});

describe("HealthDispatchDialog save, reset, conflict and validation", () => {
  it("filters out external adapters, saves strict allowlisted payload, and resets with dispatch: null", async () => {
    const onClose = vi.fn();
    let currentTrack = makeHealthTrack({ dispatch_editable: true, revision: 3 });
    mockHub.handler = async (path, init) => {
      if (path === "/assistant/tracks/health" && init.method === "PUT") {
        const body = init.json as { revision: number; config_override: { dispatch: Record<string, string> | null } };
        currentTrack = makeHealthTrack({
          dispatch_editable: true,
          revision: body.revision + 1,
          config: { ...currentTrack.config, dispatch: body.config_override.dispatch },
        });
        return currentTrack;
      }
      if (path.includes("/launchers/claude/models")) return claudeModelsPayload;
      if (path.includes("/launchers/codex/models")) return codexModelsPayload;
      if (path.includes("/launchers")) return defaultLaunchersPayload;
      return {};
    };

    act(() => root.render(<HealthDispatchDialog open track={currentTrack} mid="mac-default" onClose={onClose} />));
    await flush(10);

    const providerSelect = document.body.querySelector<HTMLSelectElement>('[data-testid="health-dispatch-provider"]')!;
    const providerValues = [...providerSelect.options].map((o) => o.value);
    expect(providerValues).toContain("claude");
    expect(providerValues).toContain("codex");
    expect(providerValues).not.toContain(EXTERNAL_LAUNCHER_NAME);
    expect(providerValues).not.toContain("third-ext");
    expect(document.body.querySelector('[data-testid="health-dispatch-reset"]')).toBeNull();

    // Switch to codex -> model & effort populate for codex.
    await act(async () => {
      providerSelect.value = "codex";
      providerSelect.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await flush(10);

    const modelSelect = document.body.querySelector<HTMLSelectElement>('[data-testid="health-dispatch-model"]')!;
    await act(async () => {
      modelSelect.value = "gpt-5.4";
      modelSelect.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await flush();

    const effortSelect = document.body.querySelector<HTMLSelectElement>('[data-testid="health-dispatch-effort"]')!;
    await act(async () => {
      effortSelect.value = "high";
      effortSelect.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await flush();

    const saveBtn = document.body.querySelector<HTMLButtonElement>('[data-testid="health-dispatch-save"]')!;
    await act(async () => saveBtn.click());
    await flush();

    const putCall = mockHub.calls.find((c) => c.method === "PUT" && c.path === "/assistant/tracks/health")!;
    expect(putCall.json).toEqual({
      revision: 3,
      config_override: {
        dispatch: { launcher: "codex", model: "gpt-5.4", effort: "high" },
      },
    });
    expect(Object.keys(putCall.json as Record<string, unknown>).sort()).toEqual(["config_override", "revision"]);
    expect(onClose).toHaveBeenCalledTimes(1);

    // Reopen with saved dispatch and click Follow global default -> sends { dispatch: null }.
    mockHub.calls = [];
    act(() => root.render(<HealthDispatchDialog open={false} track={currentTrack} mid="mac-default" onClose={onClose} />));
    await flush();
    act(() => root.render(<HealthDispatchDialog open track={currentTrack} mid="mac-default" onClose={onClose} />));
    await flush(10);

    const resetBtn = document.body.querySelector<HTMLButtonElement>('[data-testid="health-dispatch-reset"]')!;
    expect(resetBtn).not.toBeNull();
    await act(async () => resetBtn.click());
    await flush();

    const resetCall = mockHub.calls.find((c) => c.method === "PUT" && c.path === "/assistant/tracks/health")!;
    expect(resetCall.json).toEqual({
      revision: 4,
      config_override: { dispatch: null },
    });
    expect(onClose).toHaveBeenCalledTimes(2);
  });

  it("refreshes tracks on 409 Conflict, shows stale notice, and retries cleanly with the updated revision", async () => {
    const onClose = vi.fn();
    let putAttempts = 0;
    const initial = makeHealthTrack({ dispatch_editable: true, revision: 2 });
    const latestFromHub = makeHealthTrack({
      dispatch_editable: true,
      revision: 5,
      config: { ...initial.config, dispatch: { launcher: "claude", model: "claude-sonnet-4-6" } },
    });
    mockHub.handler = async (path, init) => {
      if (path === "/assistant/tracks/health" && init.method === "PUT") {
        putAttempts++;
        if (putAttempts === 1) throw new ApiError(409, "revision conflict", { error: "revision conflict" });
        const body = init.json as { revision: number; config_override: { dispatch: Record<string, string> | null } };
        return makeHealthTrack({
          dispatch_editable: true,
          revision: body.revision + 1,
          config: { ...initial.config, dispatch: body.config_override.dispatch },
        });
      }
      if (path === "/assistant/tracks") return { tracks: [latestFromHub] };
      if (path.includes("/launchers/claude/models")) return claudeModelsPayload;
      if (path.includes("/launchers/codex/models")) return codexModelsPayload;
      if (path.includes("/launchers")) return defaultLaunchersPayload;
      return {};
    };

    act(() => root.render(<HealthDispatchDialog open track={initial} mid="mac-default" onClose={onClose} />));
    await flush(10);

    const saveBtn = document.body.querySelector<HTMLButtonElement>('[data-testid="health-dispatch-save"]')!;
    await act(async () => saveBtn.click());
    await flush(10);

    expect(onClose).not.toHaveBeenCalled();
    expect(document.body.querySelector('[data-testid="health-dispatch-note-stale"]')?.textContent).toBe(t("health.dispatch_stale"));
    // Form refreshed to the hub's latest model.
    expect(document.body.querySelector<HTMLSelectElement>('[data-testid="health-dispatch-model"]')?.value).toBe("claude-sonnet-4-6");

    // Second save uses the refreshed revision 5 and succeeds.
    await act(async () => saveBtn.click());
    await flush(10);

    const puts = mockHub.calls.filter((c) => c.method === "PUT" && c.path === "/assistant/tracks/health");
    expect(puts).toHaveLength(2);
    expect((puts[0].json as { revision: number }).revision).toBe(2);
    expect((puts[1].json as { revision: number }).revision).toBe(5);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("shows an error alert on 400 Bad Request and 403 Forbidden and keeps the dialog open", async () => {
    const onClose = vi.fn();
    let status: 400 | 403 = 400;
    mockHub.handler = async (path, init) => {
      if (path === "/assistant/tracks/health" && init.method === "PUT") {
        throw status === 400
          ? new ApiError(400, "invalid effort value", { error: "invalid effort value" })
          : new ApiError(403, "built-in health track only allows editing config_override.dispatch", { error: "built-in health track only allows editing config_override.dispatch" });
      }
      if (path.includes("/launchers/claude/models")) return claudeModelsPayload;
      if (path.includes("/launchers")) return defaultLaunchersPayload;
      return {};
    };

    act(() => root.render(<HealthDispatchDialog open track={makeHealthTrack({ dispatch_editable: true })} mid="mac-default" onClose={onClose} />));
    await flush(10);

    const saveBtn = document.body.querySelector<HTMLButtonElement>('[data-testid="health-dispatch-save"]')!;
    await act(async () => saveBtn.click());
    await flush();

    expect(onClose).not.toHaveBeenCalled();
    const alert400 = document.body.querySelector('[data-testid="health-dispatch-note-failed"]');
    expect(alert400?.getAttribute("role")).toBe("alert");
    expect(alert400?.textContent).toContain("invalid effort value");

    status = 403;
    await act(async () => saveBtn.click());
    await flush();

    expect(onClose).not.toHaveBeenCalled();
    const alert403 = document.body.querySelector('[data-testid="health-dispatch-note-failed"]');
    expect(alert403?.getAttribute("role")).toBe("alert");
    expect(alert403?.textContent).toContain("built-in health track only allows editing config_override.dispatch");
  });

  it("ignores stale model-list responses when switching launchers rapidly (ABA fencing)", async () => {
    const slowClaude = deferred<typeof claudeModelsPayload>();
    mockHub.handler = async (path) => {
      if (path.includes("/launchers/claude/models")) return slowClaude.promise;
      if (path.includes("/launchers/codex/models")) return codexModelsPayload;
      if (path.includes("/launchers")) return defaultLaunchersPayload;
      return {};
    };

    act(() => root.render(<HealthDispatchDialog open track={makeHealthTrack({ dispatch_editable: true })} mid="mac-default" onClose={() => {}} />));
    await flush(10);

    const providerSelect = document.body.querySelector<HTMLSelectElement>('[data-testid="health-dispatch-provider"]')!;
    await act(async () => {
      providerSelect.value = "codex";
      providerSelect.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await flush(10);

    // Resolve slow claude response after codex is already active: codex models must stay intact.
    slowClaude.resolve(claudeModelsPayload);
    await flush(10);

    const modelOptions = [...document.body.querySelector<HTMLSelectElement>('[data-testid="health-dispatch-model"]')!.options].map((o) => o.value);
    expect(modelOptions).toContain("gpt-5.4");
    expect(modelOptions).not.toContain("claude-opus-4-6");
  });

  it("buildHealthDispatchPayload drops runtime/channel when launcher is set and returns null when empty", () => {
    expect(buildHealthDispatchPayload({ launcher: "", runtime: "", channel: "", model: "", effort: "" })).toBeNull();
    expect(buildHealthDispatchPayload({ launcher: "codex", runtime: "claude", channel: "gw", model: "gpt-5.4", effort: "high" })).toEqual({
      launcher: "codex",
      model: "gpt-5.4",
      effort: "high",
    });
    expect(buildHealthDispatchPayload({ launcher: "", runtime: "claude", channel: "gw", model: "opus", effort: "" })).toEqual({
      runtime: "claude",
      channel: "gw",
      model: "opus",
    });
  });
});
