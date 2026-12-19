// @vitest-environment jsdom
// Settings › Appearance › Chat width + Message box width: the three reading widths, the match/wide message-box choice,
// their shared live sketch, and the choices kept for this browser (ui/look.ts, styles.css).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it } from "vitest";
import { t } from "../../i18n";
import { CHAT_COMPOSER_WIDTH_KEY, CHAT_WIDTH_KEY } from "../../ui/look";
import { ChatWidthRows } from "./LookSettings";
import { CompactRowHints } from "./SettingsParts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const row = (anchor: string) => host.querySelector<HTMLElement>(`[data-settings-row="${anchor}"]`)!;
const radios = (anchor: string) => [...row(anchor).querySelectorAll<HTMLButtonElement>('[role="radio"]')];
const preview = () => host.querySelector<HTMLElement>('[data-appearance-preview="chat-width"]')!;
const bar = (part: "stream" | "composer") => Number.parseFloat(preview().querySelector<HTMLElement>(`[data-preview-chat-${part}]`)!.style.width);

beforeEach(async () => {
  localStorage.clear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  await act(async () => {
    root.render(
      <CompactRowHints.Provider value={true}>
        <ChatWidthRows />
      </CompactRowHints.Provider>,
    );
  });
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  localStorage.clear();
});

it("offers the three reading widths and the two message-box widths, with both defaults chosen", () => {
  expect(radios("chat-width").map((button) => button.textContent)).toEqual([
    t("ui-look.chat_width_focus"), t("ui-look.chat_width_comfort"), t("ui-look.chat_width_wide"),
  ]);
  expect(radios("chat-width").map((button) => button.getAttribute("aria-checked"))).toEqual(["false", "true", "false"]);
  expect(radios("chat-composer-width").map((button) => button.textContent)).toEqual([
    t("ui-look.chat_composer_match"), t("ui-look.chat_composer_wide"),
  ]);
  expect(radios("chat-composer-width").map((button) => button.getAttribute("aria-checked"))).toEqual(["true", "false"]);
  expect(localStorage.getItem(CHAT_WIDTH_KEY)).toBeNull();
  expect(localStorage.getItem(CHAT_COMPOSER_WIDTH_KEY)).toBeNull();
  for (const [anchor, key] of [["chat-width", "chat_width_hint"], ["chat-composer-width", "chat_composer_hint"]]) {
    const hint = row(anchor).querySelector<HTMLElement>("[data-row-hint]")!;
    expect(hint.textContent).toBe(t(`ui-look.${key}`));
    expect(hint.classList.contains("truncate")).toBe(false);
  }
});

it("draws equal columns in match and a 64 px overhang in wider, following both choices at once", async () => {
  // Comfort + match: 880 / 1224 (the widest message box) gives equal bars.
  expect([bar("stream"), bar("composer")]).toEqual([71.9, 71.9]);
  const [focus, , wide] = radios("chat-width");
  const [, wider] = radios("chat-composer-width");
  await act(async () => wider.click());
  expect(localStorage.getItem(CHAT_COMPOSER_WIDTH_KEY)).toBe("wide");
  expect(document.documentElement.dataset.chatComposer).toBe("wide");
  // Comfort + wider: 880 / 944 of 1224.
  expect([bar("stream"), bar("composer")]).toEqual([71.9, 77.12]);
  await act(async () => wide.click());
  expect(localStorage.getItem(CHAT_WIDTH_KEY)).toBe("wide");
  expect(document.documentElement.dataset.chatWidth).toBe("wide");
  // Wide + wider: 1160 / 1224; the transcript still ends short of the message box.
  expect([bar("stream"), bar("composer")]).toEqual([94.77, 100]);
  await act(async () => focus.click());
  // Focus + wider: 760 / 824 of 1224.
  expect([bar("stream"), bar("composer")]).toEqual([62.09, 67.32]);
  const [match] = radios("chat-composer-width");
  await act(async () => match.click());
  expect(localStorage.getItem(CHAT_COMPOSER_WIDTH_KEY)).toBeNull();
  expect(document.documentElement.dataset.chatComposer).toBeUndefined();
  // Focus + match: equal bars.
  expect([bar("stream"), bar("composer")]).toEqual([62.09, 62.09]);
});
