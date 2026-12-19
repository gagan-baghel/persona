// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import type { Machine } from "../../lib/types";
import { ServicesPanel, type MachineServicesReport } from "./ServicesPanel";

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

const sampleReport: MachineServicesReport = {
  at: 1700000000,
  os: "linux",
  managers: [{ kind: "systemd", available: true }],
  services: [
    {
      kind: "systemd",
      id: "redis.service",
      name: "redis.service",
      state: "running",
      sub_state: "running",
      status: "active (running)",
    },
    {
      kind: "systemd",
      id: "nginx.service",
      name: "nginx.service",
      state: "running",
      sub_state: "running",
      status: "active (running)",
    },
  ],
  containers: [],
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

describe("ServicesPanel async races", () => {
  const onlineMachines: Machine[] = [{ id: "linux-1", name: "Linux Box", online: true }];
  const offlineMachines: Machine[] = [{ id: "linux-1", name: "Linux Box", online: false }];

  it("does not reload services on an offline machine when an in-flight action settles", async () => {
    const actionPost = deferred<Response>();
    let servicesGetCount = 0;

    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url === "/api/v1/machines/linux-1/services") {
          servicesGetCount++;
          return Promise.resolve(json(sampleReport));
        }
        if (url === "/api/v1/machines/linux-1/services/action" && method === "POST") {
          return actionPost.promise;
        }
        return Promise.resolve(json({ error: "unexpected" }, 404));
      }),
    );

    act(() => root.render(<ServicesPanel machines={onlineMachines} />));
    await flush();
    expect(servicesGetCount).toBe(1);

    const redisRow = host.querySelector('[data-service-row="systemd:redis.service"]')!;
    const restartBtn = [...redisRow.querySelectorAll("button")].find((b) =>
      b.textContent?.includes(t("machines-services.action_restart")),
    )!;
    click(restartBtn);
    await flush();
    click(document.body.querySelector('[data-testid="service-action-confirm"]')!);
    await flush();

    // Machine goes offline while the action POST is still in flight.
    act(() => root.render(<ServicesPanel machines={offlineMachines} />));
    await flush();

    // Action POST settles while offline: must not invoke a stale fetchServices().
    actionPost.resolve(json({ kind: "systemd", id: "redis.service", action: "restart", ok: true }));
    await flush();

    expect(servicesGetCount).toBe(1);
    expect(host.textContent).toContain(t("machines-services.offline"));
  });

  it("resets acting on offline->online transition and does not let a stale action clobber a newer dialog", async () => {
    const actionPost = deferred<Response>();
    let servicesGetCount = 0;

    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url === "/api/v1/machines/linux-1/services") {
          servicesGetCount++;
          return Promise.resolve(json(sampleReport));
        }
        if (url === "/api/v1/machines/linux-1/services/action" && method === "POST") {
          return actionPost.promise;
        }
        return Promise.resolve(json({ error: "unexpected" }, 404));
      }),
    );

    act(() => root.render(<ServicesPanel machines={onlineMachines} />));
    await flush();
    expect(servicesGetCount).toBe(1);

    // Start restart action for redis.service.
    const redisRow = host.querySelector('[data-service-row="systemd:redis.service"]')!;
    click(
      [...redisRow.querySelectorAll("button")].find((b) =>
        b.textContent?.includes(t("machines-services.action_restart")),
      )!,
    );
    await flush();
    click(document.body.querySelector('[data-testid="service-action-confirm"]')!);
    await flush();

    // Machine flaps offline then back online while the old POST is still pending.
    act(() => root.render(<ServicesPanel machines={offlineMachines} />));
    await flush();
    act(() => root.render(<ServicesPanel machines={onlineMachines} />));
    await flush();
    expect(servicesGetCount).toBe(2);

    // Open a new confirmation dialog for nginx.service.
    const nginxRow = host.querySelector('[data-service-row="systemd:nginx.service"]')!;
    click(
      [...nginxRow.querySelectorAll("button")].find((b) =>
        b.textContent?.includes(t("machines-services.action_restart")),
      )!,
    );
    await flush();

    const confirmBtn = document.body.querySelector('[data-testid="service-action-confirm"]') as HTMLButtonElement | null;
    expect(confirmBtn).not.toBeNull();
    expect(confirmBtn!.disabled).toBe(false);

    // Stale POST from before the offline flap settles: must not close nginx's dialog or trigger another fetch.
    actionPost.resolve(json({ kind: "systemd", id: "redis.service", action: "restart", ok: true }));
    await flush();

    expect(document.body.querySelector('[data-testid="service-action-confirm"]')).not.toBeNull();
    expect(servicesGetCount).toBe(2);
  });

  it("aborts in-flight manual services refreshes when going offline or unmounting", async () => {
    const manualRefresh1 = deferred<Response>();
    const manualRefresh2 = deferred<Response>();
    const signals: (AbortSignal | undefined)[] = [];
    let servicesGetCount = 0;

    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url === "/api/v1/machines/linux-1/services") {
          servicesGetCount++;
          signals.push(init?.signal ?? undefined);
          if (servicesGetCount === 1 || servicesGetCount === 3) {
            return Promise.resolve(json(sampleReport));
          }
          return servicesGetCount === 2 ? manualRefresh1.promise : manualRefresh2.promise;
        }
        return Promise.resolve(json({ error: "unexpected" }, 404));
      }),
    );

    act(() => root.render(<ServicesPanel machines={onlineMachines} />));
    await flush();
    expect(servicesGetCount).toBe(1);

    // Trigger manual refresh.
    click(host.querySelector('[data-testid="services-refresh"]')!);
    await flush();
    expect(servicesGetCount).toBe(2);
    const manualSignal = signals[1];
    expect(manualSignal).toBeDefined();
    expect(manualSignal!.aborted).toBe(false);

    // Going offline must abort the manual refresh.
    act(() => root.render(<ServicesPanel machines={offlineMachines} />));
    await flush();
    expect(manualSignal!.aborted).toBe(true);

    // Re-entering online and unmounting during a manual refresh must also abort it.
    act(() => root.render(<ServicesPanel machines={onlineMachines} />));
    await flush();
    expect(servicesGetCount).toBe(3);
    click(host.querySelector('[data-testid="services-refresh"]')!);
    await flush();
    expect(servicesGetCount).toBe(4);
    const unmountSignal = signals[3];
    expect(unmountSignal).toBeDefined();
    expect(unmountSignal!.aborted).toBe(false);
    act(() => root.unmount());
    expect(unmountSignal!.aborted).toBe(true);
    root = createRoot(host);
  });

  it("aborts an in-flight manual logs refresh and prevents stale logs from leaking after close", async () => {
    const manualLogs = deferred<Response>();
    const nginxLogs = deferred<Response>();
    const logSignals: (AbortSignal | undefined)[] = [];
    let logsGetCount = 0;

    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url === "/api/v1/machines/linux-1/services") {
          return Promise.resolve(json(sampleReport));
        }
        if (url.startsWith("/api/v1/machines/linux-1/services/logs")) {
          logsGetCount++;
          logSignals.push(init?.signal ?? undefined);
          if (logsGetCount === 1) {
            return Promise.resolve(
              json({
                kind: "systemd",
                id: "redis.service",
                lines: 100,
                content: "initial redis log",
              }),
            );
          }
          if (logsGetCount === 2) {
            return manualLogs.promise;
          }
          return nginxLogs.promise;
        }
        return Promise.resolve(json({ error: "unexpected" }, 404));
      }),
    );

    act(() => root.render(<ServicesPanel machines={onlineMachines} />));
    await flush();

    // Open logs dialog for redis.service.
    const redisRow = host.querySelector('[data-service-row="systemd:redis.service"]')!;
    click(
      [...redisRow.querySelectorAll("button")].find((b) =>
        b.textContent?.includes(t("machines-services.action_logs")),
      )!,
    );
    await flush();
    expect(logsGetCount).toBe(1);
    expect(document.body.querySelector('[data-testid="service-logs-dialog"]')?.textContent).toContain("initial redis log");

    // Click Refresh inside the logs dialog.
    const dialog = document.body.querySelector('[role="dialog"]')!;
    const logRefreshBtn = [...dialog.querySelectorAll("button")].find((b) =>
      b.textContent?.includes(t("machines-services.refresh")),
    )!;
    click(logRefreshBtn);
    await flush();
    expect(logsGetCount).toBe(2);
    const manualLogSignal = logSignals[1];
    expect(manualLogSignal).toBeDefined();
    expect(manualLogSignal!.aborted).toBe(false);

    // Close the logs dialog while manual refresh is in flight.
    const closeBtn = [...dialog.querySelectorAll("button")].find((b) => b.textContent?.includes(t("ui-atoms.close")))!;
    click(closeBtn);
    await flush();
    expect(manualLogSignal!.aborted).toBe(true);

    // Open nginx.service logs (pending) and settle the stale redis manual refresh.
    const nginxRow = host.querySelector('[data-service-row="systemd:nginx.service"]')!;
    click(
      [...nginxRow.querySelectorAll("button")].find((b) =>
        b.textContent?.includes(t("machines-services.action_logs")),
      )!,
    );
    await flush();
    manualLogs.resolve(
      json({
        kind: "systemd",
        id: "redis.service",
        lines: 100,
        content: "stale redis log",
      }),
    );
    await flush();

    const nginxDialog = document.body.querySelector('[data-testid="service-logs-dialog"]');
    expect(nginxDialog?.textContent).not.toContain("stale redis log");
  });

  it("does not reload services when an in-flight action settles after unmount", async () => {
    const actionPost = deferred<Response>();
    let servicesGetCount = 0;

    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url === "/api/v1/machines/linux-1/services") {
          servicesGetCount++;
          return Promise.resolve(json(sampleReport));
        }
        if (url === "/api/v1/machines/linux-1/services/action" && method === "POST") {
          return actionPost.promise;
        }
        return Promise.resolve(json({ error: "unexpected" }, 404));
      }),
    );

    act(() => root.render(<ServicesPanel machines={onlineMachines} />));
    await flush();
    expect(servicesGetCount).toBe(1);

    const redisRow = host.querySelector('[data-service-row="systemd:redis.service"]')!;
    click(
      [...redisRow.querySelectorAll("button")].find((b) =>
        b.textContent?.includes(t("machines-services.action_restart")),
      )!,
    );
    await flush();
    click(document.body.querySelector('[data-testid="service-action-confirm"]')!);
    await flush();

    act(() => root.unmount());
    root = createRoot(host);

    actionPost.resolve(json({ kind: "systemd", id: "redis.service", action: "restart", ok: true }));
    await flush();

    expect(servicesGetCount).toBe(1);
  });
});
