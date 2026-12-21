// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clearTemporaryViewToken, getTemporaryViewToken, getToken, isTemporaryViewSession, isViewLinkToken, setPairedToken, setTemporaryViewToken, setToken } from "./api";
import { openLinkedToken } from "./auth";
import { storeCredentials } from "./compatibility";

function jsonResp(status: number, body: Record<string, unknown>): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

describe("temporary read-only view tokens", () => {
  beforeEach(() => {
    clearTemporaryViewToken();
    storeCredentials("");
    sessionStorage.clear();
    localStorage.clear();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    clearTemporaryViewToken();
    storeCredentials("");
    sessionStorage.clear();
    localStorage.clear();
  });

  it("stores jv_ tokens only in sessionStorage and never writes localStorage", () => {
    setTemporaryViewToken("jv_ephemeral_abc");
    expect(isViewLinkToken("jv_ephemeral_abc")).toBe(true);
    expect(getTemporaryViewToken()).toBe("jv_ephemeral_abc");
    expect(getToken()).toBe("jv_ephemeral_abc");
    expect(isTemporaryViewSession()).toBe(true);
    expect(localStorage.getItem("persona.token")).toBeNull();
    expect(sessionStorage.getItem("persona.viewToken")).toBe("jv_ephemeral_abc");
  });

  it("reads no persisted credentials when this tab has no view link", () => {
    // The store asks at import, also under Node where there is no localStorage (#19641).
    const reads = vi.spyOn(Storage.prototype, "getItem");
    try {
      expect(isTemporaryViewSession()).toBe(false);
      expect(reads.mock.contexts).toContain(sessionStorage);
      expect(reads.mock.contexts).not.toContain(localStorage);
    } finally {
      reads.mockRestore();
    }
  });

  it("never lets a temporary view token override a persistent login", () => {
    setPairedToken("jd_persistent_1", "dev_1");
    setTemporaryViewToken("jv_ephemeral_abc");
    expect(getToken()).toBe("jd_persistent_1");
    expect(isTemporaryViewSession()).toBe(false);
  });

  it("clears the temporary view token on sign-in or sign-out", () => {
    setTemporaryViewToken("jv_ephemeral_abc");
    setPairedToken("jd_persistent_2", "dev_2");
    expect(getTemporaryViewToken()).toBe("");
    expect(isTemporaryViewSession()).toBe(false);

    storeCredentials("");
    setTemporaryViewToken("jv_ephemeral_xyz");
    expect(isTemporaryViewSession()).toBe(true);
    setToken("");
    expect(getToken()).toBe("");
    expect(getTemporaryViewToken()).toBe("");
    expect(isTemporaryViewSession()).toBe(false);
  });

  it("clears a rejected stale persistent credential so a valid jv_ view link takes effect", async () => {
    setPairedToken("jd_revoked_old", "dev_old");
    vi.stubGlobal("fetch", vi.fn(async (_url: string, init?: RequestInit) => {
      const auth = new Headers(init?.headers).get("Authorization");
      if (auth === "Bearer jd_revoked_old") return jsonResp(401, { error: "invalid token" });
      if (auth === "Bearer jv_valid_link") return jsonResp(200, { machines: [] });
      return jsonResp(401, { error: "invalid token" });
    }));

    await openLinkedToken("jv_valid_link");

    expect(localStorage.getItem("persona.token")).toBeNull();
    expect(localStorage.getItem("persona.tokenId")).toBeNull();
    expect(getToken()).toBe("jv_valid_link");
    expect(isTemporaryViewSession()).toBe(true);
  });

  it("clears a rejected stale persistent credential when the jv_ link is also expired", async () => {
    setPairedToken("jd_revoked_old", "dev_old");
    vi.stubGlobal("fetch", vi.fn(async () => jsonResp(401, { error: "invalid token" })));

    await expect(openLinkedToken("jv_expired_link")).rejects.toThrow("invalid token");

    expect(localStorage.getItem("persona.token")).toBeNull();
    expect(getToken()).toBe("");
    expect(isTemporaryViewSession()).toBe(false);
  });

  it("keeps a valid persistent credential intact when opening a jv_ view link", async () => {
    setPairedToken("jd_valid_now", "dev_live");
    const fetchMock = vi.fn(async (_url: string, init?: RequestInit) => {
      const auth = new Headers(init?.headers).get("Authorization");
      if (auth === "Bearer jd_valid_now") return jsonResp(200, { machines: [] });
      return jsonResp(401, { error: "unexpected" });
    });
    vi.stubGlobal("fetch", fetchMock);

    await openLinkedToken("jv_expired_link");

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(getToken()).toBe("jd_valid_now");
    expect(isTemporaryViewSession()).toBe(false);
    expect(getTemporaryViewToken()).toBe("");
  });

  it("reports an expired view link after a transient check without signing out", async () => {
    setPairedToken("jd_saved", "dev_saved");
    vi.stubGlobal("fetch", vi.fn()
      .mockResolvedValueOnce(jsonResp(500, { error: "busy" }))
      .mockResolvedValueOnce(jsonResp(401, { error: "invalid token" })));
    await expect(openLinkedToken("jv_expired_link")).rejects.toMatchObject({ status: 401 });
    expect(getToken()).toBe("jd_saved");
    expect(localStorage.getItem("persona.tokenId")).toBe("dev_saved");
    expect(localStorage.getItem("persona.lastSignOut")).toBeNull();
  });

  it("keeps the persistent credential when both checks fail with a non-auth server error", async () => {
    setPairedToken("jd_valid_offline", "dev_live");
    vi.stubGlobal("fetch", vi.fn(async () => jsonResp(500, { error: "hub busy", code: "internal" })));

    await expect(openLinkedToken("jv_valid_link")).rejects.toThrow("hub busy");

    expect(getToken()).toBe("jd_valid_offline");
    expect(isTemporaryViewSession()).toBe(false);
  });

  it("re-checks a transiently failed persistent credential before clearing it", async () => {
    setPairedToken("jd_flaky_valid", "dev_live");
    let persistentCalls = 0;
    vi.stubGlobal("fetch", vi.fn(async (_url: string, init?: RequestInit) => {
      const auth = new Headers(init?.headers).get("Authorization");
      if (auth === "Bearer jd_flaky_valid") {
        persistentCalls++;
        return persistentCalls === 1 ? jsonResp(500, { error: "temporary glitch", code: "internal" }) : jsonResp(200, { machines: [] });
      }
      if (auth === "Bearer jv_valid_link") return jsonResp(200, { machines: [] });
      return jsonResp(401, { error: "invalid token" });
    }));

    await openLinkedToken("jv_valid_link");

    expect(persistentCalls).toBe(2);
    expect(getToken()).toBe("jd_flaky_valid");
    expect(isTemporaryViewSession()).toBe(false);
    expect(getTemporaryViewToken()).toBe("");
  });

  it.each([409, 500, 503, 0, 401, 403])("handles persistent recheck %i independently of a valid view link", async status => {
    setPairedToken("jd_saved", "dev_saved");
    let checks = 0;
    vi.stubGlobal("fetch", vi.fn(async (_url: string, init?: RequestInit) => {
      if (new Headers(init?.headers).get("Authorization") === "Bearer jv_valid_link") return jsonResp(200, { machines: [] });
      if (++checks === 1) return jsonResp(500, { error: "busy" });
      if (!status) throw new TypeError("offline");
      return jsonResp(status, { error: "failed" });
    }));
    await openLinkedToken("jv_valid_link");
    expect(checks).toBeGreaterThanOrEqual(2);
    const rejected = status === 401 || status === 403;
    expect(getToken()).toBe(rejected ? "jv_valid_link" : "jd_saved");
    expect(localStorage.getItem("persona.tokenId")).toBe(rejected ? null : "dev_saved");
    expect(JSON.parse(localStorage.getItem("persona.lastSignOut") ?? "null")).toEqual(
      rejected ? { reason: "linked_token_auth_failed", timestamp: expect.any(Number) } : null);
  }, 15000);

  it.each(["http_401", "ws_4001", "user_logout"] as const)("records only reason and time for %s", reason => {
    setPairedToken("jd_saved", "dev_saved");
    setToken("", undefined, reason);
    expect(JSON.parse(localStorage.getItem("persona.lastSignOut")!)).toEqual({ reason, timestamp: expect.any(Number) });
  });
});
