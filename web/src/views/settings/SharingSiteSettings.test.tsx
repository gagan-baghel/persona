// @vitest-environment jsdom
// Settings › Hub › Sharing links (#26515, #26752): default hub address, optional separate address with revert,
// private-network explanation + one-click reverse-proxy fix, and explicit disabled button explanations.
import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { setToken } from "../../lib/api";
import type { SharingSite } from "../../sharing/types";
import { SharingSiteSettings } from "./SharingSiteSettings";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const jsonResponse = (data: unknown, status = 200) =>
  new Response(JSON.stringify(data), { status, headers: { "Content-Type": "application/json" } });

async function flush() {
  for (let i = 0; i < 10; i++) await act(async () => { await Promise.resolve(); });
}

function mockSiteAPI(initial: SharingSite) {
  let site: SharingSite = { ...initial };
  const puts: Array<{ origin: string }> = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    if (!url.endsWith("/sharing/site")) return jsonResponse({ code: "not_found" }, 404);
    if (method === "PUT") {
      const body = JSON.parse(String(init?.body ?? "{}")) as { origin: string };
      puts.push(body);
      const nextOrigin = (body.origin || "").trim();
      if (nextOrigin.includes("localhost") || nextOrigin.includes(".local")) {
        return jsonResponse({ code: "site_private_address", error: "private" }, 400);
      }
      if (!nextOrigin) {
        const def = site.default_origin ?? "";
        site = { ...site, origin: def, source: def ? "default" : "", ready: Boolean(def), private_network: !def };
      } else {
        site = { ...site, origin: nextOrigin, source: "settings", ready: true, private_network: false };
      }
    }
    return jsonResponse(site);
  });
  vi.stubGlobal("fetch", fetch);
  return { fetch, puts };
}

async function renderSettings() {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  await act(async () => root.render(createElement(SharingSiteSettings)));
  await flush();
  return {
    host,
    cleanup: async () => {
      await act(async () => root.unmount());
      host.remove();
    },
  };
}

beforeEach(() => setToken("synthetic-credential"));
afterEach(async () => {
  vi.unstubAllGlobals();
  setToken("");
  await initI18n("zh-Hans");
});

describe("SharingSiteSettings", () => {
  it("shows the hub's default address as active, treats a separate address as optional, and reverts in one click", async () => {
    await initI18n("en");
    const { puts } = mockSiteAPI({
      origin: "https://hub.example.com",
      default_origin: "https://hub.example.com",
      source: "default",
      ready: true,
      http: false,
      can_edit: true,
    });
    const view = await renderSettings();
    try {
      expect(view.host.querySelector("[data-settings-sharing-current]")?.textContent).toBe("https://hub.example.com");
      expect(view.host.textContent).toContain("Using this Persona server's address by default.");
      expect(view.host.textContent).toContain("Separate sharing address (optional)");
      const saveBtn = view.host.querySelector<HTMLButtonElement>('[data-testid="settings-sharing-save"]')!;
      expect(saveBtn.disabled).toBe(true);
      expect(view.host.querySelector("[data-settings-sharing-hint]")?.textContent).toContain("Enter a separate address to save.");

      const input = view.host.querySelector<HTMLInputElement>("input[type=url]")!;
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
      await act(async () => {
        setter.call(input, "https://share.example.com");
        input.dispatchEvent(new Event("input", { bubbles: true }));
      });
      expect(saveBtn.disabled).toBe(false);
      await act(async () => saveBtn.click());
      await flush();

      expect(puts).toEqual([{ origin: "https://share.example.com" }]);
      expect(view.host.querySelector("[data-settings-sharing-current]")?.textContent).toBe("https://share.example.com");
      const resetBtn = view.host.querySelector<HTMLButtonElement>('[data-testid="settings-sharing-reset"]')!;
      expect(resetBtn.textContent?.trim()).toBe("Use Persona server address");
      await act(async () => resetBtn.click());
      await flush();

      expect(puts).toEqual([{ origin: "https://share.example.com" }, { origin: "" }]);
      expect(view.host.querySelector("[data-settings-sharing-current]")?.textContent).toBe("https://hub.example.com");
      expect(view.host.querySelector('[data-testid="settings-sharing-reset"]')).toBeNull();
    } finally {
      await view.cleanup();
    }
  });

  it("explains private-network hubs and offers a one-click fix when opened on a public origin", async () => {
    await initI18n("en");
    const prevLocation = window.location;
    vi.stubGlobal("location", new URL("https://proxy.example.com/settings?tab=hub"));
    const { puts } = mockSiteAPI({
      origin: "",
      source: "",
      ready: false,
      http: false,
      private_network: true,
      can_edit: true,
    });
    const view = await renderSettings();
    try {
      expect(view.host.textContent).toContain("only reachable on a private network");
      expect(view.host.querySelector("[data-settings-sharing-suggested]")?.textContent).toContain("https://proxy.example.com");
      const useCurrent = view.host.querySelector<HTMLButtonElement>('[data-testid="settings-sharing-use-current"]')!;
      await act(async () => useCurrent.click());
      await flush();
      expect(puts).toEqual([{ origin: "https://proxy.example.com" }]);
      expect(view.host.querySelector("[data-settings-sharing-current]")?.textContent).toBe("https://proxy.example.com");
    } finally {
      vi.stubGlobal("location", prevLocation);
      await view.cleanup();
    }
  });

  it.each(["en", "zh-Hans", "ja"] as const)("has no raw i18n keys or internal terms in %s", async (lang) => {
    await initI18n(lang);
    mockSiteAPI({
      origin: "",
      source: "",
      ready: false,
      http: false,
      private_network: true,
      can_edit: false,
      reason: "private_network",
    });
    const view = await renderSettings();
    try {
      expect(view.host.textContent).not.toMatch(/settings-hubsettings\./);
      expect(view.host.textContent).not.toMatch(/primary hub|enroll|gate|launcher/i);
    } finally {
      await view.cleanup();
    }
  });

  it("fences double-submit, malformed PUT replies, and unmount during save", async () => {
    await initI18n("en");
    const initial: SharingSite = {
      origin: "https://hub.example.com",
      default_origin: "https://hub.example.com",
      source: "default",
      ready: true,
      http: false,
      can_edit: true,
    };
    const pendingPuts: Array<(res: Response) => void> = [];
    vi.stubGlobal("fetch", vi.fn<typeof globalThis.fetch>(async (_input, init) => {
      if (init?.method === "PUT") {
        return new Promise<Response>((resolve) => { pendingPuts.push(resolve); });
      }
      return jsonResponse(initial);
    }));

    const view = await renderSettings();
    try {
      const input = view.host.querySelector<HTMLInputElement>("input[type=url]")!;
      const saveBtn = view.host.querySelector<HTMLButtonElement>('[data-testid="settings-sharing-save"]')!;
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
      await act(async () => {
        setter.call(input, "https://share.example.com");
        input.dispatchEvent(new Event("input", { bubbles: true }));
      });

      // Double-submit before re-render sends only one PUT.
      await act(async () => {
        saveBtn.click();
        saveBtn.click();
      });
      expect(pendingPuts).toHaveLength(1);

      // Malformed PUT reply surfaces an error and keeps the previous valid site intact.
      await act(async () => {
        pendingPuts[0](jsonResponse(null));
      });
      await flush();
      expect(view.host.querySelector('[role="alert"]')?.textContent).toBeTruthy();
      expect(view.host.querySelector("[data-settings-sharing-current]")?.textContent).toBe("https://hub.example.com");

      // Unmounting while a PUT is in flight does not fire post-unmount toasts or errors.
      await act(async () => {
        saveBtn.click();
      });
      expect(pendingPuts).toHaveLength(2);
      await view.cleanup();
      await act(async () => {
        pendingPuts[1](jsonResponse({ ...initial, origin: "https://share.example.com", source: "settings" }));
      });
      await flush();
      expect(document.querySelector('[role="status"]')).toBeNull();
    } finally {
      if (view.host.isConnected) await view.cleanup();
    }
  });
});
