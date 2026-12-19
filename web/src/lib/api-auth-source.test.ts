// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const edge = vi.hoisted(() => ({ reload: vi.fn() }));
vi.mock("./edge-auth", async (original) => ({ ...await original<typeof import("./edge-auth")>(), reloadForSignIn: edge.reload }));

import { api, getToken, handleUnauthorized, latestHttp401Diagnostics, setToken } from "./api";
import { pathPattern as hookPathPattern, setErrorSink } from "./error-hook";
import { pathPattern as fullPathPattern } from "./error-reports";

const unauthorized = vi.fn();

const responses = {
  plain401: () => new Response("denied", { status: 401, headers: { "Content-Type": "text/plain; charset=utf-8" } }),
  empty401: () => new Response(null, { status: 401 }),
  html401: () => new Response("<html>sign in</html>", { status: 401, headers: { "Content-Type": "text/html" } }),
  plain403: () => new Response("denied", { status: 403, headers: { "Content-Type": "text/plain" } }),
  plain407: () => new Response("denied", { status: 407, headers: { "Content-Type": "text/plain" } }),
  html511: () => new Response("<html>network sign in</html>", { status: 511, headers: { "Content-Type": "text/html; charset=utf-8" } }),
  hubPlain: (status: number) => new Response("relayed upstream error", {
    status,
    headers: { "Content-Type": "text/plain", "X-Request-Id": "1234abcd" },
  }),
  unavailable503: () => new Response(JSON.stringify({ error: "token store unavailable", code: "token_store_unavailable" }), {
    status: 503,
    headers: { "Content-Type": "application/json", "X-Request-Id": "1234abcd" },
  }),
  hub401: (marked: boolean) => new Response(JSON.stringify({ error: "invalid token", code: "invalid_token" }), {
    status: 401,
    headers: { "Content-Type": "application/json; charset=utf-8", ...(marked ? { "X-Persona-Auth": "rejected" } : {}) },
  }),
};

const calls = {
  "shared GET": () => api("/sessions", { timeout: 0 }),
  request: () => api("/sessions", { method: "POST", json: {}, timeout: 0 }),
};

beforeEach(() => {
  localStorage.clear();
  setToken("synthetic-a", "dev_synthetic");
  unauthorized.mockReset();
  unauthorized.mockImplementation((reason?: "http_401" | "ws_4001") => {
    setToken("", undefined, reason, reason === "http_401" ? latestHttp401Diagnostics() : undefined);
  });
  edge.reload.mockReset();
  handleUnauthorized(unauthorized);
});

afterEach(() => {
  handleUnauthorized(() => {});
  vi.unstubAllGlobals();
  setToken("");
});

function answer(response: Response) {
  vi.stubGlobal("fetch", vi.fn(async () => response));
}

describe("proxy auth failures never end the Hub session", () => {
  for (const [mode, call] of Object.entries(calls)) {
    it.each([
      ["plain401", 401],
      ["empty401", 401],
      ["html401", 401],
      ["plain403", 403],
      ["plain407", 407],
      ["html511", 511],
    ] as const)(`${mode}: %s only reloads the edge sign-in`, async (kind, status) => {
      answer(responses[kind]());
      await expect(call()).rejects.toMatchObject({ status });
      expect(getToken()).toBe("synthetic-a");
      expect(localStorage.getItem("persona.token")).toBe("synthetic-a");
      expect(localStorage.getItem("persona.tokenId")).toBe("dev_synthetic");
      expect(unauthorized).not.toHaveBeenCalled();
      expect(edge.reload).toHaveBeenCalledTimes(1);
      expect(localStorage.getItem("persona.lastSignOut")).toBeNull();
    });

    it.each([401, 403, 407, 511])(`${mode}: a Hub-relayed plain %s error is not an edge interception`, async (status) => {
      answer(responses.hubPlain(status));
      await expect(call()).rejects.toMatchObject({ status });
      expect(getToken()).toBe("synthetic-a");
      expect(unauthorized).not.toHaveBeenCalled();
      expect(edge.reload).not.toHaveBeenCalled();
      expect(localStorage.getItem("persona.lastSignOut")).toBeNull();
    });

    it(`${mode}: a retryable 503 never clears the credential`, async () => {
      answer(responses.unavailable503());
      await expect(call()).rejects.toMatchObject({ status: 503, code: "token_store_unavailable" });
      expect(getToken()).toBe("synthetic-a");
      expect(localStorage.getItem("persona.token")).toBe("synthetic-a");
      expect(localStorage.getItem("persona.tokenId")).toBe("dev_synthetic");
      expect(unauthorized).not.toHaveBeenCalled();
      expect(edge.reload).not.toHaveBeenCalled();
      expect(localStorage.getItem("persona.lastSignOut")).toBeNull();
    });
  }

  it("a JSON 401 without a Hub error body is not a confirmed credential refusal", async () => {
    answer(new Response("{}", { status: 401, headers: { "Content-Type": "application/json" } }));
    await expect(calls["shared GET"]()).rejects.toMatchObject({ status: 401 });
    expect(getToken()).toBe("synthetic-a");
    expect(unauthorized).not.toHaveBeenCalled();
    expect(edge.reload).not.toHaveBeenCalled();
    expect(localStorage.getItem("persona.lastSignOut")).toBeNull();
  });
});

describe("confirmed Hub 401 responses sign out with redacted diagnostics", () => {
  it.each([
    ["new Hub marker", true],
    ["legacy Hub JSON error", false],
  ])("%s", async (_name, marked) => {
    answer(responses.hub401(marked));
    await expect(api("/sessions/machine-secret/session-secret?token=query-secret", { timeout: 0 }))
      .rejects.toMatchObject({ status: 401 });

    expect(getToken()).toBe("");
    expect(localStorage.getItem("persona.token")).toBeNull();
    expect(localStorage.getItem("persona.tokenId")).toBeNull();
    const raw = localStorage.getItem("persona.lastSignOut");
    expect(raw).toBeTruthy();
    const record = JSON.parse(raw!);
    expect(record).toMatchObject({
      reason: "http_401",
      status: 401,
      contentType: "application/json",
      isJson: true,
      route: "/sessions/:id/:id",
    });
    expect(JSON.stringify(record)).not.toMatch(/machine-secret|session-secret|query-secret|dev_synthetic|synthetic-a/);
  });

  it("reads a legacy JSON error body even when the response omits Content-Type", async () => {
    answer(new Response(JSON.stringify({ error: "invalid token" }), { status: 401 }));
    await expect(calls.request()).rejects.toMatchObject({ status: 401 });
    expect(unauthorized).toHaveBeenCalledWith("http_401");
    expect(edge.reload).not.toHaveBeenCalled();
  });

  it("the request path forwards the same diagnostics", async () => {
    answer(responses.hub401(true));
    await expect(calls.request()).rejects.toMatchObject({ status: 401 });
    const record = JSON.parse(localStorage.getItem("persona.lastSignOut")!);
    expect(record).toMatchObject({ reason: "http_401", status: 401, route: "/sessions", isJson: true });
  });

  it("redacts unknown route segments before error-reports loads and delegates once registered", () => {
    setErrorSink(null);
    expect(hookPathPattern("/secret-root/secret-id?token=query-secret")).toBe("/:id/:id");
    expect(hookPathPattern("/api/v1/machines/my-box/sessions/s1/items/abc/full")).toBe("/machines/:id/:id/:id/:id/:id/:id");
    setErrorSink({
      navigation() {},
      request() {},
      boundary() {},
      error() {},
      pathPattern: fullPathPattern,
    });
    try {
      expect(hookPathPattern("/api/v1/machines/my-box/sessions/s1/items/abc/full")).toBe("/machines/:id/sessions/:id/items/:id/full");
    } finally {
      setErrorSink(null);
    }
  });
});
