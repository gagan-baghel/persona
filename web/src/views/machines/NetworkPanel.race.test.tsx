// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import type { Machine } from "../../lib/types";
import { NetworkPanel, type MachineNetworkReport } from "./NetworkPanel";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const json = (v: unknown, status = 200) =>
  new Response(JSON.stringify(v), { status, headers: { "Content-Type": "application/json" } });

interface Deferred<T> {
  promise: Promise<T>;
  resolve: (v: T) => void;
  reject: (e: unknown) => void;
}

function deferred<T>(): Deferred<T> {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 6; i++) {
    await act(async () => {
      await new Promise((r) => setTimeout(r, 0));
    });
  }
};

const click = (el: Element) =>
  act(() => {
    el.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
  });

const sampleReport: MachineNetworkReport = {
  checked_at: Math.floor(Date.now() / 1000) - 5,
  interfaces: [{ name: "eth0", up: true, addresses: ["192.0.2.10"] }],
  proxy: { active: false },
  probes: [
    {
      id: "github_https",
      name: "GitHub HTTPS",
      target: "https://github.com",
      protocol: "https",
      via_proxy: false,
      reachable: true,
      status_code: 200,
      latency_ms: 42,
    },
  ],
};

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

describe("NetworkPanel async races", () => {
  const onlineMachines: Machine[] = [{ id: "m1", name: "Workstation", online: true }];
  const offlineMachines: Machine[] = [{ id: "m1", name: "Workstation", online: false }];

  const findRecheckButtons = () =>
    [...host.querySelectorAll("button")].filter((b) => b.textContent?.includes(t("machines-network.recheck")));

  it("aborts an in-flight manual re-check when the machine goes offline", async () => {
    const manualCheck = deferred<Response>();
    const signals: (AbortSignal | undefined)[] = [];
    let count = 0;

    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        if (String(input) === "/api/v1/machines/m1/network") {
          count++;
          signals.push(init?.signal ?? undefined);
          return count === 1 ? Promise.resolve(json(sampleReport)) : manualCheck.promise;
        }
        return Promise.resolve(json({ error: "unexpected" }, 404));
      }),
    );

    act(() => root.render(<NetworkPanel machines={onlineMachines} />));
    await flush();
    expect(count).toBe(1);

    click(findRecheckButtons()[0]!);
    await flush();
    expect(count).toBe(2);
    const manualSignal = signals[1];
    expect(manualSignal).toBeDefined();
    expect(manualSignal!.aborted).toBe(false);

    act(() => root.render(<NetworkPanel machines={offlineMachines} />));
    await flush();
    expect(manualSignal!.aborted).toBe(true);
  });

  it("aborts an in-flight manual re-check when unmounting", async () => {
    const manualCheck = deferred<Response>();
    const signals: (AbortSignal | undefined)[] = [];
    let count = 0;

    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        if (String(input) === "/api/v1/machines/m1/network") {
          count++;
          signals.push(init?.signal ?? undefined);
          return count === 1 ? Promise.resolve(json(sampleReport)) : manualCheck.promise;
        }
        return Promise.resolve(json({ error: "unexpected" }, 404));
      }),
    );

    act(() => root.render(<NetworkPanel machines={onlineMachines} />));
    await flush();
    expect(count).toBe(1);

    click(findRecheckButtons()[0]!);
    await flush();
    expect(count).toBe(2);
    const manualSignal = signals[1];
    expect(manualSignal).toBeDefined();
    expect(manualSignal!.aborted).toBe(false);

    act(() => root.unmount());
    expect(manualSignal!.aborted).toBe(true);
    root = createRoot(host);
  });

  it("aborts an in-flight error retry when the machine goes offline", async () => {
    const retryCheck = deferred<Response>();
    const signals: (AbortSignal | undefined)[] = [];
    let count = 0;

    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        if (String(input) === "/api/v1/machines/m1/network") {
          count++;
          signals.push(init?.signal ?? undefined);
          return count === 1 ? Promise.resolve(json({ error: "probe boom" }, 500)) : retryCheck.promise;
        }
        return Promise.resolve(json({ error: "unexpected" }, 404));
      }),
    );

    act(() => root.render(<NetworkPanel machines={onlineMachines} />));
    await flush();
    expect(count).toBe(1);

    // Click the retry button rendered inside the error alert block (last matching recheck button).
    const buttons = findRecheckButtons();
    expect(buttons.length).toBeGreaterThanOrEqual(2);
    click(buttons[buttons.length - 1]!);
    await flush();
    expect(count).toBe(2);
    const retrySignal = signals[1];
    expect(retrySignal).toBeDefined();
    expect(retrySignal!.aborted).toBe(false);

    act(() => root.render(<NetworkPanel machines={offlineMachines} />));
    await flush();
    expect(retrySignal!.aborted).toBe(true);
  });
});
