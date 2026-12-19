// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { getState } from "../../lib/store";
import { blankTask, withRepeat, type Task } from "../../lib/routines";
import { Toasts } from "../../ui/atoms";
import { TaskEditor } from "./TaskEditor";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
});
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
let writes: Record<string, unknown>[];
let task: Task;
const onSaved = vi.fn();
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

beforeAll(() => initI18n("en"));
afterAll(() => initI18n("zh-Hans"));
beforeEach(() => {
  writes = [];
  onSaved.mockClear();
  task = { ...withRepeat(blankTask(), "cron", new Date()), id: "job", title: "Review", prompt: "Review notes", cron: "30 9 * * 1-5" };
  Object.assign(getState(), { features: ["task_cron"], assistant: { machine_id: "server", timezone: "UTC", conversations: [] }, machines: [] });
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input), "http://localhost");
    if (url.pathname === "/api/v1/assistant/tasks/cron") {
      const cron = url.searchParams.get("cron") ?? "";
      if (cron === "bad" || cron.startsWith("bad ")) return json({ error: "Invalid Cron expression" }, 400);
      return json({ cron, text: "Validated by the hub", timezone: "UTC", next_runs: [] });
    }
    if (url.pathname === "/api/v1/assistant/tasks/job" && init?.method === "PUT") {
      const body = JSON.parse(String(init.body));
      writes.push(body);
      task = { ...task, ...body };
      return json({ task });
    }
    if (url.pathname === "/api/v1/assistant/runs") return json({ runs: [] });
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

const flush = async (ms = 0) => {
  for (let i = 0; i < 8; i++) await act(async () => { await new Promise((resolve) => setTimeout(resolve, ms)); });
};
const open = async () => {
  await act(async () => root.render(<><TaskEditor task={task} onClose={() => {}} onSaved={onSaved} onDeleted={() => {}} /><Toasts /></>));
  await flush(40); // lets the real 300 ms Cron validation timer finish
};
const editor = () => document.querySelector<HTMLElement>("[data-cron-schedule]")!;
const advanced = () => editor().querySelector<HTMLElement>("[data-cron-advanced]")!;
/** The raw Cron fold's header: aria-expanded says whether it is open; what it holds mounts when it opens. */
const advancedHeader = () => advanced().querySelector<HTMLButtonElement>(":scope > button[aria-expanded]")!;
const advancedOpen = () => advancedHeader().getAttribute("aria-expanded") === "true";
const raw = () => advanced().querySelector<HTMLInputElement>("input")!;
/** The expression the folded header shows (the raw field itself mounts when the fold opens). */
const shownCron = () => advancedHeader().querySelector("code")!.textContent;
const frequency = () => editor().querySelector<HTMLSelectElement>("select")!;
const time = () => editor().querySelector<HTMLInputElement>('input[type="time"]')!;
const save = () => [...document.querySelectorAll<HTMLButtonElement>("button")].find((button) => button.textContent === "Save")!;
const change = async (element: HTMLInputElement | HTMLSelectElement, value: string) => {
  await act(async () => {
    const prototype = element instanceof HTMLSelectElement ? HTMLSelectElement.prototype : HTMLInputElement.prototype;
    Object.getOwnPropertyDescriptor(prototype, "value")!.set!.call(element, value);
    element.dispatchEvent(new Event(element instanceof HTMLSelectElement ? "change" : "input", { bubbles: true }));
  });
};
const click = async (element: HTMLElement) => { await act(async () => element.click()); };

describe("structured Cron editor", () => {
  it("fills weekdays from Cron, compiles a time edit and saves that exact expression", async () => {
    await open();
    expect(frequency().value).toBe("weekdays");
    expect(time().value).toBe("09:30");
    expect(editor().querySelector("[data-cron-summary]")!.textContent).toBe("Every weekday at 09:30");
    expect(advancedOpen()).toBe(false);

    await change(time(), "10:45");
    await flush(40);
    expect(shownCron()).toBe("45 10 * * 1-5");
    expect(editor().querySelector("[data-cron-summary]")!.textContent).toBe("Every weekday at 10:45");
    await click(save());
    await flush();
    expect(writes).toHaveLength(1);
    expect(writes[0]).toMatchObject({ repeat: "cron", cron: "45 10 * * 1-5" });
  });

  it("supports multiple weekdays and monthly dates, including day 31", async () => {
    await open();
    await change(frequency(), "weekly");
    for (const day of ["Wed", "Fri"]) await click(editor().querySelector(`button[aria-label="${day}"]`)!);
    expect(shownCron()).toBe("30 9 * * 1,3,5");
    expect(editor().querySelector("[data-cron-summary]")!.textContent).toBe("Every Mon, Wed, Fri at 09:30");

    await change(frequency(), "monthly");
    await change(editor().querySelectorAll<HTMLSelectElement>("select")[1], "31");
    expect(shownCron()).toBe("30 9 31 * *");
    expect(editor().textContent).toContain("Days 29–31 are skipped");
  });

  it("syncs a standard raw edit back to the controls and blocks an invalid expression", async () => {
    await open();
    await click(advancedHeader());
    expect(advancedOpen()).toBe(true);
    await change(raw(), "0 18 * * 1,3");
    expect(frequency().value).toBe("weekly");
    expect(time().value).toBe("18:00");
    expect(editor().querySelector('button[aria-label="Mon"]')!.getAttribute("aria-pressed")).toBe("true");
    expect(editor().querySelector('button[aria-label="Wed"]')!.getAttribute("aria-pressed")).toBe("true");

    await change(raw(), "bad");
    await flush(40);
    expect(advancedOpen()).toBe(true);
    expect(frequency().value).toBe("custom");
    expect(raw().value).toBe("bad");
    expect(document.body.textContent).toContain("Use 5 fields: minute, hour, day of month, month, and day of week.");
    expect(save().disabled).toBe(true);
    await click(save());
    expect(writes).toEqual([]);
  });

  it("blocks a fast save before the edited Cron has been validated", async () => {
    await open();
    await click(advancedHeader());
    const previousFetch = fetch;
    let resolvePending!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => { resolvePending = resolve; });
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), "http://localhost");
      if (url.pathname === "/api/v1/assistant/tasks/cron" && url.searchParams.get("cron") === "bad bad bad bad bad") return pending;
      return previousFetch(input, init);
    }));

    act(() => {
      const input = raw();
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "bad bad bad bad bad");
      input.dispatchEvent(new Event("input", { bubbles: true }));
      expect(save().disabled).toBe(true);
      save().click();
    });
    await flush(40); // the request has started, but its response is deliberately still pending
    expect(save().disabled).toBe(true);
    expect(writes).toEqual([]);

    resolvePending(json({ error: "Invalid Cron expression" }, 400));
    await flush();
    expect(document.body.textContent).toContain("Invalid Cron expression");
    expect(raw().getAttribute("aria-invalid")).toBe("true");
    expect(editor().querySelector('[role="alert"]')!.textContent).toBe("Invalid Cron expression");
    expect(raw().getAttribute("aria-describedby")).toBe(editor().querySelector('[role="alert"]')!.id);
    expect(save().disabled).toBe(true);
    expect(writes).toEqual([]);
  });

  it("leaves an unchanged saved task runnable while its Cron preview is pending or fails", async () => {
    const previousFetch = fetch;
    let resolvePending!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => { resolvePending = resolve; });
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), "http://localhost");
      if (url.pathname === "/api/v1/assistant/tasks/cron") return pending;
      return previousFetch(input, init);
    }));
    await open();
    const runNow = [...document.querySelectorAll<HTMLButtonElement>("button")]
      .find((button) => button.textContent === "Run now")!;
    expect(advancedOpen()).toBe(false);
    expect(runNow.disabled).toBe(false);
    expect(save().disabled).toBe(true);

    resolvePending(json({ error: "Invalid Cron expression" }, 400));
    await flush();
    expect(runNow.disabled).toBe(false);
    expect(save().parentElement!.querySelector("span.mr-auto")!.textContent).toBe("");

    const title = document.querySelector<HTMLInputElement>('[role="dialog"] input:not([type])')!;
    await change(title, "Review again");
    expect(runNow.disabled).toBe(true);
    expect(save().parentElement!.querySelector("span.mr-auto")!.textContent).toBe("Invalid Cron expression");
  });

  it("keeps a validated Cron saveable when its selected example is clicked again", async () => {
    task = { ...task, cron: "0 9 * * 1-5" };
    await open();
    const title = document.querySelector<HTMLInputElement>('[role="dialog"] input:not([type])')!;
    await change(title, "Review again");
    expect(save().disabled).toBe(false);
    await click(advancedHeader());
    const selected = editor().querySelector<HTMLButtonElement>('button[title="0 9 * * 1-5"]')!;
    expect(selected.getAttribute("aria-pressed")).toBe("true");
    await click(selected);
    expect(raw().value).toBe("0 9 * * 1-5");
    expect(save().disabled).toBe(false);
  });

  it("keeps an empty time field mounted and blocks saving until a replacement is chosen", async () => {
    await open();
    await change(time(), "");
    expect(time().value).toBe("");
    expect(shownCron()).toBe("30 9 * * 1-5");
    expect(editor().textContent).toContain("Choose a time.");
    expect(save().disabled).toBe(true);
    await click(save());
    expect(writes).toEqual([]);

    await change(time(), "10:45");
    await flush(40);
    expect(shownCron()).toBe("45 10 * * 1-5");
    expect(save().disabled).toBe(false);
  });

  it("keeps a hub-supported Cron alias in Custom and saves it unchanged", async () => {
    task = { ...task, cron: "@daily" };
    await open();
    expect(frequency().value).toBe("custom");
    expect(advancedOpen()).toBe(true);
    expect(raw().value).toBe("@daily");
    expect(raw().getAttribute("aria-invalid")).toBeNull();

    const title = document.querySelector<HTMLInputElement>('[role="dialog"] input:not([type])')!;
    await change(title, "Daily alias");
    expect(save().disabled).toBe(false);
    await click(save());
    await flush();
    expect(writes).toHaveLength(1);
    expect(writes[0].cron).toBe("@daily");
  });

  it("opens a complex custom rule in advanced mode and preserves it on save", async () => {
    task = { ...task, cron: "*/15 * * * *" };
    await open();
    expect(frequency().value).toBe("custom");
    expect(advancedOpen()).toBe(true);
    expect(raw().value).toBe("*/15 * * * *");
    expect(editor().querySelector("[data-cron-custom]")!.textContent).toContain("stays unchanged");

    const title = document.querySelector<HTMLInputElement>('[role="dialog"] input:not([type])')!;
    await change(title, "Custom review");
    await click(save());
    await flush();
    expect(writes).toHaveLength(1);
    expect(writes[0].cron).toBe("*/15 * * * *");
    expect(onSaved).toHaveBeenCalledWith(expect.objectContaining({ cron: "*/15 * * * *" }));
  });
});
