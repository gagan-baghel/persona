// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "./api";
import { setCompatibilityFeatures } from "./compatibility";

const state = vi.hoisted(() => ({
  apiMock: vi.fn(),
  currentToken: "jd_synthetic_device_token",
  currentOwner: "owner-a",
  ownerListeners: new Set<(owner: string) => void>(),
}));

vi.mock("./api", async (orig) => {
  const actual = await orig<typeof import("./api")>();
  return {
    ...actual,
    api: (...args: unknown[]) => state.apiMock(...args),
    getToken: () => state.currentToken,
    credentialOwner: () => state.currentOwner,
    onCredentialChange: (cb: (owner: string) => void) => {
      state.ownerListeners.add(cb);
      return () => state.ownerListeners.delete(cb);
    },
    subscribeCredentialOwner: (cb: () => void) => {
      const fn = () => cb();
      state.ownerListeners.add(fn);
      return () => state.ownerListeners.delete(fn);
    },
  };
});

import {
  authHeaders,
  downloadHubFile,
  fetchWithAuth,
  fileOpenRoutePath,
  isHubApiURL,
  openSignedSocket,
  peekSignedURL,
  resetSignedURLCache,
  signSocketURL,
  signURL,
  wsAuthProtocols,
} from "./url-sign";

function switchOwner(nextOwner: string, nextToken: string) {
  state.currentOwner = nextOwner;
  state.currentToken = nextToken;
  state.ownerListeners.forEach((cb) => cb(nextOwner));
}

beforeEach(() => {
  state.apiMock.mockReset();
  state.currentToken = "jd_synthetic_device_token";
  state.currentOwner = "owner-a";
  setCompatibilityFeatures([]);
  resetSignedURLCache();
});

afterEach(() => {
  setCompatibilityFeatures([]);
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("url-sign", () => {
  it("batches concurrent signURL calls in the same microtask and caches until half-TTL", async () => {
    const exp = new Date(Date.now() + 5 * 60_000).toISOString();
    state.apiMock.mockImplementation(async (_path: string, init: { json: { urls: string[] } }) => ({
      urls: init.json.urls.map((u, i) => `${u}${u.includes("?") ? "&" : "?"}sig=v1.batch.${i}`),
      expires_at: exp,
    }));

    const a = "/api/v1/machines/m1/file/download?path=%2Fa.png&inline=1";
    const b = "/api/v1/machines/m1/file/thumb?path=%2Fb.png&size=256";
    const [sa, sb, saDup] = await Promise.all([signURL(a), signURL(b), signURL(a)]);

    expect(state.apiMock).toHaveBeenCalledTimes(1);
    expect(state.apiMock.mock.calls[0][0]).toBe("/auth/url-sign");
    expect(state.apiMock.mock.calls[0][1].json).toEqual({ urls: [a, b] });
    expect(sa).toBe(`${a}&sig=v1.batch.0`);
    expect(saDup).toBe(sa);
    expect(sb).toBe(`${b}&sig=v1.batch.1`);
    expect(sa).not.toContain(state.currentToken);

    // Warm cache returns synchronously via peekSignedURL and avoids a second request.
    expect(peekSignedURL(a)).toBe(sa);
    expect(await signURL(a)).toBe(sa);
    expect(state.apiMock).toHaveBeenCalledTimes(1);

    // Switching credentials immediately clears cached signed URLs.
    switchOwner("owner-b", "jd_other_device_token");
    expect(peekSignedURL(a)).toBeUndefined();
  });

  it("retries URLs individually when a batch fails with 403", async () => {
    const exp = new Date(Date.now() + 5 * 60_000).toISOString();
    state.apiMock.mockImplementation(async (_path: string, init: { json: { urls: string[] } }) => {
      const urls = init.json.urls;
      if (urls.includes("/api/v1/machines/m2/file/download?path=%2Fsecret")) {
        throw new ApiError(403, "forbidden", {}, true);
      }
      return { urls: urls.map((u) => `${u}&sig=v1.ok`), expires_at: exp };
    });

    const ok = "/api/v1/machines/m1/file/download?path=%2Fpublic";
    const denied = "/api/v1/machines/m2/file/download?path=%2Fsecret";
    const [r1, r2] = await Promise.allSettled([signURL(ok), signURL(denied)]);

    expect(r1.status).toBe("fulfilled");
    if (r1.status === "fulfilled") expect(r1.value).toBe(`${ok}&sig=v1.ok`);
    expect(r2.status).toBe("rejected");
  });

  it("passes non-hub URLs through unchanged and omits Authorization on non-hub fetchWithAuth", async () => {
    expect(isHubApiURL("https://example.com/a.png")).toBe(false);
    expect(isHubApiURL("data:image/png;base64,AA")).toBe(false);
    expect(await signURL("https://example.com/a.png")).toBe("https://example.com/a.png");

    const fetchSpy = vi.fn().mockResolvedValue(new Response("ok"));
    vi.stubGlobal("fetch", fetchSpy);

    await fetchWithAuth("https://example.com/a.png");
    expect(fetchSpy).toHaveBeenLastCalledWith("https://example.com/a.png");

    await fetchWithAuth("/api/v1/machines/m1/file/download?path=%2Fa.txt");
    const lastInit = fetchSpy.mock.calls[1][1] as RequestInit;
    expect((lastInit.headers as Headers).get("Authorization")).toBe(`Bearer ${state.currentToken}`);
    const range = authHeaders({ Range: "bytes=4-9", "X-Persona-Client-Protocol": "1" });
    expect(range.get("Range")).toBe("bytes=4-9");
    expect(range.get("X-Persona-Client")).toBe("web/1");
    expect(range.get("X-Persona-Client-Protocol")).toBe("2");
    expect(range.get("X-Persona-Min-Hub-Protocol")).toBe("1");
    expect(authHeaders().get("Authorization")).toBe(`Bearer ${state.currentToken}`);
  });

  it("encodes WebSocket subprotocol auth without placing tokens in URLs", () => {
    const protocols = wsAuthProtocols("jd_synthetic_token+1/2=");
    expect(protocols).toHaveLength(2);
    expect(protocols?.[0]).toBe("persona");
    expect(protocols?.[1]).toMatch(/^persona-auth\.[A-Za-z0-9_-]+$/);
    const decoded = atob(protocols![1].slice("persona-auth.".length).replace(/-/g, "+").replace(/_/g, "/"));
    expect(decoded).toBe("jd_synthetic_token+1/2=");
    expect(wsAuthProtocols("")).toBeUndefined();
  });

  it("signs ws:// and wss:// hub socket URLs on the hub origin and supports openSignedSocket", async () => {
    const wsProto = location.protocol === "https:" ? "wss:" : "ws:";
    const targetWS = `${wsProto}//${location.host}/api/v1/machines/m1/ports/5900/connect`;
    state.apiMock.mockResolvedValue({
      urls: ["/api/v1/machines/m1/ports/5900/connect?sig=v1.ws"],
      expires_at: new Date(Date.now() + 60_000).toISOString(),
    });
    const signed = await signSocketURL(targetWS);
    expect(signed).toBe(`${targetWS}?sig=v1.ws`);
    expect(signed).not.toContain(state.currentToken);

    const opened: string[] = [];
    class FakeWS {
      static CONNECTING = 0;
      static OPEN = 1;
      static CLOSING = 2;
      static CLOSED = 3;
      readyState = 0;
      binaryType: BinaryType = "blob";
      onopen: ((ev: Event) => void) | null = null;
      onmessage: ((ev: MessageEvent) => void) | null = null;
      onerror: ((ev: Event) => void) | null = null;
      onclose: ((ev: CloseEvent) => void) | null = null;
      constructor(url: string) {
        opened.push(url);
      }
      send() {}
      close() {
        this.readyState = 3;
      }
    }
    vi.stubGlobal("WebSocket", FakeWS);

    const sock = openSignedSocket(targetWS);
    sock.binaryType = "arraybuffer";
    await new Promise((r) => setTimeout(r, 10));
    expect(opened).toEqual([`${targetWS}?sig=v1.ws`]);
    sock.close();
  });

  it("refuses to sign WebSocket URLs whose host does not match the hub origin", async () => {
    state.apiMock.mockResolvedValue({
      urls: ["/api/v1/machines/m1/ports/5900/connect?sig=v1.ws"],
      expires_at: new Date(Date.now() + 60_000).toISOString(),
    });

    await expect(signSocketURL("wss://evil.example.com/api/v1/machines/m1/ports/5900/connect")).rejects.toThrow(/non-hub origin/i);
    await expect(signSocketURL("ws://localhost:9999/api/v1/machines/m1/ports/5900/connect")).rejects.toThrow(/non-hub origin/i);
    await expect(signSocketURL(`ws://user@${location.host}/api/v1/machines/m1/ports/5900/connect`)).rejects.toThrow(/non-hub origin/i);
    expect(state.apiMock).not.toHaveBeenCalled();

    // Also refuses cross-origin hosts in older-hub fallback mode so legacy ?token= never leaks to another host.
    setCompatibilityFeatures(["sessions_list"]);
    await expect(signSocketURL("wss://evil.example.com/api/v1/machines/m1/ports/5900/connect")).rejects.toThrow(/non-hub origin/i);

    // Refuses plaintext ws:// downgrade when the page itself is served over https://.
    const httpsLoc = new URL("https://hub.example.com/");
    vi.stubGlobal("location", httpsLoc);
    await expect(signSocketURL("ws://hub.example.com/api/v1/machines/m1/ports/5900/connect")).rejects.toThrow(/non-hub origin/i);
    vi.unstubAllGlobals();

    // openSignedSocket fails closed without constructing a WebSocket.
    const opened: string[] = [];
    class FakeWS {
      static CONNECTING = 0;
      static OPEN = 1;
      static CLOSING = 2;
      static CLOSED = 3;
      constructor(url: string) {
        opened.push(url);
      }
    }
    vi.stubGlobal("WebSocket", FakeWS);
    let errored = false;
    let closed = false;
    const sock = openSignedSocket("wss://evil.example.com/api/v1/machines/m1/ports/5900/connect");
    sock.onerror = () => { errored = true; };
    sock.onclose = () => { closed = true; };
    await new Promise((r) => setTimeout(r, 10));
    expect(opened).toEqual([]);
    expect(errored).toBe(true);
    expect(closed).toBe(true);
    expect(state.apiMock).not.toHaveBeenCalled();
  });

  it("falls back to Authorization-header fetching for media and legacy socket token only when hub lacks url_sign", async () => {
    const mediaPath = "/api/v1/machines/m1/file/thumb?path=%2Fa.png&size=256";
    const wsProto = location.protocol === "https:" ? "wss:" : "ws:";
    const targetWS = `${wsProto}//${location.host}/api/v1/machines/m1/ports/5900/connect`;

    const fetchSpy = vi.fn().mockImplementation(async () => new Response(new Blob(["png-bytes"], { type: "image/png" }), { status: 200 }));
    vi.stubGlobal("fetch", fetchSpy);
    const created: string[] = [];
    const revoked: string[] = [];
    const createSpy = vi.spyOn(URL, "createObjectURL").mockImplementation(() => {
      const next = `blob:http://localhost/fallback-${created.length + 1}`;
      created.push(next);
      return next;
    });
    const revokeSpy = vi.spyOn(URL, "revokeObjectURL").mockImplementation((u) => {
      revoked.push(u);
    });

    // 1. Hub advertised features without url_sign: skips /auth/url-sign entirely.
    setCompatibilityFeatures(["sessions_list", "file_thumb"]);
    const resolved = await signURL(mediaPath);
    expect(state.apiMock).not.toHaveBeenCalled();
    expect(fetchSpy).toHaveBeenCalledTimes(1);
    const authHdr = (fetchSpy.mock.calls[0][1]?.headers as Headers).get("Authorization");
    expect(authHdr).toBe(`Bearer ${state.currentToken}`);
    expect(resolved).toBe("blob:http://localhost/fallback-1");
    expect(resolved).not.toContain(state.currentToken);
    expect(peekSignedURL(mediaPath)).toBe("blob:http://localhost/fallback-1");

    // Relayed sockets fall back to ?token= on the hub origin against the older hub.
    const fallbackWS = await signSocketURL(targetWS);
    expect(state.apiMock).not.toHaveBeenCalled();
    expect(fallbackWS).toBe(`${targetWS}?token=${encodeURIComponent(state.currentToken)}`);

    // Streaming downloads also fall back to Authorization-header blob downloads without putting tokens in href.
    const dlClicks: { href: string; download: string }[] = [];
    const origClick = HTMLAnchorElement.prototype.click;
    HTMLAnchorElement.prototype.click = function clickSpy(this: HTMLAnchorElement) {
      dlClicks.push({ href: this.getAttribute("href") ?? "", download: this.download });
    };
    try {
      await downloadHubFile("/api/v1/machines/m1/file/download?path=%2Fnotes.txt", "notes.txt");
    } finally {
      HTMLAnchorElement.prototype.click = origClick;
    }
    expect(state.apiMock).not.toHaveBeenCalled();
    expect(dlClicks).toHaveLength(1);
    expect(dlClicks[0].href).toMatch(/^blob:/);
    expect(dlClicks[0].href).not.toContain(state.currentToken);
    expect(dlClicks[0].download).toBe("notes.txt");

    // Once the hub upgrades and advertises url_sign, blob cache is revoked and signing resumes.
    setCompatibilityFeatures(["sessions_list", "url_sign"]);
    expect(revoked).toContain("blob:http://localhost/fallback-1");
    expect(peekSignedURL(mediaPath)).toBeUndefined();
    state.apiMock.mockResolvedValue({
      urls: [`${mediaPath}&sig=v1.upgraded`],
      expires_at: new Date(Date.now() + 60_000).toISOString(),
    });
    expect(await signURL(mediaPath)).toBe(`${mediaPath}&sig=v1.upgraded`);
    expect(state.apiMock).toHaveBeenCalledTimes(1);

    // 2. Unknown features (before hello) with 404 from /auth/url-sign: falls back to Authorization fetch and remembers.
    setCompatibilityFeatures([]);
    resetSignedURLCache();
    state.apiMock.mockReset();
    fetchSpy.mockClear();
    state.apiMock.mockRejectedValue(new ApiError(404, "not found", {}, true));

    const from404 = await signURL(mediaPath);
    expect(state.apiMock).toHaveBeenCalledTimes(1);
    expect(fetchSpy).toHaveBeenCalledTimes(1);
    expect(from404).toBe("blob:http://localhost/fallback-3");

    // Subsequent socket sign reuses the cached unsupported state without another 404 POST.
    const wsFrom404 = await signSocketURL(targetWS);
    expect(state.apiMock).toHaveBeenCalledTimes(1);
    expect(wsFrom404).toBe(`${targetWS}?token=${encodeURIComponent(state.currentToken)}`);

    // 3. Modern hub 403/500 errors must NOT fall back to blob fetch or ?token=.
    resetSignedURLCache();
    state.apiMock.mockReset();
    fetchSpy.mockClear();
    state.apiMock.mockRejectedValue(new ApiError(403, "forbidden", {}, true));
    await expect(signURL(mediaPath)).rejects.toThrow(ApiError);
    await expect(signSocketURL(targetWS)).rejects.toThrow(ApiError);
    expect(fetchSpy).not.toHaveBeenCalled();

    createSpy.mockRestore();
    revokeSpy.mockRestore();
  });

  it("builds tokenless /file routes and triggers signed streaming downloads", async () => {
    const raw = "/api/v1/machines/m1/file/download?path=%2Frepo%2Fnotes.txt&cwd=%2Frepo&inline=1";
    const route = fileOpenRoutePath(raw);
    expect(route).toBe("/file?machine=m1&path=%2Frepo%2Fnotes.txt&cwd=%2Frepo&inline=1");
    expect(route).not.toContain("token=");
    expect(route).not.toContain("sig=");

    const dlRoute = fileOpenRoutePath("/api/v1/mail/messages/a/1/attachments/att1?mailbox=INBOX", { download: true, name: "report.pdf" });
    expect(dlRoute).toContain("/file?target=");
    expect(dlRoute).toContain("download=1");
    expect(dlRoute).not.toContain("token=");

    state.apiMock.mockResolvedValue({
      urls: [`${raw}&sig=v1.dl`],
      expires_at: new Date(Date.now() + 60_000).toISOString(),
    });
    const clicks: { href: string; download: string }[] = [];
    const origClick = HTMLAnchorElement.prototype.click;
    HTMLAnchorElement.prototype.click = function clickSpy(this: HTMLAnchorElement) {
      clicks.push({ href: this.getAttribute("href") ?? "", download: this.download });
    };
    try {
      await downloadHubFile(raw, "notes.txt");
    } finally {
      HTMLAnchorElement.prototype.click = origClick;
    }
    expect(clicks).toEqual([{ href: `${raw}&sig=v1.dl`, download: "notes.txt" }]);
  });

  it("ignores stale-owner completions without wiping the active owner cache or leaking blob URLs (#28291)", async () => {
    const exp = new Date(Date.now() + 5 * 60_000).toISOString();
    const pathA = "/api/v1/machines/m1/file/thumb?path=%2Fa.png&size=256";
    const pathB = "/api/v1/machines/m1/file/thumb?path=%2Fb.png&size=256";

    // 1. Stale batch response from owner-a must not wipe owner-b's warm cache.
    let resolveOwnerA!: (value: { urls: string[]; expires_at: string }) => void;
    state.apiMock
      .mockImplementationOnce(
        () =>
          new Promise<{ urls: string[]; expires_at: string }>((resolve) => {
            resolveOwnerA = resolve;
          }),
      )
      .mockResolvedValueOnce({
        urls: [`${pathB}&sig=v1.owner_b`],
        expires_at: exp,
      });

    const pendingA = signURL(pathA);
    await Promise.resolve();
    expect(state.apiMock).toHaveBeenCalledTimes(1);

    switchOwner("owner-b", "jd_owner_b_token");
    const signedB = await signURL(pathB);
    expect(signedB).toBe(`${pathB}&sig=v1.owner_b`);
    expect(peekSignedURL(pathB)).toBe(`${pathB}&sig=v1.owner_b`);

    resolveOwnerA({ urls: [`${pathA}&sig=v1.owner_a`], expires_at: exp });
    expect(await pendingA).toBe("");
    expect(peekSignedURL(pathB)).toBe(`${pathB}&sig=v1.owner_b`);
    expect(peekSignedURL(pathA)).toBeUndefined();

    // 2. Stale legacy-hub blob fetch from owner-b must revoke its blob and keep owner-c's blob intact.
    setCompatibilityFeatures(["sessions_list"]);
    const created: string[] = [];
    const revoked: string[] = [];
    vi.spyOn(URL, "createObjectURL").mockImplementation(() => {
      const next = `blob:http://localhost/blob-${created.length + 1}`;
      created.push(next);
      return next;
    });
    vi.spyOn(URL, "revokeObjectURL").mockImplementation((u) => {
      revoked.push(u);
    });

    let resolveFetchB!: (res: Response) => void;
    const fetchSpy = vi
      .fn()
      .mockImplementationOnce(
        () =>
          new Promise<Response>((resolve) => {
            resolveFetchB = resolve;
          }),
      )
      .mockResolvedValueOnce(new Response(new Blob(["c-bytes"], { type: "image/png" }), { status: 200 }));
    vi.stubGlobal("fetch", fetchSpy);

    const pendingBlobB = signURL(pathA);
    switchOwner("owner-c", "jd_owner_c_token");
    const blobC = await signURL(pathB);
    expect(blobC).toBe("blob:http://localhost/blob-1");
    expect(peekSignedURL(pathB)).toBe(blobC);

    resolveFetchB(new Response(new Blob(["b-bytes"], { type: "image/png" }), { status: 200 }));
    expect(await pendingBlobB).toBe("");
    expect(revoked).toContain("blob:http://localhost/blob-2");
    expect(revoked).not.toContain(blobC);
    expect(peekSignedURL(pathB)).toBe(blobC);

    // 3. Stale 404 from /auth/url-sign must not trigger a fallback fetch with the old token.
    setCompatibilityFeatures([]);
    resetSignedURLCache();
    state.apiMock.mockReset();
    fetchSpy.mockClear();

    let rejectOld404!: (err: unknown) => void;
    state.apiMock.mockImplementationOnce(
      () =>
        new Promise((_, reject) => {
          rejectOld404 = reject;
        }),
    );

    const pending404 = signURL(pathA);
    await Promise.resolve();
    switchOwner("owner-d", "jd_owner_d_token");
    rejectOld404(new ApiError(404, "not found", {}, true));
    expect(await pending404).toBe("");
    expect(fetchSpy).not.toHaveBeenCalled();
  });
});
