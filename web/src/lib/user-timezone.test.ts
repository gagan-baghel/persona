// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from "vitest";

const api = vi.fn();
const getToken = vi.fn();
const onCredentialChange = vi.fn();

vi.mock("./api", () => ({
  api: (...a: unknown[]) => api(...a),
  getToken: (...a: unknown[]) => getToken(...a),
  isTemporaryViewSession: () => false,
  onCredentialChange: (...a: unknown[]) => onCredentialChange(...a),
}));

async function freshModule() {
  vi.resetModules();
  return import("./user-timezone");
}

beforeEach(() => {
  api.mockReset();
  getToken.mockReset();
  onCredentialChange.mockReset();
  api.mockResolvedValue({});
  getToken.mockReturnValue("saved-token");
});

describe("syncBrowserTimezone", () => {
  it("PUTs the browser IANA zone once with a credential", async () => {
    const m = await freshModule();
    expect(m.browserTimeZone()).toMatch(/^[A-Za-z][A-Za-z0-9_+-]*(\/[A-Za-z0-9_+-]+)*$/);
    await m.syncBrowserTimezone();
    expect(api).toHaveBeenCalledTimes(1);
    const [path, init] = api.mock.calls[0] as [string, { method: string; json: { timezone: string } }];
    expect(path).toBe("/assistant");
    expect(init.method).toBe("PUT");
    expect(init.json.timezone).toBe(m.browserTimeZone());
    await m.syncBrowserTimezone();
    expect(api).toHaveBeenCalledTimes(1);
  });

  it("sends no request without a token, then exactly one after a credential change (review finding 5)", async () => {
    getToken.mockReturnValue("");
    const m = await freshModule();
    m.startBrowserTimezoneSync();
    await Promise.resolve();
    await Promise.resolve();
    expect(api).not.toHaveBeenCalled();

    // The credential listener is registered; a login sets a token and fires it.
    expect(onCredentialChange).toHaveBeenCalledTimes(1);
    const listener = onCredentialChange.mock.calls[0]![0] as () => void;
    getToken.mockReturnValue("new-token");
    listener();
    await vi.waitFor(() => expect(api).toHaveBeenCalledTimes(1));
    const [, init] = api.mock.calls[0] as [string, { method: string }];
    expect(init.method).toBe("PUT");
  });

  it("allows a retry after a failed write", async () => {
    api.mockRejectedValueOnce(new Error("offline"));
    const m = await freshModule();
    await m.syncBrowserTimezone();
    expect(api).toHaveBeenCalledTimes(1);
    await m.syncBrowserTimezone();
    expect(api).toHaveBeenCalledTimes(2);
  });

  it("timezoneSyncReady resolves after the first credentialed sync settles", async () => {
    let resolvePut: () => void = () => {};
    api.mockReturnValueOnce(new Promise<void>((resolve) => { resolvePut = resolve; }));
    const m = await freshModule();
    void m.syncBrowserTimezone(); // starts the PUT and records firstSync
    const ready = m.timezoneSyncReady();
    let readySettled = false;
    void ready.then(() => { readySettled = true; });
    await Promise.resolve();
    expect(readySettled).toBe(false);
    resolvePut();
    await vi.waitFor(() => expect(readySettled).toBe(true));
  });
});
