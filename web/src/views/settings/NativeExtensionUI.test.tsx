// @vitest-environment jsdom
// Actual native/HTTP components and adapter with an injected transport; not live-backend evidence.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { UIStreamRequest, UIStreamSnapshot, View } from "../../lib/extension-wire";
import type { AppUIStreamPage } from "../../lib/extension-ui-app-stream";
import * as drafts from "../../lib/drafts";
const seam = vi.hoisted(() => ({
  entries: [] as Array<{ adapter: AppUIStreamPage; sent: UIStreamRequest[]; frame: (body: object) => void }>,
  views: [] as View[], draws: vi.fn(),
}));
vi.mock("../../lib/managers", () => ({ listManagers: async () => ({ default: "manager" }) }));
vi.mock("../../lib/extension-ui-app-stream", async (original) => {
  const mod = await original<typeof import("../../lib/extension-ui-app-stream")>();
  return { ...mod, appUIStreamPage: (options: Parameters<typeof mod.appUIStreamPage>[0], manager: string, effect: Parameters<typeof mod.appUIStreamPage>[2], failed: Parameters<typeof mod.appUIStreamPage>[3]) => {
    let receive: (raw: string) => void = () => {};
    const sent: UIStreamRequest[] = [];
    const adapter = new mod.AppUIStreamPage(options, manager, {
      connected: () => true, send: (r) => { sent.push(r); }, frames: (fn) => { receive = fn; return () => {}; }, connection: () => () => {},
    }, effect, failed);
    seam.entries.push({ adapter, sent, frame: (body) => receive(JSON.stringify({ type: "extension_ui_stream", manager, ...body })) });
    return adapter;
  } };
});
vi.mock("../../lib/extension-ui", async (original) => ({
  ...(await original<typeof import("../../lib/extension-ui")>()),
  renderUI: async (_extension: string, ui: string) => {
    seam.draws(ui);
    return { sections: [{ items: [{ type: "text", text: `HTTP ${ui}` }, { type: "button", title: "HTTP next", action: { id: "next", push: { ui: "legacy-detail" } } }] }] };
  },
}));
import { openOverlay, overlayDepth } from "../../lib/back-close";
import { NativeExtensionUI } from "./NativeExtensionUI";
import { LegacyExtensionUI } from "./ExtensionView";
import { closePanel, getPanel, useSidePanelHost } from "../../lib/panel";
import { getState } from "../../lib/store";
import { navigate } from "../../lib/router";
import charts from "../../../../schema/extension/examples/View.v6-charts.json";
import overview from "../../../../schema/extension/examples/View.overview-card.json";
let root: Root, host: HTMLDivElement;
beforeEach(() => {
  const features = getState().features;
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true, matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }) });
  seam.entries = []; seam.views = []; seam.draws.mockClear();
  history.replaceState({}, "", "/extension/example/main");
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
  return () => { getState().features = features; };
});
afterEach(async () => { await act(async () => root.unmount()); seam.entries.forEach((e) => e.adapter.dispose()); host.remove(); vi.useRealTimers(); vi.restoreAllMocks(); vi.unstubAllGlobals(); });
const nativeView = (): View => ({ sections: [{ key: "section", items: [{ type: "text", key: "text", text: "Native entry" }, { type: "button", key: "next", title: "Native next", action: { id: "next", push: { ui: "detail" } } }] }] });
function gapView(): View {
  const view = structuredClone(charts) as View;
  view.sections.forEach((s, si) => { s.key = `section-${si}`; s.items.forEach((i, ii) => { i.key = `item-${si}-${ii}`; }); });
  return view;
}
async function flushSnapshots() {
  await act(async () => {
    for (const [index, entry] of seam.entries.entries()) {
      if (entry.adapter.session.getState().snapshot || entry.adapter.session.getState().phase === "closed") continue;
      const request = entry.sent.find((r) => r.request === "open");
      if (!request) continue;
      const snapshot: UIStreamSnapshot = { protocol: 1, session: `session-${index}`, epoch: `epoch-${index}`, version: 1, root_key: "root", view: seam.views[index] ?? nativeView() };
      entry.frame({ kind: "snapshot", request_id: request.request_id, snapshot });
    }
  });
}
async function mount(bare = false) {
  await act(async () => root.render(<NativeExtensionUI extension="example" ui="main" bare={bare} legacy={(props) => <LegacyExtensionUI {...props} />} />));
  await flushSnapshots();
}
function top() { return [...host.children].findLast((node) => !(node as HTMLElement).hidden) as HTMLElement; }
async function click(text: string) {
  const button = [...top().querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === text)!;
  expect(button).toBeDefined(); await act(async () => button.click()); await flushSnapshots();
}
async function hostedPage(features: string[], conversationBindingReady?: boolean, extensions = ["example"]) {
  function Host() { useSidePanelHost(); return null; }
  getState().features = ["extension_ui_stream_v1", ...features];
  await act(async () => root.render(<Host />));
  await act(async () => root.render(<><Host />{extensions.map((extension) => <NativeExtensionUI key={extension}
    extension={extension} ui="main" manager="manager" conversationBindingReady={conversationBindingReady}
    legacy={(props) => <LegacyExtensionUI {...props} />} />)}</>));
  return seam.entries[0];
}
describe("native navigation repairs", () => {
  it.each([
    { reason: "a stream-only hub", features: [], ready: true },
    { reason: "an unwired binding host", features: ["extension_ui_conversation_v1"], ready: undefined },
  ])("omits conversation presentations with $reason", async ({ features, ready }) => {
    const entry = await hostedPage(features, ready);
    expect(entry.sent[0]).toMatchObject({ request: "open", context: { stream: { protocol: 1 } } });
    expect(entry.sent[0]).not.toHaveProperty("context.conversation_presentations");
  });

  it.each([true, false])("retries an invalid panel open without losing the stream (request ID: %s)", async (hasID) => {
    const entry = await hostedPage(["extension_ui_conversation_v1"], true);
    const first = entry.sent[0];
    if (first.request !== "open") throw Error("open expected");
    const { conversation_presentations, ...context } = first.context;
    expect(conversation_presentations).toEqual(["panel"]);
    const error = { kind: "error", error: { code: "invalid", message: "Invalid request" } };
    await act(async () => entry.frame({ ...error, request_id: "unrelated" }));
    expect(entry.sent).toHaveLength(1);
    await act(async () => entry.frame({ ...error, request_id: hasID ? first.request_id : undefined }));
    expect(entry.sent).toHaveLength(2);
    const retry = entry.sent[1];
    expect(retry.request_id).not.toBe(first.request_id);
    expect(retry).toEqual({ ...first, request_id: retry.request_id, context });
    const snapshot: UIStreamSnapshot = { protocol: 1, session: "retry", epoch: "epoch", version: 1, root_key: "root", view: nativeView() };
    await act(async () => entry.frame({ kind: "snapshot", request_id: retry.request_id, snapshot }));
    expect(top().textContent).toContain("Native entry");
    expect(entry.adapter.session.getState()).toMatchObject({ phase: "ready", pending: 0 });
    expect(seam.draws).not.toHaveBeenCalled();
  });

  it("does not guess which concurrent page an invalid open without a request ID belongs to", async () => {
    await hostedPage(["extension_ui_conversation_v1"], true, ["example", "another"]);
    await act(async () => {
      for (const entry of seam.entries) entry.frame({ kind: "error", error: { code: "invalid", message: "Invalid request" } });
    });
    expect(seam.entries.map((entry) => entry.sent.length)).toEqual([1, 1]);
    expect(seam.draws).not.toHaveBeenCalled();
  });

  it.each([
    { code: "invalid", ready: true, attempts: 2 },
    { code: "invalid", ready: false, attempts: 1 },
    { code: "rejected", ready: true, attempts: 1 },
  ])("falls back to HTTP after $attempts $code open(s) with binding ready=$ready", async ({ code, ready, attempts }) => {
    const entry = await hostedPage(["extension_ui_conversation_v1"], ready);
    for (let index = 0; index < attempts; index++) {
      await act(async () => entry.frame({ kind: "error", request_id: entry.sent[index].request_id, error: { code, message: "Cannot open" } }));
    }
    expect(entry.sent).toHaveLength(attempts);
    expect(seam.draws).toHaveBeenCalledTimes(1);
  });

  it.each(["current", "departed", "conflict"])("presents a %s conversation receipt at most once on the originating visit", async (scenario) => {
    seam.views = [{ sections: [{ key: "section", items: [{ type: "button", key: "open", title: "Discuss", action: { id: "open" } }] }] }];
    const entry = await hostedPage(["extension_ui_conversation_v1"], true);
    await flushSnapshots();
    expect(entry.sent[0]).toMatchObject({ request: "open", context: { conversation_presentations: ["panel"] } });
    await click("Discuss");
    const request = entry.sent.find((item) => item.request === "event")!;
    if (request.request !== "event") throw Error("event expected");
    const { session, epoch, event_id } = request.interaction;
    const conversation = { scope: "list", object_ref: "obj_aaaa", context_ref: "ctx_abcd" };
    const result = scenario === "conflict" ? { conversation, push: { ui: "detail" } } : { conversation };
    const frame = { kind: "receipt", request_id: request.request_id, receipt: { session, epoch, event_id, version: 2, status: "accepted", result } };
    if (scenario === "departed") act(() => navigate("/settings"));
    await act(async () => {
      entry.frame(frame);
      entry.frame(frame);
      entry.frame({ kind: "delta", delta: { protocol: 1, session, epoch, base_version: 1, version: 2, operations: [] } });
    });
    if (scenario === "current") expect(getPanel()).toMatchObject({ kind: "extension-conversation", conversation: { intent: conversation } });
    else expect(getPanel()).toBeNull();
    act(() => closePanel());
    await act(async () => entry.frame(frame));
    expect(getPanel()).toBeNull();
    expect(seam.entries).toHaveLength(1);
  });

  it("offers a streamed push to the full-page navigator before opening a native stack entry", async () => {
    const openPage = vi.fn(() => true);
    await act(async () => root.render(<NativeExtensionUI extension="example" ui="main" openPage={openPage} legacy={(props) => <LegacyExtensionUI {...props} />} />));
    await flushSnapshots();
    await click("Native next");
    expect(openPage).toHaveBeenCalledExactlyOnceWith({ ui: "detail" });
    expect(seam.entries).toHaveLength(1);
    expect(history.state?.extPage).toBeUndefined();
  });

  it.each(["desktop", "browser"])("opens the first streamed view in the %s web renderer", async (hostKind) => {
    if (hostKind === "desktop") vi.stubGlobal("personaDesktop", { platform: "darwin" });
    await mount();
    expect(seam.entries).toHaveLength(1);
    const entry = seam.entries[0];
    expect.soft(entry.adapter.session.getState().error).toBeUndefined();
    expect(entry.sent).toHaveLength(1);
    expect(entry.sent).toMatchObject([{ request: "open", context: { platform: "web" } }]);
    expect(top().textContent).toContain("Native entry");
    expect(seam.draws).not.toHaveBeenCalled();
  });
  it("mounts a chart-gap HTTP page exactly once", async () => {
    seam.views = [gapView()]; await mount();
    expect(seam.draws).toHaveBeenCalledTimes(1);
    expect(top().textContent).toContain("HTTP main");
    expect(seam.entries[0].adapter.session.getState().phase).toBe("closed");
  });
  it("uses one combined native/legacy history stack and returns from legacy detail", async () => {
    seam.views = [nativeView(), gapView()]; await mount();
    await click("Native next");
    expect(history.state.extPage).toBe(2);
    expect(top().textContent).toContain("HTTP detail");
    await click("HTTP next");
    expect(history.state.extPage).toBe(3);
    expect(top().textContent).toContain("HTTP legacy-detail");
    // Legacy descendants never allocate native sessions or install competing popstate stacks.
    expect(seam.entries).toHaveLength(2);
    expect(seam.draws.mock.calls.map(([ui]) => ui)).toEqual(["detail", "legacy-detail"]);
    await act(async () => {
      const popped = new Promise<void>((resolve) => addEventListener("popstate", () => resolve(), { once: true }));
      history.back(); await popped;
    });
    expect(history.state.extPage).toBe(2);
    expect(top().textContent).toContain("HTTP detail");
    expect(top().textContent).not.toContain("HTTP legacy-detail");
    expect(seam.draws).toHaveBeenCalledTimes(2);
    await act(async () => {
      const popped = new Promise<void>((resolve) => addEventListener("popstate", () => resolve(), { once: true }));
      history.back(); await popped;
    });
    expect(top().textContent).toContain("Native entry");
  });
  it("replaces an open overlay's entry when pushing so closing the overlay does not undo the push", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const backSpy = vi.spyOn(history, "back");
    seam.views = [nativeView(), gapView()];
    await mount();
    const onOverlayPop = vi.fn();
    const closeOverlay = openOverlay(onOverlayPop);
    const lenAtOverlay = history.length;
    expect(overlayDepth()).toBe(1);

    await click("Native next");
    closeOverlay();
    await act(async () => { await vi.runAllTimersAsync(); });

    expect(backSpy).not.toHaveBeenCalled();
    expect(onOverlayPop).not.toHaveBeenCalled();
    expect(history.length).toBe(lenAtOverlay);
    expect(overlayDepth()).toBe(0);
    expect(history.state.extPage).toBe(2);
    expect(top().textContent).toContain("HTTP detail");
  });
  it.each(["local", "receipt"])("replaces the eighth page for a %s push without an extra history entry", async (source) => {
    await mount();
    for (let depth = 2; depth <= 8; depth++) await click("Native next");
    expect(host.children).toHaveLength(8);
    const historyLength = history.length;
    const old = seam.entries[7];
    if (source === "local") await click("Native next");
    else {
      const initial = old.adapter.session.getState().snapshot!;
      await act(async () => old.frame({ kind: "snapshot", snapshot: { ...initial, version: 2, view: { sections: [{ key: "section", items: [{ type: "button", key: "next", title: "Receipt next", action: { id: "next" } }] }] } } }));
      await act(async () => [...top().querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === "Receipt next")!.click());
      const request = old.sent.at(-1)!;
      if (request.request !== "event") throw Error("event expected");
      await act(async () => {
        old.frame({ kind: "delta", delta: { protocol: 1, session: initial.session, epoch: initial.epoch, base_version: 2, version: 3, operations: [] } });
        old.frame({ kind: "receipt", request_id: request.request_id, receipt: { session: initial.session, epoch: initial.epoch, event_id: request.interaction.event_id, version: 3, status: "accepted", result: { push: { ui: "receipt-detail" } } } });
      });
      await flushSnapshots();
    }
    expect(host.children).toHaveLength(8);
    expect(history.length).toBe(historyLength);
    expect(history.state.extPage).toBe(8);
    expect(seam.entries).toHaveLength(9);
    expect(old.adapter.session.getState().phase).toBe("closed");
    expect(top().querySelector('[data-native-key="root"]')).not.toBeNull();
  });
  it("opens a new conversation draft for a page's own quick prompt from its native receipt", async () => {
    const sendDraft = vi.spyOn(drafts, "sendDraft").mockReturnValue(true);
    const composeView: View = { sections: [{ key: "section", items: [{ type: "button", key: "compose", title: "Compose", action: { id: "compose" } }] }] };
    seam.views = [composeView];
    await mount();
    const entry = seam.entries[0];
    const initial = entry.adapter.session.getState().snapshot!;
    await click("Compose");
    const request = entry.sent.find((r) => r.request === "event")!;
    if (request.request !== "event") throw Error("event expected");
    await act(async () => {
      entry.frame({ kind: "delta", delta: { protocol: 1, session: initial.session, epoch: initial.epoch, base_version: 1, version: 2, operations: [] } });
      entry.frame({ kind: "receipt", request_id: request.request_id, receipt: { session: initial.session, epoch: initial.epoch, event_id: request.interaction.event_id, version: 2, status: "accepted", result: { open_url: "persona://compose?prompt=today&text=What%20happened%20today%3F" } } });
      for (let i = 0; i < 12; i++) await Promise.resolve();
    });
    expect(sendDraft).toHaveBeenCalledExactlyOnceWith("persona-new", { type: "replace", text: "What happened today?" });
    expect(location.pathname).toBe("/persona/new");
  });
  it("keeps a bare full-page chart identical to non-bare rendering, including its value axis", async () => {
    vi.stubGlobal("ResizeObserver", class {
      constructor(private callback: (entries: Array<{ contentRect: { width: number } }>) => void) {}
      observe() { this.callback([{ contentRect: { width: 500 } }]); }
      disconnect() {}
    });
    const view = structuredClone(overview) as View;
    delete view.refresh_after;
    view.sections.forEach((s, si) => { s.key = `section-${si}`; s.items = s.items.filter((i) => i.type === "chart"); s.items.forEach((i, ii) => { i.key = `item-${si}-${ii}`; }); });
    seam.views = [view]; await mount(true);
    await act(async () => { await import("../extensions/ExtensionChart"); });
    const bareChart = top().querySelector("svg")!.outerHTML;
    expect(seam.draws).not.toHaveBeenCalled();
    await act(async () => root.render(<NativeExtensionUI extension="example" ui="main" bare={false} legacy={(props) => <LegacyExtensionUI {...props} />} />));
    expect(top().querySelector("svg")!.outerHTML).toBe(bareChart);
  });
});
