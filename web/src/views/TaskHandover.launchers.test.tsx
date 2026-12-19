// @vitest-environment jsdom
// Handing a to-do to a new agent goes through New Agent itself (#26246), as on iOS (TodoHandoffSheet › NewChatView) and
// the Inbox's "New agent…": the dialog's New agent tab keeps what to tell it and the preview, and its button opens New
// Agent with the item; the computer, folder and launcher are New Agent's (its own tests cover them). On a phone the
// dialog's buttons are its sheet's footer (#11511); Existing agent is searched (#26217). The hub is faked; the data made up.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../i18n";
import { onOpenNewAgent, type NewAgentPreset } from "../lib/new-agent";
import { getState, upsertSession } from "../lib/store";
import type { Machine, Session } from "../lib/types";

// wide unless a case says it is a phone (lib/viewport.ts keeps one list per query and reads `matches` each time)
const screen = vi.hoisted(() => ({ phone: false }));
vi.hoisted(() => {
  window.matchMedia = ((query: string) => ({
    get matches() {
      return screen.phone && query === "(max-width: 639px)";
    },
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

const requests: { path: string; init: { method?: string; json?: Record<string, unknown> } }[] = [];
vi.mock("../lib/api", async (orig) => ({
  ...(await orig<typeof import("../lib/api")>()),
  api: async (path: string, init = {}) => {
    requests.push({ path, init });
    if (path === "/todos/t1") return { todo };
    return {};
  },
}));
const navigate = vi.hoisted(() => vi.fn());
vi.mock("../lib/router", async (orig) => ({ ...(await orig<typeof import("../lib/router")>()), navigate }));
vi.mock("react-dom", async (original) => ({ ...(await original<typeof import("react-dom")>()), createPortal: (children: React.ReactNode) => children }));

const { HandoverDialog } = await import("../features/tasks/lazy-task-dialog");
await HandoverDialog.preload();

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};
const machines: Machine[] = [{ id: "mac", name: "Mac", online: true }];
const todo = { id: "t1", title: "Release checklist", notes: "Ship the notes with the build", created_at: "2026-11-09T08:00:00Z", updated_at: "2026-11-09T08:00:00Z" };
// what the dialog asked New Agent to open with (the app shell listens; here, this test)
const opened: NewAgentPreset[] = [];
let stopListening = () => {};

async function open(onClose = () => {}, targets = machines) {
  await act(async () => root.render(<HandoverDialog open todo={todo} machines={targets} onClose={onClose} />));
  await flush();
}

beforeEach(() => {
  requests.length = 0;
  opened.length = 0;
  stopListening = onOpenNewAgent((preset) => opened.push(preset));
  getState().launches = {};
  navigate.mockClear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(async () => {
  stopListening();
  await act(async () => root.unmount());
  host.remove();
  document.body.innerHTML = "";
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("the hand-over dialog's buttons and agent rows", () => {
  const button = (name: string) => [...document.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === name)!;
  const footerButtons = () => [...document.querySelectorAll<HTMLButtonElement>("[data-dialog-footer] button")].map((b) => b.textContent?.trim());
  beforeEach(() => void (getState().sessions = {}));
  afterEach(() => {
    screen.phone = false;
    getState().sessions = {};
  });

  it("keeps Cancel and the tab's primary in the sheet's footer on a phone, above the keyboard, with ⌘↩ still handing over", async () => {
    screen.phone = true;
    await open();
    expect(footerButtons()).toEqual([t("common.cancel"), t("todos.choose_computer")]);
    await act(async () => button(t("todos.tab_existing")).click());
    // no live agent: Send takes its place there, unavailable
    expect(footerButtons()).toEqual([t("common.cancel"), t("todos.send_and_hand")]);
    expect(button(t("todos.send_and_hand")).disabled).toBe(true);
    await act(async () => button(t("todos.tab_new")).click());
    const prompt = document.querySelector<HTMLTextAreaElement>("textarea")!;
    await act(async () => prompt.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", ctrlKey: true, bubbles: true })));
    await flush();
    expect(opened).toHaveLength(1);
  });

  it("ends the form with them on a wide screen, as before", async () => {
    await open();
    expect(document.querySelector("[data-dialog-footer]")).toBeNull();
    const row = button(t("todos.choose_computer")).parentElement!;
    expect(row.className).toBe("mt-2 flex justify-end gap-2");
    expect([...row.querySelectorAll("button")].map((b) => b.textContent?.trim())).toEqual([t("common.cancel"), t("todos.choose_computer")]);
  });

  it("lists the live agents as one radio group: Tab reaches the picked one, the arrows move the pick", async () => {
    const agent = (sid: string, title: string, updated_at: string) => ({ machine_id: "mac", session_id: sid, title, cwd: "/demo", status: "idle", updated_at }) as Session;
    upsertSession(agent("first", "First agent", "2026-11-09T09:00:00Z"));
    upsertSession(agent("second", "Second agent", "2026-11-09T08:00:00Z"));
    await open();
    await act(async () => button(t("todos.tab_existing")).click());
    const group = document.querySelector<HTMLElement>('[role="radiogroup"]')!;
    expect(document.getElementById(group.getAttribute("aria-labelledby")!)?.textContent).toBe(t("todos.pick_agent"));
    const radios = () => [...group.querySelectorAll<HTMLButtonElement>('button[role="radio"]')];
    expect(radios().map((r) => r.textContent)).toEqual([expect.stringContaining("First agent"), expect.stringContaining("Second agent")]);
    expect(radios().map((r) => [r.getAttribute("aria-checked"), r.tabIndex])).toEqual([["true", 0], ["false", -1]]);
    act(() => radios()[0].focus());
    await act(async () => radios()[0].dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true })));
    expect(radios().map((r) => [r.getAttribute("aria-checked"), r.tabIndex])).toEqual([["false", -1], ["true", 0]]);
    expect(document.activeElement).toBe(radios()[1]);
    // from the last, round to the first, and back
    await act(async () => radios()[1].dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true })));
    expect(radios().map((r) => r.getAttribute("aria-checked"))).toEqual(["true", "false"]);
    await act(async () => radios()[0].dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowUp", bubbles: true })));
    expect(radios().map((r) => r.getAttribute("aria-checked"))).toEqual(["false", "true"]);
    // a tap picks as well
    await act(async () => radios()[0].click());
    expect(radios().map((r) => r.getAttribute("aria-checked"))).toEqual(["true", "false"]);
    await act(async () => radios()[1].click());
    await act(async () => button(t("todos.send_and_hand")).click());
    await flush();
    expect(requests.filter((r) => r.init.method === "POST").map((r) => r.path)).toContain("/sessions/mac/second/messages");
  });

  describe("finding one among many live agents (#26217)", () => {
    const studio: Machine[] = [...machines, { id: "studio", name: "Studio", online: true }];
    const agent = (machine_id: string, sid: string, title: string, cwd: string, updated_at: string) =>
      ({ machine_id, session_id: sid, title, cwd, status: "idle", updated_at }) as Session;
    const search = () => document.querySelector<HTMLInputElement>(`input[aria-label="${t("todos.search_agents")}"]`)!;
    const typeInto = async (value: string) => act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(search(), value);
      search().dispatchEvent(new Event("input", { bubbles: true }));
    });
    const radios = () => [...document.querySelectorAll<HTMLButtonElement>('[role="radiogroup"] button[role="radio"]')];
    const shown = () => radios().map((r) => r.querySelector(".truncate")?.textContent);
    const picked = () => radios().find((r) => r.getAttribute("aria-checked") === "true")?.querySelector(".truncate")?.textContent;
    beforeEach(() => {
        upsertSession(agent("mac", "notes", "Release notes", "/work/web", "2026-11-09T10:00:00Z"));
      upsertSession(agent("studio", "login", "Fix login", "/work/api", "2026-11-09T09:00:00Z"));
      upsertSession(agent("studio", "build", "Release build", "/work/app", "2026-11-09T08:00:00Z"));
    });

    it("narrows the rows by every word typed, in what each row shows, and the pick follows", async () => {
      await open(() => {}, studio);
      await act(async () => button(t("todos.tab_existing")).click());
      // on a wide screen the tab opens with the field ready for words
      expect(document.activeElement).toBe(search());
      expect(shown()).toEqual(["Release notes", "Fix login", "Release build"]);
      expect(picked()).toBe("Release notes");
      // the computer's name: the pick, now hidden, moves to the first match
      await typeInto("studio");
      expect(shown()).toEqual(["Fix login", "Release build"]);
      expect(picked()).toBe("Fix login");
      // every word, any case
      await typeInto("RELEASE studio");
      expect(shown()).toEqual(["Release build"]);
      expect(picked()).toBe("Release build");
      // the name
      await typeInto("login");
      expect(shown()).toEqual(["Fix login"]);
      expect(picked()).toBe("Fix login");
      // nothing matches, a folder no row shows included (#26991): said, and Send does not act on a row out of sight
      for (const word of ["api", "zzz"]) {
        await typeInto(word);
        expect(radios()).toHaveLength(0);
        expect(document.querySelector('[role="status"]')?.textContent).toBe(t("todos.no_matching_agents"));
        expect(button(t("todos.send_and_hand")).disabled).toBe(true);
      }
      // the words cleared, the pick from before them is still the one
      await typeInto("");
      expect(shown()).toEqual(["Release notes", "Fix login", "Release build"]);
      expect(picked()).toBe("Fix login");
    });

    it("moves the pick with the arrows through the rows in sight only, sends to the one picked, and clears on Esc first", async () => {
      const onClose = vi.fn();
      await open(onClose, studio);
      await act(async () => button(t("todos.tab_existing")).click());
      await typeInto("studio");
      act(() => radios()[0].focus());
      await act(async () => radios()[0].dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true })));
      expect(picked()).toBe("Release build");
      await act(async () => radios()[1].dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true })));
      expect(picked()).toBe("Fix login");
      // Esc empties the field and leaves the dialog open
      await act(async () => search().dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })));
      expect(search().value).toBe("");
      expect(onClose).not.toHaveBeenCalled();
      expect(shown()).toHaveLength(3);
      await act(async () => button(t("todos.send_and_hand")).click());
      await flush();
      expect(requests.filter((r) => r.init.method === "POST").map((r) => r.path)).toContain("/sessions/studio/login/messages");
    });

    it("starts again with every agent when opened again", async () => {
      await open(() => {}, studio);
      await act(async () => button(t("todos.tab_existing")).click());
      await typeInto("api");
      await act(async () => root.render(<HandoverDialog open={false} todo={todo} machines={studio} onClose={() => {}} />));
      await open(() => {}, studio);
      await act(async () => button(t("todos.tab_existing")).click());
      expect(search().value).toBe("");
      expect(shown()).toEqual(["Release notes", "Fix login", "Release build"]);
      expect(picked()).toBe("Release notes");
    });
  });
});

describe("a new agent through New Agent (#26246)", () => {
  const button = (name: string) => [...document.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === name)!;
  const write = async (value: string) => {
    const prompt = document.querySelector<HTMLTextAreaElement>("textarea")!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(prompt, value);
      prompt.dispatchEvent(new Event("input", { bubbles: true }));
    });
  };
  const newTab = async () => act(async () => button(t("todos.tab_new")).click());
  beforeEach(() => void (getState().sessions = {}));

  it("says what comes next, with no computer, folder or launcher of its own", async () => {
    await open();
    await newTab();
    expect(document.body.textContent).toContain(t("todos.new_agent_next"));
    expect(document.querySelector("select")).toBeNull();
    expect(document.querySelector("input")).toBeNull();
    expect(requests.map((r) => r.path).filter((p) => p.endsWith("/launchers") || p.includes("/dirs"))).toEqual([]);
  });

  it("opens New Agent over the dialog with the item as the card, what to tell it as the message, and the start tied to it", async () => {
    const onClose = vi.fn();
    await open(onClose);
    await newTab();
    await write("Book the earliest train");
    await act(async () => button(t("todos.choose_computer")).click());
    await flush();
    expect(opened).toHaveLength(1);
    expect(opened[0]).toMatchObject({
      forwards: [{ id: "todo:t1", kind: "context", title: t("lib-todos.context_title", { title: "Release checklist" }), url: "", text: "Ship the notes with the build" }],
      prompt: "Book the earliest train",
      continuation: { todo: { id: "t1", title: "Release checklist" } },
    });
    // nothing is started or sent from here, and the dialog stays under New Agent: its Cancel comes back to it
    expect(requests.filter((r) => r.init.method === "POST")).toEqual([]);
    expect(onClose).not.toHaveBeenCalled();
    expect(document.querySelector("textarea")!.value).toBe("Book the earliest train");
    // once the agent is going, this closes
    act(() => opened[0].onStarted!({ machine_id: "mac", session_id: "new" } as Session));
    expect(onClose).toHaveBeenCalledOnce();
  });

  it("names a task as a task where the Tasks page hands it over", async () => {
    await act(async () => root.render(<HandoverDialog open todo={todo} machines={machines} kind="task" onClose={() => {}} />));
    await flush();
    await newTab();
    expect(document.body.textContent).toContain(t("todos.new_agent_next_task"));
    await act(async () => button(t("todos.choose_computer")).click());
    await flush();
    expect(opened[0].forwards![0].title).toBe(t("lib-todos.context_title_task", { title: "Release checklist" }));
  });

  it("opens it once for a double click and ⌘↩ together", async () => {
    await open();
    await newTab();
    const prompt = document.querySelector<HTMLTextAreaElement>("textarea")!;
    await act(async () => {
      prompt.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", metaKey: true, bubbles: true, cancelable: true }));
      button(t("todos.choose_computer")).click();
      button(t("todos.choose_computer")).click();
    });
    await flush();
    expect(opened).toHaveLength(1);
  });
});
