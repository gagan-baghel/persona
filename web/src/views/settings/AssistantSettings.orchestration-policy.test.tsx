// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
vi.hoisted(() => { window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {} })) as typeof window.matchMedia; });
vi.mock("../../ui/Markdown", () => ({ Markdown: () => null }));
vi.mock("./ModelProfiles", () => ({ ModelProfiles: () => null }));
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

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let root: Root;
let host: HTMLDivElement;
let policies: Record<string, string | undefined>;
let notices: Record<string, string | undefined>;
let slims: Record<string, Record<string, boolean> | undefined>;
let writes: { manager: string; body: Record<string, unknown> }[];
let rejectWrite = false;
let rejectAutonomousOldHub = false;
// A hub from before #29028 lets a saved slimming switch win under autonomous.
let savedSlimWins = false;
let mismatchedEcho: { manager?: string; orchestration_policy?: string } | null = null;
const SLIMS = ["prompt_runtime_slim", "prompt_context_dedup", "prompt_worker_slim"] as const;
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status });
const flush = async () => { for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); }); };
const segmented = () => host.querySelector<HTMLElement>('[data-testid="orchestration-policy-segmented"]');
const optionButton = (value: string) => host.querySelector<HTMLButtonElement>(`[data-testid="orchestration-policy-${value}"]`);
const selectedValue = () => {
  const checked = host.querySelector<HTMLButtonElement>('[data-testid="orchestration-policy-segmented"] [role="radio"][aria-checked="true"]');
  const id = checked?.getAttribute("data-testid") ?? "";
  return id.replace("orchestration-policy-", "");
};
const slimSwitch = (field: string) => host.querySelector<HTMLButtonElement>(`[data-prompt-slim="${field}"] [role="switch"]`);
async function clickOption(value: string) {
  await act(async () => { optionButton(value)!.click(); });
  await flush();
}
async function confirmAutonomous() {
  await clickOption("autonomous");
  await act(async () => { document.body.querySelector<HTMLButtonElement>('[data-testid="autonomous-confirm-submit"]')!.click(); });
  await flush();
}
async function current(id: string) {
  await act(async () => chooseManager(id));
  await flush();
  const advanced = host.querySelector<HTMLButtonElement>('[data-settings-group="advanced-automation"] button[aria-expanded="false"]');
  if (advanced) { await act(async () => advanced.click()); await flush(); }
}

beforeEach(async () => {
  await initI18n("en");
  history.replaceState(null, "", "/settings?tab=assistant");
  resetManagerChoice(); setRosterDefault("assistant");
  policies = { assistant: "guided", work: "future_tier" };
  notices = {};
  localStorage.clear();
  slims = { assistant: { prompt_runtime_slim: false, prompt_context_dedup: true, prompt_worker_slim: false }, work: undefined };
  writes = [];
  rejectWrite = false;
  rejectAutonomousOldHub = false;
  savedSlimWins = false;
  mismatchedEcho = null;
  vi.mocked(toast).mockClear();
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input).split("?")[0];
    const manager = new Headers(init?.headers).get("X-Persona-Manager")!;
    // The hub reports each slimming switch's effective value: on under autonomous, what is stored otherwise.
    const view = () => {
      const stored = slims[manager];
      const effective = stored && Object.fromEntries(SLIMS.map((f) => [f, (!savedSlimWins && policies[manager] === "autonomous") || stored[f]]));
      return { manager, ...(policies[manager] !== undefined ? { orchestration_policy: policies[manager] } : {}),
        ...(notices[manager] ? { orchestration_policy_notice: notices[manager] } : {}), ...effective };
    };
    if (path.endsWith("/assistant")) {
      if (init?.method === "PUT") {
        const body = JSON.parse(String(init.body)); writes.push({ manager, body });
        if (rejectWrite) return json({ error: "Denied" }, 403);
        if (rejectAutonomousOldHub && body.orchestration_policy === "autonomous") {
          return json({ error: "Task orchestration policy must be guided or model_led." }, 400);
        }
        if (body.orchestration_policy === "autonomous" && body.confirm_autonomous !== true) {
          return json({ code: "autonomous_confirmation_required", error: "Confirmation required" }, 400);
        }
        if (mismatchedEcho) return json({ manager: mismatchedEcho.manager ?? manager, orchestration_policy: mismatchedEcho.orchestration_policy ?? policies[manager] });
        if (body.orchestration_policy) policies[manager] = body.orchestration_policy;
        for (const f of SLIMS) if (typeof body[f] === "boolean" && slims[manager]) slims[manager]![f] = body[f];
      }
      return json(view());
    }
    if (path.endsWith("/tasks")) return json({ tasks: [] });
    if (path.endsWith("/memory")) return json({ files: [] });
    throw new Error(`Unexpected path: ${path}`);
  }));
});

afterEach(async () => { act(() => root.unmount()); host.remove(); document.body.innerHTML = ""; vi.unstubAllGlobals(); resetManagerChoice(); });
async function render() {
  await act(async () => root.render(<AssistantSettings />));
  await flush();
  const advanced = host.querySelector<HTMLButtonElement>('[data-settings-group="advanced-automation"] button[aria-expanded="false"]');
  if (advanced) { await act(async () => advanced.click()); await flush(); }
}

it("renders the two-tier picker, requires explicit confirmation for autonomous, and allows one-click downgrade", async () => {
  await render();
  const group = segmented()!;
  expect(group).not.toBeNull();
  expect(group.getAttribute("role")).toBe("radiogroup");
  expect(selectedValue()).toBe("guided");
  expect([...group.querySelectorAll('[role="radio"]')].map((n) => n.textContent)).toEqual(["Guided", "Full autonomy"]);
  expect(optionButton("model_led")).toBeNull();
  expect(host.textContent).toContain("step-by-step workflow and asks for the usual approvals");

  // Clicking Autonomous opens confirmation dialog and sends NO PUT until confirmed.
  await clickOption("autonomous");
  const dialog = document.body.querySelector("[data-autonomous-confirm-dialog]");
  expect(dialog).not.toBeNull();
  expect(dialog!.textContent).toContain("You still enter passwords");
  expect(dialog!.textContent).toContain("Only you can turn on Full autonomy");
  expect(dialog!.textContent).toContain("Switch back to Guided anytime");
  expect(writes).toHaveLength(0);

  // Cancelling keeps Default and sends zero PUTs.
  const cancelBtn = [...document.body.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("common.cancel"))!;
  await act(async () => cancelBtn.click());
  await flush();
  expect(document.body.querySelector("[data-autonomous-confirm-dialog]")).toBeNull();
  expect(selectedValue()).toBe("guided");
  expect(writes).toHaveLength(0);

  // Confirming sends explicit confirm_autonomous: true.
  await confirmAutonomous();
  expect(writes).toEqual([{ manager: "assistant", body: { orchestration_policy: "autonomous", confirm_autonomous: true } }]);
  expect(selectedValue()).toBe("autonomous");
  expect(toast).not.toHaveBeenCalled();

  // One-click downgrade to Default needs NO dialog and NO confirm flag.
  await clickOption("guided");
  expect(document.body.querySelector("[data-autonomous-confirm-dialog]")).toBeNull();
  expect(selectedValue()).toBe("guided");
  expect(writes.at(-1)).toEqual({ manager: "assistant", body: { orchestration_policy: "guided" } });
});

it("tells the owner once that Fewer check-ins was retired, and never again after Got it", async () => {
  notices = { assistant: "model_led_retired" };
  await render();
  const row = host.querySelector('[data-settings-row="orchestration-policy"]')!;
  // Under the row at full width, in the row's own wrapper (the row's control column does not let text wrap).
  const item = row.parentElement!;
  const notice = () => item.querySelector('[data-orchestration-policy-notice="model_led_retired"]');
  expect(selectedValue()).toBe("guided");
  expect(row.querySelector("[data-orchestration-policy-current]")).toBeNull();
  expect(notice()?.textContent).toContain(t("settings-assistantsettings.orchestration_policy_model_led_retired"));
  expect(notice()?.getAttribute("role")).toBe("status");
  expect(row.contains(notice())).toBe(false);
  await act(async () => item.querySelector<HTMLButtonElement>('[data-testid="orchestration-policy-notice-dismiss"]')!.click());
  await flush();
  expect(notice()).toBeNull();
  expect(writes).toHaveLength(0);

  act(() => root.unmount()); root = createRoot(host);
  await render();
  expect(host.querySelector('[data-orchestration-policy-notice]')).toBeNull();

  // A hub without the notice never shows it, whatever the browser remembers.
  localStorage.clear();
  notices = {};
  act(() => root.unmount()); root = createRoot(host);
  await render();
  expect(host.querySelector('[data-orchestration-policy-notice]')).toBeNull();
});

it("toggles each prompt option on its own under Default and locks all three on under Autonomous", async () => {
  await render();
  expect(SLIMS.map((f) => slimSwitch(f)?.getAttribute("aria-checked"))).toEqual(["false", "true", "false"]);
  expect(host.textContent).not.toContain("On with Full autonomy");
  await act(async () => slimSwitch("prompt_runtime_slim")!.click());
  await flush();
  expect(writes).toEqual([{ manager: "assistant", body: { prompt_runtime_slim: true } }]);
  expect(slimSwitch("prompt_runtime_slim")!.getAttribute("aria-checked")).toBe("true");
  await act(async () => slimSwitch("prompt_context_dedup")!.click());
  await flush();
  expect(writes.at(-1)).toEqual({ manager: "assistant", body: { prompt_context_dedup: false } });

  await confirmAutonomous();
  const before = writes.length;
  for (const f of SLIMS) {
    const sw = slimSwitch(f)!;
    expect(sw.getAttribute("aria-checked")).toBe("true");
    expect(sw.disabled).toBe(true);
    expect(host.querySelector(`[data-prompt-slim="${f}"]`)!.textContent).toContain("On with Full autonomy");
    await act(async () => sw.click());
  }
  await flush();
  expect(writes).toHaveLength(before);

  // Back to Default: each option shows what is stored again (runtime true, dedup false, worker false).
  await clickOption("guided");
  expect(SLIMS.map((f) => slimSwitch(f)?.getAttribute("aria-checked"))).toEqual(["true", "false", "false"]);
  expect(SLIMS.every((f) => !slimSwitch(f)!.disabled)).toBe(true);
});

it("shows an older hub's model_led by its old name, selecting neither tier, until the owner picks one", async () => {
  policies = { assistant: "model_led", work: "guided" };
  await render();
  const row = host.querySelector('[data-settings-row="orchestration-policy"]')!;
  expect(row.querySelector("[data-orchestration-policy-current]")?.textContent).toBe("Fewer check-ins");
  expect(row.textContent).toContain(t("settings-assistantsettings.orchestration_policy_model_led_legacy"));
  expect(selectedValue()).toBe("");
  expect(optionButton("model_led")).toBeNull();
  await clickOption("guided");
  expect(selectedValue()).toBe("guided");
  expect(row.querySelector("[data-orchestration-policy-current]")).toBeNull();
  expect(writes).toEqual([{ manager: "assistant", body: { orchestration_policy: "guided" } }]);
});

it("keeps a switch an older hub reports off under autonomous editable, since there what is saved applies", async () => {
  savedSlimWins = true;
  policies = { assistant: "autonomous", work: "guided" };
  await render();
  // runtime false (saved), dedup true (saved), worker false (saved): only the one reported on is locked.
  expect(SLIMS.map((f) => slimSwitch(f)?.getAttribute("aria-checked"))).toEqual(["false", "true", "false"]);
  expect(SLIMS.map((f) => slimSwitch(f)!.disabled)).toEqual([false, true, false]);
  expect(host.querySelector('[data-prompt-slim="prompt_context_dedup"]')!.textContent).toContain("On with Full autonomy");
  expect(host.querySelector('[data-prompt-slim="prompt_runtime_slim"]')!.textContent).not.toContain("On with Full autonomy");
  await act(async () => slimSwitch("prompt_runtime_slim")!.click());
  await flush();
  expect(writes).toEqual([{ manager: "assistant", body: { prompt_runtime_slim: true } }]);
  expect(slimSwitch("prompt_runtime_slim")!.getAttribute("aria-checked")).toBe("true");
  expect(slimSwitch("prompt_runtime_slim")!.disabled).toBe(true);
});

it("hides the prompt options for a hub that omits them, and the row for one that omits the policy", async () => {
  slims = { assistant: undefined, work: undefined };
  await render();
  expect(SLIMS.every((f) => slimSwitch(f) === null)).toBe(true);
  act(() => root.unmount()); root = createRoot(host);
  policies = { assistant: undefined, work: undefined };
  await render();
  expect(segmented()).toBeNull();
});

it("handles older hub rejecting autonomous gracefully and rolls back on HTTP failure or echo mismatch", async () => {
  policies = { assistant: "autonomous", work: "guided" };
  await render();
  rejectWrite = true;
  await clickOption("guided");
  expect(selectedValue()).toBe("autonomous");
  expect(toast).toHaveBeenCalledWith(expect.stringContaining("Denied"), "error");

  vi.mocked(toast).mockClear();
  rejectWrite = false;
  mismatchedEcho = { manager: "assistant", orchestration_policy: "autonomous" };
  await clickOption("guided");
  expect(selectedValue()).toBe("autonomous");
  expect(toast).toHaveBeenCalledWith(expect.stringContaining("did not confirm"), "error");

  vi.mocked(toast).mockClear();
  mismatchedEcho = null;
  await clickOption("guided");
  rejectAutonomousOldHub = true;
  await confirmAutonomous();
  expect(document.body.querySelector("[data-autonomous-confirm-dialog]")).toBeNull();
  expect(selectedValue()).toBe("guided");
  expect(toast).toHaveBeenCalledWith(expect.stringContaining("guided or model_led"), "error");
});

it("keeps unknown future policy visible without coercion and allows switching to known tiers", async () => {
  policies = { assistant: "future_tier", work: "guided" };
  await render();
  const row = host.querySelector('[data-settings-row="orchestration-policy"]')!;
  expect(row.textContent).toContain("future_tier");
  expect(selectedValue()).toBe("");
  await clickOption("guided");
  expect(selectedValue()).toBe("guided");
});

it("loads and saves each manager independently", async () => {
  await render();
  await confirmAutonomous();
  await current("work");
  expect(selectedValue()).toBe("");
  await clickOption("guided");
  await current("assistant");
  expect(selectedValue()).toBe("autonomous");
  expect(writes).toEqual([
    { manager: "assistant", body: { orchestration_policy: "autonomous", confirm_autonomous: true } },
    { manager: "work", body: { orchestration_policy: "guided" } },
  ]);
});

it("ignores a late save response after switching managers", async () => {
  policies = { assistant: "autonomous", work: "future_tier" };
  await render();
  let finish: ((response: Response) => void) | undefined;
  const realFetch = globalThis.fetch;
  vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
    const manager = new Headers(init?.headers).get("X-Persona-Manager")!;
    if (init?.method === "PUT" && manager === "assistant") {
      return new Promise<Response>((resolve) => { finish = resolve; });
    }
    return realFetch(input, init);
  }));
  await act(async () => {
    optionButton("guided")!.click();
  });
  await current("work");
  expect(selectedValue()).toBe("");
  await act(async () => finish!(json({ manager: "assistant", orchestration_policy: "guided" })));
  await flush();
  expect(selectedValue()).toBe("");
  expect(toast).not.toHaveBeenCalled();
});
