import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { t } from "../i18n";
import { ModelPicker } from "./ModelPicker";

function render(model: string, name?: string) {
  return renderToStaticMarkup(<ModelPicker
    models={{ status: "ready", list: { agent: "claude", models: name === undefined ? [] : [{ id: model, name }] } }}
    model={model} open custom query="" search={{ current: null }}
    onToggle={() => {}} onQuery={() => {}} onPick={() => {}} onReload={() => {}} failedNote=""
  />);
}

describe("模型选择项的显示名称", () => {
  it("formats a listed or unlisted GPT id and preserves explicit aliases", () => {
    expect(render("gpt-6.1-sol", "gpt-6.1-sol")).toContain("6.1 Sol");
    expect(render("gpt-6.1-sol")).toContain("6.1 Sol");
    expect(render("gpt-6.1-sol", "我的模型")).toContain("我的模型");
  });

  it("names unknown ids for people (#26534); an empty selection still says 默认", () => {
    expect(render("model-x")).toContain("Model X");
    expect(render("gpt-")).toContain("GPT");
    expect(render("")).toContain("默认");
  });
});

it("shows the context window and a cooldown badge for only the affected Antigravity model", () => {
  const markup = renderToStaticMarkup(<ModelPicker
    models={{ status: "ready", list: { agent: "agy", models: [
      { id: "gemini-pro", name: "Gemini Pro", context_window: 1_000_000 },
      { id: "gemini-flash", name: "Gemini Flash", context_window: 200_000 },
    ], unavailable_models: { "gemini-pro": null }, pending_quota_models: ["gemini-pro"] } }}
    model="" open query="" search={{ current: null }}
    onToggle={() => {}} onQuery={() => {}} onPick={() => {}} onReload={() => {}} failedNote=""
  />);
  expect(markup).toContain(`>${t("ui-modelpanel.quota_pending")}</span>`);
  expect(markup).not.toContain(t("ui-modelpanel.quota_exhausted"));
  expect(markup).toContain("1M");
  expect(markup).toContain("200K");
  expect(markup.match(/data-model-cooldown=/g)).toHaveLength(1);
});
