// @vitest-environment jsdom
// The main chat not started yet: its first message starts it on the new chat's own pick (start-conversation.ts). A model
// step the hub judged on Main chat's configured launcher says nothing of that start, so it must not hold the send that
// would run the pick: otherwise a broken default leaves no way to start the main chat on any other launcher.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { dropPick, NEW_CONVERSATION, pickLauncher } from "../../lib/assistant-chat";
import { loadPages } from "../../lib/lazy-page";
import { resetReadiness, type Readiness } from "../../lib/readiness";
import { getState, reset } from "../../lib/store";
import type { AssistantInfo } from "../../lib/types";
import { useReadinessGate, type ReadinessGate } from "./Readiness";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
beforeAll(() => loadPages(), 60_000);

const readiness: Readiness = {
  version: 1, mode: "setup", ready: false, next: "model", machine: { id: "mac", name: "Mac" }, launcher: "agy-c", dismissed: false,
  checked_at: "2026-12-18T09:00:00Z",
  steps: [
    { id: "computer", state: "ok" }, { id: "claude", state: "ok" },
    { id: "model", state: "problem", code: "model_route", launcher: "agy-c", title: "This model isn't available", action: { id: "connect_model" }, alt_actions: [{ id: "test_assistant" }] },
    { id: "first_message", state: "todo" },
  ],
};

let gate: ReadinessGate | null = null;
function Holder() {
  gate = useReadinessGate();
  return null;
}

let host: HTMLDivElement;
let root: Root;
function mount(main?: string) {
  Object.assign(getState(), {
    features: ["assistant_readiness", "assistant_model_pick"],
    assistant: { machine_id: "mac", main, conversations: [] } as unknown as AssistantInfo,
    sessions: { mac: [] },
  });
  resetReadiness(readiness);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root.render(<Holder />));
}
beforeEach(() => {
  vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify(readiness), { status: 200, headers: { "Content-Type": "application/json" } })));
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  dropPick(NEW_CONVERSATION);
  resetReadiness();
  reset();
  vi.unstubAllGlobals();
});

describe("the main chat not started yet", () => {
  it("is held by its configured launcher's model step while nothing else is picked", () => {
    mount();
    expect(gate!.step?.id).toBe("model");
    expect(gate!.blocked).toBeDefined();
  });

  it("is held when the pick is the same launcher", () => {
    mount();
    act(() => pickLauncher(NEW_CONVERSATION, "launcher.agy-c"));
    expect(gate!.step?.id).toBe("model");
    expect(gate!.blocked).toBeDefined();
  });

  it("lets the first message go once another launcher is picked for it", () => {
    mount();
    act(() => pickLauncher(NEW_CONVERSATION, "claude"));
    expect(gate!.step).toBeNull();
    expect(gate!.blocked).toBeUndefined();
    act(() => dropPick(NEW_CONVERSATION));
    expect(gate!.step?.id).toBe("model");
  });

  it("leaves a started main chat to its kept pick and Try it", () => {
    mount("m1");
    act(() => pickLauncher(NEW_CONVERSATION, "claude"));
    expect(gate!.step?.id).toBe("model");
    expect(gate!.blocked).toBeDefined();
  });
});
