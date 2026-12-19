import { describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { registerTestMailbox } from "../../test/mailbox-fixture";
import { searchSettings } from "./search";
import { ADVANCED_HUB_TABS, ASSISTANT_TABS, categoryState, FROM_LIST, itemState, NAV_GROUPS, navGroups, openedFromList, redirectLegacySettings, settingsAt, settingsHref, stepsToList, TAB_INFO, TABS } from "./nav";

describe("settings location", () => {
  it("keeps bookmarks for mirrors, recovery, and local confirmation working", () => {
    expect(redirectLegacySettings("?tab=hub", "#mirrors")).toBe("/settings?tab=integrations&integration=-markets#mirrors");
    for (const hash of ["", "#mirrors"]) {
      const to = redirectLegacySettings("?tab=hub&manager=work", hash)!;
      const url = new URL(to, "https://example.com");
      expect(Object.fromEntries(url.searchParams)).toEqual({ tab: "integrations", integration: "-markets", manager: "work" });
      expect(url.hash).toBe("#mirrors");
      expect(redirectLegacySettings(url.search, url.hash)).toBeNull();
    }
    expect(redirectLegacySettings("?tab=hub&page=recovery&manager=work", "")).toBeNull();
    expect(redirectLegacySettings("?tab=hub&manager=work", "#hub-recovery-mirrors")).toBeNull();
    expect(redirectLegacySettings("?tab=advanced", "#outward-confirmation")).toBe("/settings?tab=general#outward-confirmation");
    expect(redirectLegacySettings("?tab=task-workspace&manager=work", "#workspace-naming")).toBe("/settings?tab=persona&manager=work#workspace-naming");
    expect(redirectLegacySettings("?tab=task-workspace&manager=work", "#workspace-preference")).toBe("/settings?tab=persona&manager=work#workspace-preference");
    expect(redirectLegacySettings("?tab=task-workspace&manager=work", "#attention-prefs")).toBeNull();
  });

  it("names no category on plain /settings: the phone's list (通用 on a wide screen)", () => {
    expect(settingsAt("")).toEqual({ tab: null, sub: null, section: null });
    expect(settingsAt("?tab=nope")).toEqual({ tab: null, sub: null, section: null });
  });
  it("reads the category and the item its page has open", () => {
    expect(settingsAt("?tab=models&purpose=agent.triage", "#settings-model-config")).toEqual({ tab: "models", sub: "agent.triage", section: "model-config" });
    expect(settingsAt("?tab=agents", "#settings-codex")).toEqual({ tab: "agents", sub: null, section: "codex" });
    expect(settingsAt("?tab=agents&purpose=x")).toEqual({ tab: "agents", sub: null, section: null });
  });
  it("opens General for old Seen rows links", () => {
    expect(settingsAt("?tab=general", "#settings-seen-rows")).toEqual({ tab: "general", sub: null, section: null });
  });
  it("names 通用 on a phone, where /settings is the list, and keeps /settings for it on a wide screen", () => {
    expect(settingsHref("general", null, false)).toBe("/settings");
    expect(settingsHref("general", null, true)).toBe("/settings?tab=general");
    expect(settingsHref("channels", "wechat", false)).toBe("/settings?tab=channels&channel=wechat");
    expect(settingsHref("hub", "ignored", true)).toBe("/settings?tab=hub");
  });
  it("preserves an explicit assistant owner in configuration links", () => {
    expect(settingsHref("models", "agent.new", false, "work", "model-config")).toBe("/settings?tab=models&purpose=agent.new&manager=work#settings-model-config");
    expect(settingsHref("persona", null, false, "assistant")).toBe("/settings?tab=persona&manager=assistant");
  });
  it("round-trips every category through its URL", () => {
    for (const t of TABS) expect(settingsAt(settingsHref(t, null, true).split("?")[1] ?? "").tab).toBe(t);
  });
  it("lists each category once across Settings home and Advanced", () => {
    const listed = NAV_GROUPS.flatMap((g) => g.tabs);
    expect([...listed, ...ADVANCED_HUB_TABS].sort()).toEqual(TABS.filter((t) => !["extensions", "channels", "connectors", "sources"].includes(t)).sort());
  });
  it("knows a category was opened from the list (Back goes to it)", () => {
    expect(openedFromList({ [FROM_LIST]: true, personaOverlay: "o1" })).toBe(true);
    expect(openedFromList(null)).toBe(false);
    expect(openedFromList({ personaOverlay: "o1" })).toBe(false);
    // an item's page over it is two entries above the list; another category in its place keeps only that way back
    expect(stepsToList(itemState({ [FROM_LIST]: true }))).toBe(2);
    expect(stepsToList(itemState(null))).toBe(0);
    expect(categoryState(itemState({ [FROM_LIST]: true }))).toEqual({ [FROM_LIST]: 2 });
  });
  it("redirects each old combined category to its new section and preserves its destination", () => {
    expect(redirectLegacySettings("?tab=model-config&purpose=agent.triage&manager=work", "")).toBe("/settings?tab=models&purpose=agent.triage&manager=work#settings-model-config");
    expect(redirectLegacySettings("?tab=models&launcher=example&add=1", "")).toBeNull();
    for (const agent of ["claude", "codex", "agy", "omp", "grok"]) {
      expect(redirectLegacySettings(`?tab=${agent}`, "")).toBe(`/settings?tab=agents#settings-${agent}`);
    }
    expect(redirectLegacySettings("?tab=translate", "")).toBe("/settings?tab=general#settings-translation");
    expect(redirectLegacySettings("?tab=assistant&manager=work", "")).toBe("/settings?tab=persona&manager=work");
  });
  it("keeps Sent out of top-level navigation and redirects both legacy URL forms", () => {
    expect(TABS).not.toContain("sent");
    expect(settingsAt("?tab=sent")).toEqual({ tab: "connectors", sub: "-sent", section: null });
    expect(settingsHref("connectors", "-sent", false)).toBe("/settings?tab=connectors&connector=-sent");
    expect(redirectLegacySettings("?tab=sent&manager=work", "")).toBe("/settings?tab=integrations&manager=work&integration=-sent%40work");
    for (const path of ["/settings/sent", "/settings/sent/"]) {
      expect(redirectLegacySettings("", "", path)).toBe("/settings?tab=integrations&integration=-sent");
    }
    expect(redirectLegacySettings("?tab=connectors&connector=-sent", "")).toBe("/settings?tab=integrations&integration=-sent");
  });
  it("keeps the legacy purpose in the canonical model URL", () => {
    expect(settingsAt("?tab=model-config&purpose=agent.triage&manager=work")).toEqual({ tab: "models", sub: "agent.triage", section: "model-config" });
  });
  it("opens a link from before the rename (?tab=plugins&plugin=…) as 扩展", () => {
    expect(settingsAt("?tab=plugins&plugin=wechat")).toEqual({ tab: "extensions", sub: "wechat", section: null });
    expect(settingsAt("?tab=extensions&extension=x")).toEqual({ tab: "extensions", sub: "x", section: null });
  });
  it("opens legacy channel links in the independent channel category", () => {
    expect(settingsAt("?tab=plugins&plugin=-channels%2Fwechat")).toEqual({ tab: "channels", sub: "wechat", section: null });
    expect(settingsAt("?tab=extensions&extension=-channels%2Fwechat")).toEqual({ tab: "channels", sub: "wechat", section: null });
    expect(settingsAt("?tab=extensions&extension=-channels")).toEqual({ tab: "channels", sub: null, section: null });
    expect(settingsAt("?tab=channels&channel=wechat")).toEqual({ tab: "channels", sub: "wechat", section: null });
  });
  it("gives every category a one-line hint, and no group shares a name with one of its rows (#3636)", () => {
    for (const k of TABS) expect(TAB_INFO[k].hint.trim()).not.toBe("");
    const titles = [t("settings-nav.group_assistant", { name: "助手" }), t("settings-nav.group_device"), t("settings-nav.group_hub")];
    for (const k of TABS) expect(titles).not.toContain(TAB_INFO[k].label);
  });
});

it.each([
  ["/settings/automation", "#orchestration-policy"],
  ["/settings/safety", "#outbound-messages"],
  ["/settings/safety", "#standing-authorizations"],
])("opens the update notes link %s%s in the legacy Persona page", (path, hash) => {
  expect(redirectLegacySettings("", hash, path)).toBe(`/settings?tab=persona${hash}`);
});

describe("settings sidebar groups", () => {
  it("has the current assistant's, this device's, the hub's and Labs on its own, in that order", () => {
    expect(NAV_GROUPS.map((g) => g.key)).toEqual(["assistant", "device", "hub", "labs"]);
    expect(NAV_GROUPS.map((g) => g.tabs)).toEqual([
      ["models", "persona", "prompts", "integrations", "knowledge", "agents"],
      ["general", "appearance", "messaging", "notifications", "shortcuts"],
      ["hub", "avatar", "advanced"],
      ["labs"],
    ]);
    expect(ADVANCED_HUB_TABS).toEqual(["managers", "devices"]);
    expect([...ASSISTANT_TABS]).toEqual(NAV_GROUPS[0].tabs);
    expect(navGroups()[0]!.tabs).toEqual([
      "models", "persona", "prompts", "integrations", "knowledge", "agents",
    ]);
  });

  it("consolidates appearance controls under the dedicated Appearance tab and redirects legacy links (#18226)", () => {
    expect(NAV_GROUPS.find((g) => g.key === "device")!.tabs).toEqual(["general", "appearance", "messaging", "notifications", "shortcuts"]);
    expect(navGroups().find((g) => g.key === "device")!.tabs).toContain("appearance");
    expect(settingsHref("appearance", null, false)).toBe("/settings?tab=appearance");
    expect(redirectLegacySettings("?tab=advanced", "#theme-color")).toBe("/settings?tab=appearance#theme-color");
    expect(redirectLegacySettings("?tab=advanced", "#nav-rail-side")).toBe("/settings?tab=appearance#nav-rail-side");
    expect(redirectLegacySettings("?tab=general", "#text-size")).toBe("/settings?tab=appearance#text-size");

    for (const [query, anchor] of [
      [t("settings.theme_dark"), "theme"],
      [t("ui-look.text_size"), "text-size"],
      [t("ui-look.accent"), "theme-color"],
      [t("ui-extensionthemepicker.label"), "extension-theme"],
      [t("ui-look.font"), "font"],
      [t("ui-look.agent_icon_backdrop"), "agent-icon-backdrop"],
      [t("ui-look.agent_engine_badge"), "agent-engine-badge"],
      [t("ui-look.sidebar_icons"), "sidebar-icons"],
      [t("ui-look.nav_rail_side"), "nav-rail-side"],
      [t("ui-look.turn_loading_icon"), "turn-loading-icon"],
      [t("ui-look.turn_loading_surface"), "turn-loading-surface"],
    ]) {
      const groups = searchSettings(query).groups;
      expect(groups).toContainEqual(expect.objectContaining({ tab: "appearance", anchor }));
      expect(groups.some((g) => (g.tab === "general" || g.tab === "advanced") && g.anchor === anchor)).toBe(false);
    }
    const wsLabel = t("settings-webshell.label");
    expect(searchSettings(wsLabel, undefined, false).groups.some((g) => g.anchor === "web-shell")).toBe(false);
    expect(searchSettings(wsLabel, undefined, true).groups).toContainEqual(expect.objectContaining({ tab: "appearance", group: wsLabel, anchor: "web-shell" }));
  });

  it("redirects legacy connectors/channels/extensions/sources routes into integrations", () => {
    const sampleState = JSON.stringify({ p: "source", id: "sub_push_1" });
    const encodedState = encodeURIComponent(sampleState);
    expect(redirectLegacySettings("?tab=connectors", "", "/settings")).toBe("/settings?tab=integrations&filter=data");
    expect(redirectLegacySettings("?tab=channels", "", "/settings")).toBe("/settings?tab=integrations&filter=channels");
    expect(redirectLegacySettings("?tab=extensions", "", "/settings")).toBe("/settings?tab=integrations");
    expect(redirectLegacySettings("?tab=sources", "", "/settings")).toBe("/settings?tab=integrations&integration=-sources");
    expect(redirectLegacySettings("?tab=sources&manager=work", "", "/settings"))
      .toBe("/settings?tab=integrations&manager=work&integration=-sources%40work");
    expect(redirectLegacySettings(`?tab=sources&state=${encodedState}`, "", "/settings"))
      .toBe(`/settings?tab=integrations&integration=${encodeURIComponent(`-sources/${encodedState}`)}`);
    expect(redirectLegacySettings(`?tab=sources&state=${encodedState}&manager=work`, "", "/settings"))
      .toBe(`/settings?tab=integrations&manager=work&integration=${encodeURIComponent(`-sources@work/${encodedState}`)}`);
    expect(redirectLegacySettings("", "", "/settings/sources"))
      .toBe("/settings?tab=integrations&integration=-sources");
    expect(redirectLegacySettings("", "", `/settings/sources/${encodedState}`))
      .toBe(`/settings?tab=integrations&integration=${encodeURIComponent(`-sources/${encodedState}`)}`);
    expect(redirectLegacySettings("", "", `/settings/sources@work/${encodedState}`))
      .toBe(`/settings?tab=integrations&manager=work&integration=${encodeURIComponent(`-sources@work/${encodedState}`)}`);
    expect(redirectLegacySettings("?tab=connectors&connector=github%40work&manager=work", "", "/settings"))
      .toBe("/settings?tab=integrations&manager=work&integration=connector%3Agithub%40work");
    expect(redirectLegacySettings("?tab=connectors&connector=feishu-bot", "", "/settings"))
      .toBe("/settings?tab=integrations&integration=builtin%3Afeishu-bot");
    expect(redirectLegacySettings("?tab=channels&channel=feishu", "", "/settings"))
      .toBe("/settings?tab=integrations&integration=builtin%3Afeishu-bot");
    expect(redirectLegacySettings("?tab=channels&channel=wechat%40work", "", "/settings"))
      .toBe("/settings?tab=integrations&manager=work&integration=channel%3Awechat%40work");
    expect(redirectLegacySettings("?tab=extensions&extension=larkx%40work", "", "/settings"))
      .toBe("/settings?tab=integrations&manager=work&integration=ext%3Alarkx%40work");
    expect(redirectLegacySettings("?tab=extensions&extension=larkx%40work%2Fui%2Fboard", "", "/settings"))
      .toBe("/settings?tab=integrations&manager=work&integration=ext%3Alarkx%40work%2Fui%2Fboard");
    expect(redirectLegacySettings("?tab=extensions&extension=-market%2Fofficial%2Flarkx", "", "/settings"))
      .toBe("/settings?tab=integrations&integration=-market%2Fofficial%2Flarkx");
    expect(redirectLegacySettings("", "", "/settings/connectors/github@work"))
      .toBe("/settings?tab=integrations&manager=work&integration=connector%3Agithub%40work");
    expect(redirectLegacySettings("", "", "/settings/channels/wechat@work"))
      .toBe("/settings?tab=integrations&manager=work&integration=channel%3Awechat%40work");
    expect(redirectLegacySettings("", "", "/settings/extensions/larkx@work"))
      .toBe("/settings?tab=integrations&manager=work&integration=ext%3Alarkx%40work");
    expect(redirectLegacySettings("", "", "/settings/sent"))
      .toBe("/settings?tab=integrations&integration=-sent");
    expect(redirectLegacySettings("?tab=integrations&integration=ext%3Alarkx", "", "/settings")).toBeNull();
    expect(redirectLegacySettings("?tab=integrations&integration=-sources", "", "/settings")).toBeNull();
  });

  it("finds the integrations category by old labels and lands on current detail pages", () => {
    for (const query of ["集成与扩展", "渠道", "收件箱来源"]) {
      expect(searchSettings(query).tabs).toContain("integrations");
    }
    for (const [query, sub] of [["收件箱来源", "-sources"], ["数据流向", "-sources"], ["扩展市场", "-market"], ["以你的名义发出", "-sent"]]) {
      expect(searchSettings(query, true).groups).toContainEqual(expect.objectContaining({ tab: "integrations", sub }));
    }
    expect(searchSettings("邮箱").groups.some((g) => g.sub === "builtin:mail")).toBe(false);
    registerTestMailbox();
    expect(searchSettings("邮箱").groups).toContainEqual(expect.objectContaining({ tab: "integrations", anchor: "mail", sub: "builtin:mail" }));
    expect(searchSettings("统一集成与扩展").groups.some((g) => g.tab === "labs")).toBe(false);
  });

  // audit item 66: the hub's own page was a hard-coded lowercase "hub", and Models and Knowledge selection shared a mark
  it.each(["en", "zh-Hans", "ja"])("names every category from the catalog in %s, each with a mark of its own", async (lang) => {
    vi.resetModules();
    const { initI18n, t } = await import("../../i18n");
    await initI18n(lang);
    const { TAB_INFO, TABS } = await import("./nav");
    expect(TAB_INFO.hub.label).toBe(t("settings-nav.tab_hub"));
    expect(TAB_INFO.hub.label).not.toBe("hub");
    expect(TAB_INFO.hub.label).not.toBe(t("settings-nav.group_hub"));
    expect(new Set(TABS.map((k) => TAB_INFO[k].icon)).size).toBe(TABS.length);
  });

  it("names the assistant's profile and the assistant list apart: no row is called like a group (#3365)", () => {
    expect(TAB_INFO.persona.label).toBe("助手偏好");
    expect(TAB_INFO.managers.label).toBe("助手");
    expect(t("settings-nav.group_assistant", { name: "工作" })).toBe("当前助手：工作");
  });
});

describe("settings search", () => {
  it.each(["en", "zh-Hans", "ja"])("finds standing authorizations by its localized title in %s", async (lang) => {
    vi.resetModules();
    const { initI18n, t } = await import("../../i18n");
    await initI18n(lang);
    const { searchSettings } = await import("./search");
    const title = t("settings-standing.title");
    expect(title).not.toBe("settings-standing.title");
    expect(searchSettings(title).groups).toContainEqual({ tab: "persona", anchor: "standing-authorizations", group: title });
  });
  it("matches a category by label", () => {
    expect(searchSettings("模型").tabs).toContain("models");
    expect(searchSettings("Agent").tabs).toContain("agents");
  });
  it("matches a category by hint", () => {
    expect(searchSettings("邮箱").tabs).toContain("integrations");
  });
  it("matches a page group by its heading", () => {
    const r = searchSettings("外观");
    expect(r.groups.some((g) => g.tab === "appearance" && g.anchor === "appearance")).toBe(true);
  });
  it("matches a models/agents section", () => {
    expect(searchSettings("Codex").groups.some((g) => g.tab === "agents" && g.anchor === "settings-codex")).toBe(true);
  });
  it("finds the Sent entry under Integrations by its label and existing hint", () => {
    for (const q of ["以你的名义发出", "放行原因"]) {
      const result = searchSettings(q);
      expect(result.tabs).not.toContain("sent");
      expect(result.groups).toContainEqual(expect.objectContaining({ tab: "integrations", anchor: "sent", sub: "-sent" }));
    }
  });
  // audit item 18: only the categories and group headings were found, none of the settings on the pages
  it.each(["en", "zh-Hans", "ja"])("finds the settings on a page by their own labels in %s", async (lang) => {
    vi.resetModules();
    const { initI18n, t } = await import("../../i18n");
    await initI18n(lang);
    const { searchSettings } = await import("./search");
    const finds = (q: string, tab: string, anchor: string) => expect(searchSettings(q).groups).toContainEqual(expect.objectContaining({ tab, anchor }));
    finds(t("language.label"), "general", "language");
    finds(t("ui-look.text_size"), "appearance", "text-size");
    finds(t("ui-look.accent"), "appearance", "theme-color");
    finds(t("ui-look.font"), "appearance", "font");
    finds(t("ui-look.agent_icon_backdrop"), "appearance", "agent-icon-backdrop");
    finds(t("ui-look.agent_engine_badge"), "appearance", "agent-engine-badge");
    finds(t("ui-look.sidebar_icons"), "appearance", "sidebar-icons");
    finds(t("ui-look.nav_rail_side"), "appearance", "nav-rail-side");
    finds(t("ui-look.turn_loading_icon"), "appearance", "turn-loading-icon");
    finds(t("ui-look.turn_loading_surface"), "appearance", "turn-loading-surface");
    finds(t("settings.theme_dark"), "appearance", "theme");
    finds(t("settings.reply_motion"), "general", "reply-motion");
    finds(t("settings.disconnect_browser"), "general", "disconnect");
    finds(t("disconnect.sign_out"), "general", "disconnect");
    finds(t("settings.add_provider"), "models", "settings-providers");
    finds("API Key", "models", "settings-providers");
    finds(t("settings-notifications.sound"), "notifications", "notify-sound");
    finds(t("settings.revoke"), "devices", "devices");
    finds(t("workspace-board.setting_label"), "hub", "workflow-board");
  });
  it("finds the words people search for in Chinese", () => {
    const anchors = (q: string) => searchSettings(q).groups.map((g) => g.anchor);
    expect(anchors("主题")).toContain("theme-color");
    expect(anchors("深色")).toContain("theme");
    expect(anchors("语言")).toContain("language");
    expect(anchors("字号")).toContain("text-size");
    expect(anchors("退出")).toContain("disconnect");
    expect(anchors("撤销")).toContain("devices");
  });
  it("returns nothing for an unknown query", () => {
    expect(searchSettings("zzz-no-such-setting")).toEqual({ tabs: [], groups: [] });
    expect(searchSettings("  ")).toEqual({ tabs: [], groups: [] });
  });
});
