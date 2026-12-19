// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
vi.hoisted(() => { window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {} })) as typeof window.matchMedia; });
vi.mock("../../ui/Markdown", () => ({ Markdown: () => null }));
vi.mock("../../lib/managers", () => ({
  useRoster: () => ({ default: "assistant", managers: [{ id: "assistant", name: "Personal" }, { id: "work", name: "Work" }] }),
  managerOrder: (r: { managers: unknown[] }) => r.managers,
  managerOf: () => null,
}));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }), PersonaAvatar: () => null }));
vi.mock("./Skills", () => ({ SkillsGroup: () => null }));
vi.mock("../../lib/store", () => ({ useStore: () => [], refreshAssistant: vi.fn(), onHubEvent: () => () => {} }));
vi.mock("../../ui/atoms", async (original) => ({ ...await original<typeof import("../../ui/atoms")>(), toast: vi.fn() }));
import { initI18n, t } from "../../i18n";
import { chooseManager, resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { toast } from "../../ui/atoms";
import { AssistantSettings } from "./AssistantSettings";

// Settings › Persona › "Consolidate preferences into memory" (#18472): off by default, saved with X-Persona-Manager,
// rolled back when refused or unconfirmed, and hidden on older hubs.

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let root: Root;
let host: HTMLDivElement;
let stored: Record<string, boolean | undefined>;
let writes: { manager: string; body: Record<string, unknown> }[];
let answer: ((manager: string, body: Record<string, unknown>) => Response | Promise<Response>) | undefined;
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status });
const flush = async () => { for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); }); };
const dreamingSwitch = () => host.querySelector<HTMLButtonElement>(`[role="switch"][aria-label="${t("settings-assistantsettings.memory_dreaming")}"]`);
const state = (manager: string) => ({ manager, notes: "", ...(stored[manager] === undefined ? {} : { memory_dreaming: stored[manager] }) });

beforeEach(async () => {
  await initI18n("en");
  history.replaceState(null, "", "/settings?tab=persona");
  resetManagerChoice(); setRosterDefault("assistant");
  vi.mocked(toast).mockClear();
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
  stored = { assistant: false, work: undefined }; writes = []; answer = undefined;
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input).split("?")[0];
    const manager = new Headers(init?.headers).get("X-Persona-Manager")!;
    if (path.endsWith("/assistant")) {
      if (init?.method === "PUT") {
        const body = JSON.parse(String(init.body)); writes.push({ manager, body });
        if (answer) return answer(manager, body);
        if (typeof body.memory_dreaming !== "boolean") return json({ error: "memory_dreaming must be boolean" }, 400);
        stored[manager] = body.memory_dreaming;
      }
      return json(state(manager));
    }
    if (path.endsWith("/tasks")) return json({ tasks: [] });
    if (path.endsWith("/memory")) return json({ files: [] });
    throw new Error(`Unexpected path: ${path}`);
  }));
});
afterEach(async () => { act(() => root.unmount()); host.remove(); vi.unstubAllGlobals(); });
async function render() { await act(async () => root.render(<AssistantSettings />)); await flush(); }
async function click(node: HTMLElement) { await act(async () => { node.click(); }); await flush(); }

it("shows the hub's value, off by default, with explanation", async () => {
  await render();
  expect(dreamingSwitch()!.getAttribute("aria-checked")).toBe("false");
  expect(host.textContent).toContain(t("settings-assistantsettings.memory_dreaming_hint"));
  expect(host.textContent).toContain(t("settings-assistantsettings.memory_dreaming_footer"));
});

it("saves only its own field with X-Persona-Manager and confirms the echo", async () => {
  await render();
  await click(dreamingSwitch()!);
  expect(writes).toEqual([{ manager: "assistant", body: { memory_dreaming: true } }]);
  expect(dreamingSwitch()!.getAttribute("aria-checked")).toBe("true");
  await click(dreamingSwitch()!);
  expect(writes).toEqual([
    { manager: "assistant", body: { memory_dreaming: true } },
    { manager: "assistant", body: { memory_dreaming: false } },
  ]);
  expect(dreamingSwitch()!.getAttribute("aria-checked")).toBe("false");
  expect(toast).not.toHaveBeenCalled();
});

it("rolls back and notifies when refused or unconfirmed", async () => {
  answer = () => json({ error: "Synthetic refusal" }, 403);
  await render();
  await click(dreamingSwitch()!);
  expect(toast).toHaveBeenCalledWith(expect.stringContaining("Synthetic refusal"), "error");
  expect(dreamingSwitch()!.getAttribute("aria-checked")).toBe("false");

  vi.mocked(toast).mockClear();
  answer = (manager) => json({ manager, memory_dreaming: false });
  await click(dreamingSwitch()!);
  expect(toast).toHaveBeenCalledWith(t("settings-assistantsettings.save_failed", { error: t("settings-assistantsettings.memory_dreaming_unconfirmed") }), "error");
  expect(dreamingSwitch()!.getAttribute("aria-checked")).toBe("false");

  vi.mocked(toast).mockClear();
  answer = () => json({ manager: "other", memory_dreaming: true });
  await click(dreamingSwitch()!);
  expect(toast).toHaveBeenCalledWith(t("settings-assistantsettings.save_failed", { error: t("settings-assistantsettings.memory_dreaming_unconfirmed") }), "error");
  expect(dreamingSwitch()!.getAttribute("aria-checked")).toBe("false");
});

it("has no row on an older hub that omits memory_dreaming or sets it to null", async () => {
  stored.assistant = undefined;
  await render();
  expect(dreamingSwitch()).toBeNull();
  expect(host.textContent).not.toContain(t("settings-assistantsettings.memory_dreaming_footer"));

  (stored as Record<string, unknown>).assistant = null;
  await render();
  expect(dreamingSwitch()).toBeNull();
});

it("disables the toggle while saving or when the returned manager disagrees, and writes independently for another manager", async () => {
  let release!: (response: Response) => void;
  answer = () => new Promise<Response>((resolve) => { release = resolve; });
  await render();
  const sw = dreamingSwitch()!;
  expect(sw.disabled).toBe(false);
  await act(async () => { sw.click(); });
  expect(dreamingSwitch()!.disabled).toBe(true);
  await act(async () => { release(json({ manager: "assistant", memory_dreaming: true })); });
  await flush();
  expect(dreamingSwitch()!.disabled).toBe(false);
  expect(dreamingSwitch()!.getAttribute("aria-checked")).toBe("true");

  answer = undefined;
  stored.work = false;
  await act(async () => chooseManager("work"));
  await flush();
  expect(dreamingSwitch()!.getAttribute("aria-checked")).toBe("false");
  await click(dreamingSwitch()!);
  expect(writes.at(-1)).toEqual({ manager: "work", body: { memory_dreaming: true } });
  expect(stored.work).toBe(true);
  expect(stored.assistant).toBe(false);
});

it("disables the toggle when GET returns another manager than selected", async () => {
  const wrong = vi.fn(async () => json({ manager: "other", notes: "", memory_dreaming: false }));
  vi.stubGlobal("fetch", wrong);
  await render();
  expect(dreamingSwitch()!.disabled).toBe(true);
});

it("is found by the settings search", async () => {
  const { searchSettings } = await import("./search");
  const { groups } = searchSettings("Consolidate preferences");
  expect(groups.some((g) => g.anchor === "memory-dreaming")).toBe(true);
});
