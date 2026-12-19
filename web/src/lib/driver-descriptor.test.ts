import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "./api";
import { agentId, agentName, markId } from "./agent-kind";
import { codexThreadOf, waitsForFirstMessage } from "./codex-waiting";
import { canClearTerminalSession, isAgyCompanion, paneClaude, SESSION_CLEAR_FEATURE } from "./composer-commands";
import {
  BUILTIN_DRIVER_DESCRIPTORS,
  driverDisplayName,
  driverEffortLevels,
  driverPermissionModes,
  driverSupportsNativeAsyncQuestion,
  filterKnownEffortLevels,
  filterKnownPermissionModes,
  foldDriverAlias,
  isSafeBrandAccent,
  isSafeDriverIconPath,
  parseDriverEffortLevel,
  parseDriverFamily,
  parseDriverPermissionMode,
  parseDriverProtocol,
  parseDriverTakeoverKind,
  resolveDriver,
  resolveTakeover,
} from "./driver-descriptor";
import {
  driverStoreVersion,
  fetchMachineDrivers,
  ingestDriverList,
  ingestLauncherDrivers,
  listActiveDrivers,
  lookupDriver,
  resetDriverStore,
  subscribeDrivers,
} from "./driver-store";
import { interactionCanAnswer, isNativeAsyncQuestion } from "./format";
import { bypassRestarts, modeConfirmation, modeMenuItems } from "./header-mode";
import { effortChoices, effortRule, launcherAgent, takesTypedModel } from "./launcher-models";
import { launchableHere } from "./node-actions";
import { providerIdNote, providerLabel, providerTitle } from "./provider-names";
import { evaluateRewindEdit } from "./rewind-edit";
import { effortOptions, hasModes, switchableModes } from "./session-actions";
import type { DriverDescriptorWire, Launcher, Session } from "./types";

const FUTURE_DRIVER: DriverDescriptorWire = {
  version: 2,
  family: "future-driver",
  protocol: "runtime-sock",
  ext_id: "acme/future",
  display_name: "Future Agent",
  aliases: ["future", "future-cli"],
  icon: { kind: "builtin", key: "future" },
  brand: { accent: "#2563eb", glyph: "F" },
  permission_modes: ["default", "plan", "future-mode"],
  chat_permission_modes: ["acceptEdits", "future-chat-mode"],
  effort_levels: ["low", "high", "future-effort"],
  default_effort: "future-effort",
  uses: { interactive_session: true, model_invocation: true, terminal_pane: true },
  dispatch: { companion: true },
  runtime: { managed: true },
  behaviors: { first_message_direct_start: true, run_here: true, rewind: true },
  takeover: { supported: true, kind: "driver" },
};

const session = (over: Partial<Session> = {}): Session =>
  ({ machine_id: "m1", session_id: "s1", title: "Work", cwd: "/repo", status: "idle", state: "idle", pane_id: "p1", ...over }) as Session;

afterEach(() => {
  resetDriverStore();
  vi.restoreAllMocks();
});

describe("closed enum parsers and security validators", () => {
  it("recognizes the closed core vocabularies and collapses unknown tokens to empty", () => {
    expect(["claude", "codex", "agy", "traex"].map(parseDriverFamily)).toEqual(["claude", "codex", "agy", "traex"]);
    expect(["", "future-driver", "acme/foo", undefined].map(parseDriverFamily)).toEqual(["", "", "", ""]);

    expect(["cli", "app-server", "acp"].map(parseDriverProtocol)).toEqual(["cli", "app-server", "acp"]);
    expect(["runtime-sock", "", undefined].map(parseDriverProtocol)).toEqual(["", "", ""]);

    expect(filterKnownPermissionModes(["default", "plan", "future-mode", "plan", "bypassPermissions"]))
      .toEqual(["default", "plan", "bypassPermissions"]);
    expect(filterKnownEffortLevels(["minimal", "low", "future-effort", "ultra", "low"]))
      .toEqual(["minimal", "low", "ultra"]);
    expect(parseDriverPermissionMode("future-mode")).toBe("");
    expect(parseDriverEffortLevel("future-effort")).toBe("");

    expect(["claude", "codex", "driver"].map(parseDriverTakeoverKind)).toEqual(["claude", "codex", "driver"]);
    expect(parseDriverTakeoverKind("future-takeover")).toBe("");
  });

  it("validates brand accents and icon paths fail-closed", () => {
    expect(isSafeBrandAccent("var(--brand-trae)")).toBe("var(--brand-trae)");
    expect(isSafeBrandAccent("#2563eb")).toBe("#2563eb");
    expect(isSafeBrandAccent("#fff")).toBe("#fff");
    expect(isSafeBrandAccent("red; background:url(javascript:alert(1))")).toBeUndefined();
    expect(isSafeBrandAccent("url(https://evil.example)")).toBeUndefined();

    expect(isSafeDriverIconPath("extension", "/api/v1/extensions/acme/assets/icon.svg")).toBe("/api/v1/extensions/acme/assets/icon.svg");
    expect(isSafeDriverIconPath("extension", "/api/../secret")).toBeUndefined();
    expect(isSafeDriverIconPath("extension", "//evil.example/a.svg")).toBeUndefined();
    expect(isSafeDriverIconPath("extension", "javascript:alert(1)")).toBeUndefined();
    expect(isSafeDriverIconPath("url", "https://cdn.example.com/icon.svg")).toBe("https://cdn.example.com/icon.svg");
    expect(isSafeDriverIconPath("url", "http://cdn.example.com/icon.svg")).toBeUndefined();
    expect(isSafeDriverIconPath("url", "https://user:pw@cdn.example.com/icon.svg")).toBeUndefined();
  });
});

describe("built-in descriptor table alignment with server/internal/agentexec/builtin/descriptors.go", () => {
  it("matches claude, codex, agy and traex presentation, vocabulary, uses, dispatch, runtime, behaviors and takeover", () => {
    const claude = resolveDriver("claude");
    expect(claude.fromDescriptor).toBe(false);
    expect(claude.knownFamily).toBe("claude");
    expect(claude.protocol).toBe("cli");
    expect(claude.displayName).toBe("Claude Code");
    expect(claude.permissionModes).toEqual(["default", "acceptEdits", "plan", "auto", "bypassPermissions"]);
    expect(claude.effortLevels).toEqual(["low", "medium", "high", "xhigh", "max"]);
    expect(claude.allowAutoEffort).toBe(true);
    expect(claude.behaviors.runHere).toBe(true);
    expect(claude.takeover).toEqual({ supported: true, kind: "claude" });

    const codex = resolveDriver("codex-cli");
    expect(codex.knownFamily).toBe("codex");
    expect(codex.protocol).toBe("app-server");
    expect(codex.displayName).toBe("Codex");
    expect(codex.effortLevels).toEqual(["minimal", "low", "medium", "high", "xhigh", "max", "ultra"]);
    expect(codex.behaviors.firstMessageDirectStart).toBe(true);
    expect(codex.behaviors.runHere).toBe(true);
    expect(codex.takeover).toEqual({ supported: true, kind: "codex" });

    const agy = resolveDriver("antigravity");
    expect(agy.knownFamily).toBe("agy");
    expect(agy.protocol).toBe("acp");
    expect(agy.displayName).toBe("Antigravity");
    expect(agy.allowAutoEffort).toBe(false);
    expect(agy.inboxPermissionModes).toEqual(["default", "acceptEdits", "bypassPermissions"]);
    expect(agy.dispatch.companion).toBe(true);
    expect(agy.dispatch.needsAssistantBackend).toBe(true);
    expect(agy.takeover).toEqual({ supported: false, kind: "" });

    const traex = resolveDriver("trae_cli");
    expect(traex.knownFamily).toBe("traex");
    expect(traex.protocol).toBe("cli");
    expect(traex.displayName).toBe("TRAE CLI");
    expect(traex.permissionModes).toEqual([]);
    expect(traex.refusesStartPermissionModes).toBe(true);
    expect(traex.chatPermissionModes).toEqual(["default", "acceptEdits", "plan", "auto", "bypassPermissions"]);
    expect(traex.effortLevels).toEqual(["minimal", "low", "medium", "high", "xhigh", "max", "ultra"]);
    expect(traex.allowAutoEffort).toBe(false);
    expect(traex.uses.modelInvocation).toBe(false);
    expect(traex.behaviors.modelRun).toBe(false);
    expect(traex.dispatch.chatModes).toBe(true);
  });
});

describe("resolveDriver and driver-store three states (descriptor / fallback / unknown)", () => {
  it("stays 100% no-op on old hub launchers without driver field and falls back to static table", () => {
    const before = driverStoreVersion();
    ingestLauncherDrivers("m1", [
      { name: "claude", agent: "claude" },
      { name: "codex", agent: "codex" },
    ]);
    expect(driverStoreVersion()).toBe(before);
    expect(listActiveDrivers("m1")).toEqual([]);
    expect(lookupDriver("claude", "m1")).toBeUndefined();
    expect(resolveDriver("").knownFamily).toBe("claude");
    expect(resolveDriver({ name: "amp", agent: "amp" })).toMatchObject({
      family: "amp",
      knownFamily: "",
      fromDescriptor: false,
      icon: { kind: "letter" },
    });
  });

  it("caches descriptors from launchers.list and drivers.list, folding aliases and degrading unknown enums", () => {
    let notified = 0;
    const unsub = subscribeDrivers(() => notified++);
    ingestLauncherDrivers("m1", [
      { name: "future-work", agent: "future-driver", driver: FUTURE_DRIVER },
    ]);
    expect(notified).toBe(1);
    expect(lookupDriver("future-cli", "m1")).toBe(FUTURE_DRIVER);
    expect(lookupDriver("future-work", "m1")).toBe(FUTURE_DRIVER);
    expect(lookupDriver("acme/future")).toBe(FUTURE_DRIVER);
    expect(listActiveDrivers("m1")).toEqual([FUTURE_DRIVER]);

    const resolved = resolveDriver({ machine_id: "m1", agent: "future-cli" });
    expect(resolved.fromDescriptor).toBe(true);
    expect(resolved.family).toBe("future-driver");
    expect(resolved.knownFamily).toBe("");
    expect(resolved.protocol).toBe("");
    expect(resolved.displayName).toBe("Future Agent");
    expect(resolved.permissionModes).toEqual(["default", "plan"]);
    expect(resolved.chatPermissionModes).toEqual(["acceptEdits"]);
    expect(resolved.effortLevels).toEqual(["low", "high"]);
    expect(resolved.defaultEffort).toBe("");
    expect(resolved.takeover).toEqual({ supported: true, kind: "driver" });

    expect(foldDriverAlias("future-cli")).toBe("future-driver");
    expect(agentId("future-cli")).toBe("future-driver");
    expect(agentName("future-cli")).toBe("Future Agent");
    expect(driverDisplayName("future-cli")).toBe("Future Agent");
    expect(driverPermissionModes("future-cli", "start")).toEqual(["default", "plan"]);
    expect(driverPermissionModes("future-cli", "chat")).toEqual(["acceptEdits"]);
    expect(driverEffortLevels("future-cli")).toEqual(["low", "high"]);
    expect(markId("future-cli")).toBe("future-driver");

    // drivers.list replaces machine-scoped set
    ingestDriverList("m1", [BUILTIN_DRIVER_DESCRIPTORS.traex]);
    expect(listActiveDrivers("m1")).toEqual([BUILTIN_DRIVER_DESCRIPTORS.traex]);
    unsub();
  });

  it("handles older hub 404 cleanly in fetchMachineDrivers", async () => {
    vi.stubGlobal("localStorage", { getItem: () => "tok" });
    vi.stubGlobal("fetch", vi.fn().mockResolvedValueOnce({ ok: false, status: 404, text: async () => "not found" }));
    expect(await fetchMachineDrivers("m-old")).toEqual([]);

    vi.stubGlobal("fetch", vi.fn().mockResolvedValueOnce({
      ok: true,
      status: 200,
      text: async () => JSON.stringify({ drivers: [FUTURE_DRIVER] }),
    }));
    expect(await fetchMachineDrivers("m-new")).toEqual([FUTURE_DRIVER]);
    expect(lookupDriver("future-driver", "m-new")).toEqual(FUTURE_DRIVER);

    vi.stubGlobal("fetch", vi.fn().mockResolvedValueOnce({
      ok: false,
      status: 500,
      text: async () => JSON.stringify({ error: "boom" }),
    }));
    await expect(fetchMachineDrivers("m-err")).rejects.toBeInstanceOf(ApiError);
  });
});

describe("unified resolveTakeover", () => {
  it("resolves claude_takeover, takeover + takeover_kind, descriptor takeover, and legacy fallbacks", () => {
    expect(resolveTakeover(session({ agent: "claude", capabilities: { claude_takeover: { running: true, can_resume: true } } })))
      .toEqual({ supported: true, kind: "claude", running: true, canResume: true, reason: undefined, source: "capability" });

    expect(resolveTakeover(session({ capabilities: { takeover: { running: false, can_resume: true } } })))
      .toEqual({ supported: true, kind: "codex", running: false, canResume: true, reason: undefined, source: "capability" });

    expect(resolveTakeover(session({ agent: "future-driver", driver: FUTURE_DRIVER, capabilities: { takeover: { running: true, can_resume: true } } })))
      .toEqual({ supported: true, kind: "driver", running: true, canResume: true, reason: undefined, source: "capability" });

    expect(resolveTakeover(session({ agent: "custom", capabilities: { takeover: { running: false, can_resume: true }, takeover_kind: "claude" } })))
      .toEqual({ supported: true, kind: "claude", running: false, canResume: true, reason: undefined, source: "capability" });

    expect(resolveTakeover(session({ agent: "agy", driver: BUILTIN_DRIVER_DESCRIPTORS.agy })))
      .toEqual({ supported: false, kind: "", running: false, canResume: false, source: "none" });
  });
});

describe("B-cluster convergence with descriptor vs legacy fallback", () => {
  it("provider-names prefers descriptor display_name for unknown drivers and preserves custom names", () => {
    const launcher: Launcher = { name: "future", driver: FUTURE_DRIVER };
    expect(providerTitle(launcher)).toBe("Future Agent");
    expect(providerIdNote(launcher)).toBe("");
    expect(providerLabel({ ...launcher, display_name: "Future Agent" })).toBe("Future Agent");
    expect(providerLabel({ ...launcher, display_name: "Team Future" })).toBe("Team Future (future)");
  });

  it("session-actions and header-mode honor descriptor companion, permission modes and efforts", () => {
    const futureSession = session({ agent: "future-driver", source_kind: "runtime", driver: FUTURE_DRIVER });
    expect(hasModes(futureSession)).toBe(true);
    expect(switchableModes(false, "future-driver", false, FUTURE_DRIVER).map((m) => m.id)).toEqual(["acceptEdits"]);
    expect(effortOptions(futureSession).map((e) => e.id)).toEqual(["low", "high"]);
    expect(bypassRestarts(futureSession)).toBe(false);
    expect(modeConfirmation(futureSession, "bypassPermissions")).toBeNull();
    expect(modeMenuItems(futureSession, () => {}).map((r) => r.key)).toEqual(["acceptEdits"]);
  });

  it("launcher-models consumes descriptor managed flag, effort levels and launcher family", () => {
    expect(takesTypedModel("future-driver", { driver: FUTURE_DRIVER })).toBe(true);
    expect(takesTypedModel("future-driver")).toBe(false);
    expect(takesTypedModel("traex", { driver: { ...BUILTIN_DRIVER_DESCRIPTORS.traex, runtime: { managed: false } } })).toBe(false);
    expect(effortRule("future-driver", { driver: FUTURE_DRIVER })).toBe("listed");
    expect(effortRule("future-driver")).toBe("none");
    expect(effortChoices({ agent: "future-driver", models: [{ id: "m", name: "M", default: true, efforts: ["low", "medium", "high"] }] }, "", {}, "listed", FUTURE_DRIVER))
      .toEqual(["low", "high"]);
    expect(launcherAgent("f1", [{ name: "f1", driver: FUTURE_DRIVER }])).toBe("future-driver");
  });

  it("node-actions launchableHere honors explicit run_here and the legacy Claude rule, never a family descriptor flag", () => {
    // A family descriptor's behaviors.run_here cannot add a launcher the computer did not declare per launcher:
    // a runtime-only entry starts through runtimeStart, not the shell panes.agent path (review P2, #33387).
    expect(launchableHere({ name: "f1", agent: "future-driver", driver: FUTURE_DRIVER })).toBe(false);
    expect(launchableHere({ name: "f1", agent: "future-driver", run_here: false, driver: FUTURE_DRIVER })).toBe(false);
    expect(launchableHere({ name: "f1", agent: "future-driver", run_here: true, driver: FUTURE_DRIVER })).toBe(true);
    expect(launchableHere({ name: "codex-work", agent: "codex", agent_type: "codex", driver: BUILTIN_DRIVER_DESCRIPTORS.codex })).toBe(false);
    expect(launchableHere({ name: "agy", agent: "agy", driver: BUILTIN_DRIVER_DESCRIPTORS.agy })).toBe(false);
    expect(launchableHere({ name: "claude-desktop", source: "claude_desktop", driver: BUILTIN_DRIVER_DESCRIPTORS.claude })).toBe(false);
  });

  it("composer-commands supports descriptor terminal clear and companion compact", () => {
    const ready = { online: true, session_clear: "supported" as const };
    const futurePane = session({ agent: "future-driver", driver: FUTURE_DRIVER });
    expect(canClearTerminalSession(futurePane, [SESSION_CLEAR_FEATURE], ready)).toBe(true);
    expect(canClearTerminalSession(session({ agent: "future-driver" }), [SESSION_CLEAR_FEATURE], ready)).toBe(false);
    expect(canClearTerminalSession(session({ agent: "traex", driver: BUILTIN_DRIVER_DESCRIPTORS.traex }), [SESSION_CLEAR_FEATURE], ready)).toBe(false);
    expect(paneClaude(session({ agent: "claude-code", driver: BUILTIN_DRIVER_DESCRIPTORS.claude }))).toBe(true);
    expect(isAgyCompanion(session({ agent: "future-driver", source_kind: "runtime", driver: FUTURE_DRIVER, capabilities: { send: true } }))).toBe(true);
  });

  it("rewind-edit honors descriptor behaviors.rewind when capabilities.rewind is absent", () => {
    const baseItem = { id: "u1", role: "user", kind: "text", text: "hi" };
    const withDesc = evaluateRewindEdit({
      viewer_role: "full",
      session: { session_id: "s1", assistant: false, agent: "future-driver", state: "idle", driver: FUTURE_DRIVER },
      item: baseItem,
    });
    expect(withDesc.can_rewind).toBe(true);

    const withoutDesc = evaluateRewindEdit({
      viewer_role: "full",
      session: { session_id: "s1", assistant: false, agent: "future-driver", state: "idle" },
      item: baseItem,
    });
    expect(withoutDesc.can_rewind).toBe(false);
    expect(withoutDesc.block_reason).toBe("unsupported");
  });

  it("codex-waiting and format native async question honor descriptor capabilities", () => {
    const waiting = session({ agent: "future-driver", awaiting_first_message: true, driver: FUTURE_DRIVER });
    const started = session({ session_id: "s2", agent: "future-driver", driver: FUTURE_DRIVER });
    expect(waitsForFirstMessage(waiting)).toBe(true);
    expect(waitsForFirstMessage(session({ agent: "future-driver", awaiting_first_message: true }))).toBe(false);
    expect(codexThreadOf([started], waiting)).toBe(started);

    const traexSession = session({
      agent: "traex",
      driver: BUILTIN_DRIVER_DESCRIPTORS.traex,
      capabilities: { send: true, answer_questions: true },
    });
    const ix = {
      machine_id: "m1",
      session_id: "s1",
      kind: "question" as const,
      agent: "traex",
      tool_name: "request_user_input_async",
      questions: [{ question: "Proceed?" }],
    };
    expect(driverSupportsNativeAsyncQuestion("traex", traexSession)).toBe(true);
    expect(isNativeAsyncQuestion(ix, traexSession)).toBe(true);
    expect(interactionCanAnswer(ix, traexSession)).toBe(true);
    // Without descriptor or native_async_question capability, traex stays false (legacy codex-only)
    expect(interactionCanAnswer(ix, session({ agent: "traex", capabilities: { send: true, answer_questions: true } }))).toBe(false);
    // Explicit session capability overrides
    expect(interactionCanAnswer(ix, session({ agent: "traex", capabilities: { send: true, answer_questions: true, native_async_question: true } }))).toBe(true);
  });
});
