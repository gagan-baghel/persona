// @vitest-environment jsdom
// New Agent on a computer with several engines (#19313, docs/integrations/engines.md "Host sets"): the list follows the
// engine picked in Open in. Its launchers are read for that host once per opening (the default's without ?host=); a pick
// the new list has stays, one it lacks gives way to the engine's default with a note and comes back with the engine that
// has it; meanwhile the choice stays shown with the pill and Start waiting; a list that can't be read says so and Retry
// reads that one again.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Launcher, Machine } from "../lib/types";
import type { NewAgentPreset } from "../lib/new-agent";

const state = vi.hoisted(() => ({ loaded: true, features: [] as string[], machines: [] as Machine[] }));
vi.mock("../lib/current-assistant", async () => {
  const store = (await import("../lib/store")) as unknown as { useStore: <T>(select: (s: { machines: unknown[] }) => T) => T };
  return { useScopedMachines: () => store.useStore((s) => s.machines) };
});
// since #29558 NewAgent's Add computer entry loads ui-placements-client, which subscribes to these when it loads; no test sends one
vi.mock("../lib/store", () => ({
  getState: () => state,
  useStore: (selector: (value: typeof state) => unknown) => selector(state),
  hubHas: (features: string[], feature: string, unknown = false) => (features.length ? features.includes(feature) : unknown),
  onUIPlacementMessage: () => () => {},
  onHubEvent: () => () => {},
  onAppSocket: () => () => {},
}));
vi.mock("react-dom", async (original) => ({ ...(await original<typeof import("react-dom")>()), createPortal: (children: React.ReactNode) => children }));
const launched = vi.hoisted(() => [] as Record<string, unknown>[]);
vi.mock("../lib/new-agent", async (original) => ({ ...(await original<typeof import("../lib/new-agent")>()), launchAgent: (input: Record<string, unknown>) => { launched.push(input); return "local-1"; } }));

import { clearExecutionCatalogCache } from "../lib/execution";
import { NewAgent } from "./NewAgent";
import { t } from "../i18n";
import { resetModelListsForTests } from "../lib/session-models";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
// the computer's own list (the terminal's: the login shell's launchers and plain claude), and Paseo's providers
const OWN: Launcher[] = [{ name: "claude", agent: "claude" }, { name: "codex", agent: "codex", prompt_optional: true }, { name: "krcc", agent: "claude" }];
const PASEO: Launcher[] = [{ name: "claude-sub", source: "paseo", display_name: "Claude Sub" }, { name: "codex-cpa", source: "paseo", agent: "codex", prompt_optional: true }, { name: "krcc", source: "paseo" }];
const LISTS: Record<string, unknown> = {
  claude: { agent: "claude", models: [{ id: "default", name: "Default", default: true }, { id: "opus", name: "Opus 5.5" }] },
  codex: { agent: "codex", models: [{ id: "default", name: "Default", default: true }, { id: "gpt-5.5", name: "GPT 5.5" }] },
  krcc: { agent: "claude", models: [{ id: "default", name: "Default", default: true }, { id: "kimi", name: "Kimi" }] },
  "claude-sub": { agent: "claude", models: [{ id: "default", name: "Default", default: true }] },
  "codex-cpa": { agent: "codex", models: [{ id: "default", name: "Default", default: true }] },
};
const PURPOSE = { purpose: { id: "agent.new", effective: { provider: "launcher.claude", model: "opus" } }, providers: [] };
const asked: string[] = [];
// how the list for ?host=paseo is answered: at once, after `hold` resolves, or with a failure
let paseoReply: "ok" | "fail" | Promise<void> = "ok";
let paseoLaunchers = PASEO;

let host: HTMLDivElement;
let root: Root;
const flush = () => act(async () => { for (let i = 0; i < 10; i++) await Promise.resolve(); });
const q = <T extends HTMLElement = HTMLElement>(sel: string) => document.body.querySelector<T>(sel);
const button = (text: string) => [...document.body.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === text)!;
const engine = (name: string) => [...document.body.querySelectorAll<HTMLButtonElement>('[data-testid="start-host"] [role="radio"]')].find((b) => b.textContent?.trim().startsWith(name))!;
const pill = () => q<HTMLButtonElement>("[data-testid=new-agent-model] [data-model-pill]")!;
const panel = () => q("[data-model-panel]");
const row = (key: string) => [...document.body.querySelectorAll<HTMLElement>("[data-panel-row]")].find((r) => r.dataset.panelRow === key);
const listsAsked = () => asked.filter((url) => /\/machines\/box\/launchers(\?|$)/.test(url));
const note = () => q("[data-testid=new-agent-dropped]");
const start = () => act(() => button("启动").click());

beforeEach(() => {
  resetModelListsForTests();
  clearExecutionCatalogCache();
  state.machines = [{ id: "box", name: "Box", online: true, engine_hosts: ["orca", "paseo"], engine_default: "orca" }];
  launched.length = 0;
  asked.length = 0;
  paseoReply = "ok";
  paseoLaunchers = PASEO;
  localStorage.clear();
  localStorage.setItem("new.machine", "box");
  localStorage.setItem("new.cwd.box", "/code/app");
  vi.stubGlobal("matchMedia", (media: string) => ({ matches: false, media, addEventListener() {}, removeEventListener() {} }));
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input);
    asked.push(url);
    if (url.includes("/execution/catalog")) return json(null);
    if (new URL(url, "http://fixture").pathname.endsWith("/workspaces")) return json({ workspaces: [] });
    if (url.includes("/model-config/purposes/")) return json(PURPOSE);
    const list = /\/machines\/[^/]+\/launchers\/([^/?]+)\/models/.exec(url);
    if (list) return json(LISTS[decodeURIComponent(list[1])] ?? { models: [] });
    if (/\/machines\/box\/launchers(\?|$)/.test(url)) {
      const at = new URL(url, "http://localhost").searchParams.get("host");
      if (at !== "paseo") return json({ launchers: OWN, default: { provider: "claude", model: "opus" } });
      const reply = paseoReply;
      if (reply === "fail") return json({ error: "Paseo did not answer" }, 502);
      if (reply !== "ok") await reply;
      return json({ launchers: paseoLaunchers, default: { provider: "claude", model: "opus" } });
    }
    return json({ path: "/code", entries: [] });
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

/** Advanced options are a fold whose fields mount when it opens: these tests reach into it, so open() opens it. */
async function openAdvanced() {
  const header = document.querySelector<HTMLButtonElement>('[data-testid="new-agent-advanced"] > button[aria-expanded]');
  if (header?.getAttribute("aria-expanded") === "false") await act(async () => header.click());
}

async function open(preset?: NewAgentPreset) {
  await act(async () => root.render(<NewAgent open preset={preset} onClose={() => {}} />));
  await flush();
  await openAdvanced();
}

async function openPanel() {
  await act(async () => pill().click());
  await act(async () => { await vi.dynamicImportSettled(); }); for (let i = 0; i < 8; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); }); act(() => document.body.querySelector<HTMLButtonElement>('[data-panel-view="models"] [data-panel-view-toggle]')?.click()); // four-dimension picker: New Agent opens on model + effort; these checks are of the engine & channel view
  await act(async () => vi.dynamicImportSettled());
  await flush();
  expect(panel()).not.toBeNull();
  for (const header of document.body.querySelectorAll<HTMLButtonElement>('[data-panel-launcher][aria-expanded="false"]')) act(() => header.click());
  await flush();
}

async function pick(key: string) {
  await openPanel();
  act(() => row(key)!.click());
  await flush();
  expect(panel()).toBeNull();
}

async function openIn(name: string) {
  act(() => engine(name).click());
  await flush();
}

describe("New Agent's list follows Open in (#19313)", () => {
  it("lists the engine picked and keeps a pick it has", async () => {
    await open();
    expect(listsAsked()).toEqual(["/api/v1/machines/box/launchers"]);
    await pick("model:krcc\nkimi");
    await openIn("Paseo");
    expect(listsAsked()).toEqual(["/api/v1/machines/box/launchers", "/api/v1/machines/box/launchers?host=paseo"]);
    expect(note()).toBeNull();
    await openPanel();
    expect(row("model:claude-sub\ndefault")).toBeDefined();
    expect(row("model:codex\ngpt-5.5")).toBeUndefined();
    act(() => pill().click());
    await act(async () => { await vi.dynamicImportSettled(); }); for (let i = 0; i < 8; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); }); act(() => document.body.querySelector<HTMLButtonElement>('[data-panel-view="models"] [data-panel-view-toggle]')?.click()); // four-dimension picker: New Agent opens on model + effort; these checks are of the engine & channel view
    await flush();
    // Orca again (the default, read already) and an explicit pick of it: no read of their own
    await openIn("Orca");
    await openIn("Paseo");
    expect(listsAsked()).toHaveLength(2);
    start();
    expect(launched).toHaveLength(1);
    expect(launched[0]).toMatchObject({ launcher: "krcc", host: "paseo" });
  });

  it("goes back to the engine's default for a pick it lacks, says so, and brings the pick back", async () => {
    await open();
    await pick("model:codex\ngpt-5.5");
    await openIn("Paseo");
    expect(note()?.textContent).toBe(t("newagent.host_dropped", { name: "Codex", engine: "Paseo" }));
    expect(pill().title).not.toContain("GPT 5.5");
    // back on the engine that has it, with its model, and the note goes
    await openIn("Orca");
    expect(note()).toBeNull();
    expect(pill().title).toContain("GPT 5.5");
    await openIn("Paseo");
    start();
    expect(launched[0]).toMatchObject({ launcher: "", host: "paseo" });
    expect(launched[0].model).toBeUndefined();
  });

  it("a pick made after the note is the one that stays", async () => {
    await open();
    await pick("model:codex\ngpt-5.5");
    await openIn("Paseo");
    await pick("model:codex-cpa\ndefault");
    expect(note()).toBeNull();
    await openIn("Orca");
    expect(note()?.textContent).toBe(t("newagent.host_dropped", { name: "codex-cpa", engine: "Orca" }));
    expect(pill().title).not.toContain("GPT 5.5");
  });

  it("keeps the choice shown, waiting, while the engine's list is read", async () => {
    let answer!: () => void;
    paseoReply = new Promise<void>((resolve) => { answer = resolve; });
    await open();
    const shown = pill().title;
    await openIn("Paseo");
    expect(pill().disabled).toBe(true);
    expect(pill().title).toBe(shown);
    expect(button("启动").disabled).toBe(true);
    await act(async () => answer());
    await flush();
    expect(pill().disabled).toBe(false);
    expect(button("启动").disabled).toBe(false);
  });

  it("says when the engine's list can't be read, and Retry reads that one again", async () => {
    paseoReply = "fail";
    await open();
    await pick("model:codex\ngpt-5.5");
    await openIn("Paseo");
    expect(q("[data-testid=new-agent-launchers-failed]")).not.toBeNull();
    expect(note()).toBeNull();
    paseoReply = "ok";
    act(() => button(t("newagent.retry")).click());
    await flush();
    expect(listsAsked()).toEqual(["/api/v1/machines/box/launchers", "/api/v1/machines/box/launchers?host=paseo", "/api/v1/machines/box/launchers?host=paseo"]);
    expect(q("[data-testid=new-agent-launchers-failed]")).toBeNull();
    expect(note()?.textContent).toBe(t("newagent.host_dropped", { name: "Codex", engine: "Paseo" }));
  });

  it("reads once on a computer with one engine", async () => {
    state.machines = [{ id: "box", name: "Box", online: true, engine_hosts: ["orca"], engine_default: "orca" }];
    await open();
    expect(q('[data-testid="start-host"]')).toBeNull();
    expect(listsAsked()).toEqual(["/api/v1/machines/box/launchers"]);
  });
});

const continuation: NewAgentPreset = {
  machineId: "box",
  cwd: "/code/checkout",
  host: "paseo",
  launcher: "claude-sub",
  forwards: [{ id: "source", kind: "context", title: "Checkout review", url: "persona://session/box/source", text: "Continue this work." }],
  continuation: { todo: { id: "checkout", title: "Improve checkout" } },
};

it("opens from a read-only Agent with its folder, host-specific launcher, source link and to-do", async () => {
  await open(continuation);
  expect(listsAsked()).toEqual(["/api/v1/machines/box/launchers?host=paseo"]);
  expect(engine("Paseo").getAttribute("aria-checked")).toBe("true");
  expect(button("Box").getAttribute("aria-pressed")).toBe("true");
  expect(q("[data-new-agent-forward]")?.textContent).toContain("Checkout review");
  expect(q("[data-new-agent-continuation-todo]")?.textContent).toContain("Improve checkout");
  expect(launched).toHaveLength(0);
  start();
  expect(launched).toHaveLength(1);
  expect(launched[0]).toMatchObject({
    machineId: "box", cwd: "/code/checkout", launcher: "claude-sub", host: "paseo", todoId: "checkout",
    text: expect.stringContaining('url="persona://session/box/source"'),
  });
});

it.each([false, true])("counts the source context as a Codex first message (removed: %s)", async (removed) => {
  paseoLaunchers = PASEO.map((entry) => entry.name === "codex-cpa" ? { ...entry, prompt_optional: false } : entry);
  await open({ ...continuation, launcher: "codex-cpa" });
  expect(button(t("newagent.start")).disabled).toBe(false);

  if (removed) {
    act(() => q<HTMLButtonElement>("[data-new-agent-forward] button")!.click());
    const reason = q('[data-testid="new-agent-start-reason"]');
    expect(reason?.getAttribute("data-blocker-code")).toBe("prompt_required");
    expect(button(t("newagent.start")).getAttribute("aria-describedby")).toBe(reason?.id);
    expect(button(t("newagent.start")).disabled).toBe(true);
    return;
  }

  start();
  expect(launched).toHaveLength(1);
  expect(launched[0]).toMatchObject({ launcher: "codex-cpa", inlinePrompt: true, todoId: "checkout",
    text: expect.stringContaining('url="persona://session/box/source"'),
  });
});

it("keeps an offline source selected and uses the fallback computer's folder and host only after a choice", async () => {
  state.machines[0] = { ...state.machines[0], online: false };
  state.machines.push({ id: "other", name: "Other computer", online: true, engine_hosts: ["orca"], engine_default: "orca" });
  localStorage.setItem("new.machine", "other");
  localStorage.setItem("new.cwd.other", "/other/project");
  await open(continuation);
  expect(button("Box").getAttribute("aria-pressed")).toBe("true");
  expect(button(t("newagent.start")).disabled).toBe(true);
  act(() => button("Other computer").click());
  await flush();
  start();
  expect(launched).toHaveLength(1);
  expect(launched[0]).toMatchObject({ machineId: "other", cwd: "/other/project", todoId: "checkout", host: undefined });
});
