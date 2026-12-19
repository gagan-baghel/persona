// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import type { Machine } from "../../lib/types";
import {
  PortsProcessesPanel,
  type MachinePortsResponse,
  type MachineProcessesResponse,
} from "./PortsProcessesPanel";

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

const samplePorts: MachinePortsResponse = {
  at: 1_760_000_000,
  supported: true,
  ports: [
    {
      protocol: "tcp",
      bind_addr: "127.0.0.1",
      port: 3000,
      scope: "loopback",
      pid: 300,
      user: "dev",
      process: "node",
      cmdline: "node server.js",
    },
  ],
};

const sampleProcs: MachineProcessesResponse = {
  at: 1_760_000_000,
  supported: true,
  current_user: "dev",
  total_count: 2,
  orphan_count: 1,
  processes: [
    {
      pid: 300,
      ppid: 1,
      uid: 1000,
      user: "dev",
      name: "worker-a",
      cmdline: "node worker-a.js",
      cpu_percent: 12.0,
      rss_bytes: 64 * 1024 * 1024,
      uptime_seconds: 120,
      state: "R",
      owned: true,
      likely_orphan: true,
    },
    {
      pid: 301,
      ppid: 1,
      uid: 1000,
      user: "dev",
      name: "worker-b",
      cmdline: "node worker-b.js",
      cpu_percent: 8.0,
      rss_bytes: 32 * 1024 * 1024,
      uptime_seconds: 60,
      state: "S",
      owned: true,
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

describe("PortsProcessesPanel async races", () => {
  const onlineMachines: Machine[] = [{ id: "devbox", name: "Devbox", online: true }];
  const offlineMachines: Machine[] = [{ id: "devbox", name: "Devbox", online: false }];

  const openProcessesTab = async () => {
    const tabs = [...host.querySelectorAll('[role="tab"]')];
    click(tabs[1]!);
    await flush();
  };

  const findRowButton = (pid: number, label: string): HTMLButtonElement => {
    const row = [...host.querySelectorAll("tbody tr")].find((tr) => tr.textContent?.includes(String(pid)))!;
    return [...row.querySelectorAll("button")].find((b) => b.textContent?.includes(label)) as HTMLButtonElement;
  };

  const findDialogButton = (label: string): HTMLButtonElement => {
    const dialog = document.body.querySelector('[role="dialog"]')!;
    return [...dialog.querySelectorAll("button")].find((b) => b.textContent?.includes(label)) as HTMLButtonElement;
  };

  it("does not reload processes on an offline machine when an in-flight kill settles", async () => {
    const killPost = deferred<Response>();
    let procsGetCount = 0;

    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url.startsWith("/api/v1/machines/devbox/ports")) {
          return Promise.resolve(json(samplePorts));
        }
        if (url.startsWith("/api/v1/machines/devbox/processes?")) {
          procsGetCount++;
          return Promise.resolve(json(sampleProcs));
        }
        if (url === "/api/v1/machines/devbox/processes/300/kill" && method === "POST") {
          return killPost.promise;
        }
        return Promise.resolve(json({ error: "unexpected" }, 404));
      }),
    );

    act(() => root.render(<PortsProcessesPanel machines={onlineMachines} />));
    await flush();
    await openProcessesTab();
    expect(procsGetCount).toBe(1);

    click(findRowButton(300, t("machines-procs.action_term")));
    await flush();
    click(findDialogButton(t("machines-procs.confirm_term_button")));
    await flush();

    // Machine goes offline while the kill POST is still in flight.
    act(() => root.render(<PortsProcessesPanel machines={offlineMachines} />));
    await flush();

    // Kill POST settles while offline: must not trigger a stale load().
    killPost.resolve(json({ ok: true }));
    await flush();

    expect(procsGetCount).toBe(1);
    expect(host.textContent).toContain(t("machines-procs.no_online_machines"));
  });

  it("clears stale kill dialog and killing state across offline->online and fences stale kill completions", async () => {
    const killPost = deferred<Response>();
    let procsGetCount = 0;

    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url.startsWith("/api/v1/machines/devbox/ports")) {
          return Promise.resolve(json(samplePorts));
        }
        if (url.startsWith("/api/v1/machines/devbox/processes?")) {
          procsGetCount++;
          return Promise.resolve(json(sampleProcs));
        }
        if (url === "/api/v1/machines/devbox/processes/300/kill" && method === "POST") {
          return killPost.promise;
        }
        return Promise.resolve(json({ error: "unexpected" }, 404));
      }),
    );

    act(() => root.render(<PortsProcessesPanel machines={onlineMachines} />));
    await flush();
    await openProcessesTab();
    expect(procsGetCount).toBe(1);

    // Start SIGTERM for PID 300.
    click(findRowButton(300, t("machines-procs.action_term")));
    await flush();
    click(findDialogButton(t("machines-procs.confirm_term_button")));
    await flush();

    // Machine goes offline then comes back online while PID 300's kill POST is still pending.
    act(() => root.render(<PortsProcessesPanel machines={offlineMachines} />));
    await flush();
    act(() => root.render(<PortsProcessesPanel machines={onlineMachines} />));
    await flush();
    expect(procsGetCount).toBe(2);

    // Stale confirmation dialog from before going offline must not pop back up.
    expect(document.body.querySelector('[role="dialog"]')).toBeNull();

    // Open a new confirmation dialog for PID 301.
    click(findRowButton(301, t("machines-procs.action_term")));
    await flush();
    const confirmBtn = findDialogButton(t("machines-procs.confirm_term_button"));
    expect(confirmBtn.disabled).toBe(false);

    // Stale kill POST for PID 300 resolves: must not close PID 301's dialog or reload.
    killPost.resolve(json({ ok: true }));
    await flush();

    expect(document.body.querySelector('[role="dialog"]')).not.toBeNull();
    expect(procsGetCount).toBe(2);
  });

  it("clears an open unsubmitted SIGKILL dialog and PID input across offline->online", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL) => {
        const url = String(input);
        if (url.startsWith("/api/v1/machines/devbox/ports")) {
          return Promise.resolve(json(samplePorts));
        }
        if (url.startsWith("/api/v1/machines/devbox/processes?")) {
          return Promise.resolve(json(sampleProcs));
        }
        return Promise.resolve(json({ error: "unexpected" }, 404));
      }),
    );

    act(() => root.render(<PortsProcessesPanel machines={onlineMachines} />));
    await flush();
    await openProcessesTab();

    // Open SIGKILL dialog for PID 300 without submitting.
    click(findRowButton(300, t("machines-procs.action_kill")));
    await flush();
    expect(document.body.querySelector('[role="dialog"]')).not.toBeNull();

    // Disconnect and reconnect.
    act(() => root.render(<PortsProcessesPanel machines={offlineMachines} />));
    await flush();
    act(() => root.render(<PortsProcessesPanel machines={onlineMachines} />));
    await flush();

    // The pre-disconnect confirmation dialog must stay closed.
    expect(document.body.querySelector('[role="dialog"]')).toBeNull();
  });

  it("does not reload processes when an in-flight kill settles after unmount", async () => {
    const killPost = deferred<Response>();
    let procsGetCount = 0;

    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url.startsWith("/api/v1/machines/devbox/ports")) {
          return Promise.resolve(json(samplePorts));
        }
        if (url.startsWith("/api/v1/machines/devbox/processes?")) {
          procsGetCount++;
          return Promise.resolve(json(sampleProcs));
        }
        if (url === "/api/v1/machines/devbox/processes/300/kill" && method === "POST") {
          return killPost.promise;
        }
        return Promise.resolve(json({ error: "unexpected" }, 404));
      }),
    );

    act(() => root.render(<PortsProcessesPanel machines={onlineMachines} />));
    await flush();
    await openProcessesTab();
    expect(procsGetCount).toBe(1);

    click(findRowButton(300, t("machines-procs.action_term")));
    await flush();
    click(findDialogButton(t("machines-procs.confirm_term_button")));
    await flush();

    act(() => root.unmount());
    root = createRoot(host);

    killPost.resolve(json({ ok: true }));
    await flush();

    expect(procsGetCount).toBe(1);
  });
});
