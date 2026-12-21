// @vitest-environment jsdom
// The four dimensions in the UI: a Persona chat's anchored popover opens in model-first view (no centered modal),
// switches in-place to Engine & Channel routes with 4D combination validation, checks the three levels of VerdictNote /
// ExecutionCheck, and restores the last working setup.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { dropPick, NEW_CONVERSATION, pickedExecutionRoute, pickedModel } from "../../lib/assistant-chat";
import { anyBlocked, clearExecutionCatalogCache, modelLabel, type CombinationVerdict, type ExecutionCatalog } from "../../lib/execution";
import type { AssistantChat, AssistantSetup } from "../../lib/assistant-models";
import type { AssistantLaunchers, ModelList } from "../../lib/session-models";
import { effortTitle } from "../../lib/session-actions";
import * as confirmation from "../../ui/confirm";
import type { ModelPick, Session } from "../../lib/types";
import { RouteFields } from "./RouteFields";
import { ExecutionCheck } from "./ExecutionCheck";
import { VerdictNote } from "./VerdictNote";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = (q: string) => ({
    matches: q === "(any-pointer: fine)" || q === "(min-width: 768px)",
    media: q,
    addEventListener() {},
    removeEventListener() {},
  });
  Element.prototype.scrollIntoView ??= () => {};
});

const { AssistantModelPanel } = await import("../chat/AssistantModelPanel");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const allowed = (spec: CombinationVerdict["spec"]): CombinationVerdict => ({ spec, level: "allowed", tier: "native", recommended: true });

const catalog: ExecutionCatalog = {
  runtimes: [
    { runtime: "claude", protocols: ["anthropic_messages"], efforts: ["low", "high"] },
    { runtime: "codex", protocols: ["openai_responses"], efforts: ["low", "high", "xhigh"] },
  ],
  channels: [
    { name: "native:claude", kind: "native", runtimes: ["claude"], models: [{ canonical: "opus", name: "Opus", efforts: ["low", "high"] }] },
    { name: "gw", display_name: "Team gateway", kind: "managed", runtimes: ["claude", "codex"], models: [{ canonical: "m1", name: "Model One", efforts: ["low", "high"] }] },
    { name: "solo", kind: "managed", runtimes: ["claude"], models: [{ canonical: "m9" }] },
  ],
  machines: [{ machine: "mac", name: "Mac", online: true, known: true, runtimes: ["claude", "codex"], channels: ["native:claude", "gw", "solo"] }],
  verdicts: [
    allowed({ runtime: "claude", channel: "native:claude", model: "opus", effort: "high" }),
    allowed({ runtime: "claude", channel: "native:claude", model: "opus", effort: "low" }),
    allowed({ runtime: "codex", channel: "gw", model: "m1", effort: "high" }),
    { spec: { runtime: "claude", channel: "gw", model: "m1", effort: "high" }, level: "notice", tier: "bridged_experimental", recommended: false },
  ],
};

type Call = { url: string; method: string; body?: Record<string, unknown> };
let calls: Call[];
let validate: (body: Record<string, unknown>) => CombinationVerdict;
let lastGood: unknown;
let restore: () => Response;
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });

let host: HTMLDivElement;
let root: Root;

let anchorBtn: HTMLButtonElement;

beforeEach(async () => {
  localStorage.clear();
  clearExecutionCatalogCache();
  await initI18n("en");
  dropPick(NEW_CONVERSATION);
  calls = [];
  validate = (body) => ({ spec: body.spec as CombinationVerdict["spec"], level: "allowed", recommended: true });
  lastGood = null;
  restore = () => json({ error: "none" }, 404);
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    const call: Call = { url, method: init?.method ?? "GET", body: init?.body ? JSON.parse(String(init.body)) : undefined };
    calls.push(call);
    if (url.includes("/execution/validate")) return json(validate(call.body ?? {}));
    if (url.includes("/execution/catalog")) return json(catalog);
    if (url.endsWith("/model/last-good")) return json({ last_good: lastGood });
    if (url.endsWith("/model/restore")) return restore();
    return json({ ok: true });
  }));
  host = document.createElement("div");
  anchorBtn = document.createElement("button");
  anchorBtn.getBoundingClientRect = () => ({ left: 520, right: 640, top: 760, bottom: 790, width: 120, height: 30, x: 520, y: 760, toJSON: () => ({}) });
  document.body.append(anchorBtn, host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  anchorBtn.remove();
  document.body.innerHTML = "";
  vi.unstubAllGlobals();
});

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};
/** Past the check's short wait (useVerdict), then its answer. */
const settle = async () => {
  await act(async () => { await new Promise((r) => setTimeout(r, 260)); });
  await flush();
};
const $ = <T extends Element = HTMLElement>(sel: string) => document.querySelector<T>(sel);
const testId = <T extends Element = HTMLElement>(id: string) => $<T>(`[data-testid="${id}"]`);
const options = (id: string) => Array.from(testId<HTMLSelectElement>(id)!.options, (option) => option.textContent);
async function choose(id: string, value: string) {
  await act(async () => {
    const el = testId<HTMLSelectElement>(id)!;
    Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value")!.set!.call(el, value);
    el.dispatchEvent(new Event("change", { bubbles: true }));
  });
  await flush();
}
const click = async (el: HTMLElement | null) => {
  await act(async () => el!.click());
  await flush();
};
const session = { machine_id: "mac", session_id: "c1", agent: "claude", launcher: "claude", assistant: true } as Session;

describe("a Persona chat's model panel", () => {
  const launchersInfo: AssistantLaunchers = {
    launchers: [
      { name: "claude", agent: "claude", display_name: "Claude Code" },
      { name: "gw-codex", agent: "codex", display_name: "Codex" },
    ],
    unavailable: [
      { name: "agy", display_name: "Antigravity CLI", kind: "launcher", agent: "agy", code: "not_main_chat", reason: "Antigravity companion is disconnected." },
    ],
  };

  const lists: Record<string, ModelList> = {
    claude: {
      list: {
        agent: "claude",
        models: [
          { id: "opus", name: "Opus", efforts: ["low", "high"], default_effort: "high" },
        ],
      },
      loading: false,
      error: "",
    },
    "gw-codex": {
      list: {
        agent: "codex",
        models: [
          { id: "m1", name: "Model One", efforts: ["high"], default_effort: "high" },
          { id: "gpt-6.2-sol", name: "gpt-6.2-sol", efforts: ["low", "medium", "high", "ultra"], default_effort: "low" },
        ],
      },
      loading: false,
      error: "",
    },
  };

  async function openPanel(props: { kept?: Session; setup?: AssistantSetup; onKeepPick?: (s: Session, p: ModelPick) => Promise<boolean>; onNotice?: () => void; catalog?: ExecutionCatalog; fresh?: boolean } = {}) {
    const onKeepPick = props.onKeepPick ?? vi.fn(async () => true);
    const onClose = vi.fn();
    const s = props.kept ?? session;
    const chat: AssistantChat = props.fresh ? { isMain: true, followsDefault: true, kept: false } : { session: s, isMain: true, followsDefault: true, kept: true };
    const setup: AssistantSetup = props.setup ?? { provider: "claude", model: "opus", effort: "high", source: "default" };
    await act(async () => root.render(
      <AssistantModelPanel
        chat={chat}
        mid="mac"
        anchor={anchorBtn}
        onClose={onClose}
        launchersInfo={launchersInfo}
        getModelList={(p) => lists[p] ?? { list: undefined, loading: false, error: "" }}
        setup={setup}
        canSwitch={true}
        typed={true}
        startServiceTier={false}
        supervisionRequired={false}
        quotas={{}}
        getLatestSession={() => s}
        onKeepPick={onKeepPick}
        onDropPick={vi.fn()}
        onNotice={props.onNotice ?? vi.fn()}
        execution={props.catalog ?? catalog}
      />,
    ));
    await flush();
    return { onKeepPick, onClose };
  }

  it.each([false, true])("submits a custom ID through a discovered passthrough route in the live picker (fresh=%s)", async (fresh) => {
    const gateway: ExecutionCatalog = { ...catalog, channels: catalog.channels.map((c) => c.name === "gw" ? { ...c, model_policy: { mode: "passthrough" } } : c) };
    const { onKeepPick } = await openPanel({ catalog: gateway, fresh });
    expect($<HTMLElement>("[data-model-panel]")?.getAttribute("data-panel-view")).toBe("routes");
    await click($<HTMLElement>("[data-panel-routing-toggle]"));
    const search = $<HTMLInputElement>("[data-model-panel] input")!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(search, "vendor/unlisted-model");
      search.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await flush();
    const row = [...document.querySelectorAll<HTMLElement>("[data-panel-row]")].find((el) => el.dataset.panelRow === "typed:execution:gw:claude\nvendor/unlisted-model");
    expect(row).toBeTruthy();
    await click(row!);
    if (fresh) {
      expect(pickedExecutionRoute(NEW_CONVERSATION)).toEqual({ runtime: "claude", channel: "gw" });
      expect(pickedModel(NEW_CONVERSATION)).toBe("vendor/unlisted-model");
    } else expect(onKeepPick).toHaveBeenCalledWith(session, { launcher: "", runtime: "claude", channel: "gw", model: "vendor/unlisted-model" });
  });

  it("opens directly in an anchored launcher-first popover (never a modal) with human model labels and one-click switching", async () => {
    expect(modelLabel(catalog, "gpt-6.2-sol")).toBe("GPT-6.2 Sol");
    await openPanel();
    const panel = $<HTMLElement>("[data-model-panel]")!;
    expect(panel).not.toBeNull();
    expect(panel.getAttribute("data-panel-view")).toBe("routes");
    expect(panel.textContent).toContain("Opus");
    // Same-engine thinking effort switches immediately in one click via level column.
    const lowBtn = $<HTMLElement>('[data-panel-level="low"]')!;
    expect(lowBtn).not.toBeNull();
    await click(lowBtn);
    // By-model view excludes unavailable launchers, shows models across launchers, and hides experimental bridges.
    await click($<HTMLElement>("[data-panel-view-toggle]"));
    expect(panel.getAttribute("data-panel-view")).toBe("models");
    expect(panel.textContent).not.toContain("Antigravity CLI");
    expect(panel.textContent).toContain("Model One");
    expect(document.body.textContent).not.toContain(t("execution.bridged_experimental"));
  });

  it("toggles in-place to Engine & channel routes view, shows unavailable reasons, and takes alternatives", async () => {
    validate = (body) => {
      const spec = body.spec as CombinationVerdict["spec"];
      return spec.runtime === "agy"
        ? { spec, level: "blocked", recommended: false, reasons: [{ code: "not_assistant_capable", dimension: "runtime", text: "Antigravity cannot run assistant chats." }], alternatives: [{ runtime: "claude", channel: "native:claude", model: "opus", effort: "high" }] }
        : { spec, level: "allowed", recommended: true };
    };
    const agyCatalog: ExecutionCatalog = {
      ...catalog,
      runtimes: [...catalog.runtimes, { runtime: "agy" }],
    };
    const s = session;
    const onKeepPick = vi.fn(async () => true);
    await act(async () => root.render(
      <AssistantModelPanel
        chat={{ session: s, isMain: true, followsDefault: true, kept: true }}
        mid="mac"
        anchor={anchorBtn}
        onClose={vi.fn()}
        launchersInfo={launchersInfo}
        getModelList={(p) => lists[p] ?? { list: undefined, loading: false, error: "" }}
        setup={{ provider: "claude", model: "opus", effort: "high", source: "default" }}
        canSwitch={true}
        typed={true}
        startServiceTier={false}
        supervisionRequired={false}
        quotas={{}}
        getLatestSession={() => s}
        onKeepPick={onKeepPick}
        onDropPick={vi.fn()}
        onNotice={vi.fn()}
        execution={agyCatalog}
      />,
    ));
    await flush();

    // Starts in launcher-first routes view; toggle in-place to the Engine & channel axes.
    expect($<HTMLElement>("[data-model-panel]")?.getAttribute("data-panel-view")).toBe("routes");
    await click($<HTMLElement>("[data-panel-routing-toggle]"));
    expect($<HTMLElement>("[data-model-panel]")?.getAttribute("data-panel-view")).toBe("routes");
    const agySide = $<HTMLElement>('[data-panel-axis="runtime"] [data-panel-axis-option="agy"]')!;
    expect(agySide).not.toBeNull();
    await click(agySide);
    await settle();

    // Shows clear reason once inside VerdictNote plus inline blocked verdict alternative.
    expect($<HTMLElement>("[data-panel-side-note]")).toBeNull();
    expect($<HTMLElement>('[data-verdict="blocked"]')?.textContent).toContain("Antigravity cannot run assistant chats.");
    await click(testId("verdict-alternative-0"));
    expect(onKeepPick).toHaveBeenCalledWith(s, { launcher: "", runtime: "claude", channel: "native:claude", model: "opus", effort: "high" });
  });

  it("brings back the last working setup of a kept chat in one click", async () => {
    lastGood = { spec: { runtime: "claude", channel: "native:claude", model: "opus", effort: "low" }, machine: "mac", at: "2026-11-27T00:00:00Z" };
    restore = () => json({ ok: true, model_pick: { launcher: "claude", model: "opus", effort: "low" }, last_good: lastGood });
    const onNotice = vi.fn();
    const { onClose } = await openPanel({ kept: session, onNotice });
    expect(testId("panel-last-good")?.textContent).toContain(t("execution.last_good", { setup: `Opus · ${effortTitle("low")}` }));
    await click(testId("panel-restore"));
    expect(calls.filter((c) => c.method === "POST" && c.url.endsWith("/assistant/conversations/c1/model/restore"))).toHaveLength(1);
    expect(onNotice).toHaveBeenCalledWith(t("execution.restored"), "ok");
    expect(onClose).toHaveBeenCalled();
  });

  it.each(["mac", ""])("restores native:agy to the default account and confirms an unknown machine (%s)", async machine => {
    const kept = { ...session, launcher: "agy", agent: "agy", model: "other" };
    lastGood = { machine, spec: { runtime: "agy", channel: "native:agy", model: "gemini", effort: "high" } };
    const confirm = vi.spyOn(confirmation, "askConfirm").mockResolvedValue(false);
    const onKeepPick = vi.fn(async () => true);
    try {
      await act(async () => root.render(<AssistantModelPanel chat={{ session: kept, isMain: true, followsDefault: true, kept: true }}
        mid="mac" anchor={anchorBtn} onClose={vi.fn()} getLatestSession={() => kept} onKeepPick={onKeepPick}
        launchersInfo={{ launchers: [{ name: "agy", agent: "agy", assistant: true }], unavailable: [] }}
        getModelList={() => ({ list: { agent: "agy", models: [{ id: "gemini", name: "Gemini", efforts: ["high"] }] } })}
        setup={{ provider: "agy", model: "other", source: "own" }} canSwitch typed startServiceTier={false}
        supervisionRequired={false} quotas={{}} execution={catalog} />));
      await click(testId("panel-restore"));
      if (machine) {
        expect(confirm).not.toHaveBeenCalled();
        expect(onKeepPick).toHaveBeenCalledWith(kept, { launcher: "agy", model: "gemini", effort: "high" });
      } else {
        expect(confirm).toHaveBeenCalledOnce();
        expect(onKeepPick).not.toHaveBeenCalled();
      }
      expect(calls.some(call => call.url.endsWith("/model/restore"))).toBe(false);
    } finally {
      confirm.mockRestore();
    }
  });

  it("hides last-good banner when no restore point differs from current setup", async () => {
    lastGood = { spec: { runtime: "claude", channel: "native:claude", model: "opus", effort: "high" }, machine: "mac", at: "2026-11-27T00:00:00Z" };
    await openPanel({ kept: session });
    expect(testId("panel-last-good")).toBeNull();
  });

  it("opens POST /switch confirmation (never PUT /model) when an AGY session picks a Model-First recommended Claude row", async () => {
    const agySession = {
      machine_id: "mac",
      session_id: "c-agy",
      agent: "agy",
      launcher: "agy",
      source_kind: "runtime",
      source_instance_id: "agy",
      model: "gemini-4-neon",
      effort: "high",
      assistant: true,
    } as Session;
    const agyLaunchers: AssistantLaunchers = {
      launchers: [
        { name: "agy", source: "agy", agent: "antigravity", display_name: "Antigravity CLI", assistant: true },
        { name: "claude", source: "builtin", agent: "claude", display_name: "Claude Code" },
        { name: "gw-codex", source: "persona", agent: "codex", display_name: "Codex" },
      ],
      unavailable: [],
    };
    const agyLists: Record<string, ModelList> = {
      ...lists,
      agy: {
        list: {
          agent: "agy",
          models: [{ id: "gemini-4-neon", name: "Gemini 4 Neon", efforts: ["high"], default_effort: "high" }],
        },
        loading: false,
        error: "",
      },
    };
    const onKeepPick = vi.fn(async () => true);
    const onPrepareSwitch = vi.fn(async (_s: Session, pick: ModelPick) => ({
      operation_id: "op-agy-1",
      expected_epoch: 2,
      source_machine_id: agySession.machine_id,
      machine_id: agySession.machine_id,
      launcher: pick.launcher,
      runtime: pick.runtime,
      channel: pick.channel,
      model: pick.model,
      effort: pick.effort,
    }));
    const onSubmitSwitch = vi.fn(async () => {});
    const onClose = vi.fn();

    await act(async () => root.render(
      <AssistantModelPanel
        chat={{ session: agySession, isMain: true, followsDefault: true, kept: true }}
        mid="mac"
        anchor={anchorBtn}
        onClose={onClose}
        launchersInfo={agyLaunchers}
        getModelList={(p) => agyLists[p] ?? { list: undefined, loading: false, error: "" }}
        setup={{ provider: "agy", model: "gemini-4-neon", effort: "high", source: "own" }}
        canSwitch={true}
        typed={true}
        startServiceTier={false}
        supervisionRequired={false}
        quotas={{}}
        getLatestSession={() => agySession}
        onKeepPick={onKeepPick}
        onDropPick={vi.fn()}
        onPrepareSwitch={onPrepareSwitch}
        onSubmitSwitch={onSubmitSwitch}
        onRefreshAssistant={vi.fn()}
        onNotice={vi.fn()}
        execution={catalog}
      />,
    ));
    await flush();

    // Starts in launcher-first routes view; switch to Model-First view which offers recommended Opus from Claude Code.
    expect($<HTMLElement>("[data-model-panel]")?.getAttribute("data-panel-view")).toBe("routes");
    await click($<HTMLElement>("[data-panel-view-toggle]"));
    expect($<HTMLElement>("[data-model-panel]")?.getAttribute("data-panel-view")).toBe("models");
    const opusRow = [...document.querySelectorAll<HTMLElement>("[data-panel-row]")].find((el) => el.textContent?.includes("Opus"));
    expect(opusRow).toBeTruthy();
    await click(opusRow!);

    expect(onKeepPick).not.toHaveBeenCalled();
    const dialogs = [...document.querySelectorAll<HTMLElement>('[role="dialog"]')];
    const switchDialog = dialogs.find((d) => d.textContent?.includes(t("chat-modelpanel.switch_title")));
    expect(switchDialog).toBeTruthy();
    expect(switchDialog!.textContent).toContain("Claude Code");

    const confirmBtn = [...switchDialog!.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === t("chat-modelpanel.switch_confirm"))!;
    expect(confirmBtn).toBeTruthy();
    await click(confirmBtn);
    expect(onPrepareSwitch).toHaveBeenCalledWith(agySession, {
      launcher: "claude",
      runtime: "claude",
      channel: "native:claude",
      model: "opus",
      // #22187 carries the canonical model's default effort on the switch payload;
      // the Opus catalog in this fixture declares default_effort "high".
      effort: "high",
    });
    expect(onSubmitSwitch).toHaveBeenCalledTimes(1);
    expect(onKeepPick).not.toHaveBeenCalled();
    expect(calls.some((c) => c.url.includes("/launchers/execution"))).toBe(false);
  });

  it("stages POST /switch for synthetic execution: routes on AGY when canSwitch=true and blocks client-side when canSwitch=false", async () => {
    const agySession = {
      machine_id: "mac",
      session_id: "c-agy-exec",
      agent: "agy",
      launcher: "agy",
      source_kind: "runtime",
      source_instance_id: "agy",
      model: "gemini-4-neon",
      effort: "high",
      assistant: true,
    } as Session;
    const gateway: ExecutionCatalog = {
      ...catalog,
      channels: catalog.channels.map((c) => (c.name === "gw" ? { ...c, model_policy: { mode: "passthrough" } } : c)),
    };
    const agyLaunchers: AssistantLaunchers = {
      launchers: [
        { name: "agy", source: "agy", agent: "agy", display_name: "Antigravity CLI", assistant: true },
        { name: "claude", source: "builtin", agent: "claude", display_name: "Claude Code" },
      ],
      unavailable: [],
    };
    const agyLists: Record<string, ModelList> = {
      ...lists,
      agy: {
        list: { agent: "agy", models: [{ id: "gemini-4-neon", name: "Gemini 4 Neon", efforts: ["high"] }] },
        loading: false,
        error: "",
      },
    };
    const onKeepPick = vi.fn(async () => true);
    const onPrepareSwitch = vi.fn(async (_s: Session, pick: ModelPick) => ({
      operation_id: "op-agy-exec-1",
      expected_epoch: 3,
      source_machine_id: agySession.machine_id,
      machine_id: agySession.machine_id,
      launcher: pick.launcher,
      runtime: pick.runtime,
      channel: pick.channel,
      model: pick.model,
    }));
    const onSubmitSwitch = vi.fn(async () => {});

    await act(async () => root.render(
      <AssistantModelPanel
        chat={{ session: agySession, isMain: true, followsDefault: true, kept: true }}
        mid="mac"
        anchor={anchorBtn}
        onClose={vi.fn()}
        launchersInfo={agyLaunchers}
        getModelList={(p) => agyLists[p] ?? { list: undefined, loading: false, error: "" }}
        setup={{ provider: "agy", model: "gemini-4-neon", effort: "high", source: "own" }}
        canSwitch={true}
        typed={true}
        startServiceTier={false}
        supervisionRequired={false}
        quotas={{}}
        getLatestSession={() => agySession}
        onKeepPick={onKeepPick}
        onDropPick={vi.fn()}
        onPrepareSwitch={onPrepareSwitch}
        onSubmitSwitch={onSubmitSwitch}
        onRefreshAssistant={vi.fn()}
        onNotice={vi.fn()}
        execution={gateway}
      />,
    ));
    await flush();

    // Switch to Engine & channel axes and pick a typed model on the synthetic execution:gw:claude route.
    expect($<HTMLElement>("[data-model-panel]")?.getAttribute("data-panel-view")).toBe("routes");
    await click($<HTMLElement>("[data-panel-routing-toggle]"));
    const search = $<HTMLInputElement>("[data-model-panel] input")!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(search, "vendor/custom-claude");
      search.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await flush();
    const row = [...document.querySelectorAll<HTMLElement>("[data-panel-row]")].find((el) => el.dataset.panelRow === "typed:execution:gw:claude\nvendor/custom-claude");
    expect(row).toBeTruthy();
    await click(row!);

    expect(onKeepPick).not.toHaveBeenCalled();
    const dialogs = [...document.querySelectorAll<HTMLElement>('[role="dialog"]')];
    const switchDialog = dialogs.find((d) => d.textContent?.includes(t("chat-modelpanel.switch_title")));
    expect(switchDialog).toBeTruthy();
    expect(switchDialog!.textContent).toContain("Team gateway · Claude Code");

    const confirmBtn = [...switchDialog!.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === t("chat-modelpanel.switch_confirm"))!;
    expect(confirmBtn).toBeTruthy();
    await click(confirmBtn);
    expect(onPrepareSwitch).toHaveBeenCalledWith(agySession, {
      launcher: "",
      runtime: "claude",
      channel: "gw",
      model: "vendor/custom-claude",
    });
    expect(onSubmitSwitch).toHaveBeenCalledTimes(1);
    expect(calls.some((c) => c.url.includes("/launchers/execution"))).toBe(false);

    // With switching disabled, the route can be inspected but its model cannot be picked.
    onPrepareSwitch.mockClear();
    onSubmitSwitch.mockClear();
    await act(async () => root.render(
      <AssistantModelPanel
        key="can-switch-false"
        chat={{ session: agySession, isMain: true, followsDefault: true, kept: true }}
        mid="mac"
        anchor={anchorBtn}
        onClose={vi.fn()}
        launchersInfo={agyLaunchers}
        getModelList={(p) => agyLists[p] ?? { list: undefined, loading: false, error: "" }}
        setup={{ provider: "agy", model: "gemini-4-neon", effort: "high", source: "own" }}
        canSwitch={false}
        typed={true}
        startServiceTier={false}
        supervisionRequired={false}
        quotas={{}}
        getLatestSession={() => agySession}
        onKeepPick={onKeepPick}
        onDropPick={vi.fn()}
        onPrepareSwitch={onPrepareSwitch}
        onSubmitSwitch={onSubmitSwitch}
        onNotice={vi.fn()}
        execution={gateway}
      />,
    ));
    await flush();
    expect($<HTMLElement>("[data-model-panel]")?.getAttribute("data-panel-view")).toBe("routes");
    await click($<HTMLElement>("[data-panel-routing-toggle]"));
    await click($('[data-panel-axis="runtime"] [data-panel-axis-option="claude"]'));
    const channel = $('[data-panel-axis="channel"] [data-panel-axis-option="gw:teamgateway"]');
    const reason = t("chat-modelpanel.other_engine", { from: "Antigravity", to: "Claude Code" });
    expect(channel?.querySelector("[data-panel-axis-reason]")?.textContent).toBe(reason);
    await click(channel);
    expect(channel?.getAttribute("aria-pressed")).toBe("true");
    const blocked = [...document.querySelectorAll<HTMLElement>("[data-panel-row]")].find((el) => el.dataset.panelRow === "model:execution:gw:claude\nm1");
    expect(blocked?.getAttribute("aria-disabled")).toBe("true");
    await click(blocked!);
    expect(onKeepPick).not.toHaveBeenCalled();
    expect(onPrepareSwitch).not.toHaveBeenCalled();
    expect(onSubmitSwitch).not.toHaveBeenCalled();
    expect(calls.some((c) => c.url.includes("/launchers/execution"))).toBe(false);
  });
});

describe("a combination's three levels", () => {
  it("says nothing when allowed, the hub's words with the bridge's mark on a notice", async () => {
    await act(async () => root.render(<VerdictNote verdict={{ spec: {}, level: "allowed", recommended: true }} />));
    expect(host.textContent).toBe("");
    await act(async () => root.render(
      <VerdictNote verdict={{ spec: {}, level: "notice", tier: "bridged_experimental", recommended: false, reasons: [{ code: "bridged_experimental", text: "Runs through an experimental bridge." }, { code: "effort_clamped", text: "Runs at high." }] }} />,
    ));
    expect($('[data-verdict="notice"]')?.getAttribute("role")).toBe("status");
    expect($("[data-bridged-experimental]")?.textContent).toBe(t("execution.bridged_experimental"));
    expect(host.textContent).toContain("Runs through an experimental bridge.");
    expect(host.textContent).toContain("Runs at high.");
  });

  it("blocks a form's confirm and hands back an alternative as a launcher pick", async () => {
    validate = (body) => {
      const spec = body.spec as CombinationVerdict["spec"];
      return spec.runtime === "codex"
        ? { spec, level: "blocked", recommended: false, reasons: [{ code: "model_not_offered", text: "The channel doesn't offer m9." }], alternatives: [{ runtime: "claude", channel: "gw", model: "m1", effort: "high" }] }
        : { spec, level: "allowed", recommended: true };
    };
    const onBlocked = vi.fn();
    const onPick = vi.fn();
    await act(async () => root.render(
      <ExecutionCheck machine="mac" launcher="gw-codex" runtime="codex" channel="gw" model="m9" effort="high" catalog={catalog} scope="form-a" part="cand-1" onBlocked={onBlocked} onPick={onPick} />,
    ));
    await settle();
    expect(calls.filter((c) => c.url.includes("/execution/validate"))[0]?.body).toEqual({ spec: { runtime: "codex", channel: "gw", model: "m9", effort: "high" }, machine: "mac" });
    expect(onBlocked).toHaveBeenLastCalledWith(true);
    expect(anyBlocked("form-a")).toBe(true);
    expect(host.textContent).toContain("The channel doesn't offer m9.");
    await click(testId("verdict-alternative-0"));
    expect(onPick).toHaveBeenCalledWith({ launcher: "", runtime: "claude", channel: "gw", model: "m1", effort: "high" });
    // unmounted, the form is no longer held
    act(() => root.render(<></>));
    expect(anyBlocked("form-a")).toBe(false);
  });

  it("picks another route through the engine and channel fields", async () => {
    validate = (body) => ({ spec: body.spec as CombinationVerdict["spec"], level: "allowed", recommended: true });
    const onPick = vi.fn();
    await act(async () => root.render(<ExecutionCheck machine="mac" launcher="claude" runtime="claude" channel="native:claude" model="m1" effort="high" catalog={catalog} onPick={onPick} />));
    await settle();
    expect($('[data-verdict]')).toBeNull();
    await click(testId("execution-route-toggle"));
    expect(testId("route-model")).toBeNull(); // the form's own pickers choose the model and effort
    await choose("route-channel", "gw");
    await settle();
    await click(testId("execution-route-use"));
    expect(onPick).toHaveBeenCalledWith({ launcher: "", runtime: "claude", channel: "gw", model: "m1", effort: "high" });
  });

  it("takes explicit routes without catalog aliases", async () => {
    validate = (body) => ({ spec: body.spec as CombinationVerdict["spec"], level: "allowed", recommended: true });
    const onPick = vi.fn();
    await act(async () => root.render(<ExecutionCheck machine="mac" launcher="claude" runtime="claude" channel="native:claude" model="m9" catalog={catalog} onPick={onPick} />));
    await settle();
    await click(testId("execution-route-toggle"));
    await choose("route-channel", "solo");
    await settle();
    await click(testId("execution-route-use"));
    expect(onPick).toHaveBeenCalledWith({ launcher: "", runtime: "claude", channel: "solo", model: "m9" });
  });

  it("validates launcher-only legacy callers without catalog aliases", async () => {
    validate = (body) => {
      const spec = body.spec as CombinationVerdict["spec"];
      return spec.channel === "gw" && spec.runtime === "codex"
        ? { spec, level: "blocked", recommended: false, reasons: [{ code: "model_not_offered", text: "The channel doesn't offer m9." }] }
        : { spec, level: "allowed", recommended: true };
    };
    const onBlocked = vi.fn();
    await act(async () => root.render(<ExecutionCheck machine="mac" launcher="gw-codex" model="m9" catalog={catalog} onBlocked={onBlocked} onPick={vi.fn()} />));
    await settle();
    expect(calls.filter((c) => c.url.includes("/execution/validate"))[0]?.body).toEqual({
      spec: { runtime: "codex", channel: "gw", model: "m9" },
      machine: "mac",
    });
    expect(onBlocked).toHaveBeenLastCalledWith(true);
    expect(host.textContent).toContain("The channel doesn't offer m9.");

    calls = [];
    await act(async () => root.render(<ExecutionCheck machine="mac" launcher="claude" model="opus" catalog={catalog} onBlocked={onBlocked} onPick={vi.fn()} />));
    await settle();
    expect(calls.filter((c) => c.url.includes("/execution/validate"))[0]?.body).toEqual({
      spec: { runtime: "claude", channel: "native:claude", model: "opus" },
      machine: "mac",
    });
    expect(onBlocked).toHaveBeenLastCalledWith(false);
  });

  it("checks nothing for a launcher the hub doesn't know as an alias", async () => {
    await act(async () => root.render(<ExecutionCheck machine="mac" launcher="old-wrapper" model="x" catalog={catalog} onPick={vi.fn()} />));
    await settle();
    expect(calls.filter((c) => c.url.includes("/execution/validate"))).toEqual([]);
    expect(testId("execution-route-toggle")).not.toBeNull();
  });
});

it("offers recommendations and an arbitrary ID only for passthrough channels", async () => {
  const onChange = vi.fn();
  const passthrough = { ...catalog, channels: catalog.channels.map((c) => ({ ...c, model_policy: { mode: "passthrough" as const } })) };
  await act(async () => root.render(<RouteFields catalog={passthrough} spec={{ channel: "gw", model: "custom/id" }} onChange={onChange} />));
  expect(testId<HTMLInputElement>("route-model-id")!.value).toBe("custom/id");
  expect(options("route-model")).toContain("Model One");
  await act(async () => {
    const input = testId<HTMLInputElement>("route-model-id")!;
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "vendor/new-model");
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  expect(onChange).toHaveBeenLastCalledWith({ channel: "gw", model: "vendor/new-model" });
  await choose("route-model", "m1");
  expect(onChange).toHaveBeenLastCalledWith({ channel: "gw", model: "m1" });
  await act(async () => root.render(<RouteFields catalog={catalog} spec={{ channel: "gw" }} onChange={onChange} />));
  expect(testId("route-model-id")).toBeNull();
});

it("names no effort for what then runs, as the model panel does, and leaves the route Automatic", async () => {
  await act(async () => root.render(<RouteFields catalog={catalog} spec={{ runtime: "claude", channel: "gw", model: "m1" }} onChange={vi.fn()} />));
  expect(options("route-effort")[0]).toBe(t("ui-modelpanel.effort_unset"));
  expect(t("ui-modelpanel.effort_unset")).not.toBe(t("execution.automatic"));
  for (const id of ["route-runtime", "route-channel", "route-model"]) expect(options(id)[0]).toBe(t("execution.automatic"));
});

it("renders an unlisted default as Automatic, and permits IDs on legacy empty channels", async () => {
  const onChange = vi.fn();
  const legacy = { ...catalog, channels: [{ name: "legacy", kind: "managed" as const }] };
  await act(async () => root.render(<RouteFields catalog={legacy} spec={{ channel: "legacy", model: "default" }} onChange={onChange} />));
  expect(testId<HTMLSelectElement>("route-model")!.value).toBe("");
  expect(options("route-model")).toEqual([t("execution.automatic")]);
  expect(testId<HTMLInputElement>("route-model-id")!.value).toBe("");
  const listed = { ...catalog, channels: [{ name: "fixed", kind: "managed" as const, models: [{ canonical: "default" }] }] };
  await act(async () => root.render(<RouteFields catalog={listed} spec={{ channel: "fixed", model: "default" }} onChange={onChange} />));
  expect(testId<HTMLSelectElement>("route-model")!.value).toBe("default");
  expect(testId("route-model-id")).toBeNull();
});
