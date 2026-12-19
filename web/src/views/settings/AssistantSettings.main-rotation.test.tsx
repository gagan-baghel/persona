// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { toast } from "../../ui/atoms";
import { AssistantSettings } from "./AssistantSettings";

vi.hoisted(() => {
  window.matchMedia ??= ((media: string) => ({ matches: false, media, addEventListener() {}, removeEventListener() {} })) as typeof window.matchMedia;
});
vi.mock("../../ui/Markdown", () => ({ Markdown: () => null }));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }), PersonaAvatar: () => null }));
vi.mock("./Skills", () => ({ SkillsGroup: () => null }));
vi.mock("../../lib/store", () => ({ useStore: () => [], refreshAssistant: vi.fn(), onHubEvent: () => () => {} }));
vi.mock("../../ui/atoms", async (original) => ({ ...await original<typeof import("../../ui/atoms")>(), toast: vi.fn() }));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let root: Root;
let host: HTMLDivElement;
let saved: Record<string, unknown>;
let writes: { manager: string | null; body: Record<string, unknown> }[];
let refuse: boolean;

const group = () => host.querySelector('[data-settings-group="main-auto-rotate"]');
const toggle = () => group()?.querySelector<HTMLButtonElement>('[role="switch"]');
const inputs = () => Array.from(group()?.querySelectorAll<HTMLInputElement>('input[type="number"]') ?? []);

beforeEach(async () => {
  await initI18n("en");
  history.replaceState(null, "", "/settings?tab=persona");
  resetManagerChoice();
  setRosterDefault("assistant");
  vi.mocked(toast).mockClear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  saved = { idle_auto_rotate: false, idle_auto_rotate_minutes: 240, idle_auto_rotate_turns: 100, idle_auto_rotate_days: 7 };
  writes = [];
  refuse = false;
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = new URL(String(input), location.origin).pathname;
    const manager = new Headers(init?.headers).get("X-Persona-Manager");
    if (path.endsWith("/assistant")) {
      if (init?.method === "PUT") {
        const body = JSON.parse(String(init.body));
        writes.push({ manager, body });
        if (refuse) return Response.json({ error: "Try again" }, { status: 400 });
        saved = { ...saved, ...body };
      }
      return Response.json({ manager, notes: "", ...saved });
    }
    if (path.endsWith("/tasks")) return Response.json({ tasks: [] });
    if (path.endsWith("/memory")) return Response.json({ files: [] });
    return Response.json({});
  }));
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

async function render() {
  await act(async () => root.render(<AssistantSettings manager="assistant" />));
}

async function edit(input: HTMLInputElement, value: string) {
  await act(async () => {
    input.focus();
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await act(async () => { input.blur(); });
}

it("discloses the hub's limits after opting in and keeps them when turned off", async () => {
  await render();
  expect(toggle()?.getAttribute("aria-checked")).toBe("false");
  expect(inputs()).toHaveLength(0);
  expect(group()?.textContent).toContain(t("settings-assistantsettings.idle_auto_rotate_clear"));

  await act(async () => { toggle()!.click(); });
  expect(toggle()?.getAttribute("aria-checked")).toBe("true");
  expect(inputs().map((i) => i.value)).toEqual(["240", "100", "7"]);

  await edit(inputs()[0], "180");
  await edit(inputs()[1], "120");
  await edit(inputs()[2], "14");
  await act(async () => { toggle()!.click(); });
  expect(inputs()).toHaveLength(0);
  expect(writes).toEqual([
    { manager: "assistant", body: { idle_auto_rotate: true } },
    { manager: "assistant", body: { idle_auto_rotate_minutes: 180 } },
    { manager: "assistant", body: { idle_auto_rotate_turns: 120 } },
    { manager: "assistant", body: { idle_auto_rotate_days: 14 } },
    { manager: "assistant", body: { idle_auto_rotate: false } },
  ]);
  await act(async () => { toggle()!.click(); });
  expect(inputs().map((i) => i.value)).toEqual(["180", "120", "14"]);
});

it("keeps invalid input local and restores the confirmed value on refusal", async () => {
  saved.idle_auto_rotate = true;
  await render();
  await edit(inputs()[1], "0");
  await edit(inputs()[2], "366");
  expect(writes).toHaveLength(0);
  expect(inputs().map((i) => i.value)).toEqual(["240", "100", "7"]);

  refuse = true;
  await edit(inputs()[1], "120");
  expect(inputs()[1].value).toBe("100");
  expect(toast).toHaveBeenCalledWith(expect.stringContaining("Try again"), "error");
  await act(async () => { toggle()!.click(); });
  expect(toggle()?.getAttribute("aria-checked")).toBe("true");
});

it("omits the controls when the hub does not provide the setting", async () => {
  saved = {};
  await render();
  expect(group()).toBeNull();
});
