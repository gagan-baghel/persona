// @vitest-environment jsdom
// "Try it" (#1892): the probe's read waits past the hub's own limit for it, and a try that gets no answer says so on the
// card instead of ending silently, without an earlier try's result standing in for it.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { HubTimeoutError, pastHub, READ_TIMEOUT_MS, setToken } from "../../lib/api";
import { chooseManager, MANAGER_HEADER, resetManagerChoice } from "../../lib/manager-choice";
import { PROBE_HUB_MS, refreshReadiness, resetReadiness, useReadiness, type Readiness, type ReadinessStep } from "../../lib/readiness";
import { getState } from "../../lib/store";
import type { ReadinessGate } from "./Readiness";
// the card itself (Readiness.tsx draws it through a lazy chunk, #20767)
import { ReadinessCard } from "./ReadinessCards";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// A hub that never answers: the request ends only when its signal aborts.
function hang(_url: string, init?: RequestInit): Promise<Response> {
  return new Promise((_resolve, reject) => {
    init?.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")), { once: true });
  });
}

const step: ReadinessStep = { id: "model", state: "problem", code: "auth_failed", title: "Fix the key", action: { id: "test_assistant" } };
const readiness = (probe?: Readiness["probe"]): Readiness => ({
  version: 1, mode: "setup", ready: false, next: "model", machine: null, launcher: "claude", steps: [step], dismissed: false,
  checked_at: "2026-11-09T09:00:00Z", ...(probe ? { probe } : {}),
});

let seen: { readiness: Readiness | null; probing: boolean; probeError: string; pending: boolean } = { readiness: null, probing: false, probeError: "", pending: false };
function Probe() {
  const r = useReadiness();
  seen = { readiness: r.readiness, probing: r.probing, probeError: r.probeError, pending: r.pending };
  return null;
}

describe("Try it's read", () => {
  let host: HTMLDivElement;
  let root: Root;
  beforeEach(() => {
    vi.useFakeTimers();
    Object.assign(getState(), { features: ["assistant_readiness"] });
    host = document.createElement("div");
    root = createRoot(host);
  });
  afterEach(() => {
    act(() => root.unmount());
    vi.useRealTimers();
    vi.unstubAllGlobals();
    resetManagerChoice();
    setToken("");
    resetReadiness();
  });

  it("waits past the hub's own limit, then says the try got no answer", async () => {
    // the hub's 20 s to work out the turn, its 170 s bound on the check and the 12 s self-check after it
    expect(PROBE_HUB_MS).toBeGreaterThanOrEqual(202_000);
    vi.stubGlobal("fetch", vi.fn(hang));
    resetReadiness(readiness({ ok: true, answer: "an earlier try" }));
    act(() => root.render(<Probe />));
    let done = false;
    act(() => void refreshReadiness({ probe: true }).then(() => (done = true)));
    expect({ probing: seen.probing, probeError: seen.probeError }).toEqual({ probing: true, probeError: "" });
    // past a plain read's limit the try is still waiting for the hub
    await act(() => vi.advanceTimersByTimeAsync(READ_TIMEOUT_MS + 1));
    expect(done).toBe(false);
    expect(seen.probing).toBe(true);
    await act(() => vi.advanceTimersByTimeAsync(pastHub(PROBE_HUB_MS) - READ_TIMEOUT_MS));
    expect(done).toBe(true);
    expect({ probing: seen.probing, probeError: seen.probeError }).toEqual({ probing: false, probeError: new HubTimeoutError().message });
  });

  it("clears a failed try's words when the next answer lands", async () => {
    vi.stubGlobal("fetch", vi.fn(() => Promise.reject(new TypeError("Failed to fetch"))));
    resetReadiness(readiness());
    act(() => root.render(<Probe />));
    await act(() => refreshReadiness({ probe: true }));
    expect(seen.probeError).not.toBe("");
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify(readiness({ ok: true, answer: "hi" })), { status: 200, headers: { "Content-Type": "application/json" } })));
    await act(() => refreshReadiness({ probe: true }));
    expect({ probing: seen.probing, probeError: seen.probeError }).toEqual({ probing: false, probeError: "" });
  });

  it("keeps probing active and ignores errors or results from a superseded probe", async () => {
    const probes: Array<{ resolve: (r: Response) => void; reject: (e: unknown) => void }> = [];
    vi.stubGlobal("fetch", vi.fn((url: string) => {
      if (!String(url).includes("probe=1")) return Promise.resolve(new Response(JSON.stringify(readiness()), { status: 200, headers: { "Content-Type": "application/json" } }));
      return new Promise<Response>((resolve, reject) => {
        probes.push({ resolve, reject });
      });
    }));
    resetReadiness(readiness());
    await act(async () => root.render(<Probe />));

    let first!: Promise<void>;
    let second!: Promise<void>;
    act(() => {
      first = refreshReadiness({ probe: true });
      second = refreshReadiness({ probe: true });
    });
    expect(probes).toHaveLength(2);
    expect(seen.probing).toBe(true);

    // Superseded first probe failing must not clear probing or set probeError while the second probe is still running.
    await act(async () => {
      probes[0].reject(new TypeError("stale failure"));
      await first;
    });
    expect(seen.probing).toBe(true);
    expect(seen.probeError).toBe("");

    await act(async () => {
      probes[1].resolve(new Response(JSON.stringify(readiness({ ok: true, answer: "second" })), { status: 200, headers: { "Content-Type": "application/json" } }));
      await second;
    });
    expect(seen.probing).toBe(false);
    expect(seen.probeError).toBe("");
    expect(seen.readiness?.probe?.answer).toBe("second");

    // Superseded probe resolving after the newer probe succeeded must not overwrite the newer result.
    let third!: Promise<void>;
    let fourth!: Promise<void>;
    act(() => {
      third = refreshReadiness({ probe: true });
      fourth = refreshReadiness({ probe: true });
    });
    await act(async () => {
      probes[3].resolve(new Response(JSON.stringify(readiness({ ok: true, answer: "newest" })), { status: 200, headers: { "Content-Type": "application/json" } }));
      await fourth;
    });
    expect(seen.readiness?.probe?.answer).toBe("newest");
    await act(async () => {
      probes[2].resolve(new Response(JSON.stringify(readiness({ ok: true, answer: "stale" })), { status: 200, headers: { "Content-Type": "application/json" } }));
      await third;
    });
    expect(seen.readiness?.probe?.answer).toBe("newest");
  });

  it("refetches in useReadiness on manager switch without duplicating an explicit switcher refresh", async () => {
    const calls: Array<{ manager: string | null; resolve: (r: Response) => void }> = [];
    vi.stubGlobal("fetch", vi.fn((url: string, init?: RequestInit) => {
      if (!String(url).includes("/assistant/readiness")) {
        return Promise.resolve(new Response(JSON.stringify({}), { status: 200, headers: { "Content-Type": "application/json" } }));
      }
      return new Promise<Response>((resolve) => {
        calls.push({ manager: new Headers(init?.headers).get(MANAGER_HEADER), resolve });
      });
    }));
    resetReadiness();
    await act(async () => root.render(<Probe />));
    expect(calls).toHaveLength(1);
    expect(calls[0].manager).toBeNull();
    await act(async () => {
      calls[0].resolve(new Response(JSON.stringify(readiness()), { status: 200, headers: { "Content-Type": "application/json" } }));
    });
    expect(seen.readiness?.mode).toBe("setup");

    // Programmatic manager switch clears stale readiness and triggers one fetch for the new manager.
    await act(async () => chooseManager("m-work"));
    expect(seen.readiness).toBeNull();
    expect(seen.pending).toBe(true);
    expect(calls).toHaveLength(2);
    expect(calls[1].manager).toBe("m-work");
    await act(async () => {
      calls[1].resolve(new Response(JSON.stringify({ ...readiness(), mode: "full", ready: true, next: null }), { status: 200, headers: { "Content-Type": "application/json" } }));
    });
    expect(seen.readiness?.mode).toBe("full");

    // Switching like AssistantSwitcher (chooseManager + immediate refreshReadiness({ force: true })) shares the single request.
    await act(async () => {
      chooseManager("m-home");
      void refreshReadiness({ force: true });
    });
    expect(calls).toHaveLength(3);
    expect(calls[2].manager).toBe("m-home");
  });
});

describe("the card after a try", () => {
  const gate = (o: Partial<ReadinessGate>): ReadinessGate => ({
    readiness: readiness(), step, nudged: 0, help: () => {}, confirm: () => {}, probing: false, probeError: "", dialog: null, ...o,
  });

  it("says a try that got no answer failed, not an earlier try's result", () => {
    const html = renderToStaticMarkup(<ReadinessCard gate={gate({ readiness: readiness({ ok: true, answer: "an earlier try" }), probeError: "The hub took too long" })} />);
    expect(html).toContain("The hub took too long");
    expect(html).not.toContain("an earlier try");
  });

  it("shows the try's result when it got one, and nothing while it runs", () => {
    expect(renderToStaticMarkup(<ReadinessCard gate={gate({ readiness: readiness({ ok: true, answer: "pong" }) })} />)).toContain("pong");
    const running = renderToStaticMarkup(<ReadinessCard gate={gate({ readiness: readiness({ ok: true, answer: "pong" }), probing: true, probeError: "an-unseen-error" })} />);
    expect(running).not.toContain("pong");
    expect(running).not.toContain("an-unseen-error");
  });
});
