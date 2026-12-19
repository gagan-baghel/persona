// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { MANAGER_HEADER, resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { AssistantSettings } from "./AssistantSettings";

vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({
    matches: false, media: query, addEventListener() {}, removeEventListener() {},
  })) as typeof window.matchMedia;
});
vi.mock("../../ui/Markdown", () => ({ Markdown: () => null }));
vi.mock("../../lib/managers", () => ({
  useRoster: () => ({ default: "assistant", managers: [{ id: "assistant", name: "Persona" }] }),
  managerOrder: (r: { managers: unknown[] }) => r.managers,
  managerOf: () => null,
}));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }), PersonaAvatar: () => null }));
vi.mock("./Skills", () => ({ SkillsGroup: () => null }));
vi.mock("./StandingAuthorizations", () => ({ StandingAuthorizations: () => null }));
vi.mock("./OutboundMessages", () => ({ OutboundMessages: () => null }));
vi.mock("./Repositories", () => ({ Repositories: () => null }));
vi.mock("../../lib/store", () => ({ useStore: () => [], onHubEvent: () => () => {} }));

const defaults = {
  idle_auto_compact: true,
  idle_auto_compact_minutes: 30,
  idle_auto_compact_tokens: 300_000,
  agy_idle_auto_compact: true,
  agy_idle_auto_compact_minutes: 10,
  agy_idle_auto_compact_tokens: 200_000,
  idle_release_minutes: 20,
};
const groups = {
  main: "main-compact-window",
  idle: "idle-auto-compact",
  agy: "agy-idle-auto-compact",
  release: "idle-release",
};

let root: Root;
let host: HTMLDivElement;
let stored: Record<string, unknown>;
let writes: Array<{ patch: Record<string, unknown>; manager: string | null }>;
let answer: ((patch: Record<string, unknown>) => Response | Promise<Response>) | undefined;
const json = (data: unknown, status = 200) => new Response(JSON.stringify(data), { status });
const panel = () => host.querySelector<HTMLElement>('[data-settings-chapter="auto-compaction"]')!;
const group = (name: keyof typeof groups) => panel().querySelector<HTMLElement>(`[data-settings-group="${groups[name]}"]`)!;
const input = (name: keyof typeof groups, index = 0) => group(name).querySelectorAll<HTMLInputElement>("input")[index]!;
const toggle = (name: "idle" | "agy") => group(name).querySelector<HTMLButtonElement>('[role="switch"]')!;
const save = () => panel().querySelector<HTMLButtonElement>('button[type="submit"]')!;
const status = () => panel().querySelector('[role="status"]')?.textContent;
const error = () => panel().querySelector('[role="alert"]')?.textContent;
const click = async (button: HTMLButtonElement) => act(async () => button.click());

async function edit(element: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  await act(async () => {
    setter.call(element, value);
    element.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

async function render() {
  await act(async () => root.render(<AssistantSettings bare manager="assistant" />));
  await vi.waitFor(() => expect(panel()).not.toBeNull());
}

beforeEach(async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  await initI18n("en");
  history.replaceState(null, "", "/settings?tab=persona");
  resetManagerChoice();
  setRosterDefault("assistant");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  stored = { manager: "assistant", notes: "Keep my notes", launcher: "claude", ...defaults };
  writes = [];
  answer = undefined;
  vi.stubGlobal("fetch", vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
    const path = String(url).split("?")[0];
    if (path.endsWith("/assistant")) {
      if (init?.method === "PUT") {
        const patch = JSON.parse(String(init.body));
        writes.push({ patch, manager: new Headers(init.headers).get(MANAGER_HEADER) });
        if (answer) return answer(patch);
        stored = { ...stored, ...patch };
      }
      return json(stored);
    }
    if (path.endsWith("/tasks")) return json({ tasks: [] });
    if (path.endsWith("/memory")) return json({ files: [] });
    throw new Error(`Unexpected path: ${path}`);
  }));
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

it("shows the Hub values, including zero and false, with the same scope and timing", async () => {
  Object.assign(stored, {
    main_compact_window: 0, idle_auto_compact: false, idle_auto_compact_minutes: 45,
    idle_auto_compact_tokens: 420_000, agy_idle_auto_compact: false, agy_idle_auto_compact_minutes: 16,
    agy_idle_auto_compact_tokens: 260_000, idle_release_minutes: 47,
  });
  await render();
  expect([input("main"), input("idle"), input("idle", 1), input("agy"), input("agy", 1), input("release")].map((el) => el.valueAsNumber))
    .toEqual([0, 45, 420_000, 16, 260_000, 47]);
  expect(toggle("idle").getAttribute("aria-checked")).toBe("false");
  expect(toggle("agy").getAttribute("aria-checked")).toBe("false");
  expect(input("idle").disabled && input("idle", 1).disabled).toBe(true);
  expect(input("agy").disabled && input("agy", 1).disabled).toBe(true);
  expect(panel().textContent).toContain("online computers immediately");
  expect(save().disabled).toBe(true);
});

it("uses Hub defaults when unset and leaves omitted legacy controls read-only", async () => {
  delete stored.agy_idle_auto_compact;
  delete stored.agy_idle_auto_compact_minutes;
  delete stored.agy_idle_auto_compact_tokens;
  await render();
  expect([input("main"), input("idle"), input("idle", 1), input("agy"), input("agy", 1), input("release")].map((el) => el.valueAsNumber))
    .toEqual([400_000, 30, 300_000, 10, 200_000, 20]);
  expect(toggle("idle").getAttribute("aria-checked")).toBe("true");
  expect(toggle("agy").getAttribute("aria-checked")).toBe("true");
  expect(toggle("agy").disabled && input("agy").disabled && input("agy", 1).disabled).toBe(true);
  expect(input("main").disabled).toBe(false);
  expect(panel().textContent).toContain("Update your Persona server");
  expect(writes).toEqual([]);
});

it("saves only edited fields for the selected assistant and leaves other settings in place", async () => {
  await render();
  await edit(input("idle", 1), "9999");
  expect(save().disabled).toBe(true);
  await click(toggle("idle"));
  expect(input("idle").disabled && input("idle", 1).disabled).toBe(true);
  expect(input("agy").disabled).toBe(false);
  await click(toggle("agy"));
  expect(input("agy").disabled && input("agy", 1).disabled).toBe(true);
  await edit(input("main"), "0");
  await edit(input("release"), "55");
  await click(save());
  expect(writes).toEqual([{ manager: "assistant", patch: {
    main_compact_window: 0, idle_auto_compact: false, agy_idle_auto_compact: false, idle_release_minutes: 55,
  } }]);
  expect(stored).toMatchObject({ notes: "Keep my notes", launcher: "claude", idle_auto_compact_tokens: 300_000 });
  expect(input("idle", 1).valueAsNumber).toBe(300_000);
  expect(status()).toBe("Saved");
});

it("saves both pairs of idle limits and keeps the controls busy until the Hub confirms", async () => {
  let reply!: (response: Response) => void;
  const pending = new Promise<Response>((resolve) => { reply = resolve; });
  answer = () => pending;
  await render();
  await edit(input("idle"), "1");
  await edit(input("idle", 1), "10000");
  await edit(input("agy"), "1440");
  await edit(input("agy", 1), "10000000");
  await click(save());
  expect(status()).toBe("Saving…");
  expect(save().disabled && toggle("agy").disabled && input("idle").disabled).toBe(true);
  const patch = {
    idle_auto_compact_minutes: 1, idle_auto_compact_tokens: 10_000,
    agy_idle_auto_compact_minutes: 1_440, agy_idle_auto_compact_tokens: 10_000_000,
  };
  expect(writes).toEqual([{ manager: "assistant", patch }]);
  await act(async () => reply(json({ ...stored, ...patch })));
  expect(status()).toBe("Saved");
  expect(input("agy", 1).valueAsNumber).toBe(10_000_000);
});

describe("numeric bounds", () => {
  it.each([
    ["main", 0, "99999", "100000"],
    ["main", 0, "10000001", "10000000"],
    ["idle", 0, "0", "1"],
    ["idle", 0, "1441", "1440"],
    ["idle", 1, "9999", "10000"],
    ["agy", 0, "1.5", "1"],
    ["agy", 0, "1441", "1440"],
    ["agy", 1, "10000001", "10000000"],
    ["release", 0, "4", "5"],
    ["release", 0, "", "55"],
    ["release", 0, "56", "55"],
  ] as const)("validates %s field %i (%s → %s)", async (name, index, invalid, valid) => {
    await render();
    const field = input(name, index);
    await edit(field, invalid);
    expect(field.getAttribute("aria-invalid")).toBe("true");
    expect(document.getElementById(field.getAttribute("aria-describedby")!)?.textContent).toBeTruthy();
    expect(save().disabled).toBe(true);
    expect(writes).toEqual([]);
    await edit(field, valid);
    expect(field.getAttribute("aria-invalid")).not.toBe("true");
    expect(save().disabled).toBe(false);
  });
});

it("shows a Hub validation error and retains the draft for retry", async () => {
  answer = () => json({ user_message: "This Hub refused the new idle time." }, 400);
  await render();
  await edit(input("release"), "25");
  await click(save());
  expect(error()).toContain("This Hub refused the new idle time.");
  expect(input("release").valueAsNumber).toBe(25);
  expect(save().disabled).toBe(false);
  expect(stored.idle_release_minutes).toBe(20);
  answer = undefined;
  await click(save());
  expect(stored.idle_release_minutes).toBe(25);
  expect(status()).toBe("Saved");
  expect(error()).toBeUndefined();
});

it("keeps the confirmed subset when an older Hub ignores the main-chat window", async () => {
  answer = ({ idle_release_minutes }) => json({ ...stored, idle_release_minutes });
  await render();
  await edit(input("main"), "500000");
  await edit(input("release"), "25");
  await click(save());
  expect(status()).not.toBe("Saved");
  expect(error()).toContain("The Persona server did not confirm every change");
  expect(input("main").disabled).toBe(true);
  expect(input("main").valueAsNumber).toBe(400_000);
  expect(input("release").valueAsNumber).toBe(25);
  expect(save().disabled).toBe(true);
});

it("does not display another assistant's response as confirmation", async () => {
  answer = (patch) => json({ ...stored, ...patch, manager: "another-assistant" });
  await render();
  await edit(input("release"), "25");
  await click(save());
  expect(error()).toContain("selected assistant");
  expect(status()).not.toBe("Saved");
  expect(save().disabled).toBe(false);
});

it("guards against same-tick double-submit, malformed replies, and unmount while saving (#28109)", async () => {
  let reply!: (response: Response) => void;
  const pending = new Promise<Response>((resolve) => { reply = resolve; });
  answer = () => pending;
  await render();
  await edit(input("release"), "25");

  // Same-tick double submit (two form submit events before React flushes saving state) sends only one PUT.
  const form = panel().querySelector<HTMLFormElement>("form")!;
  await act(async () => {
    form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  });
  expect(writes).toHaveLength(1);
  await act(async () => reply(json({ ...stored, idle_release_minutes: 25 })));
  expect(status()).toBe("Saved");

  // Malformed (null) reply reports unconfirmed instead of throwing a TypeError or locking main_compact_window.
  answer = () => json(null);
  await edit(input("main"), "500000");
  await click(save());
  expect(error()).toContain("The Persona server did not confirm every change");
  expect(input("main").disabled).toBe(false);

  // Unmounting while a PUT is in flight does not throw or warn on late settlement.
  let lateReply!: (response: Response) => void;
  const latePending = new Promise<Response>((resolve) => { lateReply = resolve; });
  answer = () => latePending;
  const warn = vi.spyOn(console, "error").mockImplementation(() => {});
  await click(save());
  await act(async () => root.unmount());
  await act(async () => lateReply(json({ ...stored, main_compact_window: 500_000 })));
  expect(warn).not.toHaveBeenCalled();
  warn.mockRestore();
});
