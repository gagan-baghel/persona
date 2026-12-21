// @vitest-environment jsdom
// Component & interaction tests for UI v18 primitives in ExtensionView:
// 1. Field.bind zero-RPC local model mirroring + visible & $expr reactivity + three-state merge + secret guard.
// 2. Action.copy across buttons, rows and row menus with zero RPCs.
// 3. Multi-column compact form rows (Section.columns + Component.span) and restrained reading width.
// 4. Collapsible sections (Section.collapsible + Section.collapsed) preserving form drafts.
// 5. Side Sheet drawer (Push.presentation: "sheet") preserving underlying page state & closing cleanly.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { loadPages } from "../../lib/lazy-page";
import { resetPendingClipboardClear } from "../../lib/extension-copy";
import { ExtensionUIStreamSession } from "../../lib/extension-ui-stream";
import type { UIStreamRequest, UIStreamSnapshot } from "../../lib/extension-wire";
import { ExtensionStreamSections } from "../extensions/ExtensionStreamSections";

type DrawReq = { ui: string; state?: string; resolve: (view: unknown) => void };
type ActReq = { ui: string; action: string; state?: string; values?: Record<string, string>; resolve: (res: unknown) => void };

const mock = vi.hoisted(() => ({
  draws: [] as DrawReq[],
  acts: [] as ActReq[],
  toasts: [] as Array<{ text: string; tone?: string }>,
}));

vi.mock("../../lib/extension-ui", async (original) => {
  const real = await original<typeof import("../../lib/extension-ui")>();
  return {
    ...real,
    renderUI: (_ext: string, ui: string, _ctx: unknown, state?: string) =>
      new Promise((resolve) => mock.draws.push({ ui, state, resolve: (v) => resolve(real.readView(v)) })),
    actUI: (_ext: string, ui: string, action: string, opts: { state?: string; values?: Record<string, string> } = {}) =>
      new Promise((resolve) => mock.acts.push({
        ui,
        action,
        state: opts.state,
        values: opts.values,
        resolve: (r: unknown) => {
          const obj = r as Record<string, unknown>;
          resolve({
            ...obj,
            ...(obj.view ? { view: real.readView(obj.view) } : {}),
          });
        },
      })),
  };
});

vi.mock("../../lib/store", async (original) => ({
  ...(await original<typeof import("../../lib/store")>()),
  onHubEvent: () => () => {},
}));

vi.mock("../../ui/atoms", async (original) => ({
  ...(await original<typeof import("../../ui/atoms")>()),
  toast: (text: string, tone?: string) => { mock.toasts.push({ text, tone }); },
}));

import { LegacyExtensionUI } from "./ExtensionView";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.IS_REACT_ACT_ENVIRONMENT = true;
  g.matchMedia = (q: string) => ({ matches: q.includes("min-width"), addEventListener() {}, removeEventListener() {} });
});

let host: HTMLDivElement;
let root: Root;

const settle = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};

const resolveDraw = async (view: unknown) => {
  const req = mock.draws.shift();
  expect(req, "expected pending renderUI request").toBeTruthy();
  await act(async () => req!.resolve(view));
  await settle();
  return req!;
};

const resolveAct = async (res: unknown) => {
  const req = mock.acts.shift();
  expect(req, "expected pending actUI request").toBeTruthy();
  await act(async () => req!.resolve(res));
  await settle();
  return req!;
};

const typeInput = async (input: HTMLInputElement | HTMLTextAreaElement, value: string) => {
  await act(async () => {
    const proto = input instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
    Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(input, value);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await settle();
};

beforeAll(() => loadPages(), 60_000);

beforeEach(() => {
  mock.draws = [];
  mock.acts = [];
  mock.toasts = [];
  resetPendingClipboardClear();
  Object.defineProperty(document, "visibilityState", { configurable: true, get: () => "visible" });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  resetPendingClipboardClear();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("ExtensionView UI v18 primitives", () => {
  it("mirrors Field.bind edits to local View.model with zero RPCs, updates visible/$expr, submits under field.name, and never binds secret fields", async () => {
    await act(async () => root.render(<LegacyExtensionUI extension="demo" ui="config" history={false} />));
    await resolveDraw({
      title: "Connection Profile",
      model: { auth_mode: "token", tls: false },
      sections: [{
        title: "Endpoint",
        columns: 2,
        items: [
          {
            type: "field",
            name: "auth_field",
            bind: "auth_mode",
            kind: "choice",
            label: "Authentication",
            value: "token",
            choices: [{ value: "token", title: "API Token" }, { value: "oauth", title: "OAuth" }],
          },
          { type: "field", name: "tls_field", bind: "tls", kind: "toggle", label: "Require TLS", value: "false" },
          { type: "field", name: "host_field", bind: "host", kind: "text", label: "Host", value: "api.example.com" },
          { type: "field", name: "secret_field", bind: "secret_leak", kind: "secret", label: "Secret" },
          {
            type: "field",
            name: "oauth_client",
            kind: "text",
            label: "OAuth Client ID",
            visible: { $expr: ["eq", ["get", "auth_mode"], "oauth"] },
          },
          {
            type: "text",
            text: { $expr: ["fmt", "Target: {0}", ["get", "host"]] },
            visible: { $expr: ["eq", ["get", "tls"], true] },
            span: "full",
          },
          { type: "button", title: "Save", action: { id: "save", submit: true } },
        ],
      }],
    });

    // Initially OAuth Client ID and TLS summary are hidden
    expect(host.querySelector("#extension-ui-oauth_client")).toBeNull();
    expect(host.textContent).not.toContain("Target:");

    // Switch choice field bound to auth_mode -> zero RPC, reveals OAuth Client ID immediately
    const oauthRadio = [...host.querySelectorAll<HTMLButtonElement>('[role="radio"]')].find((b) => b.textContent === "OAuth")!;
    await act(async () => oauthRadio.click());
    await settle();
    expect(mock.acts).toHaveLength(0);
    expect(host.querySelector("#extension-ui-oauth_client")).not.toBeNull();

    // Toggle bound to tls -> reveals live $expr text; typing in host_field updates it immediately
    const tlsSwitch = host.querySelector<HTMLButtonElement>('[role="switch"]')!;
    await act(async () => tlsSwitch.click());
    await settle();
    expect(host.textContent).toContain("Target: api.example.com");

    const hostInput = host.querySelector<HTMLInputElement>("#extension-ui-host_field")!;
    await typeInput(hostInput, "edge.example.com");
    expect(host.textContent).toContain("Target: edge.example.com");
    expect(mock.acts).toHaveLength(0);

    // Submit sends field.name keys (NOT bind keys)
    const saveBtn = [...host.querySelectorAll("button")].find((b) => b.textContent === "Save")!;
    await act(async () => saveBtn.click());
    await settle();
    const submitted = await resolveAct({
      view: {
        title: "Connection Profile",
        model: { auth_mode: "token", tls: false },
        sections: [{
          title: "Endpoint",
          items: [
            { type: "field", name: "auth_field", bind: "auth_mode", kind: "choice", label: "Authentication", value: "token", choices: [{ value: "token" }, { value: "oauth" }] },
            { type: "field", name: "oauth_client", kind: "text", label: "OAuth Client ID", visible: { $expr: ["eq", ["get", "auth_mode"], "oauth"] } },
          ],
        }],
      },
    });
    expect(submitted.values).toMatchObject({
      auth_field: "oauth",
      tls_field: "true",
      host_field: "edge.example.com",
      secret_field: "",
    });
    expect(submitted.values).not.toHaveProperty("auth_mode");
    expect(submitted.values).not.toHaveProperty("tls");
    // Fresh snapshot returned by submit resets local draft so server state wins cleanly
    expect(host.querySelector("#extension-ui-oauth_client")).toBeNull();
  });

  it("evaluates dynamic Action.values for plain presses, form submits and row controls using the latest model", async () => {
    const selected = { $expr: ["fmt", "B={0}", ["get", "batch"]] };
    await act(async () => root.render(<LegacyExtensionUI extension="demo" ui="reactive" history={false} />));
    await resolveDraw({
      model: { batch: 32 },
      sections: [{ items: [
        { type: "field", key: "batch", name: "batch_field", bind: "batch", kind: "number", label: "Batch", value: "32" },
        { type: "button", title: "Preview", action: { id: "preview", values: { selected_batch: selected, mode: "full" } } },
        { type: "button", title: "Save", action: { id: "save", submit: true, values: { selected_batch: selected, mode: "full" } } },
        { type: "row", title: "Power", control: { kind: "switch", name: "power", on: false, action: { id: "toggle", values: { selected_batch: selected, mode: "full", power: "from-action" } } } },
      ] }],
    });
    await typeInput(host.querySelector<HTMLInputElement>("#extension-ui-batch_field")!, "256");

    await act(async () => [...host.querySelectorAll("button")].find((b) => b.textContent === "Preview")!.click());
    await settle();
    const preview = await resolveAct({});
    expect(preview.values).toEqual({ selected_batch: "B=256", mode: "full" });

    await act(async () => [...host.querySelectorAll("button")].find((b) => b.textContent === "Save")!.click());
    await settle();
    const saved = await resolveAct({});
    expect(saved.values).toMatchObject({ batch_field: "256", selected_batch: "B=256", mode: "full" });
    expect(saved.values).not.toHaveProperty("batch");

    await act(async () => host.querySelector<HTMLButtonElement>('[role="switch"]')!.click());
    await settle();
    const toggled = await resolveAct({});
    expect(toggled.values).toEqual({ selected_batch: "B=256", mode: "full", power: "true" });
    for (const request of [preview, saved, toggled]) expect(JSON.stringify(request.values)).not.toContain("$expr");
  });

  it("executes Action.copy locally across buttons and rows with zero RPCs", async () => {
    const writeText = vi.fn(async () => {});
    vi.stubGlobal("navigator", { clipboard: { writeText } });

    await act(async () => root.render(<LegacyExtensionUI extension="demo" ui="keys" history={false} />));
    await resolveDraw({
      title: "Credentials",
      no_cache: true,
      sections: [{
        title: "Tokens",
        items: [
          {
            type: "row",
            title: "Webhook Secret",
            value: "whsec_••••42",
            action: { id: "copy-row", copy: { text: "whsec_demo_42", sensitive: true, clear_after_seconds: 30, label: "Webhook Secret" } },
          },
          {
            type: "button",
            title: "Copy Endpoint",
            action: { id: "copy-btn", copy: { text: "https://hooks.example.com/v1", toast: "Endpoint copied" } },
          },
        ],
      }],
    });

    const rowBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes("Webhook Secret"))!;
    await act(async () => rowBtn.click());
    await settle();
    expect(writeText).toHaveBeenCalledWith("whsec_demo_42");
    expect(mock.acts).toHaveLength(0);
    expect(mock.toasts[0]?.tone).toBe("ok");
    expect(mock.toasts[0]?.text).toContain("30");

    const copyBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes("Copy Endpoint"))!;
    await act(async () => copyBtn.click());
    await settle();
    expect(writeText).toHaveBeenCalledWith("https://hooks.example.com/v1");
    expect(mock.acts).toHaveLength(0);
    expect(mock.toasts[1]).toEqual({ text: "Endpoint copied", tone: "ok" });
  });

  it("renders multi-column field grids with Component.span, restrained width, and collapsible sections that preserve typed values", async () => {
    await act(async () => root.render(<LegacyExtensionUI extension="demo" ui="form" history={false} />));
    await resolveDraw({
      title: "Server Setup",
      sections: [
        {
          title: "Primary",
          columns: 2,
          items: [
            { type: "field", name: "region", kind: "text", label: "Region", value: "us-east" },
            { type: "field", name: "port", kind: "number", label: "Port", value: "8443" },
            { type: "field", name: "notes", kind: "multiline", label: "Notes", span: "full", value: "" },
          ],
        },
        {
          title: "Advanced TLS",
          collapsible: true,
          collapsed: true,
          items: [
            { type: "field", name: "ca_bundle", kind: "text", label: "CA Bundle", value: "/etc/ssl/ca.pem" },
          ],
        },
      ],
    });

    // Restrained reading width container on form view
    expect(host.querySelector('[data-form-layout="restrained"]')?.className).toContain("max-w-[760px]");
    const grid = host.querySelector('[data-field-grid="2"]')!;
    expect(grid).not.toBeNull();
    const spans = [...grid.querySelectorAll("[data-item-span]")].map((el) => el.getAttribute("data-item-span"));
    expect(spans).toEqual(["auto", "auto", "full"]);

    // Collapsible section starts collapsed (aria-expanded="false")
    const toggleBtn = [...host.querySelectorAll<HTMLButtonElement>("button[aria-expanded]")].find((b) => b.textContent?.includes("Advanced TLS"))!;
    expect(toggleBtn.getAttribute("aria-expanded")).toBe("false");

    // Expand, edit field, collapse, and expand again -> typed value preserved
    await act(async () => toggleBtn.click());
    await settle();
    expect(toggleBtn.getAttribute("aria-expanded")).toBe("true");
    const caInput = host.querySelector<HTMLInputElement>("#extension-ui-ca_bundle")!;
    await typeInput(caInput, "/custom/ca.pem");
    expect(caInput.value).toBe("/custom/ca.pem");

    await act(async () => toggleBtn.click());
    await settle();
    expect(toggleBtn.getAttribute("aria-expanded")).toBe("false");

    await act(async () => toggleBtn.click());
    await settle();
    expect(host.querySelector<HTMLInputElement>("#extension-ui-ca_bundle")?.value).toBe("/custom/ca.pem");
  });

  it("opens Push.presentation: sheet in a Side Sheet drawer without disturbing underlying page drafts, and closes on pop, ESC, or backdrop click", async () => {
    await act(async () => root.render(<LegacyExtensionUI extension="demo" ui="main" history={false} />));
    await resolveDraw({
      title: "Main Form",
      sections: [{
        items: [
          { type: "field", name: "draft_title", kind: "text", label: "Title", value: "Initial" },
          { type: "row", title: "Inspect Item", action: { id: "open-sheet", push: { ui: "inspector", state: "item=42", title: "Inspector", presentation: "sheet" } } },
          { type: "row", title: "Open Full Page", action: { id: "open-page", push: { ui: "detail", state: "item=42", title: "Full Detail", presentation: "page" } } },
        ],
      }],
    });

    // Type an unsaved draft on the underlying page before opening the sheet
    await typeInput(host.querySelector<HTMLInputElement>("#extension-ui-draft_title")!, "Unsaved draft");

    // Open sheet
    const inspectRow = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes("Inspect Item"))!;
    await act(async () => inspectRow.click());
    await settle();

    const sheetEl = document.body.querySelector('[data-testid="extension-sheet"]');
    expect(sheetEl).not.toBeNull();
    expect(sheetEl?.getAttribute("role")).toBe("dialog");
    expect(sheetEl?.textContent).toContain("Inspector");

    // Resolve sheet's view draw with a new title and a Save button returning { pop: true }
    const sheetDraw = await resolveDraw({
      title: "Item #42 Details",
      sections: [{
        items: [
          { type: "text", text: "Detailed diagnostics for item 42" },
          { type: "button", title: "Apply & Close", action: { id: "apply" } },
        ],
      }],
    });
    expect(sheetDraw.ui).toBe("inspector");
    expect(sheetDraw.state).toBe("item=42");
    expect(document.body.querySelector('[data-testid="extension-sheet"] h2')?.textContent).toBe("Item #42 Details");
    expect(document.body.querySelector('[data-testid="extension-sheet"]')?.textContent).toContain("Detailed diagnostics for item 42");

    // Underlying page stayed mounted with its unsaved draft intact
    expect(host.querySelector<HTMLInputElement>("#extension-ui-draft_title")?.value).toBe("Unsaved draft");

    // Action returning { pop: true } closes the sheet
    const applyBtn = [...document.body.querySelectorAll<HTMLButtonElement>('[data-testid="extension-sheet"] button')].find((b) => b.textContent === "Apply & Close")!;
    await act(async () => applyBtn.click());
    await settle();
    await resolveAct({ pop: true, toast: "Applied" });
    expect(document.body.querySelector('[data-testid="extension-sheet"]')).toBeNull();
    expect(host.querySelector<HTMLInputElement>("#extension-ui-draft_title")?.value).toBe("Unsaved draft");

    // Re-open sheet and verify ESC closes it
    await act(async () => inspectRow.click());
    await settle();
    await resolveDraw({ title: "Reopened", sections: [{ items: [{ type: "text", text: "Ok" }] }] });
    expect(document.body.querySelector('[data-testid="extension-sheet"]')).not.toBeNull();
    await act(async () => { window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })); });
    await settle();
    expect(document.body.querySelector('[data-testid="extension-sheet"]')).toBeNull();

    // Re-open sheet and verify backdrop click closes it
    await act(async () => inspectRow.click());
    await settle();
    await resolveDraw({ title: "Backdrop test", sections: [{ items: [{ type: "text", text: "Ok" }] }] });
    const backdrop = document.body.querySelector<HTMLElement>('[data-testid="extension-sheet-backdrop"]')!;
    await act(async () => { backdrop.dispatchEvent(new MouseEvent("mousedown", { bubbles: true })); });
    await settle();
    expect(document.body.querySelector('[data-testid="extension-sheet"]')).toBeNull();

    // Regular presentation: "page" still uses the full-page navigation stack (no sheet overlay)
    const fullRow = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes("Open Full Page"))!;
    await act(async () => fullRow.click());
    await settle();
    expect(document.body.querySelector('[data-testid="extension-sheet"]')).toBeNull();
    const pageDraw = await resolveDraw({ title: "Full Detail", sections: [{ items: [{ type: "text", text: "Full page content" }] }] });
    expect(pageDraw.ui).toBe("detail");
    expect(host.textContent).toContain("Full page content");
  });

  it("preserves unsaved bound field drafts across background redraws (three-state merge) and runs row-menu Action.copy locally", async () => {
    const writeText = vi.fn(async () => {});
    vi.stubGlobal("navigator", { clipboard: { writeText } });

    const makeView = (subtitle: string) => ({
      title: "Profiles",
      model: { mode: "basic" },
      sections: [{
        items: [
          {
            type: "field",
            key: "mode",
            name: "mode_field",
            bind: "mode",
            kind: "choice",
            label: "Mode",
            value: "basic",
            choices: [{ value: "basic", title: "Basic" }, { value: "custom", title: "Custom" }],
          },
          {
            type: "text",
            key: "hint",
            text: subtitle,
            visible: { $expr: ["eq", ["get", "mode"], "custom"] },
          },
          {
            type: "row",
            key: "r1",
            title: "Staging Key",
            actions: [{ title: "Copy Key", action: { id: "copy-menu", copy: { text: "stg_key_99", toast: "Staging key copied" } } }],
          },
        ],
      }],
    });

    await act(async () => root.render(<LegacyExtensionUI extension="demo" ui="profiles" revision="v1" history={false} />));
    await resolveDraw(makeView("Custom mode active v1"));
    expect(host.textContent).not.toContain("Custom mode active");

    // Local bound edit reveals the conditional text with zero RPC
    const customRadio = [...host.querySelectorAll<HTMLButtonElement>('[role="radio"]')].find((b) => b.textContent === "Custom")!;
    await act(async () => customRadio.click());
    await settle();
    expect(host.textContent).toContain("Custom mode active v1");

    // Background redraw (revision changes) arrives with server snapshot still "basic":
    // unsubmitted form draft wins over server snapshot so conditional UI stays visible
    await act(async () => root.render(<LegacyExtensionUI extension="demo" ui="profiles" revision="v2" history={false} />));
    await resolveDraw(makeView("Custom mode active v2"));
    expect(host.textContent).toContain("Custom mode active v2");

    // Row overflow menu Action.copy runs locally without calling actUI
    const moreBtn = host.querySelector<HTMLButtonElement>('button[aria-haspopup="menu"]')!;
    await act(async () => moreBtn.click());
    await settle();
    const copyMenuItem = [...document.body.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')].find((b) => b.textContent?.includes("Copy Key"))!;
    expect(copyMenuItem).toBeTruthy();
    await act(async () => copyMenuItem.click());
    await settle();
    expect(writeText).toHaveBeenCalledWith("stg_key_99");
    expect(mock.acts).toHaveLength(0);
    expect(mock.toasts.at(-1)).toEqual({ text: "Staging key copied", tone: "ok" });
  });

  it("keeps native section folds independent across toggles and reordered snapshots", async () => {
    const identity = { owner: "o1", hubGroup: "g1", extension: "demo", contribution: "form", navigation: "nav1" };
    const session = new ExtensionUIStreamSession({
      identity,
      context: { platform: "web", ui_version: 18, stream: { protocol: 1, components: ["text"] } },
      transport: { send: async () => {} },
    });
    const snapshot: UIStreamSnapshot = {
      protocol: 1, session: "s1", epoch: "e1", version: 1, root_key: "root",
      view: { sections: [
        { key: "first", title: "First", collapsible: true, items: [{ key: "one", type: "text", text: "One" }] },
        { key: "second", title: "Second", collapsible: true, collapsed: true, items: [{ key: "two", type: "text", text: "Two" }] },
      ] },
    };
    const headers = () => [...host.querySelectorAll<HTMLButtonElement>("[data-section-collapsible] button[aria-expanded]")];
    const folds = () => headers().map((button) => [button.textContent, button.getAttribute("aria-expanded")]);
    try {
      await act(async () => root.render(<ExtensionStreamSections identity={identity} availableAdapter={session} fallback={null} />));
      await act(async () => { expect(session.receiveSnapshot(snapshot)).toBe(true); });
      expect(folds()).toEqual([["First", "true"], ["Second", "false"]]);
      await act(async () => headers()[0].click());
      expect(folds()).toEqual([["First", "false"], ["Second", "false"]]);
      await act(async () => headers()[1].click());
      expect(folds()).toEqual([["First", "false"], ["Second", "true"]]);
      await act(async () => {
        expect(session.receiveSnapshot({ ...snapshot, version: 2, view: { sections: [...snapshot.view.sections].reverse() } })).toBe(true);
      });
      expect(folds()).toEqual([["Second", "true"], ["First", "false"]]);
    } finally {
      await act(async () => { session.close(); });
    }
  });

  it("supports Field.bind visibility and local Action.copy inside native stream sections without sending stream events", async () => {
    const writeText = vi.fn(async () => {});
    vi.stubGlobal("navigator", { clipboard: { writeText } });
    const sent: UIStreamRequest[] = [];
    let seq = 0;
    const identity = { owner: "o1", hubGroup: "g1", extension: "demo", contribution: "form", navigation: "nav1" };
    const session = new ExtensionUIStreamSession({
      identity,
      id: () => `req-${++seq}`,
      context: { platform: "web", ui_version: 18, stream: { protocol: 1, components: ["field", "text", "button"] } },
      transport: { send: async (r) => { sent.push(r); } },
    });
    const snapshot: UIStreamSnapshot = {
      protocol: 1,
      session: "s1",
      epoch: "e1",
      version: 1,
      root_key: "root",
      view: {
        model: { use_proxy: false },
        sections: [{
          key: "sec",
          items: [
            { type: "field", key: "f-proxy", name: "proxy_on", bind: "use_proxy", kind: "toggle", label: "Use Proxy", value: "false" },
            { type: "text", key: "t-proxy", text: "Proxy enabled", visible: { $expr: ["eq", ["get", "use_proxy"], true] } },
            { type: "button", key: "b-copy", title: "Copy Config", action: { id: "copy-cfg", copy: { text: "proxy=1", toast: "Config copied" } } },
          ],
        }],
      },
    };
    try {
      await act(async () => root.render(<ExtensionStreamSections identity={identity} availableAdapter={session} fallback={<p>fallback</p>} />));
      await act(async () => { expect(session.receiveSnapshot(snapshot)).toBe(true); });
      await settle();

      expect(host.textContent).not.toContain("Proxy enabled");
      const toggle = host.querySelector<HTMLButtonElement>('[role="switch"]')!;
      await act(async () => toggle.click());
      await settle();
      expect(host.textContent).toContain("Proxy enabled");

      const copyBtn = [...host.querySelectorAll("button")].find((b) => b.textContent === "Copy Config")!;
      await act(async () => copyBtn.click());
      await settle();
      expect(writeText).toHaveBeenCalledWith("proxy=1");
      expect(mock.toasts.at(-1)).toEqual({ text: "Config copied", tone: "ok" });
      expect(sent.filter((r) => r.request === "event")).toHaveLength(0);
    } finally {
      await act(async () => { session.close(); });
    }
  });
});
