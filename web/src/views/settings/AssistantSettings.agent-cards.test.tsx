// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
vi.hoisted(() => { window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {} })) as typeof window.matchMedia; });
vi.mock("../../ui/Markdown", () => ({ Markdown: () => null }));
vi.mock("../../lib/managers", () => ({
  useRoster: () => ({ default: "assistant", managers: [{ id: "assistant", name: "Personal" }] }),
  managerOrder: (r: { managers: unknown[] }) => r.managers,
  managerOf: () => null,
}));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }), PersonaAvatar: () => null }));
vi.mock("./Skills", () => ({ SkillsGroup: () => null }));
vi.mock("../../lib/store", () => ({ useStore: () => [], refreshAssistant: vi.fn(), onHubEvent: () => () => {} }));
vi.mock("../../ui/atoms", async (original) => ({ ...await original<typeof import("../../ui/atoms")>(), toast: vi.fn() }));
import { initI18n, t } from "../../i18n";
import { resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { toast } from "../../ui/atoms";
import { AssistantSettings } from "./AssistantSettings";

// Settings › Assistant › Agent follow-up: "Which Agents go to a supervisor first" (#22285), one picker of
// main_only (default), supervised, all and off; a hub that has only the older agent_cards_to_owner switch gets all and off.

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let root: Root;
let host: HTMLDivElement;
/** The hub's assistant settings; a field left out is one an older hub does not have. */
let stored: Record<string, unknown>;
let writes: Record<string, unknown>[];
/** What a PUT answers instead of saving, when set. */
let answer: (() => Response) | undefined;
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status });
const flush = async () => { for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); }); };
const picker = () => host.querySelector<HTMLSelectElement>(`select[aria-label="${t("settings-assistantsettings.agent_card_supervision")}"]`);
const options = () => [...picker()!.options].filter((o) => !o.disabled).map((o) => o.value);
beforeEach(async () => {
  await initI18n("en");
  history.replaceState(null, "", "/settings?tab=persona");
  resetManagerChoice(); setRosterDefault("assistant");
  vi.mocked(toast).mockClear();
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
  stored = {
    manager: "assistant",
    notes: "",
    agent_tasks: false,
    agent_cards_to_owner: false,
    agent_card_supervision: "main_only",
    archive_closed_days: 3,
  };
  writes = []; answer = undefined;
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input).split("?")[0];
    if (path.endsWith("/assistant")) {
      if (init?.method === "PUT") {
        const body = JSON.parse(String(init.body)); writes.push(body);
        if (answer) return answer();
        stored = { ...stored, ...body };
      }
      return json(stored);
    }
    if (path.endsWith("/tasks")) return json({ tasks: [] });
    if (path.endsWith("/memory")) return json({ files: [] });
    throw new Error(`Unexpected path: ${path}`);
  }));
});
afterEach(async () => { act(() => root.unmount()); host.remove(); vi.unstubAllGlobals(); });
async function render() { await act(async () => root.render(<AssistantSettings />)); await flush(); }
async function choose(value: string) {
  await act(async () => {
    const select = picker()!;
    select.value = value;
    select.dispatchEvent(new Event("change", { bubbles: true }));
  });
  await flush();
}

it("shows the hub's scope, main_only by default, as one picker with four choices", async () => {
  await render();
  expect(picker()!.value).toBe("main_only");
  expect(options()).toEqual(["main_only", "supervised", "all", "off"]);
  expect(writes).toEqual([]);
  expect(host.textContent).toContain("Agent follow-up");
  expect(host.textContent).toContain(t("settings-assistantsettings.agent_card_supervision_hint"));
  expect(host.querySelector(`[role="switch"][aria-label="${t("settings-assistantsettings.agent_card_supervision")}"]`)).toBeNull();
});

it("saves only the scope across all four values and keeps what the hub confirmed", async () => {
  await render();
  for (const scope of ["supervised", "all", "off", "main_only"]) {
    stored = { ...stored, agent_cards_to_owner: scope === "off" };
    await choose(scope);
    expect(picker()!.value).toBe(scope);
  }
  expect(writes).toEqual([
    { agent_card_supervision: "supervised" },
    { agent_card_supervision: "all" },
    { agent_card_supervision: "off" },
    { agent_card_supervision: "main_only" },
  ]);
  expect(toast).not.toHaveBeenCalled();
});

it("keeps the hub's value and warns when the hub does not confirm the scope", async () => {
  answer = () => json({ ...stored, agent_card_supervision: "main_only" });
  await render();
  await choose("all");
  expect(writes).toEqual([{ agent_card_supervision: "all" }]);
  expect(picker()!.value).toBe("main_only");
  expect(toast).toHaveBeenCalledWith(expect.stringContaining(t("settings-assistantsettings.agent_card_supervision_unconfirmed")), "error");
});

it("goes back with the hub's reason when the change is refused", async () => {
  answer = () => json({ error: "Synthetic refusal" }, 403);
  await render();
  await choose("off");
  expect(toast).toHaveBeenCalledWith(expect.stringContaining("Synthetic refusal"), "error");
  expect(picker()!.value).toBe("main_only");
});

it("offers all and off on a hub that has only the older switch, and writes the switch", async () => {
  delete stored.agent_card_supervision;
  stored.agent_cards_to_owner = false;
  await render();
  expect(picker()!.value).toBe("all");
  expect(options()).toEqual(["all", "off"]);
  await choose("off");
  expect(writes).toEqual([{ agent_cards_to_owner: true }]);
  expect(picker()!.value).toBe("off");
  await choose("all");
  expect(writes).toEqual([{ agent_cards_to_owner: true }, { agent_cards_to_owner: false }]);
  expect(picker()!.value).toBe("all");
  expect(toast).not.toHaveBeenCalled();
});

it("has no row on a hub before it", async () => {
  delete stored.agent_cards_to_owner;
  delete stored.agent_card_supervision;
  await render();
  expect(picker()).toBeNull();
  expect(host.textContent).toContain("Agent follow-up"); // the group's other rows stay
});
