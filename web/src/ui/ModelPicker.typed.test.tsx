// @vitest-environment jsdom
// "New agent"'s model list with a typed model ID (#1644): the IDs typed before under the agent's own (each with Forget),
// "Other model…" whose field says why an ID can't be used as it is typed, the same for what is typed in the search, and
// "Enter model ID…" when the list is empty or couldn't be read.
import { act, useRef, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../i18n";
import { codexDefaultModels } from "../lib/launcher-model-binding.fixture";
import type { LauncherModels } from "../lib/launcher-models";
import { ModelPicker, type ModelList } from "./ModelPicker";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const list: LauncherModels = { agent: "claude", models: [
  { id: "default", name: "Default", default: true },
  { id: "opus", name: "Opus 5.5" },
  { id: "vendor/model-x", name: "vendor/model-x", description: "之前用过的模型 ID", custom: true },
] };

let host: HTMLDivElement;
let root: Root;
const picked = vi.fn();
const forgot = vi.fn();

function Picker({ models, initial = "", defaultLabel }: { models: ModelList; initial?: string; defaultLabel?: string }) {
  const [model, setModel] = useState(initial);
  const [query, setQuery] = useState("");
  const search = useRef<HTMLInputElement>(null);
  return (
    <ModelPicker models={models} model={model} defaultLabel={defaultLabel} open query={query} onQuery={setQuery} search={search} custom typing
      onToggle={() => {}} onPick={(id) => { picked(id); setModel(id); }} onReload={() => {}} onForget={forgot} failedNote="没读到" />
  );
}

function type(el: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  act(() => {
    setter.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
}
const button = (text: string) => [...host.querySelectorAll("button")].find((b) => b.textContent?.includes(text));
const enter = (el: HTMLElement) => act(() => { el.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })); });

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  picked.mockClear();
  forgot.mockClear();
});

afterEach(async () => {
  act(() => root.unmount());
  host.remove();
  await initI18n("zh-Hans");
});

it("distinguishes gateway owners during search and after selection without changing the model ID", () => {
  const gateway = { agent: "claude", models: [
    { id: "first/model", name: "Model", owned_by: "studio", description: "Team gateway" },
    { id: "studio/model", name: "Model", owned_by: "relay", description: "Team gateway" },
    { id: "third/model", name: "Model", description: "Team gateway" },
  ] };
  act(() => root.render(<Picker models={{ status: "ready", list: gateway }} />));
  const options = () => [...host.querySelectorAll<HTMLButtonElement>('[role="option"]')];
  expect(options().find((row) => row.textContent?.includes("third/model"))?.textContent).toBe("Modelthird/model");
  type(host.querySelector<HTMLInputElement>("input")!, "RELAY");
  const selected = options().find((row) => row.textContent?.includes("studio/model"))!;
  const source = t("ui-modelpanel.model_source", { owner: "relay" });
  expect(selected.textContent).toContain(source);
  expect(selected.title).toContain("Team gateway");
  expect(options().some((row) => row.textContent?.includes("first/model"))).toBe(false);
  act(() => selected.click());
  expect(picked).toHaveBeenCalledWith("studio/model");
  expect(host.querySelector("button[aria-expanded]")!.textContent).toContain(source);
});

describe("New agent: a typed model ID (#1644)", () => {
  it("lists the IDs typed before under their own heading, each with Forget", () => {
    act(() => root.render(<Picker models={{ status: "ready", list }} />));
    expect(host.textContent).toContain("历史输入");
    const forget = host.querySelector<HTMLButtonElement>('button[aria-label="移除「vendor/model-x」"]')!;
    act(() => forget.click());
    expect(forgot).toHaveBeenCalledWith("vendor/model-x");
    expect(picked).not.toHaveBeenCalled();
  });

  it("Other model… says why as it is typed, and picks a good ID; the trigger then shows it as typed", () => {
    act(() => root.render(<Picker models={{ status: "ready", list }} />));
    act(() => button("其他模型…")!.click());
    const input = host.querySelector<HTMLInputElement>("[data-model-id-field] input")!;
    type(input, "vendor model");
    expect(host.querySelector("[data-model-id-problem]")!.textContent).toBe("模型 ID 不能包含空格");
    expect(button("使用")!.disabled).toBe(true);
    enter(input);
    expect(picked).not.toHaveBeenCalled();
    type(input, "acme/coder-9");
    expect(host.querySelector("[data-model-id-problem]")).toBeNull();
    expect(button("使用")!.disabled).toBe(false);
    enter(input);
    expect(picked).toHaveBeenCalledWith("acme/coder-9");
    expect(host.querySelector("button[aria-expanded]")!.textContent).toContain("手动输入的模型 ID");
  });

  it("what is typed in the search: a good ID is offered, a bad one says why", () => {
    act(() => root.render(<Picker models={{ status: "ready", list }} />));
    const search = host.querySelector<HTMLInputElement>('input[aria-label="搜索模型"]')!;
    type(search, "a;b");
    expect(host.querySelector('[data-testid="model-picker-problem"]')!.textContent).toContain("「;」");
    expect(host.querySelector('[data-testid="model-picker-suggestion"]')).toBeNull();
    type(search, "GPT-6.2 Sol");
    const sug = host.querySelector<HTMLButtonElement>('[data-testid="model-picker-suggestion"]')!;
    expect(sug.textContent).toContain("gpt-6.2-sol");
    act(() => sug.click());
    expect(picked).toHaveBeenCalledWith("gpt-6.2-sol");
    type(search, "acme/coder-9");
    expect(button("使用「acme/coder-9」")).toBeTruthy();
  });

  it("Enter selects the exact concrete default ID and the Default row still clears it", () => {
    act(() => root.render(<Picker models={{ status: "ready", list: codexDefaultModels() }} defaultLabel="跟随启动器默认" />));
    const trigger = () => host.querySelector<HTMLButtonElement>("button[aria-expanded]")!;
    const rows = () => [...host.querySelectorAll<HTMLButtonElement>('[role="option"]')];
    expect(trigger().textContent).toContain("跟随启动器默认");
    expect(trigger().textContent).toContain("gpt-6.2-sol");
    expect(rows()[0].textContent).toContain("跟随启动器默认");
    expect(rows()[0].querySelector("[data-current-default-badge]")).toBeNull();
    expect(rows()[1].textContent).toContain("GPT-6.2 Sol");
    expect(rows()[1].querySelector("[data-current-default-badge]")?.textContent).toBe(t("ui-modelpicker.current_default"));
    expect(rows()[2].querySelector("[data-current-default-badge]")).toBeNull();

    const search = host.querySelector<HTMLInputElement>('input[aria-label="搜索模型"]')!;
    type(search, "启动器");
    expect(rows()[0].textContent).toContain("跟随启动器默认");

    type(search, "gpt-6.2-sol");
    enter(search);
    expect(picked).toHaveBeenLastCalledWith("gpt-6.2-sol");
    expect(trigger().textContent).toContain("GPT-6.2 Sol");
    expect(trigger().textContent).not.toContain("跟随启动器默认");

    const follow = host.querySelector<HTMLButtonElement>('[role="option"]:first-child')!;
    expect(follow.getAttribute("aria-selected")).toBe("false");
    act(() => follow.click());
    expect(picked).toHaveBeenLastCalledWith("");
    expect(trigger().textContent).toContain("跟随启动器默认");
  });

  it.each([
    ["en", "Current default"],
    ["zh-Hans", "当前默认"],
    ["ja", "現在のデフォルト"],
  ])("localizes the current default badge in %s and omits it on custom or placeholder rows", async (lang, badge) => {
    await initI18n(lang);
    const catalog: LauncherModels = {
      agent: "codex",
      models: [
        { id: "default", name: "Default", default: true },
        ...codexDefaultModels().models,
        { id: "vendor/custom", name: "vendor/custom", default: true, custom: true },
      ],
    };
    act(() => root.render(<Picker models={{ status: "ready", list: catalog }} defaultLabel={t("settings-modelconfiguration.follow_launcher_default")} />));
    const badges = [...host.querySelectorAll("[data-current-default-badge]")];
    expect(badges).toHaveLength(1);
    expect(badges[0].textContent).toBe(badge);
    expect(badges[0].closest('[role="option"]')?.textContent).toContain("GPT-6.2 Sol");
  });

  it("offers Enter model ID… when the list is empty or couldn't be read", () => {
    act(() => root.render(<Picker models={{ status: "ready", list: { agent: "claude", models: [] } }} />));
    expect(button("输入模型 ID…")).toBeTruthy();
    act(() => root.render(<Picker key="error" models={{ status: "error", error: "claude 没有登录" }} initial="acme/coder-9" />));
    expect(button("输入模型 ID…")).toBeTruthy();
    // the typed pick stays on the trigger while the list is out
    expect(host.querySelector("button[aria-expanded]")!.textContent).toContain("Coder 9");
  });
});

it("folds catalog effort variants, finds them by concrete ID, and accepts an unlisted ID", () => {
  const agy: LauncherModels = { agent: "agy", models: [
    { id: "gemini-4-neon-low", name: "Gemini 4 Neon (Low)", default_effort: "low" },
    { id: "gemini-4-neon-medium", name: "Gemini 4 Neon (Medium)", default_effort: "medium", default: true },
    { id: "gemini-4-neon-xhigh", name: "Gemini 4 Neon (XHigh)", default_effort: "xhigh" },
    { id: "gemini-4-flash-low", name: "Gemini 4 Flash (Low)", default_effort: "low" },
  ] };
  act(() => root.render(<Picker models={{ status: "ready", list: agy }} initial="gemini-4-neon-xhigh" />));
  const trigger = () => host.querySelector("button[aria-expanded]")!.textContent;
  const options = () => [...host.querySelectorAll('[role="option"]')].map((row) => row.textContent);
  expect(trigger()).toBe("Gemini 4 Neongemini-4-neon-xhigh");
  expect(options().filter((row) => row?.includes("Gemini 4 Neon"))).toEqual([`Gemini 4 Neongemini-4-neon${t("ui-modelpicker.current_default")}`]);
  expect(options().some((row) => row?.includes("Gemini 4 Flash (Low)"))).toBe(true);

  const search = host.querySelector<HTMLInputElement>('input[aria-label="搜索模型"]')!;
  for (const id of ["gemini-4-neon-xhigh", "gemini-4-neon-medium", "gemini-4-neon"]) {
    type(search, id);
    expect(options().filter((row) => row?.includes("Gemini 4 Neon"))).toHaveLength(1);
    expect(button(`使用「${id}」`)).toBeUndefined();
    enter(search);
    expect(picked).toHaveBeenLastCalledWith("gemini-4-neon-medium");
  }
  type(search, "vendor/new-model");
  enter(search);
  expect(picked).toHaveBeenLastCalledWith("vendor/new-model");
});
