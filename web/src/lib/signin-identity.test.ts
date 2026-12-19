// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import {
  applySignInDocumentIdentity,
  DEFAULT_SIGNIN_IDENTITY,
  isDefaultSignInBranding,
  parseSignInIdentity,
  readBootSignInIdentity,
  readCachedSignInIdentity,
  resolveSignInAvatarURL,
  saveCachedSignInIdentity,
  type SignInIdentity,
} from "./signin-identity";

function installHeadLinks() {
  document.head.innerHTML = [
    '<link rel="manifest" href="manifest.webmanifest" />',
    '<link rel="icon" href="app-icon-64.png" type="image/png" media="(prefers-color-scheme: light)" />',
    '<link rel="icon" href="app-icon-dark-64.png" type="image/png" media="(prefers-color-scheme: dark)" />',
  ].join("");
  document.title = "Persona";
}

beforeEach(() => {
  localStorage.clear();
  installHeadLinks();
});

afterEach(() => {
  localStorage.clear();
  document.head.innerHTML = "";
  document.title = "";
});

describe("signin-identity parsing and safety", () => {
  it("recognizes default branding only for built-in persona with no custom name", () => {
    expect(isDefaultSignInBranding(DEFAULT_SIGNIN_IDENTITY)).toBe(true);
    expect(isDefaultSignInBranding({ assistant_name: "Nova", look_id: "persona" })).toBe(false);
    expect(isDefaultSignInBranding({ assistant_name: "Persona", look_id: "pebble", look_rev: "r1", avatar_light: "/api/v1/auth/identity/avatar/light?rev=r1" })).toBe(false);
    expect(isDefaultSignInBranding(null)).toBe(false);
  });

  it("rejects external or protocol-relative avatar URLs and falls back to built-in persona", () => {
    expect(resolveSignInAvatarURL("https://evil.example/a.png")).toBe("");
    expect(resolveSignInAvatarURL("//evil.example/a.png")).toBe("");
    expect(resolveSignInAvatarURL("javascript:alert(1)")).toBe("");
    expect(resolveSignInAvatarURL("data:image/svg+xml,<svg/>")).toBe("");
    expect(resolveSignInAvatarURL("/api/v1/auth/identity/avatar/light?rev=r1")).toBe("/api/v1/auth/identity/avatar/light?rev=r1");
    expect(resolveSignInAvatarURL("api/v1/auth/identity/avatar/light?rev=r1")).toBe("/api/v1/auth/identity/avatar/light?rev=r1");

    const parsed = parseSignInIdentity({
      assistant_name: "Nova",
      look_id: "pebble",
      look_rev: "r1",
      avatar_light: "https://evil.example/a.png",
      avatar_dark: "javascript:alert(1)",
      accent: { light: "#1b6ef3", dark: "not-hex" },
    });
    expect(parsed).toEqual({
      assistant_name: "Nova",
      look_id: "persona",
      accent: { light: "#1b6ef3", dark: "#1b6ef3" },
    });
  });

  it("reads the server-injected #persona-signin-identity script synchronously", () => {
    expect(readBootSignInIdentity()).toBeNull();

    const script = document.createElement("script");
    script.id = "persona-signin-identity";
    script.type = "application/json";
    script.textContent = JSON.stringify({
      assistant_name: "Nova",
      look_id: "pebble",
      look_rev: "rev42",
      avatar_light: "/api/v1/auth/identity/avatar/light?rev=rev42",
      avatar_dark: "/api/v1/auth/identity/avatar/dark?rev=rev42",
      accent: { light: "#1B6EF3", dark: "#7FB0FF" },
    });
    document.head.append(script);

    expect(readBootSignInIdentity()).toEqual({
      assistant_name: "Nova",
      look_id: "pebble",
      look_rev: "rev42",
      avatar_light: "/api/v1/auth/identity/avatar/light?rev=rev42",
      avatar_dark: "/api/v1/auth/identity/avatar/dark?rev=rev42",
      accent: { light: "#1b6ef3", dark: "#7fb0ff" },
    });
  });

  it("caches and restores identity via localStorage", () => {
    const sample: SignInIdentity = {
      assistant_name: "Nova",
      look_id: "pebble",
      look_rev: "rev42",
      avatar_light: "/api/v1/auth/identity/avatar/light?rev=rev42",
      avatar_dark: "/api/v1/auth/identity/avatar/dark?rev=rev42",
      accent: { light: "#1b6ef3", dark: "#7fb0ff" },
    };
    expect(readCachedSignInIdentity()).toBeNull();
    saveCachedSignInIdentity(sample);
    expect(readCachedSignInIdentity()).toEqual(sample);
  });

  it("updates tab title and light/dark favicons without altering manifest.webmanifest", () => {
    const custom: SignInIdentity = {
      assistant_name: "Nova",
      look_id: "pebble",
      look_rev: "rev42",
      avatar_light: "/api/v1/auth/identity/avatar/light?rev=rev42",
      avatar_dark: "/api/v1/auth/identity/avatar/dark?rev=rev42",
    };
    applySignInDocumentIdentity(custom);
    expect(document.title).toBe("Nova");
    const icons = [...document.querySelectorAll<HTMLLinkElement>('link[rel="icon"]')];
    expect(icons.map((el) => el.getAttribute("href"))).toEqual([
      "/api/v1/auth/identity/avatar/light?rev=rev42",
      "/api/v1/auth/identity/avatar/dark?rev=rev42",
    ]);
    expect(document.querySelector('link[rel="manifest"]')?.getAttribute("href")).toBe("manifest.webmanifest");

    // Switching back to built-in default restores the original Persona icons and title.
    applySignInDocumentIdentity(DEFAULT_SIGNIN_IDENTITY);
    expect(document.title).toBe("Persona");
    expect(icons.map((el) => el.getAttribute("href"))).toEqual([
      "app-icon-64.png",
      "app-icon-dark-64.png",
    ]);
  });
});
