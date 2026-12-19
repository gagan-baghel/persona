// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { assistantEngineId, assistantSpecSwitchNeeded, assistantSwitchNeeded, conversationSwitchState, forgetSharedConversationStates, prepareConversationSwitch, SHARED_STATE_MS, sharedConversationSwitchState, submitConversationSwitch } from "./conversation-switch";
import type { Session } from "./types";

const session = { machine_id: "computer", session_id: "chat", launcher: "claude", agent: "claude", permission_mode: "acceptEdits" } as Session;
afterEach(() => vi.unstubAllGlobals());
it("requires staging for another adapter even when its engine kind matches", () => {
  expect(assistantSwitchNeeded(session, { name: "other-claude", source: "zshrc" }, "claude")).toBe(false);
  expect(assistantSwitchNeeded(session, { name: "codex", source: "path" }, "codex")).toBe(true);
  expect(assistantSwitchNeeded(session, { name: "hosted-claude", source: "runtime-one" }, "claude")).toBe(true);
  const runtime = { ...session, source_kind: "runtime", source_instance_id: "runtime-one" };
  expect(assistantSwitchNeeded(runtime, { name: "other", source: "runtime-two" }, "claude")).toBe(true);
  expect(assistantSwitchNeeded(runtime, { name: "other", source: "runtime-one" }, "claude")).toBe(false);
});
it("reads the epoch without writing, then retries the exact explicit operation", async () => {
  const calls: { url: string; method?: string; body?: unknown }[] = [];
  let fail = true;
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    calls.push({ url: String(input), method: init?.method, body: init?.body && JSON.parse(String(init.body)) });
    if (String(input).includes("/segments?")) return new Response(JSON.stringify({ enabled: true, epoch: 8 }), { headers: { "Content-Type": "application/json" } });
    if (fail) { fail = false; throw new TypeError("lost response"); }
    return new Response(JSON.stringify({ phase: "preparing" }), { headers: { "Content-Type": "application/json" } });
  }));
  const request = await prepareConversationSwitch(session, { launcher: "codex", model: "example-model", effort: "high" });
  expect(calls).toHaveLength(1);
  expect(request.expected_epoch).toBe(8);
  expect(request.permission_mode).toBe("acceptEdits");
  await expect(submitConversationSwitch(session, request)).rejects.toThrow();
  await submitConversationSwitch(session, request);
  expect(calls[1].body).toEqual(calls[2].body);
  expect(calls[1].body).toEqual({ operation_id: request.operation_id, expected_epoch: 8, source_machine_id: "computer", machine_id: "computer",
    launcher: "codex", model: "example-model", effort: "high", permission_mode: "acceptEdits" });
  expect(calls.some((c) => c.url.endsWith("/model"))).toBe(false);
});
it("prepares a v4 UUID operation_id when crypto.randomUUID is unavailable (plain HTTP)", async () => {
  const real = globalThis.crypto;
  vi.stubGlobal("crypto", { getRandomValues: (a: Uint8Array) => real.getRandomValues(a) });
  vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ enabled: true, epoch: 3 }), { headers: { "Content-Type": "application/json" } })));
  const request = await prepareConversationSwitch(session, { launcher: "agy" });
  expect(request.operation_id).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
  expect(request.expected_epoch).toBe(3);
  expect(request.launcher).toBe("agy");
});
// The hub decodes the switch strictly (DisallowUnknownFields): exactly its contract's keys reach the body, the four
// dimensions included, and nothing else a pick or session object happens to carry.
const SWITCH_KEYS = ["channel", "effort", "expected_epoch", "launcher", "machine_id", "model", "operation_id", "permission_mode", "runtime", "source_machine_id"];
it("posts only the contract's keys, whatever else the pick carries", async () => {
  const bodies: Record<string, unknown>[] = [];
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    if (init?.body) bodies.push(JSON.parse(String(init.body)));
    if (String(input).includes("/segments?")) return new Response(JSON.stringify({ enabled: true, epoch: 5 }), { headers: { "Content-Type": "application/json" } });
    return new Response(JSON.stringify({ phase: "preparing" }), { headers: { "Content-Type": "application/json" } });
  }));
  const pick = { launcher: "codex", model: "example-model", effort: "high", runtime: "codex", channel: "example-channel",
    label: "Example", source: "path", spec: { runtime: "codex" }, extra: true } as unknown as Parameters<typeof prepareConversationSwitch>[1];
  await submitConversationSwitch(session, await prepareConversationSwitch(session, pick));
  expect(Object.keys(bodies[0]).sort()).toEqual(SWITCH_KEYS);
  expect(bodies[0]).toMatchObject({ runtime: "codex", channel: "example-channel", launcher: "codex" });
  // A bare launcher pick sends only the required keys and the session's mode; no empty optional fields.
  await submitConversationSwitch(session, await prepareConversationSwitch(session, { launcher: "agy" }));
  expect(Object.keys(bodies[1]).sort()).toEqual(["expected_epoch", "launcher", "machine_id", "operation_id", "permission_mode", "source_machine_id"]);
});

it("normalizes runtime aliases and detects cross-engine spec picks even when launcher is empty", () => {
  expect(assistantEngineId("antigravity")).toBe("agy");
  expect(assistantEngineId("Antigravity CLI")).toBe("agy");
  expect(assistantEngineId("google-antigravity")).toBe("agy");
  expect(assistantEngineId("claude-code")).toBe("claude");
  expect(assistantEngineId("codex-cli")).toBe("codex");
  expect(assistantEngineId("deepseek-harness")).toBe("dsh");
  expect(assistantEngineId("trae-cli")).toBe(assistantEngineId("traex"));

  const agy = {
    ...session,
    launcher: "agy",
    agent: "agy",
    source_kind: "runtime",
    source_instance_id: "agy",
  } as Session;
  const agyNameless = { ...agy, launcher: undefined } as Session;
  expect(assistantSwitchNeeded(agyNameless, { name: "agy", source: "agy", agent: "antigravity" }, "antigravity")).toBe(false);
  expect(assistantSwitchNeeded(agy, { name: "claude", source: "builtin", agent: "claude" }, "claude")).toBe(true);

  // The local companion verifies the session before committing the pick.
  const agyWrapper = { ...agy, launcher: "agy-acct-a" } as Session;
  expect(assistantSwitchNeeded(agyWrapper, { name: "agy-acct-a", source: "path", agent: "agy" }, "agy")).toBe(false);
  expect(assistantSwitchNeeded(agyWrapper, { name: "agy-acct-b", source: "path", agent: "agy" }, "agy")).toBe(false);
  expect(assistantSwitchNeeded(agyWrapper, { name: "agy", source: "agy", agent: "agy" }, "agy")).toBe(false);
  expect(assistantSwitchNeeded(agy, { name: "agy-acct-a", source: "path", agent: "agy" }, "agy")).toBe(false);

  expect(assistantSwitchNeeded(agyWrapper, { name: "managed", source: "persona" }, "agy")).toBe(false);
  expect(assistantSwitchNeeded(agyWrapper, { name: "agy@work", source: "agy" }, "agy")).toBe(true);
  expect(assistantSwitchNeeded(agyWrapper, { name: "other", source: "remote" }, "agy")).toBe(true);
  expect(assistantSpecSwitchNeeded(agy, { launcher: "", runtime: "agy", channel: "shell:work" })).toBe(false);

  // Model-First recommended row (`pickOfSpec` leaves launcher "") and synthetic passthrough spec both require POST /switch on agy.
  expect(assistantSpecSwitchNeeded(agy, { launcher: "", runtime: "claude", channel: "native:claude" }, { name: "claude", source: "builtin", agent: "claude" }, "claude")).toBe(true);
  expect(assistantSpecSwitchNeeded(agy, { launcher: "", runtime: "claude", channel: "gw" }, undefined, "claude")).toBe(true);
  expect(assistantSpecSwitchNeeded(agy, { launcher: "", runtime: "codex", channel: "native:codex" })).toBe(true);

  // Same-engine native session keeps in-place PUT /model for managed/native specs, while a runtime session must stage a switch.
  expect(assistantSpecSwitchNeeded(session, { launcher: "", runtime: "claude", channel: "gw" }, undefined, "claude")).toBe(false);
  const runtimeClaude = { ...session, launcher: "hosted-claude", source_kind: "runtime", source_instance_id: "runtime-one" } as Session;
  expect(assistantSpecSwitchNeeded(runtimeClaude, { launcher: "", runtime: "claude", channel: "gw" }, undefined, "claude")).toBe(true);
});

it("supports an explicit targetMachineId while defaulting to session.machine_id", async () => {
  vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ enabled: true, epoch: 6 }), { headers: { "Content-Type": "application/json" } })));
  const same = await prepareConversationSwitch(session, { launcher: "claude" });
  expect(same.source_machine_id).toBe("computer");
  expect(same.machine_id).toBe("computer");

  const moved = await prepareConversationSwitch(session, { launcher: "claude" }, "second-computer");
  expect(moved.source_machine_id).toBe("computer");
  expect(moved.machine_id).toBe("second-computer");
});

it("shares one state read among the readers that show it, per manager and history and for SHARED_STATE_MS", async () => {
  forgetSharedConversationStates();
  vi.useFakeTimers();
  const reads: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
    reads.push(String(input));
    return new Response(JSON.stringify({ enabled: true, epoch: reads.length }), { headers: { "Content-Type": "application/json" } });
  }));
  try {
    const signal = () => new AbortController().signal;
    const [a, b] = await Promise.all([sharedConversationSwitchState(session, "h1", signal()), sharedConversationSwitchState(session, "h1", signal())]);
    expect([a.epoch, b.epoch, reads.length]).toEqual([1, 1, 1]);
    expect((await sharedConversationSwitchState(session, "h1", signal())).epoch).toBe(1); // after the answer, still shared
    expect((await sharedConversationSwitchState(session, "h2", signal())).epoch).toBe(2); // another history
    expect((await sharedConversationSwitchState(session, "h1", signal(), "work")).epoch).toBe(3); // another manager
    expect((await conversationSwitchState(session, signal())).epoch).toBe(4); // a switch reads fresh
    vi.advanceTimersByTime(SHARED_STATE_MS + 1);
    expect((await sharedConversationSwitchState(session, "h1", signal())).epoch).toBe(5);
    expect(reads).toHaveLength(5);
  } finally {
    vi.useRealTimers();
  }
});

it("lets one reader go without cancelling the read the others wait for, and keeps no failed read", async () => {
  forgetSharedConversationStates();
  let answer!: (r: Response) => void;
  let reads = 0;
  vi.stubGlobal("fetch", vi.fn(() => {
    reads++;
    return reads === 1 ? new Promise<Response>((resolve) => { answer = resolve; }) : Promise.resolve(new Response("{}", { status: 503 }));
  }));
  const leaving = new AbortController();
  const gone = sharedConversationSwitchState(session, "h1", leaving.signal);
  const staying = sharedConversationSwitchState(session, "h1", new AbortController().signal);
  leaving.abort();
  await expect(gone).rejects.toBeDefined();
  answer(new Response(JSON.stringify({ enabled: true, epoch: 7 }), { headers: { "Content-Type": "application/json" } }));
  expect((await staying).epoch).toBe(7);
  forgetSharedConversationStates();
  await expect(sharedConversationSwitchState(session, "h1", new AbortController().signal)).rejects.toBeDefined();
  await expect(sharedConversationSwitchState(session, "h1", new AbortController().signal)).rejects.toBeDefined();
  expect(reads).toBe(3); // the failed read was not kept
});
