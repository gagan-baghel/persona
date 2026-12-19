// @vitest-environment jsdom
import { afterEach, describe, expect, it } from "vitest";
import { initI18n } from "../i18n";
import { localizeModelDescription, localizeModelName } from "./model-copy";

afterEach(() => initI18n("zh-Hans"), 30_000);

describe("localizeModelName and localizeModelDescription across en / zh-Hans / ja", () => {
  it("localizes CLI default and custom tier copy in zh-Hans", async () => {
    await initI18n("zh-Hans");
    expect(localizeModelName("Default (recommended)", "default")).toBe("默认（推荐）");
    expect(localizeModelName("Opus 5.5", "claude-opus-5-5")).toBe("Opus 5.5");
    expect(localizeModelDescription("Use the default model")).toBe("使用默认模型");
    expect(localizeModelDescription("Use the default model (currently Opus 5.5) · $4/$20 per Mtok")).toBe(
      "使用默认模型（当前为 Opus 5.5） · $4/$20 / 1M token",
    );
    expect(localizeModelDescription("Custom Opus model (claude-opus-5-5)")).toBe(
      "自定义 Opus 模型（claude-opus-5-5）",
    );
    expect(localizeModelDescription("Served through the RelayGate gateway.")).toBe("通过 RelayGate 网关提供");
    expect(localizeModelDescription("Opus 5.5 · Best for everyday, complex tasks")).toBe("Opus 5.5 · 适合日常复杂任务");
    expect(localizeModelDescription("Team custom note")).toBe("Team custom note");
  });

  it("keeps standard English phrasing in en", async () => {
    await initI18n("en");
    expect(localizeModelName("Default (recommended)", "default")).toBe("Default (recommended)");
    expect(localizeModelDescription("Use the default model (currently Opus 5.5) · $4/$20 per Mtok")).toBe(
      "Use the default model (currently Opus 5.5) · $4/$20 per Mtok",
    );
    expect(localizeModelDescription("Custom Opus model (claude-opus-5-5)")).toBe(
      "Custom Opus model (claude-opus-5-5)",
    );
    expect(localizeModelDescription("Served through the RelayGate gateway.")).toBe(
      "Served through the RelayGate gateway.",
    );
  });

  it("localizes CLI default and custom tier copy in ja", async () => {
    await initI18n("ja");
    expect(localizeModelName("Default (recommended)", "default")).toBe("デフォルト（推奨）");
    expect(localizeModelDescription("Use the default model (currently Opus 5.5) · $4/$20 per Mtok")).toBe(
      "既定のモデルを使用（現在: Opus 5.5） · $4/$20 / 1Mトークン",
    );
    expect(localizeModelDescription("Custom Opus model (claude-opus-5-5)")).toBe(
      "カスタム Opus モデル（claude-opus-5-5）",
    );
    expect(localizeModelDescription("Served through the RelayGate gateway.")).toBe("RelayGate ゲートウェイ経由で提供");
  });

  // what the hub says of a tier alias set to a model of no known family (#26534): never "Opus" for a model that is not
  it.each([
    ["en", "Custom model (1M context)", "Custom model"],
    ["zh-Hans", "自定义模型（1M 上下文）", "自定义模型"],
    ["ja", "カスタムモデル（コンテキスト 1M）", "カスタムモデル"],
  ] as const)("names a custom model by no family in %s", async (lang, detail, plain) => {
    await initI18n(lang);
    expect(localizeModelDescription("Custom model (1M context)")).toBe(detail);
    expect(localizeModelDescription("Custom model")).toBe(plain);
  });
});
