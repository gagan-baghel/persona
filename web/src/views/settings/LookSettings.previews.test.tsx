// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { PHONE_NAV_KEY, setPhoneNavMode } from "../../lib/phone-nav";
import { setSidebarIconMode } from "../../lib/sidebar-icons";
import { SIDEBAR_USAGE_ALERT_KEY } from "../../lib/sidebar-usage";
import { avatarParts } from "../../ui/CodingAgentAvatar";
import { CHAT_COMPOSER_WIDTH_KEY, CHAT_WIDTH_KEY, GLASS_TRANSLUCENCY_KEY, SURFACE_STYLE_KEY, TRAY_HEIGHT_KEY } from "../../ui/look";
import { AppearancePage } from "../settings-v2/AppearancePage";
import { CompactRowHints } from "./SettingsParts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

vi.hoisted(() => {
  window.matchMedia = (query) => ({
    matches: false,
    media: query,
    onchange: null,
    addListener() {},
    removeListener() {},
    addEventListener() {},
    removeEventListener() {},
    dispatchEvent: () => false,
  });
});

let host: HTMLDivElement;
let root: Root;

beforeAll(() => avatarParts.load());
beforeEach(async () => {
  localStorage.clear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  await act(async () => {
    root.render(
      <CompactRowHints.Provider value={true}>
        <AppearancePage />
      </CompactRowHints.Provider>,
    );
  });
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  localStorage.clear();
});

function find<E extends HTMLElement>(selector: string, within: ParentNode = host): E {
  const element = within.querySelector<E>(selector);
  expect(element, selector).not.toBeNull();
  return element!;
}

const row = (anchor: string) => `[data-settings-row="${anchor}"]`;
const preview = (name: string) => find(`[data-appearance-preview="${name}"]`);

it("shows the three real Agent marks and updates their circle and badge together", () => {
  const strip = preview("agent-icons");
  const avatars = [...strip.querySelectorAll<HTMLElement>("[data-coding-agent-avatar]")];
  const backdrop = () => Array.from(avatars, (avatar) => avatar.dataset.avatarBackdrop);
  const badges = () => Array.from(avatars, (avatar) => avatar.dataset.hostingEngine);

  expect(avatars.map((avatar) => avatar.dataset.codingAgentAvatar)).toEqual(["claude", "codex", "agy"]);
  expect(backdrop()).toEqual([undefined, undefined, undefined]);
  expect(badges()).toEqual(["orca", "herdr", "paseo"]);

  const [, circle] = host.querySelectorAll<HTMLButtonElement>(`${row("agent-icon-backdrop")} [role="radio"]`);
  const badge = find<HTMLButtonElement>(`${row("agent-engine-badge")} [role="switch"]`);
  act(() => circle.click());
  expect(backdrop()).toEqual(["circle", "circle", "circle"]);
  expect(badges()).toEqual(["orca", "herdr", "paseo"]);

  act(() => badge.click());
  expect(backdrop()).toEqual(["circle", "circle", "circle"]);
  expect(badges()).toEqual([undefined, undefined, undefined]);
  act(() => badge.click());
  expect(badges()).toEqual(["orca", "herdr", "paseo"]);
});

it("opens the topic strip and moves the message marks independently within one chat sketch", () => {
  const chat = preview("conversation");
  const topics = find("[data-topics-shown]", chat);
  const rail = () => find("[data-message-rail]", chat).dataset.messageRail;
  const toggle = find<HTMLButtonElement>(`${row("conversation-topics-bar")} [role="switch"]`);
  const [right, left] = host.querySelectorAll<HTMLButtonElement>(`${row("nav-rail-side")} [role="radio"]`);

  expect([topics.dataset.topicsShown, rail()]).toEqual(["false", "right"]);
  act(() => toggle.click());
  expect([topics.dataset.topicsShown, rail()]).toEqual(["true", "right"]);
  act(() => left.click());
  expect([topics.dataset.topicsShown, rail()]).toEqual(["true", "left"]);
  act(() => toggle.click());
  expect([topics.dataset.topicsShown, rail()]).toEqual(["false", "left"]);
  act(() => right.click());
  expect([topics.dataset.topicsShown, rail()]).toEqual(["false", "right"]);
});

it.each([
  { name: "sidebar-icons", key: "persona.sidebar-icons", alternate: "colored", reset: () => setSidebarIconMode("monochrome") },
  { name: "phone-nav", key: PHONE_NAV_KEY, alternate: "tabs", reset: () => setPhoneNavMode("switch") },
])("selects $name by clicking the diagram or using the keyboard and follows preference updates", ({ name, key, alternate, reset }) => {
  const group = preview(name);
  const [first, second] = group.querySelectorAll<HTMLButtonElement>('[role="radio"]');
  const selection = () => [first, second].map((button) => [button.getAttribute("aria-checked"), button.tabIndex]);
  expect(selection()).toEqual([["true", 0], ["false", -1]]);

  act(() => find('[aria-hidden="true"].block', second).click());
  expect(selection()).toEqual([["false", -1], ["true", 0]]);
  expect(localStorage.getItem(key)).toBe(alternate);

  act(() => second.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowLeft", bubbles: true })));
  expect(document.activeElement).toBe(first);
  expect(selection()).toEqual([["true", 0], ["false", -1]]);
  expect(localStorage.getItem(key)).toBeNull();

  act(() => second.click());
  act(reset);
  expect(selection()).toEqual([["true", 0], ["false", -1]]);
});

function moveSlider(input: HTMLInputElement, value: number) {
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, String(value));
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

it("compares both window materials and updates only the glass sample while adjusting translucency", () => {
  const samples = preview("surface-style");
  const windows = () => [...samples.querySelectorAll<HTMLElement>("[data-material-translucency]")].map((sample) => sample.dataset.materialTranslucency);
  const [classic, glass] = host.querySelectorAll<HTMLButtonElement>(`${row("surface-style")} [role="radio"]`);
  const slider = find<HTMLInputElement>(`${row("glass-translucency")} input`);
  const controls = find(`${row("glass-translucency")} [role="group"]`);

  expect(find('[data-selected="true"]', samples).textContent).toBe(t("ui-look.surface_default"));
  expect(windows()).toEqual(["0", "75"]);
  expect(slider.disabled).toBe(false);
  expect(document.getElementById(controls.getAttribute("aria-describedby")!)?.textContent).toContain(t("ui-look.glass_translucency_inactive"));

  act(() => moveSlider(slider, 45));
  expect(windows()).toEqual(["0", "45"]);
  expect(localStorage.getItem(GLASS_TRANSLUCENCY_KEY)).toBe("45");
  expect(localStorage.getItem(SURFACE_STYLE_KEY)).toBeNull();

  act(() => glass.click());
  expect(find('[data-selected="true"]', samples).textContent).toBe(t("ui-look.surface_liquid_glass"));
  expect(controls.hasAttribute("aria-describedby")).toBe(false);
  act(() => moveSlider(slider, 95));
  expect(windows()).toEqual(["0", "95"]);

  act(() => classic.click());
  expect(find('[data-selected="true"]', samples).textContent).toBe(t("ui-look.surface_default"));
  expect(slider.value).toBe("95");
});

it("draws all five task panel heights and highlights the choice made with the keyboard", () => {
  const samples = preview("tray-height");
  const panels = [...samples.querySelectorAll<HTMLElement>("[data-preview-tray-height]")];
  expect(panels.map((panel) => panel.style.height)).toEqual(["50%", "60%", "70%", "80%", "90%"]);
  expect(find('[data-selected="true"]', samples).textContent).toBe("70%");

  const active = find<HTMLButtonElement>(`${row("tray-height")} [aria-checked="true"]`);
  act(() => active.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowRight", bubbles: true })));

  expect(document.activeElement?.textContent).toBe("80%");
  expect(find('[data-selected="true"]', samples).textContent).toBe("80%");
  expect(localStorage.getItem(TRAY_HEIGHT_KEY)).toBe("80");
});

it("explains the sidebar quota prerequisite while keeping the alert level editable", () => {
  const [off, whenLow, always] = host.querySelectorAll<HTMLButtonElement>(`${row("sidebar-usage")} [role="radio"]`);
  const slider = find<HTMLInputElement>(`${row("sidebar-usage-alert")} input`);
  const controls = find(`${row("sidebar-usage-alert")} [role="group"]`);
  expect(controls.hasAttribute("aria-describedby")).toBe(false);

  act(() => off.click());
  const reason = document.getElementById(controls.getAttribute("aria-describedby")!);
  expect(reason?.textContent).toContain(t("ui-look.sidebar_usage_alert_inactive"));
  expect(reason?.closest("[data-row-hint]")?.hasAttribute("data-compact-hint")).toBe(false);
  expect(controls.style.getPropertyValue("--accent")).toBe("var(--ink-3)");
  expect(slider.disabled).toBe(false);

  act(() => moveSlider(slider, 35));
  expect(localStorage.getItem(SIDEBAR_USAGE_ALERT_KEY)).toBe("35");
  expect(slider.getAttribute("aria-valuetext")).toBe(t("ui-look.sidebar_usage_alert_value", { percent: 35 }));

  act(() => whenLow.click());
  expect(slider.value).toBe("35");
  expect(controls.hasAttribute("aria-describedby")).toBe(false);
  expect(controls.style.getPropertyValue("--accent")).toBe("");

  act(() => off.click());
  act(() => always.click());
  expect(slider.value).toBe("35");
  expect(controls.hasAttribute("aria-describedby")).toBe(false);
});

it("sets both chat widths from the Appearance rows and moves their shared sketch", () => {
  const [focus, comfort, wide] = host.querySelectorAll<HTMLButtonElement>(`${row("chat-width")} [role="radio"]`);
  const [match, wider] = host.querySelectorAll<HTMLButtonElement>(`${row("chat-composer-width")} [role="radio"]`);
  const bar = (part: "stream" | "composer") => Number.parseFloat(preview("chat-width").querySelector<HTMLElement>(`[data-preview-chat-${part}]`)!.style.width);
  expect([comfort.getAttribute("aria-checked"), match.getAttribute("aria-checked")]).toEqual(["true", "true"]);
  expect([bar("stream"), bar("composer")]).toEqual([71.9, 71.9]);
  act(() => wider.click());
  expect(localStorage.getItem(CHAT_COMPOSER_WIDTH_KEY)).toBe("wide");
  expect(document.documentElement.dataset.chatComposer).toBe("wide");
  expect([bar("stream"), bar("composer")]).toEqual([71.9, 77.12]);
  act(() => wide.click());
  expect(localStorage.getItem(CHAT_WIDTH_KEY)).toBe("wide");
  expect(document.documentElement.dataset.chatWidth).toBe("wide");
  expect([bar("stream"), bar("composer")]).toEqual([94.77, 100]);
  act(() => focus.click());
  expect(localStorage.getItem(CHAT_WIDTH_KEY)).toBe("focus");
  expect([bar("stream"), bar("composer")]).toEqual([62.09, 67.32]);
  act(() => comfort.click());
  expect(localStorage.getItem(CHAT_WIDTH_KEY)).toBeNull();
  expect(document.documentElement.dataset.chatWidth).toBeUndefined();
  act(() => match.click());
  expect(localStorage.getItem(CHAT_COMPOSER_WIDTH_KEY)).toBeNull();
  expect(document.documentElement.dataset.chatComposer).toBeUndefined();
  expect([bar("stream"), bar("composer")]).toEqual([71.9, 71.9]);
});

it("keeps the appearance hints readable even in the compact Settings shell", () => {
  const hints = [
    ["tray-height", "tray_height_hint"],
    ["chat-width", "chat_width_hint"],
    ["chat-composer-width", "chat_composer_hint"],
    ["agent-icon-backdrop", "agent_icon_backdrop_hint"],
    ["agent-engine-badge", "agent_engine_badge_hint"],
    ["sidebar-icons", "sidebar_icons_hint"],
    ["phone-nav", "phone_nav_hint"],
    ["conversation-topics-bar", "conversation_topics_bar_hint"],
    ["nav-rail-side", "nav_rail_side_hint"],
  ];
  for (const [anchor, key] of hints) {
    const hint = find(`${row(anchor)} [data-row-hint]`);
    expect(hint.textContent).toBe(t(`ui-look.${key}`));
    expect(hint.hasAttribute("data-compact-hint"), anchor).toBe(false);
    expect(hint.classList.contains("truncate"), anchor).toBe(false);
  }
});

it("puts Show in sidebar & More right after Sidebar pages", () => {
  const groups = [...host.querySelectorAll<HTMLElement>("[data-settings-group]")].map((g) => g.dataset.settingsGroup);
  expect(groups).toContain("sidebar-visibility");
  expect(groups[groups.indexOf("sidebar-pages") + 1]).toBe("sidebar-visibility");
  expect(find('[data-settings-group="sidebar-visibility"] [data-group-title]').textContent).toBe(t("sidebar-display.nav_header"));
});

it("lets the 3-way appearance theme row wrap cleanly on narrow viewports and large text", () => {
  const themeRow = find(row("theme"));
  expect(themeRow.className).toContain("flex-wrap");
  const segmentedBtns = host.querySelectorAll<HTMLButtonElement>(`${row("text-size")} [role="radio"]`);
  expect(segmentedBtns.length).toBeGreaterThan(0);
  for (const btn of segmentedBtns) {
    expect(btn.className).toContain("min-h-7");
  }
});
