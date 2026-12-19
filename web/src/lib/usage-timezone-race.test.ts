// @vitest-environment jsdom
// Independent review round 2, finding 1: the usage-read ordering gate must cover (a) a read that
// starts before app-after-render calls startBrowserTimezoneSync(), and (b) a credential/owner switch
// whose new PUT must be awaited by reads taken after the switch.
import { beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
  api: vi.fn(),
  getToken: vi.fn(),
  onCredentialChange: vi.fn(),
}));

vi.mock("./api", () => ({
  api: (...a: unknown[]) => mocks.api(...a),
  getToken: () => mocks.getToken(),
  isTemporaryViewSession: () => false,
  onCredentialChange: (...a: unknown[]) => mocks.onCredentialChange(...a),
}));

const flush = (ms = 5) => new Promise((r) => setTimeout(r, ms));

async function loadModules() {
  const timezone = await import("./user-timezone");
  const usageHistory = await import("./usage-history");
  return { timezone, usageHistory };
}

describe("usage reads await the current timezone sync (round 2 race windows)", () => {
  beforeEach(() => {
    vi.resetModules();
    mocks.api.mockReset();
    mocks.getToken.mockReset();
    mocks.getToken.mockReturnValue("owner-1-token");
    mocks.onCredentialChange.mockClear();
  });

  it("(a) a usage read started before startBrowserTimezoneSync waits for the on-demand PUT", async () => {
    let resolvePut: () => void = () => {};
    mocks.api.mockImplementation((path: string) => {
      if (path === "/assistant") {
        return new Promise<void>((resolve) => {
          resolvePut = () => resolve();
        });
      }
      if (String(path).startsWith("/usage/hours")) {
        return Promise.resolve({
          usage: { zone: "Asia/Shanghai", hours: [], machines: [], agents: [], total: {} },
        });
      }
      return Promise.resolve({});
    });

    const { timezone, usageHistory } = await loadModules();

    // The lazy Resources/Token Calendar chunk issues its read before app-after-render boots the sync.
    const usage = usageHistory.fetchUsageHours(7);
    await flush();

    const pathsBeforeStart = mocks.api.mock.calls.map(([p]) => String(p));
    expect(pathsBeforeStart.filter((p) => p === "/assistant")).toHaveLength(1);
    expect(pathsBeforeStart.some((p) => p.startsWith("/usage/hours"))).toBe(false);

    // The shell starter runs later; it must join the in-flight on-demand sync instead of issuing a second PUT.
    timezone.startBrowserTimezoneSync();
    await flush();
    expect(mocks.api.mock.calls.filter(([p]) => String(p) === "/assistant")).toHaveLength(1);

    resolvePut();
    const hours = await usage;
    expect(hours.zone).toBe("Asia/Shanghai");

    const paths = mocks.api.mock.calls.map(([p]) => String(p));
    const putIndex = paths.indexOf("/assistant");
    const usageIndex = paths.findIndex((p) => p.startsWith("/usage/hours"));
    expect(putIndex).toBeGreaterThanOrEqual(0);
    expect(usageIndex).toBeGreaterThan(putIndex);
  });

  it("(b) a read after a credential/owner switch waits for the new owner's delayed PUT", async () => {
    let resolvePut1: () => void = () => {};
    let resolvePut2: () => void = () => {};
    let putCount = 0;
    mocks.api.mockImplementation((path: string) => {
      if (path === "/assistant") {
        putCount += 1;
        if (putCount === 1) {
          return new Promise<void>((resolve) => {
            resolvePut1 = () => resolve();
          });
        }
        return new Promise<void>((resolve) => {
          resolvePut2 = () => resolve();
        });
      }
      if (String(path).startsWith("/usage/hours")) {
        return Promise.resolve({
          usage: { zone: "Asia/Shanghai", hours: [], machines: [], agents: [], total: {} },
        });
      }
      return Promise.resolve({});
    });

    const { timezone, usageHistory } = await loadModules();

    // First owner's shell sync starts and settles.
    timezone.startBrowserTimezoneSync();
    await flush();
    expect(mocks.api.mock.calls.filter(([p]) => String(p) === "/assistant")).toHaveLength(1);
    resolvePut1();
    await flush(10);

    // Credential/owner change: the listener resets the zone marker and starts a second, delayed PUT.
    mocks.getToken.mockReturnValue("owner-2-token");
    expect(mocks.onCredentialChange).toHaveBeenCalledTimes(1);
    const listener = mocks.onCredentialChange.mock.calls[0]![0] as () => void;
    listener();
    await flush();
    expect(mocks.api.mock.calls.filter(([p]) => String(p) === "/assistant")).toHaveLength(2);

    // The usage read after the switch must join the SECOND sync, not the first owner's settled promise.
    const usage = usageHistory.fetchUsageHours(7);
    await flush();
    expect(mocks.api.mock.calls.some(([p]) => String(p).startsWith("/usage/hours"))).toBe(false);

    resolvePut2();
    const hours = await usage;
    expect(hours.zone).toBe("Asia/Shanghai");

    const paths = mocks.api.mock.calls.map(([p]) => String(p));
    const putIndexes = paths.map((p, i) => (p === "/assistant" ? i : -1)).filter((i) => i >= 0);
    const secondPutIndex = putIndexes[putIndexes.length - 1]!;
    const usageIndex = paths.findIndex((p) => p.startsWith("/usage/hours"));
    expect(usageIndex).toBeGreaterThan(secondPutIndex);
  });

  it("(r3-a) a credential switch during an in-flight PUT starts the new owner PUT and reads wait for it", async () => {
    let resolvePut1: () => void = () => {};
    let resolvePut2: () => void = () => {};
    let putCount = 0;
    mocks.api.mockImplementation((path: string) => {
      if (path === "/assistant") {
        putCount += 1;
        if (putCount === 1) {
          return new Promise<void>((resolve) => {
            resolvePut1 = () => resolve();
          });
        }
        return new Promise<void>((resolve) => {
          resolvePut2 = () => resolve();
        });
      }
      if (String(path).startsWith("/usage/hours")) {
        return Promise.resolve({
          usage: { zone: "Asia/Shanghai", hours: [], machines: [], agents: [], total: {} },
        });
      }
      return Promise.resolve({});
    });

    const { timezone, usageHistory } = await loadModules();

    // Owner 1's PUT is delayed and still in flight when the credential switches.
    timezone.startBrowserTimezoneSync();
    await flush();
    expect(mocks.api.mock.calls.filter(([p]) => String(p) === "/assistant")).toHaveLength(1);

    mocks.getToken.mockReturnValue("owner-2-token");
    const listener = mocks.onCredentialChange.mock.calls[0]![0] as () => void;
    listener();
    await flush();

    // The listener must start owner 2's PUT instead of joining owner 1's in-flight attempt.
    expect(mocks.api.mock.calls.filter(([p]) => String(p) === "/assistant")).toHaveLength(2);

    // A usage read after the switch must await the newest (owner 2) attempt.
    const usage = usageHistory.fetchUsageHours(7);
    await flush();
    expect(mocks.api.mock.calls.some(([p]) => String(p).startsWith("/usage/hours"))).toBe(false);

    resolvePut2();
    const hours = await usage;
    expect(hours.zone).toBe("Asia/Shanghai");

    // Let the older attempt settle too; its late callback must not overwrite the newest attempt state.
    resolvePut1();
    await flush(10);

    const paths = mocks.api.mock.calls.map(([p]) => String(p));
    const putIndexes = paths.map((p, i) => (p === "/assistant" ? i : -1)).filter((i) => i >= 0);
    const secondPutIndex = putIndexes[1]!;
    const usageIndex = paths.findIndex((p) => p.startsWith("/usage/hours"));
    expect(usageIndex).toBeGreaterThan(secondPutIndex);
  });

  it("(r3-b) ensure detects a credential change in the window before the sync listener is registered", async () => {
    let resolvePut1: () => void = () => {};
    let resolvePut2: () => void = () => {};
    let putCount = 0;
    mocks.api.mockImplementation((path: string) => {
      if (path === "/assistant") {
        putCount += 1;
        if (putCount === 1) {
          return new Promise<void>((resolve) => {
            resolvePut1 = () => resolve();
          });
        }
        return new Promise<void>((resolve) => {
          resolvePut2 = () => resolve();
        });
      }
      if (String(path).startsWith("/usage/hours")) {
        return Promise.resolve({
          usage: { zone: "Asia/Shanghai", hours: [], machines: [], agents: [], total: {} },
        });
      }
      return Promise.resolve({});
    });

    const { timezone, usageHistory } = await loadModules();

    // A lazy usage module triggers the on-demand owner-1 sync before startBrowserTimezoneSync runs,
    // so no credential listener exists yet in this module instance.
    const firstRead = usageHistory.fetchUsageHours(7);
    await flush();
    expect(mocks.api.mock.calls.filter(([p]) => String(p) === "/assistant")).toHaveLength(1);
    expect(mocks.onCredentialChange).not.toHaveBeenCalled();

    // The credential changes in that window; the next read's ensure must notice the generation mismatch.
    mocks.getToken.mockReturnValue("owner-2-token");
    const secondRead = usageHistory.fetchUsageHours(7);
    await flush();
    expect(mocks.api.mock.calls.filter(([p]) => String(p) === "/assistant")).toHaveLength(2);
    expect(mocks.api.mock.calls.some(([p]) => String(p).startsWith("/usage/hours"))).toBe(false);

    // The shell starter now registers the listener and joins the current owner-2 attempt.
    timezone.startBrowserTimezoneSync();
    await flush();
    expect(mocks.onCredentialChange).toHaveBeenCalledTimes(1);
    expect(mocks.api.mock.calls.filter(([p]) => String(p) === "/assistant")).toHaveLength(2);

    resolvePut2();
    const hours2 = await secondRead;
    expect(hours2.zone).toBe("Asia/Shanghai");
    resolvePut1();
    const hours1 = await firstRead;
    expect(hours1.zone).toBe("Asia/Shanghai");
    await flush(10);

    const paths = mocks.api.mock.calls.map(([p]) => String(p));
    const putIndexes = paths.map((p, i) => (p === "/assistant" ? i : -1)).filter((i) => i >= 0);
    const usageIndexes = paths.map((p, i) => (p.startsWith("/usage/hours") ? i : -1)).filter((i) => i >= 0);
    expect(usageIndexes[0]).toBeGreaterThan(putIndexes[0]!);
    expect(usageIndexes[1]).toBeGreaterThan(putIndexes[1]!);
  });
});
