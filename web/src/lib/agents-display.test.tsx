// @vitest-environment jsdom
import { beforeEach, expect, it, vi } from "vitest";
import { onQuietSettingsSaved, refreshAgentsDisplay, resetAgentsDisplay, retryAgentsDisplay, saveAgentsDisplay, useAgentsDisplay, useBotmuxHidden, useHerdrTabName, useKeepSeenUnread, useHideAgentIntroducedUnread, useSortByActivity } from "./agents-display";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { setToken } from "./api";
import { t } from "../i18n";
import { AgentsDisplayRow } from "../views/settings/AgentsDisplayRow";
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let saved: boolean | undefined;
let preferTab: boolean;
let fail = "";
let requests: { method: string; body?: Record<string,unknown> }[];
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status, headers:{"Content-Type":"application/json"} });
beforeEach(() => {
 localStorage.clear(); resetAgentsDisplay(); saved = undefined; preferTab = false; fail = ""; requests = [];
 vi.stubGlobal("fetch", vi.fn(async (_url, init) => {
  const method = init?.method ?? "GET";
  const body = init?.body ? JSON.parse(init.body) : undefined;
  requests.push({method,body});
  if (fail === method) return json({error:"offline"},503);
  if (typeof body?.show_botmux === "boolean" && (!body.only_if_unset || saved === undefined)) saved = body.show_botmux;
  if (typeof body?.use_herdr_tab_name === "boolean") preferTab = body.use_herdr_tab_name;
  return json({ show_botmux:saved ?? true,configured:saved !== undefined,use_herdr_tab_name:preferTab });
 }));
});

it("saves the Settings › Agents name switch and follows later hub reads", async () => {
  const host = document.createElement("div");
  const root = createRoot(host);
  const nameSwitch = () => [...host.querySelectorAll<HTMLButtonElement>('[role="switch"]')]
    .find((button) => button.getAttribute("aria-label") === t("settings.use_herdr_tab_name"))!;
  await act(async () => { root.render(<AgentsDisplayRow />); });
  expect(nameSwitch().getAttribute("aria-checked")).toBe("false");
  await act(async () => { nameSwitch().click(); });
  expect(requests.at(-1)).toEqual({ method: "PUT", body: { use_herdr_tab_name: true } });
  expect(nameSwitch().getAttribute("aria-checked")).toBe("true");
  expect(saved).toBeUndefined();
  preferTab = false;
  await act(refreshAgentsDisplay);
  expect(nameSwitch().getAttribute("aria-checked")).toBe("false");
  await act(async () => { root.unmount(); });
});

it("shows the local BotMux transcript switch only while the hub shows BotMux sessions", async () => {
  saved = false;
  const host = document.createElement("div");
  const root = createRoot(host);
  const rawRow = () => host.querySelector('[data-settings-row="botmux-transcript-format"]');
  const rawSwitch = () => rawRow()?.querySelector<HTMLButtonElement>('[role="switch"]');
  const visibilityRow = () => host.querySelector('[data-settings-row="botmux-display"]')!;
  const visibilitySwitch = () => visibilityRow().querySelector<HTMLButtonElement>('[role="switch"]')!;

  await act(async () => { root.render(<AgentsDisplayRow />); });
  expect(rawRow()).toBeNull();

  await act(async () => { visibilitySwitch().click(); });
  expect(visibilityRow().nextElementSibling).toBe(rawRow());
  expect(rawSwitch()?.getAttribute("aria-label")).toBe(t("settings.show_raw_botmux"));
  expect(rawSwitch()?.getAttribute("aria-checked")).toBe("false");

  const requestsBeforeFormatChange = requests.length;
  await act(async () => { rawSwitch()!.click(); });
  expect(rawSwitch()?.getAttribute("aria-checked")).toBe("true");
  expect(localStorage.getItem("persona.agentBotmuxMode")).toBe("all");
  expect(requests).toHaveLength(requestsBeforeFormatChange);

  await act(async () => { visibilitySwitch().click(); });
  expect(rawRow()).toBeNull();
  expect(localStorage.getItem("persona.agentBotmuxMode")).toBe("all");
  await act(async () => { visibilitySwitch().click(); });
  expect(rawSwitch()?.getAttribute("aria-checked")).toBe("true");

  await act(async () => { rawSwitch()!.click(); });
  expect(rawSwitch()?.getAttribute("aria-checked")).toBe("false");
  expect(localStorage.getItem("persona.agentBotmuxMode")).toBe("decode");
  await act(async () => { root.unmount(); });
});

it("fresh default, conditional legacy migration, explicit choice wins and clearing storage preserves it", async () => {
 await refreshAgentsDisplay(); expect(saved).toBeUndefined(); expect(requests).toHaveLength(1);
 localStorage.setItem("persona.agentHideBotmux","1"); await refreshAgentsDisplay();
 expect(saved).toBe(false); expect(requests.at(-1)?.body).toEqual({show_botmux:false,only_if_unset:true});expect(localStorage.getItem("persona.agentHideBotmux")).toBeNull();
 await saveAgentsDisplay(true);
 localStorage.setItem("persona.agentHideBotmux","1");await refreshAgentsDisplay();expect(saved).toBe(true);expect(requests.at(-1)?.method).toBe("GET");expect(localStorage.getItem("persona.agentHideBotmux")).toBeNull();
 localStorage.clear();resetAgentsDisplay();await refreshAgentsDisplay();expect(saved).toBe(true);
});
it("retains the legacy key on failed reads and migration writes, then retries",async()=>{
 localStorage.setItem("persona.agentHideBotmux","1");fail="GET";await refreshAgentsDisplay();expect(localStorage.getItem("persona.agentHideBotmux")).toBe("1");
 fail="PUT";await refreshAgentsDisplay();expect(localStorage.getItem("persona.agentHideBotmux")).toBe("1");expect(saved).toBeUndefined();
 fail="";await refreshAgentsDisplay();expect(saved).toBe(false);expect(localStorage.getItem("persona.agentHideBotmux")).toBeNull();
});
it("migrates a locally hidden chip only when the hub has no explicit choice", async () => {
  localStorage.setItem("persona.agentBotmuxMode", "hide");
  await refreshAgentsDisplay();
  expect(requests.at(-1)?.body).toEqual({ show_botmux: false, only_if_unset: true });
  expect(localStorage.getItem("persona.agentBotmuxMode")).toBeNull();

  saved = true;
  localStorage.setItem("persona.agentBotmuxMode", "hide");
  await refreshAgentsDisplay();
  expect(requests.at(-1)?.method).toBe("GET");
  expect(saved).toBe(true);
  expect(localStorage.getItem("persona.agentBotmuxMode")).toBeNull();
});
it("a concurrent explicit choice wins at the conditional server boundary",async()=>{
 localStorage.setItem("persona.agentHideBotmux","1");
 const fetcher=vi.mocked(fetch);fetcher.mockImplementationOnce(async()=>{saved=true;return json({show_botmux:true,configured:false});});
 await refreshAgentsDisplay();expect(saved).toBe(true);expect(localStorage.getItem("persona.agentHideBotmux")).toBeNull();
});
it("retries the failed write after a background refresh", async () => {
  await refreshAgentsDisplay();
  fail = "PUT";
  await saveAgentsDisplay(false);
  await refreshAgentsDisplay();
  fail = "";
  await retryAgentsDisplay();
  expect(requests.at(-1)).toEqual({ method: "PUT", body: { show_botmux: false } });
  expect(saved).toBe(false);
});
it("hides botmux rows until the hub acknowledges the display preference", async () => {
  const host = document.createElement("div");
  const root = createRoot(host);
  function Probe() { return <span>{useBotmuxHidden() ? "hidden" : "shown"}</span>; }
  await act(async () => { root.render(<Probe />); });
  expect(host.textContent).toBe("hidden");
  vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 404 }));
  await act(async () => { await retryAgentsDisplay(); });
  expect(host.textContent).toBe("hidden");
  await act(async () => { await retryAgentsDisplay(); });
  expect(host.textContent).toBe("shown");
  await act(async () => { root.unmount(); });
});
it("updates display consumers only when their own acknowledged choice changes", async () => {
  saved = false;
  await refreshAgentsDisplay();
  const host = document.createElement("div");
  const root = createRoot(host);
  let botmuxRenders = 0;
  let titleRenders = 0;
  function Botmux() {
    botmuxRenders++;
    return <span>{useBotmuxHidden() ? "hidden" : "shown"}</span>;
  }
  function Title() {
    titleRenders++;
    return <span>{useHerdrTabName() ? "tab" : "conversation"}</span>;
  }
  await act(async () => { root.render(<><Botmux /><Title /></>); });
  expect(host.textContent).toBe("hiddenconversation");

  await act(refreshAgentsDisplay);
  fail = "GET";
  await act(refreshAgentsDisplay);
  expect([botmuxRenders, titleRenders]).toEqual([1, 1]);

  fail = "";
  preferTab = true;
  await act(refreshAgentsDisplay);
  expect(host.textContent).toBe("hiddentab");
  expect([botmuxRenders, titleRenders]).toEqual([1, 2]);

  saved = true;
  await act(refreshAgentsDisplay);
  expect(host.textContent).toBe("showntab");
  expect([botmuxRenders, titleRenders]).toEqual([2, 2]);
  await act(async () => { root.unmount(); });
});

it("does not apply a stale read over a save or a credential change",async()=>{
 let finish!:(response:Response)=>void;
 vi.mocked(fetch).mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
 const read=refreshAgentsDisplay();await saveAgentsDisplay(false);finish(json({show_botmux:true,configured:true}));await read;
 expect(saved).toBe(false);
 // Read back through the actual hook and prove failure keeps the acknowledged value.
 const host=document.createElement("div");const root=createRoot(host);
 function Probe(){const s=useAgentsDisplay();return <span>{JSON.stringify(s.value)}</span>;}
 await act(async()=>{root.render(<Probe/>);});expect(host.textContent).toContain('"show_botmux":false');
 fail="PUT";await act(async()=>{await saveAgentsDisplay(true);});expect(host.textContent).toContain('"show_botmux":false');
 let done!:(response:Response)=>void;vi.mocked(fetch).mockImplementationOnce(()=>new Promise(resolve=>{done=resolve;}));
 const old=refreshAgentsDisplay();await act(async()=>{setToken("new-owner");done(json({show_botmux:false,configured:true}));await old;});expect(host.textContent).toBe("null");
 await act(async()=>{root.unmount();});
});

it("saves the Settings › Agents sort switch without exposing a Filter lock", async () => {
  let sort: boolean | undefined = false;
  vi.mocked(fetch).mockImplementation(async (_url, init) => {
    const body = init?.body ? JSON.parse(init.body as string) : undefined;
    requests.push({ method: init?.method ?? "GET", body });
    if (typeof body?.sort_by_activity === "boolean") sort = body.sort_by_activity;
    return json({ show_botmux: true, configured: false, use_herdr_tab_name: false, ...(sort === undefined ? {} : { sort_by_activity: sort, show_filter: false }) });
  });
  const host = document.createElement("div");
  const root = createRoot(host);
  const sw = (label: string) => [...host.querySelectorAll<HTMLButtonElement>('[role="switch"]')].find((b) => b.getAttribute("aria-label") === label);
  function Probe() { return <span data-probe>{String(useSortByActivity())}</span>; }
  await act(async () => { root.render(<><AgentsDisplayRow /><Probe /></>); });
  expect(sw(t("settings.sort_by_activity"))!.getAttribute("aria-checked")).toBe("false");
  expect(host.querySelector('[data-settings-row="agents-show-filter"]')).toBeNull();
  expect(host.querySelector("[data-probe]")!.textContent).toBe("false");
  await act(async () => { sw(t("settings.sort_by_activity"))!.click(); });
  expect(requests.at(-1)).toEqual({ method: "PUT", body: { sort_by_activity: true } });
  expect(requests.some((r) => r.body && "show_filter" in r.body)).toBe(false);
  expect(host.querySelector("[data-probe]")!.textContent).toBe("true");
  // An older hub has no sort switch; filtering needs no hub display field.
  sort = undefined;
  resetAgentsDisplay();
  await act(refreshAgentsDisplay);
  expect(sw(t("settings.sort_by_activity"))).toBeUndefined();
  expect(host.querySelector('[data-settings-row="agents-show-filter"]')).toBeNull();
  expect(host.querySelector("[data-probe]")!.textContent).toBe("false");
  await act(async () => { root.unmount(); });
});

it("bounds automatic activity reads while explicit refreshes stay immediate", async () => {
  vi.useFakeTimers();
  try {
    await refreshAgentsDisplay();
    expect(requests).toHaveLength(1);
    await refreshAgentsDisplay(true);
    await refreshAgentsDisplay(true);
    expect(requests).toHaveLength(1);

    await vi.advanceTimersByTimeAsync(59_999);
    await refreshAgentsDisplay(true);
    expect(requests).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(1);
    await refreshAgentsDisplay(true);
    expect(requests).toHaveLength(2);

    await refreshAgentsDisplay();
    expect(requests).toHaveLength(3);
    await refreshAgentsDisplay(true);
    expect(requests).toHaveLength(3);
  } finally {
    vi.useRealTimers();
  }
});

it("saves the Settings › Agents keep_seen_unread switch and hides it on older hubs (#19618)", async () => {
  let keep: boolean | undefined = false;
  vi.mocked(fetch).mockImplementation(async (_url, init) => {
    const body = init?.body ? JSON.parse(init.body as string) : undefined;
    requests.push({ method: init?.method ?? "GET", body });
    if (typeof body?.keep_seen_unread === "boolean") keep = body.keep_seen_unread;
    return json({ show_botmux: true, configured: false, use_herdr_tab_name: false, ...(keep === undefined ? {} : { keep_seen_unread: keep }) });
  });
  const host = document.createElement("div");
  const root = createRoot(host);
  const sw = (label: string) => [...host.querySelectorAll<HTMLButtonElement>('[role="switch"]')].find((b) => b.getAttribute("aria-label") === label);
  function Probe() { return <span data-probe>{String(useKeepSeenUnread())}</span>; }
  await act(async () => { root.render(<><AgentsDisplayRow /><Probe /></>); });
  expect(sw(t("settings.keep_seen_unread"))!.getAttribute("aria-checked")).toBe("false");
  expect(host.querySelector("[data-probe]")!.textContent).toBe("false");
  await act(async () => { sw(t("settings.keep_seen_unread"))!.click(); });
  expect(requests.at(-1)).toEqual({ method: "PUT", body: { keep_seen_unread: true } });
  expect(sw(t("settings.keep_seen_unread"))!.getAttribute("aria-checked")).toBe("true");
  expect(host.querySelector("[data-probe]")!.textContent).toBe("true");
  // Older hubs omit keep_seen_unread: switch stays hidden and off.
  keep = undefined;
  resetAgentsDisplay();
  await act(refreshAgentsDisplay);
  expect(sw(t("settings.keep_seen_unread"))).toBeUndefined();
  expect(host.querySelector("[data-probe]")!.textContent).toBe("false");
  await act(async () => { root.unmount(); });
});

it("offers selective Unread only on supporting hubs and restores the saved broad choice", async () => {
  let selective: boolean | undefined;
  let broad = false;
  vi.stubGlobal("fetch", vi.fn(async (_url, init) => {
    if (init?.method === "PUT") {
      const body = JSON.parse(init.body);
      expect(Object.keys(body)).toEqual(["hide_background_unread"]);
      selective = body.hide_background_unread;
    }
    return json({ show_botmux: false, configured: true, hide_agent_introduced_unread: broad, hide_background_unread: selective });
  }));
  const host = document.createElement("div");
  const root = createRoot(host);
  function Probe() { return <output>{String(useHideAgentIntroducedUnread())}</output>; }
  const toggle = () => host.querySelector<HTMLButtonElement>('[data-settings-row="quiet-background-unread"] [role="switch"]');
  await act(async () => { root.render(<><AgentsDisplayRow /><Probe /></>); });
  expect(toggle()).toBeNull();
  selective = false;
  for (broad of [false, true]) {
    await act(refreshAgentsDisplay);
    expect(toggle()?.getAttribute("aria-checked")).toBe("false");
    await act(async () => { toggle()!.click(); });
    expect(host.querySelector("output")?.textContent).toBe("true");
    expect(toggle()?.getAttribute("aria-checked")).toBe("true");
    await act(async () => { toggle()!.click(); });
    expect(host.querySelector("output")?.textContent).toBe(String(broad));
  }
  await act(async () => { root.unmount(); });
});

it("saves configurable routine-task, origin, prefix, and settle-hours quiet rules", async () => {
  let routine = false;
  let origins: string[] = [];
  let prefixes: string[] = [];
  let settle = 0;
  let failNextPut = false;
  const puts: Record<string, unknown>[] = [];
  vi.stubGlobal("fetch", vi.fn(async (_url, init) => {
    if (init?.method === "PUT") {
      if (failNextPut) {
        failNextPut = false;
        return new Response(JSON.stringify({ error: "save failed" }), { status: 503, headers: { "Content-Type": "application/json" } });
      }
      const body = JSON.parse(init.body as string) as Record<string, unknown>;
      expect(Object.keys(body)).toHaveLength(1);
      puts.push(body);
      if (typeof body.hide_routine_task_unread === "boolean") routine = body.hide_routine_task_unread;
      if (Array.isArray(body.unread_quiet_origins)) origins = body.unread_quiet_origins as string[];
      if (Array.isArray(body.unread_quiet_prefixes)) prefixes = body.unread_quiet_prefixes as string[];
      if (typeof body.unread_settle_hours === "number") settle = body.unread_settle_hours;
    }
    return json({
      show_botmux: false,
      configured: true,
      hide_agent_introduced_unread: false,
      hide_background_unread: false,
      hide_routine_task_unread: routine,
      unread_quiet_origins: origins,
      unread_quiet_prefixes: prefixes,
      unread_settle_hours: settle,
    });
  }));
  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  function Probe() { return <output>{String(useHideAgentIntroducedUnread())}</output>; }
  await act(async () => { root.render(<><AgentsDisplayRow /><Probe /></>); });
  // Wait for lazy UnreadQuietSettings chunk resolution.
  const routineSw = await vi.waitFor(() => {
    const el = host.querySelector<HTMLButtonElement>('[data-settings-row="quiet-routine-task-unread"] [role="switch"]');
    if (!el) throw new Error("UnreadQuietSettings not loaded yet");
    return el;
  });
  expect(host.querySelector("output")?.textContent).toBe("false");

  // Toggle routine tasks on -> activates selective Unread filtering.
  await act(async () => { routineSw.click(); });
  expect(puts.at(-1)).toEqual({ hide_routine_task_unread: true });
  expect(host.querySelector("output")?.textContent).toBe("true");

  // Toggle chat-triggered origin checkbox.
  const originBox = host.querySelectorAll<HTMLInputElement>('[data-settings-row="quiet-unread-origins"] input[type="checkbox"]')[0]!;
  await act(async () => { originBox.click(); });
  expect(puts.at(-1)).toEqual({ unread_quiet_origins: ["lark_agent"] });

  // Control characters are rejected before submitting.
  const input = host.querySelector<HTMLInputElement>('[data-settings-row="quiet-unread-prefixes"] input[type="text"]')!;
  const addBtn = host.querySelector<HTMLButtonElement>('[data-settings-row="quiet-unread-prefixes"] button[type="submit"]')!;
  const setInput = (val: string) => {
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
    setter.call(input, val);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  };
  await act(async () => { setInput("bad\u0007prefix"); });
  expect(addBtn.disabled).toBe(true);

  // Failed save keeps draftPrefix intact; subsequent successful save clears it.
  failNextPut = true;
  await act(async () => { setInput("  /cmd ·  "); });
  expect(addBtn.disabled).toBe(false);
  await act(async () => { addBtn.click(); });
  expect(input.value).toBe("  /cmd ·  ");
  await act(async () => { addBtn.click(); });
  expect(puts.at(-1)).toEqual({ unread_quiet_prefixes: ["/cmd ·"] });
  expect(input.value).toBe("");

  const removeBtn = host.querySelector<HTMLButtonElement>('[data-settings-row="quiet-unread-prefixes"] [role="listitem"] button')!;
  await act(async () => { removeBtn.click(); });
  expect(puts.at(-1)).toEqual({ unread_quiet_prefixes: [] });

  // Change settle window to 72 hours.
  const select = host.querySelector<HTMLSelectElement>('[data-settings-row="quiet-unread-settle-hours"] select')!;
  await act(async () => {
    select.value = "72";
    select.dispatchEvent(new Event("change", { bubbles: true }));
  });
  expect(puts.at(-1)).toEqual({ unread_settle_hours: 72 });
  await act(async () => { root.unmount(); });
  host.remove();
});

it("resolves queued saveAgentsDisplay promises only after persistence and invokes quiet refresh hook", async () => {
  let quietSavedCalls = 0;
  onQuietSettingsSaved(() => { quietSavedCalls++; });
  let releaseFirst!: () => void;
  const firstGate = new Promise<void>((r) => { releaseFirst = r; });
  let callNum = 0;
  vi.stubGlobal("fetch", vi.fn(async (_url, init) => {
    callNum++;
    const body = init?.body ? JSON.parse(init.body as string) as Record<string, unknown> : {};
    if (callNum === 1) {
      await firstGate;
      return json({ show_botmux: false, configured: true, hide_routine_task_unread: Boolean(body.hide_routine_task_unread) });
    }
    return new Response(JSON.stringify({ error: "queued save failed" }), { status: 503, headers: { "Content-Type": "application/json" } });
  }));

  const p1 = saveAgentsDisplay({ hide_routine_task_unread: true });
  const p2 = saveAgentsDisplay({ unread_quiet_prefixes: ["/first"] });
  // Coalescing a newer value on the same key resolves the superseded waiter as false before releaseFirst().
  let p3Settled = false;
  const p3 = saveAgentsDisplay({ unread_quiet_prefixes: ["/second"] }).then((ok) => { p3Settled = true; return ok; });
  expect(await p2).toBe(false);
  expect(p3Settled).toBe(false);

  releaseFirst();
  expect(await p1).toBe(true);
  expect(await p3).toBe(false);
  expect(quietSavedCalls).toBe(1);
});
