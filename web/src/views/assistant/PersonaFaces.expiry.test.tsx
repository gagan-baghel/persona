// @vitest-environment jsdom
// The chosen look's face on a page left open (#29512): it never goes back to an expired signed URL, a load that fails
// once is signed again and tried once more before the built-in dumpling stands in, and a new file URL takes the
// dumpling away again. Before, one failed load kept the dumpling until the page reloaded.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { setToken } from "../../lib/api";
import type { PersonaInfo } from "../../lib/persona";
import { resetSignedURLCache } from "../../lib/url-sign";
import { acrossExpiry, expiringUrlSign } from "../../test/url-sign-clock";
import { PackagePersonaAvatar, PackagePersonaDot } from "./PersonaFaces";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const look = (rev: string) => ({
  id: "claude",
  rev,
  manifest: {
    format: 1,
    id: "claude",
    name: "Claude",
    avatar: { sizes: { "64": "looks/claude/avatar/64.png", "128": "looks/claude/avatar/128.png" } },
    dot: { size: 144, states: { idle: { file: "looks/claude/dot/idle.png" } } },
  },
}) as unknown as PersonaInfo;

let host: HTMLDivElement;
let root: Root;
let sign: ReturnType<typeof expiringUrlSign>;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};
const dumpling = (el: ParentNode = host) => el.querySelector('svg[viewBox="0 0 1024 1024"]') !== null;
const img = (el: ParentNode = host) => el.querySelector("img");
const fail = async (el: ParentNode = host) => {
  act(() => { img(el)?.dispatchEvent(new Event("error")); });
  await flush();
};

beforeEach(() => {
  vi.useFakeTimers({ now: new Date("2026-12-11T05:00:00Z"), toFake: ["Date"] });
  resetSignedURLCache();
  setToken("tok-test");
  sign = expiringUrlSign();
  vi.stubGlobal("fetch", sign.fetch);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  resetSignedURLCache();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("the chosen look's face", () => {
  it("keeps the newest signed URL it showed, not its first one once expired", async () => {
    let tick = 0;
    const [first, middle, last] = await acrossExpiry({
      render: async (both) => {
        tick++;
        act(() => root.render(
          <>
            <div data-copy="first" data-tick={tick}><PackagePersonaAvatar size={32} persona={look("r1")} current /></div>
            {both && <div data-copy="second"><PackagePersonaAvatar size={28} persona={look("r1")} current /></div>}
          </>,
        ));
        await flush();
      },
      shown: () => host.querySelector("[data-copy=first] img")?.getAttribute("src"),
      advance: (ms) => vi.setSystemTime(Date.now() + ms),
    });
    expect(middle, "took the newer URL").not.toBe(first);
    expect(last, "went back to its first URL").not.toBe(first);
    expect(sign.expired(last), "shows an expired URL").toBe(false);
    expect(dumpling(), "fell back to the dumpling").toBe(false);
  });

  it("signs the file again once after a failed load, then falls back", async () => {
    act(() => root.render(<PackagePersonaAvatar size={32} persona={look("r1")} current />));
    await flush();
    const before = img()?.getAttribute("src");
    await fail();
    expect(dumpling(), "fell back after one failure").toBe(false);
    const retried = img()?.getAttribute("src");
    expect(sign.sigOf(retried)).not.toBe(sign.sigOf(before));
    expect(sign.expired(retried)).toBe(false);
    await fail();
    expect(dumpling(), "falls back after the retry failed too").toBe(true);
  });

  it("drops the fallback when the file URL changes", async () => {
    act(() => root.render(<PackagePersonaAvatar size={32} persona={look("r1")} current />));
    await flush();
    await fail();
    await fail();
    expect(dumpling()).toBe(true);
    act(() => root.render(<PackagePersonaAvatar size={32} persona={look("r2")} current />));
    await flush();
    expect(dumpling(), "kept the fallback for a new file").toBe(false);
    expect(img()?.getAttribute("src")).toContain("rev=r2");
  });

  it("gives the moving dot the same second try", async () => {
    act(() => root.render(<PackagePersonaDot size={16} state="idle" persona={look("r1")} current />));
    await flush();
    const before = img()?.getAttribute("src");
    await fail();
    expect(dumpling(), "fell back after one failure").toBe(false);
    expect(sign.sigOf(img()?.getAttribute("src"))).not.toBe(sign.sigOf(before));
    await fail();
    expect(dumpling()).toBe(true);
  });
});
