// @vitest-environment jsdom
// Put in terminal's button (views/chat/PutInTerminal.tsx, docs/web/web.md "Put in terminal"): shown only on a full device,
// with a computer online that keeps My terminals (in an Agent's chat, the Agent's own) and the Settings switch on; in an
// Agent's chat it opens a new tab in the Agent's folder, in the assistant's the shell used last, and either way hands the
// command to the Terminal page (never with a newline at its end); what went wrong is said under the bar with Retry and
// Copy.
import { act, StrictMode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { pendingPasteFor, takePendingPaste } from "../../lib/pending-paste";
import { setPutInTerminal } from "../../lib/put-in-terminal-pref";
import type { PanesResponse } from "../../lib/terminals";
import type { Machine } from "../../lib/types";
import type { CodeTerminalChat } from "../../ui/code-terminal";
import { PutInTerminal } from "./PutInTerminal";
import { resetPutInTerminalReads } from "./put-in-terminal-reads";

vi.hoisted(() => Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true }));

const env = vi.hoisted(() => ({
  machines: [] as Machine[],
  features: ["pane_home_space"],
  role: "full",
  panes: {} as Record<string, unknown>,
  posts: [] as { path: string; json: unknown }[],
  post: async (_path: string): Promise<unknown> => ({ terminal: "pane:w9:p7" }),
  routes: [] as unknown[],
}));

vi.mock("../../lib/api", async (original) => {
  const real = await original<typeof import("../../lib/api")>();
  return {
    ...real,
    api: vi.fn(async (path: string, init: { method?: string; json?: unknown } = {}) => {
      if (path === "/auth/tokens") {
        if (env.role !== "full") throw new real.ApiError(403, "full devices only", {});
        return { tokens: [{ id: "dev", role: "full" }], current: "dev" };
      }
      if (init.method === "POST") {
        env.posts.push({ path, json: init.json });
        return env.post(path);
      }
      const mid = /^\/machines\/([^/]+)\/panes$/.exec(path)?.[1];
      if (mid && env.panes[mid]) return env.panes[mid];
      throw new real.ApiError(404, "no", {});
    }),
  };
});
vi.mock("../../lib/current-assistant", async (original) => ({
  ...(await original<typeof import("../../lib/current-assistant")>()),
  useScopedMachines: () => env.machines,
}));
vi.mock("../../lib/manager-choice", async (original) => ({
  ...(await original<typeof import("../../lib/manager-choice")>()),
  useShownManager: () => "",
}));
vi.mock("../../lib/store", async (original) => {
  const real = await original<typeof import("../../lib/store")>();
  return {
    ...real,
    useStore: <T,>(read: (s: ReturnType<typeof real.getState>) => T) => read({ ...real.getState(), machines: env.machines, features: env.features }),
    getSession: (mid: string, sid: string) => (mid === "a" && sid === "s1" ? { machine_id: "a", session_id: "s1", cwd: "/home/me/app" } : undefined),
  };
});
vi.mock("../../lib/router", async (original) => ({
  ...(await original<typeof import("../../lib/router")>()),
  navigate: (r: unknown) => env.routes.push(r),
}));

const home = (panes: object[] = [], capable = true): PanesResponse => ({
  hosts: [{
    kind: "herdr", stream: true, control: true, new_tab: true, abilities: capable ? { home_space: true } : {},
    workspaces: capable ? [{ id: "w9", label: "Persona ~/", role: "home" }] : [], tabs: [], panes: panes as PanesResponse["hosts"][0]["panes"],
  }],
});
const agentChat: CodeTerminalChat = { assistant: false, mid: "a", sid: "s1", Action: PutInTerminal };
const assistantChat: CodeTerminalChat = { assistant: true, mid: "hub", sid: "main", Action: PutInTerminal };

let host: HTMLDivElement, root: Root, notice: HTMLDivElement;
const settle = () => act(async () => { for (let i = 0; i < 5; i++) await Promise.resolve(); });
async function draw(chat: CodeTerminalChat, text = "npm test\n", lang = "bash", strict = false) {
  const button = <PutInTerminal chat={chat} text={text} lang={lang} notice={notice} />;
  await act(async () => root.render(strict ? <StrictMode>{button}</StrictMode> : button));
  await settle();
  await settle();
}
const button = () => host.querySelector<HTMLButtonElement>("[data-put-in-terminal]");
const press = async () => {
  await act(async () => button()!.click());
  await settle();
};

beforeEach(async () => {
  await initI18n("en");
  localStorage.clear();
  resetPutInTerminalReads(); // nothing is drawn yet
  env.machines = [{ id: "a", name: "Server", online: true }, { id: "b", name: "Laptop", online: true }] as Machine[];
  env.features = ["pane_home_space"];
  env.role = "full";
  env.panes = { a: home([]), b: home([], false) };
  env.posts = [];
  env.routes = [];
  env.post = async () => ({ terminal: "pane:w9:p7" });
  host = document.createElement("div");
  notice = document.createElement("div");
  document.body.append(host, notice);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  notice.remove();
  const left = pendingPasteFor("a", "pane:w9:p7") ?? pendingPasteFor("a", "pane:w9:p2");
  if (left) takePendingPaste(left);
});

describe("when it is shown", () => {
  it("shows on a full device with a computer that keeps My terminals", async () => {
    await draw(agentChat);
    expect(button()?.textContent).toBe(t("chat-putinterminal.put"));
    expect(button()?.title).toBe(t("chat-putinterminal.put_title"));
  });

  it("never on a device without full access (a watch, an answer-only device, an extension)", async () => {
    env.role = "answer";
    await draw(agentChat);
    expect(button()).toBeNull();
  });

  it("not with the Settings switch off, nor on an older hub, nor with no computer that can", async () => {
    act(() => setPutInTerminal(false));
    await draw(agentChat);
    expect(button()).toBeNull();
    act(() => setPutInTerminal(true));
    await settle();
    expect(button()).not.toBeNull();

    env.features = [];
    await draw(agentChat);
    expect(button()).toBeNull();

    env.features = ["pane_home_space"];
    act(() => root.unmount());
    root = createRoot(host);
    act(() => resetPutInTerminalReads());
    env.panes = { a: home([], false), b: home([], false) };
    await draw(assistantChat);
    expect(button()).toBeNull();
  });
});

describe("pressed", () => {
  it("in an Agent's chat: a new tab of My terminals in the Agent's folder, then the Terminal page with the command", async () => {
    await draw(agentChat, "npm test\n");
    await press();
    expect(env.posts).toEqual([{ path: "/machines/a/panes", json: { home: true, reuse: false, cwd: "/home/me/app" } }]);
    expect(env.routes).toEqual([{ name: "shell", mid: "a", id: "pane:w9:p7" }]);
    expect(pendingPasteFor("a", "pane:w9:p7")).toMatchObject({ text: "npm test", lines: 1, computer: "Server", fresh: true });
  });

  it("works after React's development double mount (StrictMode)", async () => {
    await draw(agentChat, "npm test\n", "bash", true);
    await press();
    expect(env.routes).toEqual([{ name: "shell", mid: "a", id: "pane:w9:p7" }]);
  });

  it("in the assistant's chat: the shell used last, without asking for a new one", async () => {
    env.panes = { a: home([{ pane: "w9:p2", terminal: "pane:w9:p2", tab_id: "w9:t2", workspace_id: "w9", foreground: "zsh" }]), b: home([], false) };
    localStorage.setItem("persona.terminal.home", JSON.stringify({ order: ["a"], pane: { a: "pane:w9:p2" } }));
    await draw(assistantChat, "$ git pull\n$ git status\n", "console");
    await press();
    expect(env.posts).toEqual([]);
    expect(env.routes).toEqual([{ name: "shell", mid: "a", id: "pane:w9:p2" }]);
    expect(pendingPasteFor("a", "pane:w9:p2")).toMatchObject({ text: "git pull\ngit status", lines: 2, computer: "Server", fresh: false });
  });

  it("with several computers and none used here yet, it points to the Terminal page instead of asking", async () => {
    env.panes = { a: home([]), b: home([]) };
    await draw(assistantChat);
    await press();
    expect(env.posts).toEqual([]);
    expect(notice.textContent).toContain(t("chat-putinterminal.choose"));
    const open = [...notice.querySelectorAll("button")].find((b) => b.textContent === t("chat-putinterminal.open_terminal"))!;
    await act(async () => open.click());
    expect(env.routes).toEqual([{ name: "shell" }]);
    expect(notice.textContent).toBe("");
  });

  it("in an Agent's chat, only the Agent's computer decides: none is shown when it cannot, whatever the others can", async () => {
    const asked: string[] = [];
    const { api } = await import("../../lib/api");
    vi.mocked(api).mockClear();
    env.panes = { a: home([], false), b: home([]) };
    env.machines = [{ id: "a", name: "Server", online: true }, { id: "b", name: "Laptop", online: true }] as Machine[];
    await draw(agentChat);
    expect(button()).toBeNull();
    for (const [path] of vi.mocked(api).mock.calls) if (String(path).endsWith("/panes")) asked.push(String(path));
    expect(asked).toEqual(["/machines/a/panes"]); // the other computers are not read

    // offline: none either
    act(() => root.unmount());
    root = createRoot(host);
    act(() => resetPutInTerminalReads());
    env.panes = { a: home([]), b: home([]) };
    env.machines = [{ id: "a", name: "Server", online: false }, { id: "b", name: "Laptop", online: true }] as Machine[];
    await draw(agentChat);
    expect(button()).toBeNull();
  });

  it("offers Copy when a press finds the Agent's computer can no longer keep My terminals: an update there helps, or it cannot", async () => {
    const now = Date.now();
    await draw(agentChat);
    expect(button()).not.toBeNull();
    // Persona there was replaced by an older one since the block was drawn; the press reads it again
    env.panes = { a: home([], false), b: home([]) };
    const later = vi.spyOn(Date, "now").mockReturnValue(now + 10_000);
    try {
      await press();
    } finally {
      later.mockRestore();
    }
    expect(env.posts).toEqual([]);
    expect(env.routes).toEqual([]);
    expect(notice.textContent).toContain(t("chat-putinterminal.unable_outdated", { computer: "Server" }));
    expect([...notice.querySelectorAll("button")].map((b) => b.textContent)).toContain(t("ui-markdown.copy"));
    // closed: the button goes with it, since nothing here can work now
    await act(async () => [...notice.querySelectorAll("button")].find((b) => b.getAttribute("aria-label") === t("common.close"))!.click());
    expect(button()).toBeNull();

    // only another terminal app there: an update would not help
    act(() => root.unmount());
    root = createRoot(host);
    act(() => resetPutInTerminalReads());
    env.panes = { a: home([]), b: home([]) };
    await draw(agentChat);
    env.panes = { a: { hosts: [{ kind: "orca", stream: true, control: true, new_tab: true, workspaces: [], tabs: [], panes: [] }] }, b: home([]) };
    const later2 = vi.spyOn(Date, "now").mockReturnValue(now + 20_000);
    try {
      await press();
    } finally {
      later2.mockRestore();
    }
    expect(notice.textContent).toContain(t("chat-putinterminal.unable", { computer: "Server" }));
  });

  it("says a failed request plainly, with Retry and Copy", async () => {
    env.post = async () => {
      throw new Error("the computer did not answer");
    };
    await draw(agentChat);
    await press();
    expect(env.routes).toEqual([]);
    expect(notice.querySelector('[role="alert"]')?.textContent).toContain(t("chat-putinterminal.failed", { computer: "Server", error: "the computer did not answer" }));
    const labels = [...notice.querySelectorAll("button")].map((b) => b.textContent);
    expect(labels).toEqual(expect.arrayContaining([t("terminal-shellpage.retry"), t("ui-markdown.copy")]));
    env.post = async () => ({ terminal: "pane:w9:p7" });
    const retry = [...notice.querySelectorAll("button")].find((b) => b.textContent === t("terminal-shellpage.retry"))!;
    await act(async () => retry.click());
    await settle();
    expect(env.posts).toHaveLength(2);
    expect(env.routes).toEqual([{ name: "shell", mid: "a", id: "pane:w9:p7" }]);
  });

  it("refuses a block over 16 KB", async () => {
    await draw(agentChat, "x".repeat(16 * 1024 + 1));
    await press();
    expect(env.posts).toEqual([]);
    expect(notice.textContent).toContain(t("chat-putinterminal.too_long"));
  });
});
