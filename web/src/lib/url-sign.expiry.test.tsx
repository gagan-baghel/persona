// @vitest-environment jsdom
// A picture on screen longer than its signed URL lives (#29512): once it has shown a newer URL that another picture of
// the same file signed, it never goes back to its own first one. That one has expired by then, signed answers are
// no-store, so the browser would fetch it again and the hub would answer 401.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { setToken } from "./api";
import { resetSignedURLCache, useSignedURL, useSignedURLs } from "./url-sign";
import { acrossExpiry, expiringUrlSign } from "../test/url-sign-clock";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const FILE = "/api/v1/personas/claude/looks/claude/avatar/64.png?rev=r1";
const OTHER = "/api/v1/personas/claude/looks/claude/avatar/128.png?rev=r1";

let host: HTMLDivElement;
let root: Root;
let sign: ReturnType<typeof expiringUrlSign>;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};
const advance = (ms: number) => vi.setSystemTime(Date.now() + ms);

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

function One({ id, tick }: { id: string; tick: number }) {
  const src = useSignedURL(FILE);
  return <span data-id={id} data-tick={tick} data-src={src ?? ""} />;
}

function Many({ id, tick }: { id: string; tick: number }) {
  const [src] = useSignedURLs([FILE, OTHER]);
  return <span data-id={id} data-tick={tick} data-src={src ?? ""} />;
}

function steps(Pic: typeof One) {
  let tick = 0;
  return acrossExpiry({
    render: async (both) => {
      tick++;
      act(() => root.render(<>{<Pic id="first" tick={tick} />}{both && <Pic id="second" tick={tick} />}</>));
      await flush();
    },
    shown: () => host.querySelector("[data-id=first]")?.getAttribute("data-src"),
    advance,
  });
}

describe("a signed URL on screen past its life", () => {
  it("useSignedURL keeps the newest URL it showed instead of its first, expired one", async () => {
    const [first, middle, last] = await steps(One);
    expect(sign.sigOf(first), "signed at first").toBe("v1.s1");
    expect(sign.sigOf(middle), "took the newer URL").toBe("v1.s2");
    expect(last, "went back to its first URL").not.toBe(first);
    expect(sign.expired(last), "shows an expired URL").toBe(false);
  });

  it("useSignedURLs keeps the newest URL it showed for each file", async () => {
    const [first, middle, last] = await steps(Many);
    expect(sign.sigOf(first), "signed at first").not.toBe("");
    expect(middle, "took the newer URL").not.toBe(first);
    expect(last, "went back to its first URL").not.toBe(first);
    expect(sign.expired(last), "shows an expired URL").toBe(false);
  });
});
