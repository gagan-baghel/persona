// @vitest-environment jsdom
import { useEffect, type ReactNode } from "react";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { DEV_MODE_KEY } from "./lib/dev-probe";
import type { ErrorReport } from "./lib/extension-wire";

let root: Root | undefined;
let finishDiagnostics: (() => void) | undefined;
let finishCatalog: (() => void) | undefined;
let listen: ReturnType<typeof spyOnWindow>;
let unlisten: ReturnType<typeof spyOnWindowRemoval>;
let hub: { conn: string; features: string[] };
const posted = vi.fn((_path: string, _options: { json: { reports: ErrorReport[] } }) => Promise.resolve({ enabled: true }));

vi.mock("react-dom/client", async (load) => {
  const { createRoot } = await load<typeof import("react-dom/client")>();
  return { createRoot: (...args: Parameters<typeof createRoot>) => (root = createRoot(...args)) };
});
vi.mock("./modules/standalone", () => ({ standalonePage: () => null }));
vi.mock("./lib/pwa", () => ({ startPWA: () => {} }));
vi.mock("./app-after-render", () => ({}));
vi.mock("./lib/dev-mode", () => ({ startDevMode: () => {} }));
vi.mock("./ui/extension-theme-provider", () => ({ ExtensionThemeProvider: ({ children }: { children: ReactNode }) => children }));
vi.mock("./lib/api", async (load) => ({ ...await load<typeof import("./lib/api")>(), api: posted }));
vi.mock("./lib/store", () => ({ getState: () => hub, subscribe: () => () => {} }));

function spyOnWindow() {
  return vi.spyOn(window, "addEventListener");
}

function spyOnWindowRemoval() {
  return vi.spyOn(window, "removeEventListener");
}

function expectEarlyListenersRemoved(handoff = false) {
  for (const type of ["error", "unhandledrejection"]) {
    const additions = listen.mock.calls.flatMap(([event, listener], index) =>
      event === type ? [{ listener, order: listen.mock.invocationCallOrder[index] }] : [],
    );
    expect(additions).toHaveLength(handoff ? 2 : 1);
    const removal = unlisten.mock.calls.findIndex(([event, listener]) => event === type && listener === additions[0].listener);
    expect(removal).toBeGreaterThanOrEqual(0);
    if (handoff) expect(unlisten.mock.invocationCallOrder[removal]).toBeLessThan(additions[1].order);
  }
}

function start(App: () => ReactNode = TestApp, failDiagnostics = false) {
  let requested!: () => void;
  const requesting = new Promise<void>((resolve) => { requested = resolve; });
  const held = new Promise<void>((resolve) => { finishDiagnostics = resolve; });
  vi.doMock("./App", () => ({ App }));
  vi.doMock("./lib/error-reports-start", async (load) => {
    requested();
    await held;
    if (failDiagnostics) throw new Error("Diagnostics chunk failed to load");
    return load();
  });
  return { main: import("./main"), requesting };
}

function TestApp() {
  useEffect(() => { new WebSocket(new URL("/api/v1/ws", "ws://localhost")); }, []);
  return <main />;
}

const opened = vi.fn();
class TestSocket extends EventTarget {
  constructor() {
    super();
    opened(new.target);
  }
}

beforeEach(() => {
  vi.resetModules();
  localStorage.clear();
  history.replaceState(null, "", "/");
  document.body.innerHTML = '<div id="root"></div>';
  hub = { conn: "connecting", features: [] };
  posted.mockClear();
  opened.mockClear();
  vi.stubGlobal("WebSocket", TestSocket);
  listen = spyOnWindow();
  unlisten = spyOnWindowRemoval();
});

afterEach(async () => {
  vi.useRealTimers();
  finishDiagnostics?.();
  finishCatalog?.();
  await vi.dynamicImportSettled();
  root?.unmount();
  root = undefined;
  finishDiagnostics = undefined;
  finishCatalog = undefined;
  vi.doUnmock("./App");
  vi.doUnmock("./lib/error-reports-start");
  for (const [type, listener] of listen.mock.calls) window.removeEventListener(type, listener);
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
});

it.each([["/persona", 1], ["/settings", 0]] as const)(
  "at %s starts %i early assistant reads while startup strings are loading",
  async (address, expected) => {
    history.replaceState(null, "", address);
    localStorage.setItem("persona.token", "saved-token");
    vi.stubEnv("DEV", false);
    const i18n = await import("./i18n");
    let catalogStarted!: () => void;
    const called = new Promise<void>((resolve) => { catalogStarted = resolve; });
    const held = new Promise<void>((resolve) => { finishCatalog = resolve; });
    vi.spyOn(i18n, "startI18n").mockImplementation(async () => {
      catalogStarted();
      await held;
      return i18n.initI18n("zh-Hans");
    });

    vi.doMock("./App", () => ({ App: () => null }));
    vi.doMock("./lib/error-reports-start", () => ({ startDiagnostics: () => {} }));
    const main = import("./main");
    try {
      await Promise.race([called, main.then(() => { throw new Error("main finished without starting the catalog"); })]);
      expect(i18n.startI18n).toHaveBeenCalledOnce();
      expect(posted.mock.calls.filter(([path]) => path === "/assistant")).toHaveLength(expected);
    } finally {
      finishCatalog?.();
      await main;
    }
  },
);

it("mounts the app while the diagnostics import is held", async () => {
  const { main, requesting } = start();
  await requesting;
  await vi.waitFor(() => expect(document.querySelector("#root main")).not.toBeNull());
  await vi.waitFor(() => expect(opened).toHaveBeenCalledWith(TestSocket));
  await main;
});

it("wraps the first socket before mounting with Developing Persona enabled", async () => {
  localStorage.setItem(DEV_MODE_KEY, "2026-12-05T00:00:00.000Z");
  const { main, requesting } = start();
  await requesting;
  // Give the shell time to mount if it bypasses the held import.
  await expect(vi.waitFor(() => expect(opened).toHaveBeenCalled())).rejects.toThrow();
  finishDiagnostics?.();
  await main;
  await vi.waitFor(() => expect(opened).toHaveBeenCalled());
  expect(opened.mock.calls.every(([Socket]) => Socket === window.WebSocket && Socket !== TestSocket)).toBe(true);
});

it("sends first-render errors once after reading a hello that already arrived", async () => {
  const { navigationCrumb, reportError, requestCrumb } = await import("./lib/error-hook");
  const { PageBoundary } = await import("./views/PageBoundary");
  const logged = vi.spyOn(console, "error").mockImplementation(() => {});
  let firstRender = true;
  function Crash(): never {
    if (firstRender) {
      firstRender = false;
      navigationCrumb("managers");
      requestCrumb("GET", "/managers", 503);
      window.dispatchEvent(new ErrorEvent("error", { error: new Error("Early window error") }));
      window.dispatchEvent(new ErrorEvent("error", {
        message: "Early error without an Error object",
        filename: `${location.origin}/assets/early.js?example=1`,
        lineno: 3,
        colno: 5,
      }));
      window.dispatchEvent(new ErrorEvent("error", { message: "Script error." }));
      dispatchRejection(new DOMException("Early abort", "AbortError"));
      dispatchRejection("Early rejection");
      reportError(new Error("Early explicit error"), "example");
    }
    throw new Error("Early render error");
  }
  const { main, requesting } = start(() => <PageBoundary page="shell"><Crash /></PageBoundary>);
  await requesting;
  await vi.waitFor(() => expect(document.querySelector("#root [role=alert]")).not.toBeNull());
  expect(logged).toHaveBeenCalledWith(expect.stringContaining("Component stack:"));
  hub = { conn: "online", features: ["error_reports"] };
  expect(posted).not.toHaveBeenCalled();

  finishDiagnostics?.();
  await main;
  await vi.waitFor(() => expect(posted).toHaveBeenCalledTimes(1));
  const [[path, { json: { reports } }]] = posted.mock.calls;
  expect(path).toBe("/error-reports");
  expect(reports.map((report) => [report.tags?.mechanism, report.message])).toEqual([
    ["onerror", "Error: Early window error"],
    ["onerror", "Error: Early error without an Error object"],
    ["unhandledrejection", "UnhandledRejection: Early rejection"],
    ["example", "Error: Early explicit error"],
    ["page_boundary", "Error: Early render error"],
  ]);
  expect(reports.every((report) => !report.breadcrumbs)).toBe(true);
  expect(reports[1].exceptions?.[0].frames).toEqual([{ file: "/assets/early.js", in_app: true, line: 3, column: 5 }]);
  expect(reports[4]).toMatchObject({ level: "fatal", exceptions: [{ type: "ComponentStack" }, { type: "Error" }] });
  expectEarlyListenersRemoved(true);

  const { FLUSH_DELAY_MS } = await import("./lib/error-reports");
  vi.useFakeTimers();
  window.dispatchEvent(new ErrorEvent("error", { error: new Error("Error after diagnostics started") }));
  dispatchRejection("Rejection after diagnostics started");
  await vi.advanceTimersByTimeAsync(FLUSH_DELAY_MS);
  expect(posted).toHaveBeenCalledTimes(2);
  expect(posted.mock.calls[1][1].json.reports.map((report) => report.message)).toEqual([
    "Error: Error after diagnostics started",
    "UnhandledRejection: Rejection after diagnostics started",
  ]);
});

it("bounds the number of errors buffered while diagnostics loads", async () => {
  const { reportError } = await import("./lib/error-hook");
  const { main, requesting } = start();
  await requesting;
  await main;
  const messages = Array.from({ length: 20 }, (_, i) => `Early error ${i + 1}`);
  for (const message of [...messages, "Overflow error"]) reportError(message);
  hub = { conn: "online", features: ["error_reports"] };
  finishDiagnostics?.();
  await vi.waitFor(() => expect(posted).toHaveBeenCalled());
  expect(posted.mock.calls.flatMap(([, { json }]) => json.reports.map((report) => report.message))).toEqual(
    messages.map((message) => `Error: ${message}`),
  );
});

it("discards buffered errors and removes the listeners if diagnostics fails to load", async () => {
  const { reportError, setErrorSink } = await import("./lib/error-hook");
  const { main, requesting } = start(TestApp, true);
  await requesting;
  await vi.waitFor(() => expect(document.querySelector("#root main")).not.toBeNull());
  window.dispatchEvent(new ErrorEvent("error", { message: "Buffered before failure" }));
  reportError("Explicit error before failure");
  hub = { conn: "online", features: ["error_reports"] };

  finishDiagnostics?.();
  await main;
  await vi.dynamicImportSettled();
  expectEarlyListenersRemoved();
  expect(posted).not.toHaveBeenCalled();
  const error = vi.fn();
  setErrorSink({ error, boundary: vi.fn(), navigation: vi.fn(), request: vi.fn() });
  window.dispatchEvent(new ErrorEvent("error", { message: "After failure" }));
  expect(error).not.toHaveBeenCalled();
});

function dispatchRejection(reason: unknown) {
  window.dispatchEvent(Object.assign(new Event("unhandledrejection"), { reason }));
}
