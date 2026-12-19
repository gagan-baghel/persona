import { afterEach, describe, expect, it, vi } from "vitest";
import { currentLanguage, formatList, formatLocale, hasKey, i18nRest, LANG_MATCHES, LANG_NAMES, LANGS, initI18n, interpolate, resolveLanguage, startI18n, t, type CatalogLoaders, type CatalogModule } from "./index";
import { flatten } from "./locales/flatten";
import startupNamespaces from "./startup-namespaces.json";
import { startupMatcher } from "./startup-keys";
import enAgentFilter from "./locales/en/lib-agent-filter.json";
import jaAgentFilter from "./locales/ja/lib-agent-filter.json";
import zhAgentFilter from "./locales/zh-Hans/lib-agent-filter.json";
import enAssistantSettings from "./locales/en/settings-assistantsettings.json";
import jaAssistantSettings from "./locales/ja/settings-assistantsettings.json";
import zhAssistantSettings from "./locales/zh-Hans/settings-assistantsettings.json";

// First in the file: en's rest is not loaded yet here (the setup loads zh-Hans), so it is still on its way when
// startI18n resolves.
describe("startI18n", { timeout: 30_000 }, () => {
  afterEach(() => initI18n("zh-Hans"), 30_000);

  it("starts on the first screen's part of the catalog, and reads the rest once it is in", async () => {
    const files = import.meta.glob<Record<string, string>>("./locales/en/*.json", { import: "default" });
    const inStartup = startupMatcher(startupNamespaces);
    const keysOf = async (ns: string) => Object.keys(flatten({ [`./${ns}.json`]: await files[`./locales/en/${ns}.json`]() }));
    // a namespace the list leaves out whole, and one it takes some keys of: its listed key and another
    const file = Object.keys(files).find((p) => !/\/(?:_|admin-)/.test(p) && !startupNamespaces.some((e) => e.split(".")[0] === p.slice("./locales/en/".length, -".json".length)))!;
    const key = Object.keys(flatten({ [`./${file.split("/").pop()}`]: await files[file]() }))[0];
    const listed = startupNamespaces.find((e) => e.includes("."))!;
    const splitKeys = await keysOf(listed.split(".")[0]);
    const kept = splitKeys.find(inStartup)!;
    const deferred = splitKeys.find((k) => !inStartup(k))!;
    await startI18n("en");
    const rest = i18nRest();
    expect(rest).toBeInstanceOf(Promise);
    expect(t("common.cancel")).toBe("Cancel");
    expect(() => t("agents-archives.restore")).toThrow(/startup-namespaces\.json/);
    for (const name of ["stopped", "busy", "load_failed", "no_progress", "page_cap", "not_found", "origin_changed", "return", "menu"]) {
      const primary = `chat-chatview.search_${name}`;
      expect(hasKey(primary)).toBe(true);
      expect(t(primary)).not.toBe(primary);
    }
    expect(() => t("chat-chatsearch.title")).toThrow(/startup-namespaces\.json/);
    // In the build, a module reading it now would have run ahead of its lazy import's wait.
    expect(() => t(key)).toThrow(/startup-namespaces\.json/);
    expect(() => hasKey(key)).toThrow(/startup-namespaces\.json/);
    expect(t(kept)).not.toBe(kept);
    expect(() => t(deferred)).toThrow(/startup-namespaces\.json/);
    await rest;
    expect(t("agents-archives.restore")).toBe("Restore");
    expect(t(deferred)).not.toBe(deferred);
    expect(i18nRest()).toBeUndefined();
    expect(t(key)).not.toBe(key);
    expect(t("chat-chatsearch.title")).toBe(t("chat-chatview.search_menu"));
  });
});

describe("resolveLanguage (docs/protocol/i18n.md)", () => {
  it("maps any Chinese to zh-Hans, any Japanese to ja, the rest to en", () => {
    for (const tag of ["zh", "zh-CN", "zh-Hans", "zh-Hant", "zh-TW", "zh_HK", "ZH-mo"]) expect(resolveLanguage(tag), tag).toBe("zh-Hans");
    for (const tag of ["ja", "ja-JP", "JA_jp"]) expect(resolveLanguage(tag), tag).toBe("ja");
    for (const tag of ["en", "en-GB", "fr", "ko-KR", "de", "", null, undefined]) expect(resolveLanguage(tag), String(tag)).toBe("en");
  });
});

// Loading a whole language's catalogs (hundreds of JSON files) can take seconds on a busy machine.
describe("t", { timeout: 30_000 }, () => {
  afterEach(async () => {
    vi.restoreAllMocks();
    await initI18n("zh-Hans");
  }, 30_000);

  it("reads the loaded language and fills placeholders", async () => {
    expect(currentLanguage()).toBe("zh-Hans");
    expect(t("common.cancel")).toBe("取消");
    await initI18n("en");
    expect(t("common.cancel")).toBe("Cancel");
    expect(t("language.system_detail", { language: "English" })).toBe("Match system (English)");
    await initI18n("ja");
    expect(t("common.cancel")).toBe("キャンセル");
  });

  it("returns an unknown key as itself", () => {
    expect(t("nope.missing")).toBe("nope.missing");
  });

  it("leaves a placeholder with no value visible", () => {
    expect(interpolate("{a} and {b}", { a: 1 })).toBe("1 and {b}");
  });

  // A whole sentence filled into a longer one (a hub refusal as the reason) keeps one full stop, not "。），" (#6822).
  it("drops a filled-in sentence's full stop before the text's own punctuation", () => {
    const refusal = "这个会话正在 Claude 桌面版里开着。这次没有发送。";
    expect(interpolate("这条没发出去（{error}），字还在输入框里", { error: refusal })).toBe("这条没发出去（这个会话正在 Claude 桌面版里开着。这次没有发送），字还在输入框里");
    expect(interpolate("不能开始：{error}。重试", { error: "电脑没连上。 " })).toBe("不能开始：电脑没连上。重试");
    expect(interpolate("Not sent ({error}).", { error: "Nothing was sent." })).toBe("Not sent (Nothing was sent).");
    // kept: before plain text, at the end, an ellipsis, and any other mark
    expect(interpolate("{a} 再试", { a: "没连上。" })).toBe("没连上。 再试");
    expect(interpolate("没发出去：{error}", { error: "这次没有发送。" })).toBe("没发出去：这次没有发送。");
    expect(interpolate("（{a}）", { a: "等一下..." })).toBe("（等一下...）");
    expect(interpolate("（{a}）", { a: "真的吗？" })).toBe("（真的吗？）");
    expect(interpolate("（{a}）", { a: 1.5 })).toBe("（1.5）");
  });

  // formatList keeps the system's region when the system is in the interface language, and Node's navigator reports the
  // machine's locale: on an en-SG machine an unpinned check got "a, b and c" on every run (#4955).
  it("joins lists the language's way", async () => {
    const system = vi.spyOn(navigator, "languages", "get").mockReturnValue(["en-US"]);
    await initI18n("en");
    expect(formatList(["a", "b", "c"])).toBe("a, b, and c");
    system.mockReturnValue(["en-GB"]);
    expect(formatList(["a", "b", "c"])).toBe("a, b and c");
    system.mockReturnValue(["ja-JP"]);
    expect(formatList(["a", "b", "c"])).toBe("a, b, and c");
  });

  // A test that timed out while switching to en kept loading and switched the next test back (#4955).
  it("keeps the last call's language when an earlier load finishes after it", async () => {
    let release!: () => void;
    const held = new Promise<void>((r) => (release = r));
    const empty: CatalogModule = { default: {}, fallbacks: {} };
    const slow: CatalogLoaders = { "zh-Hans": async () => empty, en: () => held.then(() => empty), ja: async () => empty };
    const first = initI18n("en", slow);
    await initI18n("ja");
    release();
    await first;
    expect(currentLanguage()).toBe("ja");
    expect(t("common.cancel")).toBe("キャンセル");
  });
});


describe("resource-driven languages", () => {
  afterEach(async () => {
    delete LANG_MATCHES.ko;
    vi.restoreAllMocks();
    await initI18n("zh-Hans");
  });

  it("resolves a newly registered subtag without another switch case", () => {
    LANG_MATCHES.ko = "ko";
    expect(resolveLanguage("KO_kr")).toBe("ko");
    for (const lang of LANGS) expect(LANG_NAMES[lang]).not.toBe("");
    expect(resolveLanguage("constructor")).toBe("en");
  });

  it("formats an unsupported system language using the English fallback, not that system language", async () => {
    vi.spyOn(navigator, "languages", "get").mockReturnValue(["fr-FR"]);
    await initI18n("en");
    expect(formatLocale()).toBe("en");
  });

  it("falls back when a forced language has no catalog", async () => {
    await initI18n("xx");
    expect(currentLanguage()).toBe("en");
    expect(t("common.cancel")).toBe("Cancel");
  });
});

describe("plain Agents filter and terminal-only copy (#18027)", () => {
  const copies = [
    ["en", enAgentFilter, enAssistantSettings, "Agent tool", "only its terminal-backed tab"],
    ["zh-Hans", zhAgentFilter, zhAssistantSettings, "Agent 工具", "仅关闭承接该 Agent 的终端标签页"],
    ["ja", jaAgentFilter, jaAssistantSettings, "Agent ツール", "ターミナルタブだけ"],
  ] as const;

  it.each(copies)("%s names the Agent tool without Harness jargon", (_lang, filters, _settings, label) => {
    expect(filters.filter_harness).toBe(label);
  });

  it.each(copies)("%s limits close_ended_terminals to terminal tabs", (_lang, _filters, settings, _label, terminalOnly) => {
    expect(settings.close_ended_terminals_hint).toContain(terminalOnly);
  });
});
