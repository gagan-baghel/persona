// @vitest-environment jsdom
// Settings › Labs › "Right-hand workspace" (#30419, steps 5 and 6): the chat header's side panel buttons fold into one
// Workspace button, in an Agent chat Session overview's place (its first tab, D3) and in a Persona chat Tasks'. Files,
// Screen and Terminal are the workspace's tabs, so their header buttons go; ⌘J and ⋯ still switch the middle to the
// terminal. Off, the header is as before.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Item, Machine, Session } from "../../lib/types";

const media = vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = (query: string) => ({
    media: query,
    matches: /pointer: *fine|hover: *hover/.test(query),
    addEventListener() {},
    removeEventListener() {},
  });
  g.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };
  g.IntersectionObserver = class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } };
  return {};
});
void media;

const transcript = vi.hoisted(() => ({ items: [] as Item[], loading: false, error: "", hasMore: false, streaming: "", loadingEarlier: false }));
vi.mock("./useTranscript", () => ({ useTranscript: () => transcript }));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }) }));

const { Header } = await import("../shell/chat/ChatView");
const { getState, reset } = await import("../../lib/store");
const { closePanel, getPanel } = await import("../../lib/panel");
const { openAgentMore } = await import("../../test/agent-menu");
const { initI18n, t } = await import("../../i18n");
const { registerModule, resetModulesForTest } = await import("../../core/module-host");
const { SCREEN_PAGE } = await import("../../lib/screen-offer");
const { WORKSPACE_LAB_KEY } = await import("../../lib/labs");
const { CONVERSATION_TASKS } = await import("./conversation-header-placements");
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const sharing = { id: "mac", name: "Mac Studio", online: true, computer: { enabled: true, screen_sharing: true } } as Machine;
const agent = { machine_id: "mac", session_id: "s1", title: "Checks", cwd: "/code", status: "idle", state: "idle" } as Session;
const persona = { machine_id: "mac", session_id: "c1", title: "Persona", status: "idle", state: "idle", assistant: true, agent: "claude" } as Session;

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};
const header = () => host.querySelector("header")!;
const button = (label: string) => header().querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`);
const workspace = () => button(t("chat-chatview.workspace"));
const files = () => button(t("chat-chatview.files"));
const screen = () => button(t("chat-chatview.screen"));
const overviewButton = () => button(t("chat-chatview.session_overview"));
const terminal = () => button(t("lib-terminals.terminal"));
const moreRows = async () => {
  act(() => button(t("chat-chatview.more_actions"))!.click());
  await flush();
  const more = openAgentMore();
  return [...document.querySelectorAll<HTMLElement>('[role="menu"] [role^="menuitem"]'), ...more.querySelectorAll<HTMLElement>('[role^="menuitem"]')];
};
const overview = { id: "overview", open: false, toggle: () => {} };
const drawAgent = (props: { termDot?: boolean; onView?: (v: "chat" | "term") => void } = {}) =>
  act(() => root.render(
    <Header session={agent} title="Checks" machineName="Mac Studio" siblings={[]} onInterrupt={() => {}} view="chat" onView={props.onView ?? (() => {})} termDot={props.termDot} overview={overview} />,
  ));

beforeEach(async () => {
  await initI18n("en");
  localStorage.clear();
  resetModulesForTest();
  registerModule({ id: "live-screen", title: () => "Live screen", description: () => "", standalonePages: [SCREEN_PAGE], load: async () => ({ Standalone: () => null }) });
  vi.stubGlobal("fetch", vi.fn(async () => new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } })));
  // a wide header: the placements' regular scope, where Files and Tasks are toolbar buttons
  const offsetWidth = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "offsetWidth")!.get!;
  vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockImplementation(function (this: HTMLElement) {
    return this.tagName === "HEADER" ? 1280 : offsetWidth.call(this);
  });
  Object.assign(getState(), { machines: [sharing] });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  act(() => closePanel());
  host.remove();
  reset();
  resetModulesForTest();
  localStorage.clear();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("an Agent chat's header", () => {
  it("keeps Session overview, Files, Screen and the terminal switch while the trial is off", async () => {
    drawAgent();
    await flush();
    expect(overviewButton()).not.toBeNull();
    expect(files()).not.toBeNull();
    expect(screen()).not.toBeNull();
    expect(terminal()).not.toBeNull();
    expect(workspace()).toBeNull();
  });

  it("has one Workspace button in Session overview's place while the trial is on, opening the side panel at the overview", async () => {
    localStorage.setItem(WORKSPACE_LAB_KEY, "1");
    drawAgent();
    await flush();
    expect(workspace()).not.toBeNull();
    expect(overviewButton()).toBeNull();
    expect(files()).toBeNull();
    expect(screen()).toBeNull();
    expect(terminal()).toBeNull();
    // no ⌘B handler is registered here (App registers it): the button falls back to the overview, the first tab
    act(() => workspace()!.click());
    expect(getPanel()).toEqual({ kind: "overview", mid: "mac", sid: "s1" });
    drawAgent();
    expect(workspace()!.getAttribute("aria-pressed")).toBe("true");
  });

  it("carries the terminal's dot while the terminal waits on a dialog", async () => {
    localStorage.setItem(WORKSPACE_LAB_KEY, "1");
    drawAgent({ termDot: true });
    await flush();
    expect(workspace()!.querySelector("[data-terminal-waits]") ?? workspace()!.parentElement!.querySelector("[data-terminal-waits]")).not.toBeNull();
  });

  it("keeps the switch to the terminal in ⋯", async () => {
    localStorage.setItem(WORKSPACE_LAB_KEY, "1");
    const onView = vi.fn();
    drawAgent({ onView });
    await flush();
    const row = (await moreRows()).find((r) => r.textContent?.includes(t("lib-terminals.terminal")));
    expect(row).toBeTruthy();
    act(() => row!.click());
    expect(onView).toHaveBeenCalledWith("term");
  });
});

describe("a Persona chat's header", () => {
  it("has the Workspace button in Tasks' place, opening the chat's tasks, and no Screen button, while the trial is on", async () => {
    localStorage.setItem(WORKSPACE_LAB_KEY, "1");
    const onSelect = vi.fn();
    act(() => root.render(
      <Header session={persona} title="Persona" machineName="Mac Studio" siblings={[]} onInterrupt={() => {}} assistant placement={{ id: CONVERSATION_TASKS, checked: false, onSelect }} />,
    ));
    await flush();
    expect(button(t("sidepanel.conversation_tasks"))).toBeNull();
    expect(screen()).toBeNull();
    act(() => workspace()!.click());
    expect(onSelect).toHaveBeenCalledWith(CONVERSATION_TASKS);
  });

  it("keeps Tasks and Screen while the trial is off", async () => {
    act(() => root.render(
      <Header session={persona} title="Persona" machineName="Mac Studio" siblings={[]} onInterrupt={() => {}} assistant placement={{ id: CONVERSATION_TASKS, checked: false, onSelect: () => {} }} />,
    ));
    await flush();
    expect(workspace()).toBeNull();
    expect(button(t("sidepanel.conversation_tasks"))).not.toBeNull();
    expect(screen()).not.toBeNull();
  });
});
