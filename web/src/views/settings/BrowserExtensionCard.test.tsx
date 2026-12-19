// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { BrowserExtensionCard } from "./BrowserExtensionCard";

vi.mock("../../lib/base", () => ({ BASE: "/persona" }));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
const writeText = vi.fn(async (_: string) => {});
const initialURL = location.href;
const button = (key: string) => Array.from(host.querySelectorAll("button")).find((b) => b.textContent === t(key))!;

beforeEach(async () => {
  vi.stubGlobal("matchMedia", (q: string) => ({ matches: true, media: q, addEventListener() {}, removeEventListener() {} }));
  vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
  writeText.mockClear();
  history.replaceState(null, "", "/persona/settings?tab=devices#browser-extension");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  await act(async () => root.render(<BrowserExtensionCard>{null}</BrowserExtensionCard>));
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  history.replaceState(null, "", initialURL);
  vi.unstubAllGlobals();
});

describe("Browser extension setup", () => {
  it("fetches the same-origin subpath, opens the three steps and rejects the SPA fallback", async () => {
    const fetchZip = vi.fn(async () => new Response("<html><title>Persona</title></html>"));
    vi.stubGlobal("fetch", fetchZip);
    const setup = button("settings-browser-extension.setup");
    expect(setup.getAttribute("aria-expanded")).toBe("false");
    expect(host.querySelector("ol")).toBeNull();

    await act(async () => button("settings-browser-extension.download").click());
    expect(fetchZip).toHaveBeenCalledWith(`${location.origin}/persona/browser-extension.zip`, expect.objectContaining({ redirect: "error" }));
    expect(host.querySelector("[role=alert]")?.textContent).toBe(t("settings-browser-extension.download_failed"));
    expect(setup.getAttribute("aria-expanded")).toBe("true");
    expect(host.querySelectorAll("ol li")).toHaveLength(3);
    expect(host.querySelector('a[href^="chrome:"]')).toBeNull();

    act(() => setup.click());
    expect(setup.getAttribute("aria-expanded")).toBe("false");
    expect(host.querySelector("ol")).toBeNull();
  });

  it("copies the internal Chrome page and the Hub's public base without the Settings route", async () => {
    act(() => button("settings-browser-extension.setup").click());
    await act(async () => button("settings-browser-extension.copy_chrome_page").click());
    await act(async () => button("settings-browser-extension.copy_hub_address").click());
    expect(writeText.mock.calls).toEqual([["chrome://extensions"], [`${location.origin}/persona`]]);
  });
});
