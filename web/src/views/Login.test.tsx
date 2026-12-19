// @vitest-environment jsdom
// The login page (#3356): the QR panel is the default first screen, the master-key form starts folded, each form
// signs in with its own field, and a rejected link clears its credential from the field. Round-2 review coverage adds
// the full non-truncated hub address (D3), the password-mode shared shell (finding 3), and stricter link shape checks.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const fake = vi.hoisted(() => ({ pair: vi.fn<(tok: string) => Promise<void>>() }));
const hubsMock = vi.hoisted(() => ({ here: vi.fn(() => "http://localhost/"), rememberHub: vi.fn() }));
const qr = vi.hoisted(() => ({ mounted: 0 }));
vi.mock("../lib/auth", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/auth")>()),
  pair: (tok: string) => fake.pair(tok),
}));
vi.mock("../lib/hubs", () => ({ here: hubsMock.here, rememberHub: hubsMock.rememberHub }));
vi.mock("./BrowserLoginQR", () => ({ BrowserLoginQR: () => { qr.mounted++; return null; } }));
vi.mock("./Hubs", () => ({ OtherHubs: () => null }));

import { t } from "../i18n";
import { ApiError } from "../lib/api";
import { Login } from "./Login";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  fake.pair.mockReset();
  hubsMock.here.mockReturnValue("http://localhost/");
  hubsMock.rememberHub.mockClear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
  document.getElementById("persona-signin-identity")?.remove();
  document.head.querySelectorAll('link[rel="icon"]').forEach((el) => el.remove());
  document.title = "";
  localStorage.clear();
});

const input = (label: string) => host.querySelector<HTMLInputElement>(`input[aria-label="${label}"]`)!;
const advancedToggle = () => host.querySelector<HTMLButtonElement>('button[aria-controls="login-advanced"]')!;
// each form's own error line: the link form's under it, the master key's under its button inside its form. The link
// field is masked (type=password) too, so anchor the master form by its own aria-label rather than the first password.
const alert = (from: "link" | "master" = "link") => {
  const masterForm = input(t("login.master_placeholder"))?.form ?? null;
  const [own] = [...host.querySelectorAll('[role="alert"]')].filter((el) =>
    from === "master" ? Boolean(masterForm?.contains(el)) : !masterForm?.contains(el),
  );
  return own?.textContent;
};

function type(el: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  act(() => {
    setter.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

async function submit(el: HTMLInputElement) {
  await act(async () => {
    el.form!.requestSubmit();
  });
}

function stubState(state: Record<string, unknown>) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) =>
      String(url).includes("/auth/password/state")
        ? new Response(JSON.stringify(state), { headers: { "Content-Type": "application/json" } })
        : new Response("{}", { headers: { "Content-Type": "application/json" } }),
    ),
  );
}

describe("Login", () => {
  it.each(["link", "master"] as const)("explains an exchange 401 for the %s form regardless of the server's wording", async (from) => {
    const onDone = vi.fn();
    fake.pair.mockRejectedValueOnce(new ApiError(401, "Unauthorized", {}));
    act(() => root.render(<Login onDone={onDone} />));
    if (from === "master") act(() => advancedToggle().click());
    const field = input(t(from === "link" ? "login.link_placeholder" : "login.master_placeholder"));
    type(field, from === "link" ? "https://hub.example/#token=jp_example" : "synthetic-master-key");
    await submit(field);
    expect(alert(from)).toBe(t(from === "link" ? "login.invalid_link" : "login.invalid_token"));
    expect(onDone).not.toHaveBeenCalled();
    if (from === "link") {
      // round-2 finding 6: the rejected credential is cleared from the masked field
      expect(field.value).toBe("");
      expect((field.form!.querySelector("button[type=submit]") as HTMLButtonElement).disabled).toBe(true);
    } else {
      expect(field.form!.querySelector("button")!.disabled).toBe(false);
    }
  });

  it.each([new ApiError(500, "storage unavailable", {}), new TypeError("Failed to fetch")])("keeps an exchange failure visible and allows retry: %s", async (error) => {
    const onDone = vi.fn();
    fake.pair.mockRejectedValueOnce(error);
    act(() => root.render(<Login onDone={onDone} />));
    const field = input(t("login.link_placeholder"));
    type(field, "https://hub.example/#token=jp_example");
    await submit(field);
    // latest main's errorText localizes transport/server failures (and appends the server detail); the point is that
    // the failure stays visible as a non-auth error and the field is retained for retry.
    expect(alert()).toBeTruthy();
    expect(alert()).not.toBe(t("login.invalid_link"));
    if (error instanceof ApiError) expect(alert()).toContain("storage unavailable");
    expect(onDone).not.toHaveBeenCalled();
    expect(field.value).toBe("https://hub.example/#token=jp_example");
    expect((field.form!.querySelector("button[type=submit]") as HTMLButtonElement).disabled).toBe(false);
    fake.pair.mockResolvedValueOnce();
    type(field, "https://hub.example/#token=jp_abcd");
    await submit(field);
    expect(onDone).toHaveBeenCalledTimes(1);
    expect(alert()).toBe("");
  });

  it("starts with the master-key section folded", () => {
    act(() => root.render(<Login onDone={() => {}} />));
    expect(advancedToggle().getAttribute("aria-expanded")).toBe("false");
    act(() => advancedToggle().click());
    expect(advancedToggle().getAttribute("aria-expanded")).toBe("true");
  });

  it("signs in with the pasted link and reports a bad link as a bad link", async () => {
    const onDone = vi.fn();
    fake.pair.mockRejectedValueOnce(new Error("invalid token"));
    act(() => root.render(<Login onDone={onDone} />));
    const field = input(t("login.link_placeholder"));
    type(field, "  https://hub.example/#token=jp_abc  ");
    await submit(field);
    expect(fake.pair).toHaveBeenCalledWith("https://hub.example/#token=jp_abc");
    expect(alert()).toBe(t("login.invalid_link"));
    expect(onDone).not.toHaveBeenCalled();

    // the spent value was cleared; a fresh link retries successfully
    fake.pair.mockResolvedValueOnce();
    type(field, "https://hub.example/#token=jp_ok");
    await submit(field);
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it("signs in with the master key on its own field and reports its own error", async () => {
    fake.pair.mockRejectedValueOnce(new Error("invalid token"));
    act(() => root.render(<Login onDone={() => {}} />));
    type(input(t("login.link_placeholder")), "not-this-one");
    act(() => advancedToggle().click());
    type(input(t("login.master_placeholder")), "master-key");
    await submit(input(t("login.master_placeholder")));
    expect(fake.pair).toHaveBeenCalledWith("master-key");
    expect(alert("master")).toBe(t("login.invalid_token"));
  });

  it("says the master key's error under its own button, not under the link form, and drops it once edited (web usability audit item 41)", async () => {
    fake.pair.mockRejectedValueOnce(new ApiError(401, "Unauthorized", {}));
    act(() => root.render(<Login onDone={() => {}} />));
    act(() => advancedToggle().click());
    const key = input(t("login.master_placeholder"));
    type(key, "wrong-master");
    await submit(key);
    const shown = [...host.querySelectorAll('[role="alert"]')].find((el) => el.textContent === t("login.invalid_token"))!;
    // in the master key's form, after its button
    expect(key.form!.contains(shown)).toBe(true);
    expect(key.form!.querySelector('button[type="submit"]')!.compareDocumentPosition(shown) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(alert("link")).toBe("");
    type(key, "wrong-master-2");
    expect(alert("master")).toBe("");
  });

  it("drops the link form's error once the link is edited, a signed-out note included", async () => {
    fake.pair.mockRejectedValueOnce(new Error("invalid token"));
    act(() => root.render(<Login onDone={() => {}} error="This browser was signed out." />));
    expect(alert("link")).toBe("This browser was signed out.");
    const link = input(t("login.link_placeholder"));
    type(link, "https://hub.example/#token=jp_abc");
    expect(alert("link")).toBe("");
    await submit(link);
    expect(alert("link")).toBe(t("login.invalid_link"));
    type(link, "https://hub.example/#token=jp_abd");
    expect(alert("link")).toBe("");
  });

  it("blocks a plain word as a malformed link before any request (G3)", async () => {
    const onDone = vi.fn();
    act(() => root.render(<Login onDone={onDone} />));
    const field = input(t("login.link_placeholder"));
    type(field, "hello");
    await submit(field);
    expect(fake.pair).not.toHaveBeenCalled();
    expect(alert("link")).toBe(t("login.err_link_format"));
    expect(onDone).not.toHaveBeenCalled();
    expect(field.getAttribute("aria-invalid")).toBe("true");
  });

  it("does not reserve a permanent error slot under the field: the empty alert has no fixed height or top margin (#27390)", async () => {
    act(() => root.render(<Login onDone={() => {}} />));
    const slot = host.querySelector<HTMLElement>("#login-link-error")!;
    expect(slot).not.toBeNull();
    expect(slot.textContent).toBe("");
    expect(slot.className).not.toContain("min-h-");
    expect(slot.className).not.toContain("mt-2");
    // Once an error appears it takes its natural height and the spacing returns.
    const field = input(t("login.link_placeholder"));
    type(field, "hello");
    await submit(field);
    expect(slot.textContent).toBe(t("login.err_link_format"));
    expect(slot.className).toContain("mt-2");
  });

  it("tells a foreign https URL without a token apart from a rejected sign-in link (G3)", async () => {
    act(() => root.render(<Login onDone={() => {}} />));
    const field = input(t("login.link_placeholder"));
    type(field, "https://example.com/some/page");
    await submit(field);
    expect(fake.pair).not.toHaveBeenCalled();
    expect(alert("link")).toBe(t("login.err_link_not_persona"));
  });

  it("uses the distinct invalid/used message when the hub rejects a well-formed link (G3)", async () => {
    fake.pair.mockRejectedValueOnce(new ApiError(401, "Unauthorized", {}));
    act(() => root.render(<Login onDone={() => {}} />));
    const field = input(t("login.link_placeholder"));
    type(field, "https://hub.example.com/#token=jp_used");
    await submit(field);
    expect(fake.pair).toHaveBeenCalledTimes(1);
    expect(alert("link")).toBe(t("login.invalid_link"));
  });

  it("renders the full hub name and the complete address (origin + BASE) on separate non-truncating lines (D3, round-2 finding 2)", async () => {
    const longName = "Persona Support Security Team Very Long Hub Name";
    const longAddress = "http://hub.example.com.attacker.test:8443/persona";
    hubsMock.here.mockReturnValue(longAddress);
    stubState({ enabled: false, hub_id: "hub-1", hub_name: longName, suite: "opaque-ristretto255-sha512-argon2id-v1" });
    act(() => root.render(<Login onDone={() => {}} />));
    await vi.waitFor(() => expect(host.textContent).toContain(longName), { timeout: 10000 });

    const title = host.querySelector("#login-title")!;
    const identity = title.nextElementSibling!;
    const [hubLine, addressEl] = [...identity.querySelectorAll("p")];
    expect(hubLine.textContent?.trim()).toBe(longName);
    // the authoritative address is rendered whole, in its own element, without truncation classes
    expect(addressEl).toBeTruthy();
    expect(addressEl.textContent).toBe(longAddress);
    expect(addressEl.className).not.toContain("truncate");
    expect(addressEl.className).toContain("break-words");
    expect(addressEl.getAttribute("dir")).toBe("ltr");
    // the name is also not clipped with an ellipsis class
    const nameEl = identity.querySelector("span[dir='ltr']")!;
    expect(nameEl.className).not.toContain("truncate");
  });

  it("keeps the shared hub identity and top-anchored shell when connection-password mode is enabled (round-2 finding 3)", async () => {
    stubState({ enabled: true, hub_id: "hub-1", hub_name: "Home Hub", suite: "opaque-ristretto255-sha512-argon2id-v1" });
    act(() => root.render(<Login onDone={() => {}} />));
    await vi.waitFor(() => expect(input(t("password.connection_password"))).not.toBeNull(), { timeout: 10000 });

    // the shared Login header (single title) and D3 identity are present above the embedded password form
    expect(host.querySelectorAll("#login-title")).toHaveLength(1);
    const identity = host.querySelector("#login-title")!.nextElementSibling!;
    expect(identity.textContent).toContain("Home Hub");
    expect(identity.textContent).toContain("http://localhost/");
    // the way back to the link/QR/Key methods is offered
    expect(host.textContent).toContain(t("login.password_pairing"));
    // the embedded password field is masked
    expect(input(t("password.connection_password")).type).toBe("password");
  });

  it("lists the three current platform paths in Help and shares the Apple/Android paths with the QR hint (D1)", async () => {
    act(() => root.render(<Login onDone={() => {}} />));
    const helpToggle = host.querySelector<HTMLButtonElement>('button[aria-controls="login-help"]')!;
    act(() => helpToggle.click());
    const help = host.querySelector<HTMLElement>("#login-help")!;
    expect(help.hidden).toBe(false);
    expect(help.textContent).toContain(t("login.path_web_devices"));
    expect(help.textContent).toContain(t("login.path_apple_devices"));
    expect(help.textContent).toContain(t("login.path_android_devices"));
    expect(help.textContent).toContain(t("login.platform_apple"));
    // the hub is explained in the first Help sentence, not only in the collapsed disclosure (round-2 finding 5)
    expect(help.textContent).toContain(t("login.help_intro"));
    // the key panel no longer prints commands or file paths (G1)
    const keyToggle = host.querySelector<HTMLButtonElement>('button[aria-controls="login-advanced"]')!;
    act(() => keyToggle.click());
    const key = host.querySelector<HTMLElement>("#login-advanced")!;
    expect(key.textContent).toContain(t("login.master_how"));
    expect(key.textContent).not.toContain("personad hub pair");
    expect(key.textContent).not.toContain("hub.json");
    // the key panel offers the plain path to the help steps
    const toHelp = [...key.querySelectorAll("button")].find((b) => b.textContent?.includes(t("login.get_link")))!;
    act(() => toHelp.click());
    expect(help.hidden).toBe(false);
    expect(key.hidden).toBe(true);
  });
});

describe("scanning a code with Persona on a phone (#10291, G4 QR-first)", () => {
  it("shows the QR panel by default while the link field stays the first control", async () => {
    qr.mounted = 0;
    await act(async () => root.render(<Login onDone={() => {}} />));
    const steps = host.querySelector<HTMLElement>("#login-help")!;
    const qrPanel = host.querySelector<HTMLElement>("#login-qr")!;
    expect(steps.hidden).toBe(true);
    expect(qrPanel.hidden).toBe(false);
    expect(input(t("login.link_placeholder")).compareDocumentPosition(steps) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // the code is requested on the first screen (the mocked QR component mounted)
    expect(qr.mounted).toBeGreaterThan(0);
    const toggle = host.querySelector<HTMLButtonElement>('button[aria-controls="login-qr"]')!;
    expect(toggle.textContent).toContain(t("login.qr_short"));
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    const help = host.querySelector<HTMLButtonElement>('button[aria-controls="login-help"]')!;
    await act(async () => help.click());
    expect(steps.hidden).toBe(false);
    expect(qrPanel.hidden).toBe(true);
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
  });
});

describe("personalized signed-out identity", () => {
  function setHeadFavicons() {
    document.head.insertAdjacentHTML(
      "beforeend",
      '<link rel="icon" href="app-icon-64.png" type="image/png" media="(prefers-color-scheme: light)" />' +
      '<link rel="icon" href="app-icon-dark-64.png" type="image/png" media="(prefers-color-scheme: dark)" />',
    );
    document.title = "Persona";
  }

  function injectBoot(payload: Record<string, unknown>) {
    const script = document.createElement("script");
    script.id = "persona-signin-identity";
    script.type = "application/json";
    script.textContent = JSON.stringify(payload);
    document.head.append(script);
  }

  it("renders server-injected custom look and assistant name on first paint with tab title, favicon, and accent", async () => {
    setHeadFavicons();
    injectBoot({
      assistant_name: "Nova",
      look_id: "pebble",
      look_rev: "rev7",
      avatar_light: "/api/v1/auth/identity/avatar/light?rev=rev7",
      avatar_dark: "/api/v1/auth/identity/avatar/dark?rev=rev7",
      accent: { light: "#1b6ef3", dark: "#7fb0ff" },
    });
    const fetchMock = vi.fn(async (url: string) => {
      if (String(url).includes("/auth/identity")) {
        return new Response(
          JSON.stringify({
            assistant_name: "Nova",
            look_id: "pebble",
            look_rev: "rev7",
            avatar_light: "/api/v1/auth/identity/avatar/light?rev=rev7",
            avatar_dark: "/api/v1/auth/identity/avatar/dark?rev=rev7",
            accent: { light: "#1b6ef3", dark: "#7fb0ff" },
          }),
          { headers: { "Content-Type": "application/json" } },
        );
      }
      return new Response(
        JSON.stringify({ enabled: false, hub_id: "hub-1", hub_name: "Studio Hub", suite: "v1" }),
        { headers: { "Content-Type": "application/json" } },
      );
    });
    vi.stubGlobal("fetch", fetchMock);
    try {
      // First synchronous paint already shows Nova and the look avatar — zero Persona flash.
      act(() => root.render(<Login onDone={() => {}} />));
      const title = host.querySelector("#login-title")!;
      expect(title.textContent).toBe(t("login.title_named", { name: "Nova" }));
      expect(host.querySelector("header img")?.getAttribute("src")).toBe("/api/v1/auth/identity/avatar/light?rev=rev7");
      expect(host.querySelector("[data-signin-placeholder]")).toBeNull();
      await vi.waitFor(() => expect(title.nextElementSibling?.querySelector("p")?.textContent?.trim()).toBe("Studio Hub"), {
        timeout: 5000,
      });
      // Identity line shows only the hub name (icon + name), never repeating "Sign in to" under "Sign in to Nova".
      const hubLineText = title.nextElementSibling!.querySelector("p")!.textContent!.trim();
      expect(hubLineText).toBe("Studio Hub");
      expect(hubLineText).not.toContain("Sign in to");
      expect(document.title).toBe("Nova");
      const icons = [...document.head.querySelectorAll<HTMLLinkElement>('link[rel="icon"]')];
      expect(icons.map((el) => el.getAttribute("href"))).toEqual([
        "/api/v1/auth/identity/avatar/light?rev=rev7",
        "/api/v1/auth/identity/avatar/dark?rev=rev7",
      ]);
      const shell = host.firstElementChild as HTMLElement;
      expect(shell.style.getPropertyValue("--accent")).not.toBe("");
      expect(host.querySelector('form button[type="submit"]')?.className).toContain("bg-accent-ink");
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("holds neutral placeholders instead of flashing Persona when index.html has no boot tag on a fresh browser", async () => {
    setHeadFavicons();
    let resolveIdentity!: (resp: Response) => void;
    const identityPromise = new Promise<Response>((res) => {
      resolveIdentity = res;
    });
    const fetchMock = vi.fn((url: string) => {
      if (String(url).includes("/auth/identity")) return identityPromise;
      return Promise.resolve(
        new Response(JSON.stringify({ enabled: false, hub_id: "hub-1", hub_name: "Home Hub", suite: "v1" }), {
          headers: { "Content-Type": "application/json" },
        }),
      );
    });
    vi.stubGlobal("fetch", fetchMock);
    try {
      act(() => root.render(<Login onDone={() => {}} />));
      expect(host.querySelector('[data-signin-placeholder="mark"]')).not.toBeNull();
      expect(host.querySelector('[data-signin-placeholder="title"]')).not.toBeNull();
      expect(host.querySelector("#login-title")?.textContent).toBe("");
      expect(host.querySelector("header img")).toBeNull();

      await act(async () => {
        resolveIdentity(
          new Response(
            JSON.stringify({
              assistant_name: "Nova",
              look_id: "pebble",
              look_rev: "rev8",
              avatar_light: "/api/v1/auth/identity/avatar/light?rev=rev8",
              avatar_dark: "/api/v1/auth/identity/avatar/dark?rev=rev8",
            }),
            { headers: { "Content-Type": "application/json" } },
          ),
        );
        for (let i = 0; i < 6; i++) await Promise.resolve();
      });
      expect(host.querySelector("[data-signin-placeholder]")).toBeNull();
      expect(host.querySelector("#login-title")?.textContent).toBe(t("login.title_named", { name: "Nova" }));
      expect(host.querySelector("header img")?.getAttribute("src")).toBe("/api/v1/auth/identity/avatar/light?rev=rev8");
      expect(document.title).toBe("Nova");
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("keeps default Persona branding when the hub uses built-in look with no custom name", async () => {
    setHeadFavicons();
    injectBoot({ assistant_name: "Persona", look_id: "persona" });
    stubState({ enabled: false, hub_id: "hub-1", hub_name: "Studio Hub", suite: "v1" });
    act(() => root.render(<Login onDone={() => {}} />));
    const title = host.querySelector("#login-title")!;
    expect(title.textContent).toBe(t("login.title"));
    expect(host.querySelector("header img")?.getAttribute("src")).toBe("/app-icon.png");
    expect(document.title).toBe("Persona");
    await vi.waitFor(() => expect(title.nextElementSibling?.querySelector("p")?.textContent?.trim()).toBe("Studio Hub"), {
      timeout: 5000,
    });
    expect(title.nextElementSibling?.querySelectorAll("p")[1]?.textContent).toBe("http://localhost/");
  });

  it("shows the same personalized header, hub name, and host in password-login mode", async () => {
    setHeadFavicons();
    injectBoot({
      assistant_name: "Nova",
      look_id: "pebble",
      look_rev: "rev9",
      avatar_light: "/api/v1/auth/identity/avatar/light?rev=rev9",
      avatar_dark: "/api/v1/auth/identity/avatar/dark?rev=rev9",
      accent: { light: "#1b6ef3", dark: "#7fb0ff" },
    });
    const fetchMock = vi.fn(async (url: string) => {
      if (String(url).includes("/auth/password/state")) {
        return new Response(
          JSON.stringify({ enabled: true, hub_id: "hub-1", hub_name: "Studio Hub", suite: "v1" }),
          { headers: { "Content-Type": "application/json" } },
        );
      }
      return new Response(
        JSON.stringify({
          assistant_name: "Nova",
          look_id: "pebble",
          look_rev: "rev9",
          avatar_light: "/api/v1/auth/identity/avatar/light?rev=rev9",
          avatar_dark: "/api/v1/auth/identity/avatar/dark?rev=rev9",
          accent: { light: "#1b6ef3", dark: "#7fb0ff" },
        }),
        { headers: { "Content-Type": "application/json" } },
      );
    });
    vi.stubGlobal("fetch", fetchMock);
    try {
      act(() => root.render(<Login onDone={() => {}} />));
      await vi.waitFor(async () => {
        await act(async () => {
          await new Promise((r) => setTimeout(r, 15));
        });
        expect(host.querySelector(`input[aria-label="${t("password.connection_password")}"]`)).not.toBeNull();
      }, { timeout: 5000 });
      const title = host.querySelector("#login-title")!;
      expect(title.textContent).toBe(t("login.title_named", { name: "Nova" }));
      expect(host.querySelector("header img")?.getAttribute("src")).toBe("/api/v1/auth/identity/avatar/light?rev=rev9");
      const identity = title.nextElementSibling!;
      expect(identity.querySelector("p")?.textContent?.trim()).toBe("Studio Hub");
      expect(identity.querySelectorAll("p")[1]?.textContent).toBe("http://localhost/");
      expect(host.textContent).toContain(t("login.password_pairing"));
    } finally {
      vi.unstubAllGlobals();
    }
  });
});
