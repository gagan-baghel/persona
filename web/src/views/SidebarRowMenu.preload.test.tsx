// @vitest-environment jsdom
// A conversation row's menu is in its own chunk; its code is fetched once the pointer or the focus reaches the
// sidebar's rows, so the first ⋯ or right click opens it at once rather than a beat later (#23823).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { seedAgentsDisplay } from "../lib/agents-display";

vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
import { connect, refresh, reset } from "../lib/store";
import type { Machine, Session } from "../lib/types";
const fetched = vi.hoisted(() => ({ count: 0 }));
vi.mock("./ConversationRowMenu", async (load) => {
  fetched.count++;
  return load();
});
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
const hub = vi.fn((url: string) => {
  const path = new URL(url, "http://hub").pathname;
  if (path.endsWith("/api/v1/pins")) return json({ spaces: [], sessions: [] });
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

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  reset();
  seedAgentsDisplay({ show_botmux: true, configured: true });
  localStorage.setItem("persona.agentGrouping", "machine");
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

describe("a conversation row's menu", () => {
  it("is fetched when the rows are reached, once", async () => {
    await render();
    expect(fetched.count).toBe(0);
    const rows = host.querySelector<HTMLElement>("[data-sidebar-rows]")!;
    // the focus reaching a row (the pointer entering the rows goes the same way)
    const first = rows.querySelector<HTMLElement>("a, button")!;
    act(() => first.focus());
    await flush();
    expect(fetched.count).toBe(1);
    act(() => first.blur());
    act(() => first.focus());
    await flush();
    expect(fetched.count).toBe(1);
  });
});
