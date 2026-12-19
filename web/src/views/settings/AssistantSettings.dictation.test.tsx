// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
vi.hoisted(() => { window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {} })) as typeof window.matchMedia; });
vi.mock("../../ui/Markdown", () => ({ Markdown: () => null }));
vi.mock("../../lib/managers", () => ({ useRoster: () => ({ default: "assistant", managers: [{ id: "assistant", name: "Personal" }] }), managerOrder: (r: { managers: unknown[] }) => r.managers, managerOf: () => null }));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }), PersonaAvatar: () => null }));
vi.mock("./Skills", () => ({ SkillsGroup: () => null }));
vi.mock("../../lib/store", () => ({ useStore: () => [], refreshAssistant: vi.fn(), onHubEvent: () => () => {} }));
import { initI18n, t } from "../../i18n";
import { getDictationConfig, applyAssistantDictationConfig } from "../../lib/dictation-config";
import { resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { AssistantSettings } from "./AssistantSettings";
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let host: HTMLDivElement, root: Root;
let state: Record<string, unknown>, writes: Record<string, unknown>[];
const json = (value: unknown) => new Response(JSON.stringify(value), { headers: { "Content-Type": "application/json" } });
const flush = async () => { for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); }); };
const select = (key: string) => host.querySelector<HTMLSelectElement>(`select[aria-label="${t(`settings-assistantsettings.${key}`)}"]`);
async function choose(el: HTMLSelectElement, value: string) { await act(async () => { el.value = value; el.dispatchEvent(new Event("change", { bubbles: true })); }); await flush(); }
beforeEach(async () => {
  await initI18n("en"); resetManagerChoice(); setRosterDefault("assistant"); applyAssistantDictationConfig({});
  host = document.createElement("div"); document.body.append(host); root = createRoot(host); writes = [];
  state = { manager: "assistant", notes: "", dictation_transcription_mode: "auto", dictation_transcription_extension: "", dictation_transcription_ready: true };
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input).split("?")[0];
    if (path.endsWith("/assistant")) { if (init?.method === "PUT") { const body = JSON.parse(String(init.body)); writes.push(body); state = { ...state, ...body }; } return json(state); }
    if (path.endsWith("/extensions")) return json({ extensions: [{ id: "speech", name: "Speech", contributes: { transcription: ["live"] } }] });
    if (path.endsWith("/tasks")) return json({ tasks: [] });
    if (path.endsWith("/memory")) return json({ files: [] });
    throw new Error(`Unexpected path: ${path}`);
  }));
});
afterEach(() => { act(() => root.unmount()); host.remove(); vi.unstubAllGlobals(); });
async function render() { await act(async () => root.render(<AssistantSettings />)); await flush(); }
it("shows services and saves choices to the shared cache", async () => {
  await render(); expect(select("dictation_engine")?.value).toBe("auto");
  expect([...select("dictation_service")!.options].map(o => o.value)).toContain("speech/live");
  await choose(select("dictation_service")!, "speech/live"); expect(writes).toContainEqual({ dictation_transcription_extension: "speech/live" });
  expect(getDictationConfig().extension).toBe("speech/live");
  await choose(select("dictation_engine")!, "device"); expect(writes).toContainEqual({ dictation_transcription_mode: "device" });
  expect(getDictationConfig().mode).toBe("device"); expect(select("dictation_service")).toBeNull();
});
it("hides dictation settings for older hubs", async () => {
  state = { manager: "assistant", notes: "" }; await render();
  expect(select("dictation_engine")).toBeNull(); expect(getDictationConfig().supported).toBe(false);
});
