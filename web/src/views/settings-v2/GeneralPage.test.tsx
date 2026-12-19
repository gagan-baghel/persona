// @vitest-environment jsdom
// Settings v2 GeneralPage consolidation, 1:1 SSOT right-rail TOC, real read/write controls,
// and cross-domain boundary checks (#23352 PR 3).
import { act, Suspense } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

const mediaState = vi.hoisted(() => ({ phone: false, reduced: false }));
vi.hoisted(() => {
  window.matchMedia = ((query: string) => ({
    get matches() {
      if (query === "(prefers-reduced-motion: reduce)") return mediaState.reduced;
      if (query.includes("max-width")) return mediaState.phone;
      return false;
    },
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

import { initI18n } from "../../i18n";
import { loadPages } from "../../lib/lazy-page";
import { defaultReplyMode } from "../../lib/reply-translation-mode";
import { writeSettingsScrollMode } from "../../lib/settings/scroll-mode";
import { getTranslatePrefs } from "../../lib/translate";
import { SettingsV2Shell } from "./SettingsV2Shell";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let appShell: HTMLDivElement;
let root: Root;

const json = (body: unknown) =>
  new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } });

const flush = async (times = 8) => {
  for (let i = 0; i < times; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

function installMockObservers(scrollerWidth = 1052) {
  class FakeResizeObserver {
    private cb: ResizeObserverCallback;
    constructor(cb: ResizeObserverCallback) {
      this.cb = cb;
    }
    observe(target: Element) {
      Object.defineProperty(target, "clientWidth", { configurable: true, value: scrollerWidth });
      this.cb(
        [{ contentRect: { width: scrollerWidth } } as ResizeObserverEntry],
        {} as ResizeObserver,
      );
    }
    unobserve() {}
    disconnect() {}
  }

  class FakeIntersectionObserver {
    observe() {}
    unobserve() {}
    disconnect() {}
  }

  vi.stubGlobal("ResizeObserver", FakeResizeObserver);
  vi.stubGlobal("IntersectionObserver", FakeIntersectionObserver);
}

beforeAll(async () => {
  await loadPages();
});

beforeEach(async () => {
  mediaState.phone = false;
  mediaState.reduced = false;
  localStorage.clear();
  writeSettingsScrollMode(false);
  await initI18n("en");
  installMockObservers(1052);
  vi.stubGlobal(
    "fetch",
    vi.fn((input: RequestInfo | URL) => {
      const url = typeof input === "string" ? input : input.toString();
      if (url.includes("/settings/account-language")) {
        return Promise.resolve(json({ locale: "en", configured: true }));
      }
      if (url.includes("/model-config/purposes/translate")) {
        return Promise.resolve(
          json({
            purpose: { id: "translate", effective: { provider: "openai", model: "gpt-4o-mini" } },
            providers: [{ id: "openai", name: "OpenAI" }],
          }),
        );
      }
      return Promise.resolve(json({}));
    }),
  );

  appShell = document.createElement("div");
  appShell.setAttribute("data-app-shell", "");
  host = document.createElement("div");
  appShell.append(host);
  document.body.append(appShell);
  root = createRoot(host);
});

afterEach(async () => {
  act(() => root.unmount());
  appShell.remove();
  delete (window as { personaDesktop?: unknown }).personaDesktop;
  localStorage.clear();
  writeSettingsScrollMode(false);
  history.replaceState(null, "", "/settings");
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  await initI18n("zh-Hans");
});

async function revealGroup(anchor: string) {
  const group = host.querySelector<HTMLElement>(`[data-settings-group="${anchor}"]`)!;
  const toggle = group.querySelector<HTMLButtonElement>('[data-group-title] button[aria-expanded]')!;
  expect(toggle).not.toBeNull();
  if (toggle.getAttribute("aria-expanded") === "false") {
    await act(async () => toggle.click());
    await flush();
  }
}

async function searchAndPick(query: string, title: string) {
  const input = host.querySelector<HTMLInputElement>("[data-settings-search-input]")!;
  const nativeSetter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  await act(async () => {
    nativeSetter.call(input, query);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await flush();
  const results = [...host.querySelectorAll<HTMLButtonElement>(".sv2-search-result")];
  const result = results.find((button) => button.textContent?.includes(title));
  expect(result, title).not.toBeUndefined();
  await act(async () => result!.click());
  await flush();
}

describe("Settings v2 GeneralPage", () => {
  it("consolidates General into 4 titled cards with 1:1 right-rail TOC, zero footers, and zero cross-domain clutter", async () => {
    history.replaceState(null, "", "/settings?tab=general");
    await act(async () => {
      root.render(
        <Suspense fallback={null}>
          <SettingsV2Shell onToggleSidebar={() => {}} />
        </Suspense>,
      );
    });
    await flush();

    // Exactly 4 top-level titled cards, zero untitled cards, zero outer footers.
    const groups = [...host.querySelectorAll<HTMLElement>("[data-group]")];
    expect(groups).toHaveLength(4);
    const titles = groups.map((g) => g.querySelector("[data-group-title]")?.textContent?.trim());
    expect(titles).toEqual(["Language", "Translation", "Start & Main Chat", "About Persona"]);
    expect(host.querySelectorAll("[data-group-footer]")).toHaveLength(0);

    // SSOT right-rail TOC matches the 4 cards 1:1.
    const rail = host.querySelector('[data-settings-toc="rail"]');
    expect(rail).not.toBeNull();
    const tocItems = [...rail!.querySelectorAll("button")].map((b) => b.textContent?.trim());
    expect(tocItems).toEqual(titles);

    const hints = [...host.querySelectorAll<HTMLElement>("[data-row-hint]")];
    expect(hints.length).toBeGreaterThanOrEqual(6);
    expect(hints.every((hint) => hint.classList.contains("whitespace-normal") && !hint.hasAttribute("data-compact-hint"))).toBe(true);

    // Cross-domain sections (Approvals, Hub list, This browser, Agent preferences) are absent from General.
    expect(host.querySelector('[data-settings-group="outward-confirmation"]')).toBeNull();
    expect(host.querySelector('[data-settings-group="agent-preferences"]')).toBeNull();
    expect(host.querySelector('[data-settings-group="hubs"]')).toBeNull();
    expect(host.querySelector('[data-settings-group="this-browser"]')).toBeNull();

    // About Persona links to the repository and renders Developing Persona toggle.
    const repoLink = host.querySelector<HTMLAnchorElement>('a[href="https://github.com/nwverse/persona"]');
    expect(repoLink).not.toBeNull();
    expect(host.querySelector('[data-settings-row="developing-persona"]')).not.toBeNull();
  });

  it("folds low-frequency cards by default while language stays direct and expanded controls still write", async () => {
    history.replaceState(null, "", "/settings?tab=general");
    await act(async () => {
      root.render(
        <Suspense fallback={null}>
          <SettingsV2Shell onToggleSidebar={() => {}} />
        </Suspense>,
      );
    });
    await flush();

    const language = host.querySelector<HTMLElement>('[data-settings-group="general-basics"]')!;
    expect(language.querySelector("[aria-expanded]")).toBeNull();
    expect(language.querySelector("select")!.closest("[inert]")).toBeNull();

    for (const anchor of ["settings-translation", "start-page", "about-persona"]) {
      const group = host.querySelector<HTMLElement>(`[data-settings-group="${anchor}"]`)!;
      const toggle = group.querySelector<HTMLButtonElement>('[data-group-title] button[aria-expanded]');
      expect(toggle, anchor).not.toBeNull();
      expect(toggle!.getAttribute("aria-expanded"), anchor).toBe("false");
      expect(group.querySelector("[data-settings-row]")!.closest("[inert]"), anchor).not.toBeNull();
    }

    const translation = host.querySelector<HTMLElement>('[data-settings-group="settings-translation"]')!;
    const toggle = translation.querySelector<HTMLButtonElement>('[data-group-title] button[aria-expanded]')!;
    await act(async () => toggle.click());
    await flush();
    expect(toggle.getAttribute("aria-expanded")).toBe("true");

    const autoSwitch = translation.querySelector<HTMLButtonElement>('[data-settings-row="translate-auto"] [role="switch"]')!;
    expect(autoSwitch.closest("[inert]")).toBeNull();
    expect(autoSwitch.getAttribute("aria-checked")).toBe("false");
    await act(async () => autoSwitch.click());
    expect(autoSwitch.getAttribute("aria-checked")).toBe("true");
    expect(getTranslatePrefs().enabled).toBe(true);
    await act(async () => autoSwitch.click());
    expect(autoSwitch.getAttribute("aria-checked")).toBe("false");
    expect(getTranslatePrefs().enabled).toBe(false);
  });

  it("opens a folded card automatically for a row deep link", async () => {
    history.replaceState(null, "", "/settings?tab=general#reply-motion");
    await act(async () => {
      root.render(
        <Suspense fallback={null}>
          <SettingsV2Shell onToggleSidebar={() => {}} />
        </Suspense>,
      );
    });
    await flush();

    const group = host.querySelector<HTMLElement>('[data-settings-group="start-page"]')!;
    const toggle = group.querySelector<HTMLButtonElement>('[data-group-title] button[aria-expanded]');
    expect(toggle).not.toBeNull();
    expect(toggle!.getAttribute("aria-expanded")).toBe("true");
    expect(group.querySelector('[data-settings-row="reply-motion"]')!.closest("[inert]")).toBeNull();
  });

  it("expands a folded group from the right-rail TOC", async () => {
    history.replaceState(null, "", "/settings?tab=general");
    await act(async () => {
      root.render(
        <Suspense fallback={null}>
          <SettingsV2Shell onToggleSidebar={() => {}} />
        </Suspense>,
      );
    });
    await flush();

    const button = [...host.querySelectorAll<HTMLButtonElement>('[data-settings-toc="rail"] button')]
      .find((item) => item.textContent?.trim() === "Translation")!;
    await act(async () => button.click());
    await flush();

    const group = host.querySelector<HTMLElement>('[data-settings-group="settings-translation"]')!;
    expect(group.querySelector('[data-group-title] button[aria-expanded]')!.getAttribute("aria-expanded")).toBe("true");
    expect(group.querySelector('[data-settings-row="translate-auto"]')!.closest("[inert]")).toBeNull();
  });

  it("expands a folded group from a settings search result", async () => {
    history.replaceState(null, "", "/settings?tab=general");
    await act(async () => {
      root.render(
        <Suspense fallback={null}>
          <SettingsV2Shell onToggleSidebar={() => {}} />
        </Suspense>,
      );
    });
    await flush();

    await searchAndPick("自动翻译", "自动翻译");

    expect(location.hash).toBe("#translate-auto");
    const group = host.querySelector<HTMLElement>('[data-settings-group="settings-translation"]')!;
    expect(group.querySelector('[data-group-title] button[aria-expanded]')!.getAttribute("aria-expanded")).toBe("true");
    expect(group.querySelector('[data-settings-row="translate-auto"]')!.closest("[inert]")).toBeNull();
  });

  it("keeps folded navigation working with Modified and Scroll all", async () => {
    localStorage.setItem("persona.startPage", "inbox");
    history.replaceState(null, "", "/settings?tab=general");
    await act(async () => {
      root.render(
        <Suspense fallback={null}>
          <SettingsV2Shell onToggleSidebar={() => {}} />
        </Suspense>,
      );
    });
    await flush();

    const modified = host.querySelector<HTMLButtonElement>("[data-settings-modified-filter]")!;
    await act(async () => modified.click());
    await flush();
    expect(modified.getAttribute("aria-pressed")).toBe("true");
    expect(host.querySelector('[data-settings-v2-tab="general"]')).not.toBeNull();

    const tocButton = [...host.querySelectorAll<HTMLButtonElement>('[data-settings-toc="rail"] button')]
      .find((item) => item.textContent?.trim() === "Translation")!;
    await act(async () => tocButton.click());
    await flush();
    expect(host.querySelector('[data-settings-group="settings-translation"] [data-group-title] button[aria-expanded]')!.getAttribute("aria-expanded")).toBe("true");

    await act(async () => host.querySelector<HTMLButtonElement>("[data-settings-scroll-mode-toggle]")!.click());
    await act(async () => vi.dynamicImportSettled());
    await flush();
    expect(host.querySelector("[data-settings-v2-stream]")).not.toBeNull();
    expect(host.querySelector('[data-settings-v2-stream-section="general"]')?.getAttribute("data-settings-v2-mounted")).toBe("true");

    let toggle = host.querySelector<HTMLButtonElement>('[data-settings-group="settings-translation"] [data-group-title] button[aria-expanded]')!;
    if (toggle.getAttribute("aria-expanded") === "true") {
      await act(async () => toggle.click());
      await flush();
    }
    await searchAndPick("自动翻译", "自动翻译");

    toggle = host.querySelector<HTMLButtonElement>('[data-settings-group="settings-translation"] [data-group-title] button[aria-expanded]')!;
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    expect(host.querySelector('[data-settings-row="translate-auto"]')!.closest("[inert]")).toBeNull();
    expect(modified.getAttribute("aria-pressed")).toBe("true");
  });

  it("keeps Translation in one card when Auto-translate turns on and persists real controls", async () => {
    history.replaceState(null, "", "/settings?tab=general");
    await act(async () => {
      root.render(
        <Suspense fallback={null}>
          <SettingsV2Shell onToggleSidebar={() => {}} />
        </Suspense>,
      );
    });
    await flush();
    await revealGroup("settings-translation");

    // Turn on Auto-translate: target language and mail toggle appear inside the same Translation card.
    const autoSwitch = host.querySelector<HTMLButtonElement>(
      '[data-settings-row="translate-auto"] [role="switch"]',
    )!;
    expect(autoSwitch.getAttribute("aria-checked")).toBe("false");
    expect(host.querySelector('[data-settings-row="translate-target"]')).toBeNull();

    await act(async () => autoSwitch.click());
    await flush();

    expect(autoSwitch.getAttribute("aria-checked")).toBe("true");
    expect(host.querySelector('[data-settings-row="translate-target"]')).not.toBeNull();
    expect(host.querySelector('[data-settings-row="translate-mail"]')).not.toBeNull();
    // Still strictly 4 cards (zero fragmented sub-cards).
    expect(host.querySelectorAll("[data-group]")).toHaveLength(4);

    // Change target language and reply display mode.
    const targetSelect = host.querySelector<HTMLSelectElement>(
      '[data-settings-row="translate-target"] select',
    )!;
    await act(async () => {
      targetSelect.value = "ja";
      targetSelect.dispatchEvent(new Event("change", { bubbles: true }));
    });
    expect(getTranslatePrefs().target).toBe("ja");

    const replySelect = host.querySelector<HTMLSelectElement>(
      '[data-settings-row="translate-reply-display"] select',
    )!;
    await act(async () => {
      replySelect.value = "translation";
      replySelect.dispatchEvent(new Event("change", { bubbles: true }));
    });
    expect(defaultReplyMode()).toBe("translation");

    // Toggle main chat controls and verify persistence.
    await revealGroup("start-page");
    const starredSwitch = host.querySelector<HTMLButtonElement>(
      '[data-settings-row="starred-messages"] [role="switch"]',
    )!;
    await act(async () => starredSwitch.click());
    expect(starredSwitch.getAttribute("aria-checked")).toBe("true");

    const returnSelect = host.querySelector<HTMLSelectElement>(
      '[data-settings-row="main-chat-return-position"] select',
    )!;
    await act(async () => {
      returnSelect.value = "restore";
      returnSelect.dispatchEvent(new Event("change", { bubbles: true }));
    });
    expect(returnSelect.value).toBe("restore");

    // Clicking Translation model navigates to Models › uses › translate.
    const modelRow = host.querySelector<HTMLButtonElement>('[data-settings-row="translate-model"]')!;
    await act(async () => modelRow.click());
    await flush();
    expect(location.search).toContain("tab=models");
    expect(location.search).toContain("purpose=translate");
  });

  it("includes Desktop app local options inside About Persona when running in Persona Desktop", async () => {
    const openLocalSettings = vi.fn();
    (window as { personaDesktop?: unknown }).personaDesktop = { openLocalSettings };

    history.replaceState(null, "", "/settings?tab=general");
    await act(async () => {
      root.render(
        <Suspense fallback={null}>
          <SettingsV2Shell onToggleSidebar={() => {}} />
        </Suspense>,
      );
    });
    await flush();

    // Still 4 titled cards — Desktop options lives cleanly inside About Persona.
    expect(host.querySelectorAll("[data-group]")).toHaveLength(4);
    await revealGroup("about-persona");
    const desktopBtn = host.querySelector<HTMLButtonElement>('[data-settings-row="desktop-options"]')!;
    expect(desktopBtn).not.toBeNull();
    await act(async () => desktopBtn.click());
    expect(openLocalSettings).toHaveBeenCalledOnce();
  });
});
