// @vitest-environment jsdom
// By machine, the computers as tabs over the list (#22669): All computers, then each one; a computer's tab shows its
// workspaces alone, without its heading, and the choice stays in this browser. The Pinned group's rows are dragged into
// a new order, which goes to the hub's pin list (PUT /pins) that every device lists them by.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { seedAgentsDisplay } from "../lib/agents-display";

vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
import { t } from "../i18n";
import { connect, refresh, reset } from "../lib/store";
import type { Machine, Session } from "../lib/types";
import { Sidebar } from "./shell/navigation/Sidebar";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

class FakeSocket {
  static OPEN = 1;
  readyState = 0;
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: string }) => void) | null = null;
  onclose: ((ev: { code: number }) => void) | null = null;
  send() {}
  close() { this.readyState = 3; }
}

const machines: Machine[] = [{ id: "mac", name: "工作电脑", online: true }, { id: "studio", name: "工作室", online: true }];
const row = (machine_id: string, session_id: string, title: string, space: string): Session => ({
  machine_id, session_id, title, cwd: `/code/${space}`, status: "working", state: "working", space_id: `sp-${space}`, space_name: space, slot_id: `t-${session_id}`,
});
const sessions = [
  row("mac", "s1", "改发布脚本", "weather"),
  row("mac", "s2", "补单元测试", "weather"),
  row("studio", "s3", "迁移博客", "blog"),
  row("studio", "s4", "整理照片", "photos"),
];

const json = (body: unknown) => Promise.resolve(new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } }));
let pins = { spaces: [] as string[], sessions: [] as string[] };
const puts: unknown[] = [];
const hub = vi.fn((url: string, init?: RequestInit) => {
  const path = new URL(url, "http://hub").pathname;
  if (path.endsWith("/api/v1/pins")) {
    if (init?.method === "PUT") {
      const body = JSON.parse(String(init.body));
      puts.push(body);
      pins = body;
    }
    return json(pins);
  }
  if (path.endsWith("/api/v1/sessions")) return json({ sessions });
  if (path.endsWith("/api/v1/machines")) return json({ machines });
  return json({});
});

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};
const render = async () => {
  await refresh();
  connect();
  act(() => root.render(<Sidebar route={{ name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />));
  await flush();
};
const block = () => host.querySelector<HTMLElement>("[data-sidebar-agents]")!;
const tabs = () => [...block().querySelectorAll<HTMLButtonElement>("[data-machine-tabs] [role=radio]")];
/** The Agents shown under the controls, the Pinned group aside. */
const listed = () => [...block().querySelectorAll<HTMLElement>("a, [role=link], button")].map((e) => e.textContent ?? "").filter((x) => sessions.some((s) => x.includes(s.title!)));
const headings = () => machines.map((m) => m.name).filter((name) => [...block().querySelectorAll("button[aria-expanded]")].some((b) => b.textContent?.includes(name)));

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  reset();
  seedAgentsDisplay({ show_botmux: true, configured: true });
  localStorage.setItem("persona.agentGrouping", "machine");
  pins = { spaces: [], sessions: [] };
  puts.length = 0;
  vi.stubGlobal("WebSocket", FakeSocket);
  vi.stubGlobal("fetch", hub);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  vi.unstubAllGlobals();
});

describe("the machine tabs", () => {
  // #23823: a strip 200 px wide whose second computer's tab sits past its fade
  it("bring a chosen tab that sits past the strip's edge into view, gliding as reduced motion allows", async () => {
    const rect = Object.getOwnPropertyDescriptor(Element.prototype, "getBoundingClientRect")!;
    const scrolls: ScrollToOptions[] = [];
    const box = (left: number, right: number) => ({ left, right, top: 0, bottom: 28, width: right - left, height: 28, x: left, y: 0, toJSON: () => ({}) });
    Object.defineProperty(Element.prototype, "getBoundingClientRect", { configurable: true, value(this: Element) {
      if (this.hasAttribute("data-machine-tabs")) return box(0, 200);
      if (this.getAttribute("role") === "radio") return this.textContent === "工作室" ? box(180, 250) : box(10, 90);
      return box(0, 0);
    } });
    Object.defineProperty(HTMLElement.prototype, "scrollBy", { configurable: true, value(o: ScrollToOptions) { scrolls.push(o); } });
    // the strip's tabs are wider than it (a row that fits has nothing to scroll)
    Object.defineProperty(HTMLElement.prototype, "scrollWidth", { configurable: true, get(this: HTMLElement) { return this.hasAttribute("data-machine-tabs") ? 260 : 0; } });
    Object.defineProperty(HTMLElement.prototype, "clientWidth", { configurable: true, get(this: HTMLElement) { return this.hasAttribute("data-machine-tabs") ? 200 : 0; } });
    try {
      await render();
      expect(scrolls).toEqual([]);
      await act(async () => tabs()[2].click());
      await flush();
      // its right edge 250, the strip's 200 less the 16 px fade: 66 px further
      expect(scrolls).toEqual([{ left: 66, behavior: "smooth" }]);
    } finally {
      Object.defineProperty(Element.prototype, "getBoundingClientRect", rect);
      delete (HTMLElement.prototype as { scrollBy?: unknown }).scrollBy;
      delete (HTMLElement.prototype as { scrollWidth?: unknown }).scrollWidth;
      delete (HTMLElement.prototype as { clientWidth?: unknown }).clientWidth;
    }
  });

  it("show one computer's workspaces alone, and every computer again", async () => {
    await render();
    expect(tabs().map((b) => b.textContent)).toEqual([t("sidebar.machine_tabs_all"), "工作电脑", "工作室"]);
    expect(tabs()[0].getAttribute("aria-checked")).toBe("true");
    expect(headings()).toEqual(["工作电脑", "工作室"]);

    await act(async () => tabs()[2].click());
    await flush();
    expect(tabs()[2].getAttribute("aria-checked")).toBe("true");
    expect(headings()).toEqual([]);
    expect(listed().join("|")).toContain("迁移博客");
    expect(listed().join("|")).not.toContain("改发布脚本");
    expect(localStorage.getItem("persona.agentMachineTab")).toBe("studio");

    await act(async () => tabs()[0].click());
    await flush();
    expect(headings()).toEqual(["工作电脑", "工作室"]);
    expect(listed().join("|")).toContain("改发布脚本");
  });

  it("keep the computer chosen last, and are not there for one computer", async () => {
    localStorage.setItem("persona.agentMachineTab", "mac");
    await render();
    expect(tabs()[1].getAttribute("aria-checked")).toBe("true");
    expect(listed().join("|")).not.toContain("迁移博客");
    act(() => root.unmount());
    root = createRoot(host);
    machines.splice(1, 1);
    try {
      reset();
      await render();
      expect(tabs()).toEqual([]);
    } finally {
      machines.push({ id: "studio", name: "工作室", online: true });
    }
  });
});

describe("dragging a pinned Agent", () => {
  /** A drag event as a browser fires it: a pointer's height and the transfer the page writes the row's key into. */
  const drag = (type: string, el: Element, clientY = 0) => {
    const ev = new MouseEvent(type, { bubbles: true, cancelable: true, clientY });
    Object.defineProperty(ev, "dataTransfer", { value: { setData() {}, effectAllowed: "", dropEffect: "" } });
    el.dispatchEvent(ev);
  };
  const pinRows = () => [...block().querySelectorAll<HTMLElement>("[data-pin-row]")];

  it("puts it where it is dropped and tells the hub the new order", async () => {
    pins = { spaces: [], sessions: ["mac/s1", "studio/s3", "studio/s4"] };
    await render();
    expect(pinRows().map((r) => r.dataset.pinRow)).toEqual(["mac/s1", "studio/s3", "studio/s4"]);
    const [first, , last] = pinRows();
    act(() => drag("dragstart", first));
    // over the lower half of the last row (jsdom's rows have no height: any height below their top is the lower half)
    act(() => drag("dragover", last, 10));
    expect(last.querySelector("[data-pin-line]")).not.toBeNull();
    await act(async () => drag("drop", last, 10));
    await act(async () => { await vi.dynamicImportSettled(); });
    await flush();
    expect(puts).toEqual([{ spaces: [], sessions: ["studio/s3", "studio/s4", "mac/s1"] }]);
    expect(pinRows().map((r) => r.dataset.pinRow)).toEqual(["studio/s3", "studio/s4", "mac/s1"]);
    expect(block().querySelector("[data-pin-line]")).toBeNull();
  });

  it("changes nothing for a drop on the row it started from", async () => {
    pins = { spaces: [], sessions: ["mac/s1", "studio/s3"] };
    await render();
    const [first] = pinRows();
    act(() => drag("dragstart", first));
    act(() => drag("dragover", first, 10));
    await act(async () => drag("drop", first, 10));
    act(() => drag("dragend", first));
    await flush();
    expect(puts).toEqual([]);
  });
});
