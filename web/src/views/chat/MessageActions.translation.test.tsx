// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const request = vi.hoisted(() => vi.fn());
const media = vi.hoisted(() => ({ touch: false }));
vi.mock("../../lib/api", async (original) => ({ ...await original<typeof import("../../lib/api")>(), api: request }));
vi.mock("../../ui/media-query", async (original) => ({
  ...await original<typeof import("../../ui/media-query")>(),
  useMedia: () => media.touch,
  isNoHover: () => media.touch,
}));

import { initI18n, t } from "../../i18n";
import { ApiError, setToken } from "../../lib/api";
import { LinkManager } from "../../lib/manager-choice";
import { ChatActionsContext, type ChatActions } from "./chat-actions";
import { MessageActions } from "../shell/chat/MessageActions";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
let owner = 0;
beforeEach(async () => {
  await initI18n("zh-Hans");
  setToken(`test-message-actions-${++owner}`);
  request.mockReset().mockResolvedValue({ text: "Translated **reply**" });
  media.touch = false;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

async function settle(operation: () => void | Promise<void>) {
  await act(async () => {
    await operation();
    await vi.dynamicImportSettled();
  });
}

async function draw({ assistant = true, text = "Original reply", isUser = false, bar = true, textLang = undefined as string | undefined } = {}) {
  const actions: ChatActions = { assistant, draftKey: "m/s", canCompose: true, speaker: "Persona", title: "Chat", images: () => [] };
  await settle(async () => {
    root.render(
      <LinkManager.Provider value="chosen-assistant">
        <ChatActionsContext.Provider value={actions}>
          <MessageActions text={text} bar={bar} isUser={isUser} itemId="reply#0" textLang={textLang}><p data-original>{text}</p></MessageActions>
        </ChatActionsContext.Provider>
      </LinkManager.Provider>,
    );
  });
  await settle(async () => { await vi.dynamicImportSettled(); });
}

function translationButton(): HTMLButtonElement {
  const area = host.querySelector(media.touch ? "[data-reply-touch-bar]" : "[data-reply-bar]");
  const button = area?.querySelector<HTMLButtonElement>('[data-testid="reply-translate"]');
  expect(button).toBeTruthy();
  return button!;
}

describe("one-click reply translation", () => {
  it.each([true, false])("appears in the action row (main chat=%s), targets UI language and toggles without spending twice", async (assistant) => {
    await draw({ assistant });
    expect(request).not.toHaveBeenCalled();
    expect(translationButton().getAttribute("aria-label")).toBe(t("chat-messageactions.translate"));
    await settle(async () => translationButton().click());
    expect(request).toHaveBeenCalledExactlyOnceWith("/translate/message", expect.objectContaining({
      json: { text: "Original reply", target: "zh-Hans", stream: true },
      headers: { "X-Persona-Manager": "chosen-assistant" },
    }));
    expect(host.querySelector("[data-reply-translation] strong")?.textContent).toBe("reply");
    expect(host.querySelector('[data-reply-translation="zh-Hans"][data-items="reply#0"]')).not.toBeNull();
    expect(host.querySelector("[data-original]")).toBeNull();
    expect(translationButton().getAttribute("aria-label")).toBe(t("chat-messageactions.show_original"));
    await settle(async () => translationButton().click());
    expect(host.querySelector("[data-original]")?.textContent).toBe("Original reply");
    await settle(async () => translationButton().click());
    expect(host.querySelector("[data-reply-translation]")).not.toBeNull();
    expect(request).toHaveBeenCalledTimes(1);
  });

  it("has the same translation action in the phone's touch row", async () => {
    media.touch = true;
    await draw();
    expect(translationButton().className).toContain("touch-hit");
    await settle(async () => translationButton().click());
    expect(host.querySelector("[data-reply-translation]")).not.toBeNull();
    expect(request).toHaveBeenCalledTimes(1);
  });

  it("disables the action during its request and ignores a result for replaced source text", async () => {
    let resolve!: (value: { text: string }) => void;
    request.mockReturnValue(new Promise((done) => { resolve = done; }));
    await draw();
    await settle(async () => { translationButton().click(); translationButton().click(); });
    expect(translationButton().disabled).toBe(true);
    expect(request).toHaveBeenCalledTimes(1);
    await draw({ text: "A different reply" });
    await settle(async () => resolve({ text: "Stale translation" }));
    expect(host.querySelector("[data-original]")?.textContent).toBe("A different reply");
    expect(host.querySelector("[data-reply-translation]")).toBeNull();
  });

  it("keeps the original on failure and retries only when explicitly clicked", async () => {
    request.mockRejectedValueOnce(new Error("Translation service unavailable"));
    await draw();
    await settle(async () => translationButton().click());
    expect(host.querySelector("[role=alert]")?.textContent).toContain("Translation service unavailable");
    expect(host.querySelector("[data-original]")).not.toBeNull();
    await settle(async () => translationButton().click());
    expect(host.querySelector("[role=alert]")).toBeNull();
    expect(host.querySelector("[data-reply-translation]")).not.toBeNull();
    expect(request).toHaveBeenCalledTimes(2);
  });

  // The hub's translation model is busy for a moment (429 model_busy, #20110): its words while the button waits for
  // Retry-After, then one more request; an error only when that fails too, and none of it for a long wait.
  const busyWords = "翻译模型正忙，几秒后再试。";
  const busy = (seconds: number) =>
    new ApiError(429, busyWords, { code: "model_busy", error: busyWords }, true, undefined, "/translate/message", seconds);

  it("shows the hub's words while the model is busy and asks once more after Retry-After", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    try {
      request.mockRejectedValueOnce(busy(2));
      await draw();
      await settle(async () => translationButton().click());
      expect(host.querySelector("[role=status]")?.textContent).toBe(busyWords);
      expect(host.querySelector("[role=alert]")).toBeNull();
      expect(translationButton().disabled).toBe(true);
      await settle(async () => { vi.advanceTimersByTime(1999); });
      expect(request).toHaveBeenCalledTimes(1);
      await settle(async () => { vi.advanceTimersByTime(1); });
      expect(request).toHaveBeenCalledTimes(2);
      expect(host.querySelector("[data-reply-translation]")).not.toBeNull();
      expect(host.querySelector("[role=status]")).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it("shows an error when the model is still busy after the one more request", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    try {
      request.mockRejectedValueOnce(busy(1)).mockRejectedValueOnce(busy(1));
      await draw();
      await settle(async () => translationButton().click());
      await settle(async () => { vi.advanceTimersByTime(1000); });
      expect(host.querySelector("[role=alert]")?.textContent).toBe(busyWords);
      expect(host.querySelector("[role=status]")).toBeNull();
      expect(host.querySelector("[data-original]")).not.toBeNull();
      expect(translationButton().disabled).toBe(false);
      await settle(async () => { vi.advanceTimersByTime(60_000); });
      expect(request).toHaveBeenCalledTimes(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it("does not wait out a long busy pause", async () => {
    request.mockRejectedValueOnce(busy(120));
    await draw();
    await settle(async () => translationButton().click());
    expect(host.querySelector("[role=alert]")?.textContent).toBe(busyWords);
    expect(translationButton().disabled).toBe(false);
    expect(request).toHaveBeenCalledTimes(1);
  });

  it("never offers a paid action on user messages or streaming/narration rows", async () => {
    await draw({ isUser: true, bar: false });
    expect(host.querySelector("button[aria-pressed]")).toBeNull();
    await draw({ isUser: false, bar: false });
    expect(host.querySelector("button[aria-pressed]")).toBeNull();
    expect(request).not.toHaveBeenCalled();
  });

  it.each(["en", "ja"])("uses the actual %s interface language, not translation preferences", async (language) => {
    await initI18n(language);
    await draw();
    await settle(async () => translationButton().click());
    expect(request.mock.calls[0][1].json.target).toBe(language);
  });
});

// #21695: the hub tells each reply's language (Item.text_lang); one already in the interface language has Translate in
// its menus instead of a button under it, and the button comes back while the translation runs or shows.
describe("a reply already in the interface language", () => {
  const menuItem = (label: string) => [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((item) => item.textContent?.trim() === label);
  const openMore = async (selector: string) => {
    await settle(async () => {
      host.querySelector(selector)!.querySelector<HTMLButtonElement>('button[aria-haspopup="menu"]')!.click();
      await import("../shell/chat/ReplyBar");
    });
  };

  it.each([false, true])("has no button, Translate in the ⋯ menu, and the button back once translating (touch=%s)", async (touch) => {
    media.touch = touch;
    await draw({ text: "中文回复", textLang: "zh" });
    expect(host.querySelector("button[aria-pressed]")).toBeNull();
    await openMore(touch ? "[data-reply-touch-bar]" : "[data-reply-bar]");
    const item = menuItem(t("chat-messageactions.translate"));
    expect(item).toBeTruthy();
    await settle(async () => item!.click());
    expect(request).toHaveBeenCalledExactlyOnceWith("/translate/message", expect.objectContaining({ json: { text: "中文回复", target: "zh-Hans", stream: true } }));
    expect(translationButton().getAttribute("aria-pressed")).toBe("true");
    await settle(async () => translationButton().click()); // back to the original: the button goes again
    expect(host.querySelector("button[aria-pressed]")).toBeNull();
    expect(request).toHaveBeenCalledTimes(1);
  });

  it("has Translate in the right-click menu too", async () => {
    await draw({ text: "中文回复", textLang: "zh" });
    await settle(async () => {
      host.querySelector("[data-original]")!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 20, clientY: 20 }));
      await import("../shell/chat/ReplyBar");
    });
    expect(menuItem(t("chat-messageactions.translate"))).toBeTruthy();
  });

  it.each([["en", undefined], ["ja", undefined], ["en", "zh"], ["zh-Hans", "en"], ["zh-Hans", "ja"]] as const)(
    "keeps the button in %s for a reply in %s, and no Translate in the menu", async (language, textLang) => {
      await initI18n(language);
      await draw({ textLang });
      expect(translationButton()).toBeTruthy();
      await openMore("[data-reply-bar]");
      expect(menuItem(t("chat-messageactions.translate"))).toBeUndefined();
    });
});
