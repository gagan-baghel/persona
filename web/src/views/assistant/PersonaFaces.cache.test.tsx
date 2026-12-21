// @vitest-environment jsdom
// In-memory Blob URL caching for package persona faces (#31673): state switches on PackagePersonaDot and
// remounts of PackagePersonaAvatar reuse cached `blob:` URLs synchronously without refetching under the
// hub's signed-URL `no-store` policy, while credential changes and decode errors evict and revoke blobs.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { setToken } from "../../lib/api";
import type { PersonaInfo } from "../../lib/persona";
import { resetSignedURLCache } from "../../lib/url-sign";
import { resetFaceCache } from "./face-cache";
import { PackagePersonaAvatar, PackagePersonaDot } from "./PersonaFaces";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const look = (rev: string) => ({
  id: "nwverse",
  rev,
  manifest: {
    format: 1,
    id: "nwverse",
    name: "Milk Frog",
    avatar: { sizes: { "64": "tiers/egg/avatar/64.png", "128": "tiers/egg/avatar/128.png" } },
    dot: {
      size: 144,
      states: {
        idle: { file: "tiers/egg/dot/idle.png" },
        thinking: { file: "tiers/egg/dot/thinking.png" },
        working: { file: "tiers/egg/dot/working.png" },
      },
    },
  },
}) as unknown as PersonaInfo;

let host: HTMLDivElement;
let root: Root;
let createdBlobs: string[];
let revokedBlobs: string[];
let requestedURLs: string[];
let failNextFetch: boolean;

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};
const img = (el: ParentNode = host) => el.querySelector("img");
const dumpling = (el: ParentNode = host) => el.querySelector('svg[viewBox="0 0 1024 1024"]') !== null;

beforeEach(() => {
  resetFaceCache();
  resetSignedURLCache();
  setToken("tok-a");
  createdBlobs = [];
  revokedBlobs = [];
  requestedURLs = [];
  failNextFetch = false;

  let seq = 0;
  vi.spyOn(URL, "createObjectURL").mockImplementation(() => {
    const out = `blob:persona-face-${++seq}`;
    createdBlobs.push(out);
    return out;
  });
  vi.spyOn(URL, "revokeObjectURL").mockImplementation((url) => {
    revokedBlobs.push(String(url));
  });

  vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    requestedURLs.push(url);
    const auth = init?.headers instanceof Headers
      ? init.headers.get("Authorization")
      : (init?.headers as Record<string, string> | undefined)?.Authorization;
    if (failNextFetch || !auth?.startsWith("Bearer ")) {
      failNextFetch = false;
      return Promise.resolve(new Response("error", { status: 500 }));
    }
    return Promise.resolve(
      new Response(new Uint8Array([137, 80, 78, 71]), {
        status: 200,
        headers: { "Content-Type": "image/png" },
      }),
    );
  }));

  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  resetFaceCache();
  resetSignedURLCache();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("persona face in-memory blob cache", () => {
  it("reuses cached blob URLs synchronously across PackagePersonaDot state switches without refetching", async () => {
    act(() => root.render(<PackagePersonaDot size={20} state="thinking" persona={look("r1")} current />));
    await flush();
    const thinkingBlob = img()?.getAttribute("src");
    expect(thinkingBlob).toMatch(/^blob:persona-face-/);
    expect(requestedURLs).toHaveLength(1);

    act(() => root.render(<PackagePersonaDot size={20} state="working" persona={look("r1")} current />));
    await flush();
    const workingBlob = img()?.getAttribute("src");
    expect(workingBlob).toMatch(/^blob:persona-face-/);
    expect(workingBlob).not.toBe(thinkingBlob);
    expect(requestedURLs).toHaveLength(2);

    // Switching back and forth hits the cache synchronously with zero extra fetches.
    act(() => root.render(<PackagePersonaDot size={20} state="thinking" persona={look("r1")} current />));
    expect(img()?.getAttribute("src")).toBe(thinkingBlob);
    act(() => root.render(<PackagePersonaDot size={20} state="working" persona={look("r1")} current />));
    expect(img()?.getAttribute("src")).toBe(workingBlob);
    expect(requestedURLs).toHaveLength(2);
  });

  it("reuses the cached blob URL synchronously when PackagePersonaAvatar remounts", async () => {
    act(() => root.render(<PackagePersonaAvatar size={56} persona={look("r1")} current />));
    await flush();
    const first = img()?.getAttribute("src");
    expect(first).toMatch(/^blob:persona-face-/);
    expect(requestedURLs).toHaveLength(1);

    // Unmount and remount (e.g. navigating away from and back to the welcome screen).
    act(() => root.render(null));
    act(() => root.render(<PackagePersonaAvatar size={56} persona={look("r1")} current />));
    expect(img()?.getAttribute("src")).toBe(first);
    await flush();
    expect(requestedURLs).toHaveLength(1);
  });

  it("deduplicates concurrent fetches for identical face URLs", async () => {
    act(() => root.render(
      <>
        <PackagePersonaAvatar size={56} persona={look("r1")} current />
        <PackagePersonaAvatar size={56} persona={look("r1")} current />
      </>,
    ));
    await flush();
    const imgs = [...host.querySelectorAll("img")];
    expect(imgs).toHaveLength(2);
    expect(imgs[0].getAttribute("src")).toMatch(/^blob:persona-face-/);
    expect(imgs[1].getAttribute("src")).toBe(imgs[0].getAttribute("src"));
    expect(requestedURLs).toHaveLength(1);
  });

  it("revokes and clears cached blobs on credential changes and fetches fresh assets on rev changes", async () => {
    act(() => root.render(<PackagePersonaAvatar size={56} persona={look("r1")} current />));
    await flush();
    const r1Blob = img()?.getAttribute("src")!;
    expect(r1Blob).toMatch(/^blob:persona-face-/);

    // New rev fetches separately.
    act(() => root.render(<PackagePersonaAvatar size={56} persona={look("r2")} current />));
    await flush();
    const r2Blob = img()?.getAttribute("src")!;
    expect(r2Blob).not.toBe(r1Blob);
    expect(requestedURLs).toHaveLength(2);

    // Switching credentials revokes previously cached blobs.
    act(() => { setToken("tok-b"); });
    await flush();
    expect(revokedBlobs).toContain(r1Blob);
    expect(revokedBlobs).toContain(r2Blob);
    expect(img()?.getAttribute("src")).not.toBe(r2Blob);
  });

  it("evicts a broken blob, retries once with a fresh fetch, then falls back to MochiFace", async () => {
    act(() => root.render(<PackagePersonaAvatar size={56} persona={look("r1")} current />));
    await flush();
    const first = img()?.getAttribute("src")!;
    expect(first).toMatch(/^blob:persona-face-/);

    act(() => { img()?.dispatchEvent(new Event("error")); });
    await flush();
    expect(revokedBlobs).toContain(first);
    expect(dumpling()).toBe(false);
    const retried = img()?.getAttribute("src")!;
    expect(retried).toMatch(/^blob:persona-face-/);
    expect(retried).not.toBe(first);

    act(() => { img()?.dispatchEvent(new Event("error")); });
    await flush();
    expect(dumpling()).toBe(true);
  });
});
