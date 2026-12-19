import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { isBrowserExtensionToken } from "./browser-extension-credentials";

describe("browser extension credential presentation", () => {
  it.each(["en", "zh_CN", "ja"])("matches the official popup's exact %s pairing name only for web credentials", (lang) => {
    const path = new URL(`../../../../browser-extension/_locales/${lang}/messages.json`, import.meta.url);
    const { popupDeviceName: { message: name } } = JSON.parse(readFileSync(path, "utf8"));
    expect(isBrowserExtensionToken({ kind: "web", name })).toBe(true);
    expect(isBrowserExtensionToken({ kind: "web", name: `${name} (work)` })).toBe(false);
    expect(isBrowserExtensionToken({ kind: "phone", name })).toBe(false);
  });
});
