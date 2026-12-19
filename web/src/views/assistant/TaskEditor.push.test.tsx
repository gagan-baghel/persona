// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { getState } from "../../lib/store";
import { blankTask, type Task } from "../../lib/routines";
import { Toasts } from "../../ui/atoms";
import { TaskEditor } from "./TaskEditor";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
});
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
let writes: { method: string; path: string; body: Record<string, unknown> }[];
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

beforeAll(() => initI18n("en"));
afterAll(() => initI18n("zh-Hans"));
beforeEach(() => {
  writes = [];
  Object.assign(getState(), { features: ["task_push", "task_cron"], assistant: { machine_id: "server", timezone: "UTC", conversations: [] }, machines: [] });
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input), "http://localhost");
    if (url.pathname === "/api/v1/assistant/runs") return json({ runs: [] });
    if (url.pathname === "/api/v1/assistant/tasks/cron") return json({ cron: url.searchParams.get("cron") ?? "", text: "Weekdays at 09:00", timezone: "UTC", next_runs: [] });
    if (url.pathname.startsWith("/api/v1/assistant/tasks")) {
      const body = JSON.parse(String(init?.body));
      writes.push({ method: init?.method ?? "POST", path: url.pathname, body });
      return json({ task: { id: "task_1", ...body } });
    }
    return json({ error: "not found" }, 404);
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

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};
const open = async (task: Task) => {
  await act(async () => root.render(<><TaskEditor task={task} onClose={() => {}} onSaved={() => {}} onDeleted={() => {}} /><Toasts /></>));
  await flush();
};
const button = (label: string) => [...document.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === label)!;
const click = async (label: string) => {
  const b = button(label);
  expect(b, `button ${label}`).toBeTruthy();
  await act(async () => b.click());
  await flush();
};
const fill = async (el: HTMLInputElement | HTMLTextAreaElement, value: string) => {
  await act(async () => {
    const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
    Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await flush();
};

describe("TaskEditor push defaults (#21109)", () => {
  it("defaults new recurring tasks to asked, switches to every for one-shots until touched, and sends explicit every", async () => {
    await open(blankTask());
    expect(button("Only when it alerts").getAttribute("aria-checked")).toBe("true");

    // Switching repeat before touching Push follows the repeat kind's default.
    await click("Once");
    expect(button("Every run").getAttribute("aria-checked")).toBe("true");
    await click("Interval");
    expect(button("Only when it alerts").getAttribute("aria-checked")).toBe("true");
    await click("Once");
    expect(button("Every run").getAttribute("aria-checked")).toBe("true");
    await click("Cron");
    expect(button("Only when it alerts").getAttribute("aria-checked")).toBe("true");

    // Explicitly choosing Every run sticks across repeat switches and is sent as push: "" on POST.
    await click("Every run");
    expect(button("Every run").getAttribute("aria-checked")).toBe("true");
    await click("Daily");
    expect(button("Every run").getAttribute("aria-checked")).toBe("true");

    await fill(document.querySelector<HTMLInputElement>("input")!, "Morning brief");
    await fill(document.querySelector<HTMLTextAreaElement>("textarea")!, "Send daily summary");
    await click("Add");
    expect(writes).toHaveLength(1);
    expect(writes[0]).toMatchObject({ method: "POST", path: "/api/v1/assistant/tasks" });
    expect(writes[0].body.push).toBe("");
  });

  it("preserves legacy tasks without a push field on edit and hides push on hubs without task_push for legacy tasks", async () => {
    const legacy: Task = { id: "rt_old", title: "Legacy", prompt: "Daily report", repeat: "daily", time: "09:00", weekdays: [], enabled: true };
    await open(legacy);
    expect(button("Every run").getAttribute("aria-checked")).toBe("true");
    await click("Interval");
    expect(button("Every run").getAttribute("aria-checked")).toBe("true");
    await click("Save");
    expect(writes).toHaveLength(1);
    expect(writes[0].method).toBe("PUT");
    expect("push" in writes[0].body).toBe(false);

    // Hub without task_push: Push section stays hidden for a legacy task without push, and PUT omits push.
    act(() => root.unmount());
    root = createRoot(host);
    writes = [];
    Object.assign(getState(), { features: [] });
    await open(legacy);
    expect(button("Only when it alerts")).toBeUndefined();
    await click("Interval");
    await click("Save");
    expect(writes).toHaveLength(1);
    expect("push" in writes[0].body).toBe(false);
  });
});
