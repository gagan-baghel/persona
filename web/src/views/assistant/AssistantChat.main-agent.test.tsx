// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { BUILTIN_MANAGER, chooseManager, MANAGER_HEADER, resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { loadRoster, resetRoster } from "../../lib/managers";
import { getState, reset } from "../../lib/store";
import type { Session } from "../../lib/types";
import { onModelPicker } from "../../lib/model-switch";
import { MainRotationSlot, PersistentAssistantStatus } from "./MainRuntimeSlot";
import { AssistantModelPill, assistantPickerKey } from "../chat/ModelPill";
import { CompactionStrip } from "./AssistantChat";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let nextMachine = 0;
const session = (x: Partial<Session> = {}): Session => ({
  machine_id: `main-machine-${nextMachine}`, session_id: "c1", title: "", cwd: "/", assistant: true, status: "idle", state: "idle",
  agent: "codex", launcher: "codex", model: "gpt-5.5", ...x,
}) as Session;

const managerA = "manager-a";
const managerB = "manager-b";
const claude = { name: "claude", source: "builtin" };
const codex = { name: "codex", source: "builtin", agent: "codex" };
const catalog = (provider = "claude", launchers = [claude, codex]) => ({ launchers, default: { provider }, unavailable: [] });
const roster = { default: managerA, managers: [managerA, managerB].map((id) => ({ id, name: id, online: true })) };
const assistantInfo = () => ({ machine_id: session().machine_id, main: "c1", launcher: "claude", conversations: [] });
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
function deferredResponse() {
  let answer!: (response: Response) => void;
  const promise = new Promise<Response>((resolve) => { answer = resolve; });
  return { promise, answer };
}

let host: HTMLDivElement;
let root: Root;
let fetchCalls: { url: string; manager: string | null }[];
let rosterResponse: ReturnType<typeof deferredResponse>;
let launchersResponse: () => Response | Promise<Response>;
const flush = () => act(async () => { for (let i = 0; i < 6; i++) await Promise.resolve(); });
const notice = () => host.querySelector<HTMLElement>("[data-main-chat-agent-notice]");
const launcherURL = () => `/api/v1/machines/${session().machine_id}/launchers`;
const catalogCalls = () => fetchCalls.filter(({ url }) => url.includes("/launchers"));
const requests = (manager: string, launcher = "codex") => [
  `${launcherURL()}?purpose=assistant`,
  `${launcherURL()}/${launcher}/models?purpose=assistant`,
  `${launcherURL()}?purpose=assistant.main`,
].map((url) => ({ url, manager }));
function expectManagerCatalogs(...managers: string[]) {
  const expected = managers.flatMap((manager) => requests(manager));
  expect(catalogCalls()).toHaveLength(expected.length);
  expect(catalogCalls()).toEqual(expect.arrayContaining(expected));
}
const purposeCount = (purpose: "assistant" | "assistant.main") =>
  fetchCalls.filter(({ url }) => url === `${launcherURL()}?purpose=${purpose}`).length;

beforeEach(() => {
  reset();
  nextMachine++;
  setRosterDefault(managerA);
  fetchCalls = [];
  rosterResponse = deferredResponse();
  launchersResponse = () => json(catalog());
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    fetchCalls.push({ url, manager: new Headers(init?.headers).get(MANAGER_HEADER) });
    if (url === "/api/v1/managers") return rosterResponse.promise;
    if (url === "/api/v1/assistant") return json(assistantInfo());
    if (url === `${launcherURL()}?purpose=assistant`) return launchersResponse();
    if (url === `${launcherURL()}?purpose=assistant.main`) return json({ default: { provider: "claude" } });
    if (url.includes("/models")) return json({ models: [] });
    return json({});
  }));
  Object.assign(getState(), {
    features: ["assistant_main_new", "assistant_model_pick"],
    assistant: assistantInfo(),
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetRoster();
  resetManagerChoice();
  vi.unstubAllGlobals();
});

async function show(s: Session, { pill = false, strip = true } = {}) {
  await act(async () => root.render(<>
    {pill && <AssistantModelPill session={s} />}
    {strip && <CompactionStrip session={s} />}
  </>));
  await act(async () => vi.dynamicImportSettled());
  await flush();
}

describe("Main chat catalog reads", () => {
  it("waits for a late /managers answer, then reads each purpose and model request key once", async () => {
    resetManagerChoice();
    const loading = loadRoster();
    const s = session({ agent: "claude", launcher: "claude", model: "opus", rev: 1 });
    await show(s, { pill: true });
    expect(host.querySelector("[data-model-pill]")).not.toBeNull();
    expect(fetchCalls).toContainEqual({ url: "/api/v1/managers", manager: null });
    expect(catalogCalls()).toEqual([]);
    await act(async () => { rosterResponse.answer(json(roster)); await loading; });
    await show({ ...s }, { pill: true });
    expect(catalogCalls()).toEqual(requests(managerA, "claude"));
  });

  it("reuses the finished launcher read when the notice mounts after the pill", async () => {
    const s = session({ machine_id: "logical-machine", execution_machine_id: session().machine_id });
    await show(s, { pill: true, strip: false });
    expect(catalogCalls()).toEqual(requests(managerA));
    expect(notice()).toBeNull();
    await show(s, { pill: true });
    expect(notice()?.textContent).toContain("Codex");
    expect(catalogCalls()).toEqual(requests(managerA));
  });

  it("reads immediately for a picked manager and keeps each manager's catalog separate", async () => {
    resetManagerChoice();
    await act(async () => chooseManager(managerB));
    await flush();
    const loading = loadRoster();
    await show(session(), { pill: true });
    expectManagerCatalogs(managerB);
    await act(async () => { rosterResponse.answer(json(roster)); await loading; });
    expectManagerCatalogs(managerB);
    await act(async () => chooseManager(null));
    await flush();
    expectManagerCatalogs(managerB, managerA);
    await act(async () => chooseManager(managerB));
    await flush();
    expectManagerCatalogs(managerB, managerA);
  });

  it("reads against the built-in manager after an older hub returns 404 for /managers", async () => {
    resetManagerChoice();
    const loading = loadRoster();
    await show(session(), { pill: true });
    expect(catalogCalls()).toEqual([]);
    await act(async () => { rosterResponse.answer(json({ error: "not found" }, 404)); await loading; });
    await flush();
    expect(catalogCalls()).toEqual(requests(BUILTIN_MANAGER));
  });
});

describe("persistent direction notices", () => {
  it("opens and dismisses the direction picker without a mounted model control", async () => {
    vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
    const s = session({ session_id: "garden", machine_id: "logical", execution_machine_id: session().machine_id });
    getState().assistant!.leaders = [s.session_id];
    await show(s);
    await act(async () => notice()!.querySelector("button")!.click());
    await act(async () => vi.dynamicImportSettled());
    await flush();
    expect(document.querySelector("[data-model-panel]")).not.toBeNull();
    expect(document.querySelector("[data-model-pill]")).toBeNull();
    expect(catalogCalls()).toContainEqual({ url: `${launcherURL()}/codex/models?purpose=assistant`, manager: managerA });
    expect(purposeCount("assistant.main")).toBe(0);
    act(() => document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
    expect(document.querySelector("[data-model-panel]")).toBeNull();
    await act(async () => notice()!.querySelector("button")!.click());
    expect(document.querySelector("[data-model-panel]")).not.toBeNull();
    await show({ ...s, model_pick: { launcher: "codex" } });
    expect(document.querySelector("[data-model-panel]")).toBeNull();
    await show(s);
    expect(document.querySelector("[data-model-panel]")).toBeNull();
  });

  it("opens only this direction’s model picker and respects a conversation pick", async () => {
    const s = session({ session_id: "garden" });
    getState().assistant!.leaders = [s.session_id];
    const open = vi.fn();
    const unregister = onModelPicker(assistantPickerKey(s.machine_id, s.session_id), open);
    try {
      await show(s);
      expect(notice()?.textContent).toContain("Codex");
      expect(notice()?.textContent).not.toContain(t("assistant-assistantchat.new_main_ellipsis"));
      act(() => notice()!.querySelector("button")!.click());
      expect(open).toHaveBeenCalledOnce();
      expect(document.querySelector("[data-model-panel]")).toBeNull();
      expect(purposeCount("assistant.main")).toBe(0);
      await show({ ...s, model_pick: { launcher: "codex" } });
      expect(notice()).toBeNull();
      await show(session({ session_id: "ordinary" }));
      expect(notice()).toBeNull();
    } finally {
      unregister();
    }
  });

  it("uses the direction’s own state and section without reading or linking the main chat", () => {
    const s = session({ session_id: "garden", state: "working" });
    Object.assign(getState().assistant!, { leaders: [s.session_id], main_rotated_from: { machine_id: "other", session_id: "old" } });
    act(() => root.render(<PersistentAssistantStatus sid={s.session_id} direction={s} showRuntime section={3} />));
    expect(host.querySelector("[data-main-runtime]")?.textContent).toContain(t("lib-state-labels.working"));
    expect(host.textContent).toContain(t("assistant-assistantchat.fresh_section_notice", { number: 3 }));
    expect(host.querySelector("a")).toBeNull();
    expect(fetchCalls.some(({ url }) => url.includes("view=main-runtime"))).toBe(false);
    act(() => root.render(<PersistentAssistantStatus sid={s.session_id} direction={s} showRuntime={false} section={3} />));
    expect(host.querySelector("[data-main-runtime]")).toBeNull();
    expect(host.textContent).toContain(t("assistant-assistantchat.fresh_section_notice", { number: 3 }));
    act(() => root.render(<MainRotationSlot sid={s.session_id} />));
    expect(host.textContent).toBe("");
  });
});

describe("the Main chat default's agent-kind mismatch", () => {
  it("names the actual and configured launchers and opens the existing New main chat dialog", async () => {
    await show(session());
    expect(notice()).not.toBeNull();
    expect(notice()!.textContent).toContain("Claude Code");
    expect(notice()!.textContent).toContain("Codex");
    const action = [...notice()!.querySelectorAll("button")].find((b) => b.textContent === t("assistant-assistantchat.new_main_ellipsis"))!;
    expect(action.className).toContain("touch-hit");
    await act(async () => action.click());
    await act(async () => vi.dynamicImportSettled());
    expect(document.querySelector('[role="dialog"]')?.textContent).toContain(t("assistant-assistantchat.new_main_title"));
  });

  it("stays hidden for another launcher of the same agent kind", async () => {
    launchersResponse = () => json(catalog("codex-alt", [codex, { name: "codex-alt", source: "zshrc", agent: "codex" }]));
    await show(session());
    expect(notice()).toBeNull();
  });

  it("stays hidden while the default is unknown", async () => {
    launchersResponse = () => json(catalog("gone", [codex]));
    await show(session());
    expect(notice()).toBeNull();
  });

  it("stays hidden while a pick owns the next message", async () => {
    await show(session());
    expect(notice()).not.toBeNull();
    await show(session({ model_pick: { launcher: "codex" } }));
    expect(notice()).toBeNull();
  });

  it("refreshes both launcher purposes once when the revision changes and redraws the notice", async () => {
    await show(session({ rev: 1 }), { pill: true });
    expect(notice()).not.toBeNull();
    expect(catalogCalls()).toEqual(requests(managerA));
    launchersResponse = () => json(catalog("codex"));
    await show(session({ rev: 2 }), { pill: true });
    expect(notice()).toBeNull();
    expect(purposeCount("assistant")).toBe(2);
    expect(purposeCount("assistant.main")).toBe(2);
  });

  it("holds revision refreshes while the conversation works and refreshes once when its turn ends", async () => {
    await show(session({ rev: 1 }), { pill: true });
    expect(purposeCount("assistant")).toBe(1);
    for (let rev = 2; rev <= 6; rev++) await show(session({ rev, status: "working", state: "working" }), { pill: true });
    expect(purposeCount("assistant")).toBe(1);
    await show(session({ rev: 7 }), { pill: true });
    expect(purposeCount("assistant")).toBe(2);
  });

  it.each([false, true])("keeps the revision refresh behind an in-flight read (new turn starts: %s)", async (startsWorking) => {
    const pending = deferredResponse();
    launchersResponse = () => pending.promise;
    await show(session({ rev: 1 }), { pill: true });
    expect(purposeCount("assistant")).toBe(1);
    await show(session({ rev: 2 }), { pill: true });
    if (startsWorking) await show(session({ rev: 2, status: "working", state: "working" }), { pill: true });
    expect(purposeCount("assistant")).toBe(1);
    launchersResponse = () => json(catalog("codex"));
    await act(async () => pending.answer(json(catalog())));
    await flush();
    expect(purposeCount("assistant")).toBe(2);
    expect(notice()).toBeNull();
  });
});
