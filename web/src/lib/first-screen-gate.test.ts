// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { Route } from "./router";

beforeEach(() => {
  history.replaceState(null, "", "/");
  vi.resetModules();
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

it("waits on the main conversation and stays open after the first items read", async () => {
  const {
    afterFirstMessages, deferMainRestCatalog, isFirstScreenGateOpen, openFirstScreenGate,
    openFirstScreenGateForRoute, startFirstScreenItemsCap,
  } = await import("./first-screen-gate");
  const catalogReady = vi.fn();
  const catalog = deferMainRestCatalog()!.then(catalogReady);
  openFirstScreenGateForRoute({ name: "persona" });
  expect(isFirstScreenGateOpen()).toBe(false);
  const ready = vi.fn();
  const pending = afterFirstMessages().then(ready);
  startFirstScreenItemsCap();
  await Promise.resolve();
  expect(ready).not.toHaveBeenCalled();
  expect(catalogReady).not.toHaveBeenCalled();

  openFirstScreenGate();
  expect(isFirstScreenGateOpen()).toBe(true);
  await pending;
  await catalog;
  expect(ready).toHaveBeenCalledOnce();
  expect(catalogReady).toHaveBeenCalledOnce();
  expect(vi.getTimerCount()).toBe(0);

  openFirstScreenGateForRoute({ name: "persona" });
  startFirstScreenItemsCap();
  void afterFirstMessages().then(ready);
  await Promise.resolve();
  expect(ready).toHaveBeenCalledTimes(2);
  expect(vi.getTimerCount()).toBe(0);
});

it.each([
  { name: "persona", sid: "linked-chat" },
  { name: "persona-new" },
  { name: "agents" },
  { name: "settings" },
] satisfies Route[])("opens immediately on $name ($sid)", async (route) => {
  const { afterFirstMessages, deferMainRestCatalog, isFirstScreenGateOpen, openFirstScreenGateForRoute, whenFirstMessages } = await import("./first-screen-gate");
  const ready = vi.fn();
  void afterFirstMessages().then(ready);
  const catalogReady = vi.fn();
  void deferMainRestCatalog()!.then(catalogReady);
  openFirstScreenGateForRoute(route);
  expect(isFirstScreenGateOpen()).toBe(true);
  const run = vi.fn();
  whenFirstMessages(run);
  expect(run).toHaveBeenCalledOnce();
  await Promise.resolve();
  expect(ready).toHaveBeenCalledOnce();
  expect(catalogReady).toHaveBeenCalledOnce();
  expect(vi.getTimerCount()).toBe(0);
});

it.each([false, true])("runs synchronously without a pending main conversation (gate opened: %s)", async (opened) => {
  const { openFirstScreenGate, openFirstScreenGateForRoute, whenFirstMessages } = await import("./first-screen-gate");
  if (opened) {
    openFirstScreenGateForRoute({ name: "persona" });
    openFirstScreenGate();
  }
  const run = vi.fn();
  const cancel = whenFirstMessages(run);
  expect(run).toHaveBeenCalledOnce();
  cancel();
  expect(vi.getTimerCount()).toBe(0);
});

it("runs a pending callback once after the first messages", async () => {
  const { openFirstScreenGate, openFirstScreenGateForRoute, whenFirstMessages } = await import("./first-screen-gate");
  openFirstScreenGateForRoute({ name: "persona" });
  const run = vi.fn();
  whenFirstMessages(run);
  await Promise.resolve();
  expect(run).not.toHaveBeenCalled();
  openFirstScreenGate();
  await Promise.resolve();
  openFirstScreenGate();
  await Promise.resolve();
  expect(run).toHaveBeenCalledOnce();
});

it("skips a pending callback cancelled before the first messages", async () => {
  const { openFirstScreenGate, openFirstScreenGateForRoute, whenFirstMessages } = await import("./first-screen-gate");
  openFirstScreenGateForRoute({ name: "persona" });
  const run = vi.fn();
  const cancel = whenFirstMessages(run);
  cancel();
  openFirstScreenGate();
  await Promise.resolve();
  expect(run).not.toHaveBeenCalled();
});

it("gives the rest catalog ten seconds after startup when the sidebar's items cap expires", async () => {
  history.replaceState(null, "", "/persona");
  const { afterFirstMessages, deferMainRestCatalog, startFirstScreenItemsCap } = await import("./first-screen-gate");
  const catalogReady = vi.fn();
  void deferMainRestCatalog()!.then(catalogReady);
  const sidebarReady = vi.fn();
  const lateSubscriberReady = vi.fn();
  void afterFirstMessages().then(sidebarReady);
  await vi.advanceTimersByTimeAsync(1_000);
  startFirstScreenItemsCap();
  await vi.advanceTimersByTimeAsync(3_999);
  void afterFirstMessages().then(lateSubscriberReady);
  expect(sidebarReady).not.toHaveBeenCalled();
  expect(catalogReady).not.toHaveBeenCalled();
  await vi.advanceTimersByTimeAsync(1);
  expect(sidebarReady).toHaveBeenCalledOnce();
  expect(lateSubscriberReady).toHaveBeenCalledOnce();
  expect(catalogReady).not.toHaveBeenCalled();
  await vi.advanceTimersByTimeAsync(4_999);
  expect(catalogReady).not.toHaveBeenCalled();
  await vi.advanceTimersByTimeAsync(1);
  expect(catalogReady).toHaveBeenCalledOnce();
});

it.each(["pointerdown", "keydown"])("fetches the rest on %s without releasing the sidebar", async (event) => {
  const { deferMainRestCatalog, isFirstScreenGateOpen } = await import("./first-screen-gate");
  const ready = vi.fn();
  void deferMainRestCatalog()!.then(ready);
  window.dispatchEvent(new Event(event));
  await Promise.resolve();
  expect(ready).toHaveBeenCalledOnce();
  expect(isFirstScreenGateOpen()).toBe(false);
  expect(vi.getTimerCount()).toBe(0);
});

it("defers under a reverse-proxy subpath", async () => {
  const base = document.createElement("base");
  base.href = "/prefix/";
  document.head.append(base);
  history.replaceState(null, "", "/prefix/persona");
  try {
    const { deferMainRestCatalog, openRestCatalogGate } = await import("./first-screen-gate");
    expect(deferMainRestCatalog()).toBeInstanceOf(Promise);
    openRestCatalogGate();
  } finally {
    base.remove();
  }
});

it("starts the four-second cap at the first newest-page request and keeps it on retry", async () => {
  const { afterFirstMessages, isFirstScreenGateOpen, startFirstScreenItemsCap } = await import("./first-screen-gate");
  const waiting = afterFirstMessages();
  await vi.advanceTimersByTimeAsync(5_000);
  expect(isFirstScreenGateOpen()).toBe(false);

  startFirstScreenItemsCap();
  await vi.advanceTimersByTimeAsync(2_000);
  startFirstScreenItemsCap(); // the first attempt was superseded
  await vi.advanceTimersByTimeAsync(1_999);
  expect(isFirstScreenGateOpen()).toBe(false);
  await vi.advanceTimersByTimeAsync(1);
  expect(isFirstScreenGateOpen()).toBe(true);
  await waiting;
  expect(vi.getTimerCount()).toBe(0);
});

it("counts a request that starts before any subscriber arrives", async () => {
  const { afterFirstMessages, isFirstScreenGateOpen, startFirstScreenItemsCap } = await import("./first-screen-gate");
  startFirstScreenItemsCap();
  await vi.advanceTimersByTimeAsync(2_000);
  void afterFirstMessages();
  await vi.advanceTimersByTimeAsync(1_999);
  expect(isFirstScreenGateOpen()).toBe(false);
  await vi.advanceTimersByTimeAsync(1);
  expect(isFirstScreenGateOpen()).toBe(true);
});

it.each([false, true])("releases the sidebar at its absolute cap and the rest catalog at its own deadline (late request and retry: %s)", async (lateRequest) => {
  const { afterFirstMessages, deferMainRestCatalog, isFirstScreenGateOpen, startFirstScreenItemsCap } = await import("./first-screen-gate");
  await vi.advanceTimersByTimeAsync(2_000);
  const waiting = afterFirstMessages();
  await vi.advanceTimersByTimeAsync(1_000);
  const catalogReady = vi.fn();
  void deferMainRestCatalog()!.then(catalogReady);
  await vi.advanceTimersByTimeAsync(7_000);
  if (lateRequest) startFirstScreenItemsCap();
  await vi.advanceTimersByTimeAsync(1_000);
  if (lateRequest) startFirstScreenItemsCap();
  expect(afterFirstMessages()).toBe(waiting);
  await vi.advanceTimersByTimeAsync(999);
  expect(isFirstScreenGateOpen()).toBe(false);
  await vi.advanceTimersByTimeAsync(1);
  expect(isFirstScreenGateOpen()).toBe(true);
  await waiting;
  expect(catalogReady).not.toHaveBeenCalled();
  await vi.advanceTimersByTimeAsync(999);
  expect(catalogReady).not.toHaveBeenCalled();
  await vi.advanceTimersByTimeAsync(1);
  expect(catalogReady).toHaveBeenCalledOnce();
  expect(vi.getTimerCount()).toBe(0);
});
