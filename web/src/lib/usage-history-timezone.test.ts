// @vitest-environment jsdom
// Review finding 3: the first usage-history read must order after the profile timezone write.
import { beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
  api: vi.fn(),
  getToken: vi.fn(() => "saved-token"),
  onCredentialChange: vi.fn(),
}));

vi.mock("./api", () => ({
  api: (...a: unknown[]) => mocks.api(...a),
  getToken: () => mocks.getToken(),
  isTemporaryViewSession: () => false,
  onCredentialChange: (...a: unknown[]) => mocks.onCredentialChange(...a),
}));

import { syncBrowserTimezone } from "./user-timezone";
import { fetchUsageHours } from "./usage-history";

describe("usage reads await the timezone sync", () => {
  beforeEach(() => {
    mocks.api.mockReset();
    mocks.getToken.mockReturnValue("saved-token");
  });

  it("issues the usage request only after the delayed timezone PUT settles", async () => {
    let resolvePut: () => void = () => {};
    mocks.api.mockImplementation((path: string) => {
      if (path === "/assistant") {
        return new Promise((resolve) => {
          resolvePut = () => resolve({});
        });
      }
      if (String(path).startsWith("/usage/hours")) {
        return Promise.resolve({ usage: { zone: "Asia/Shanghai", hours: [], machines: [], agents: [], total: {} } });
      }
      return Promise.resolve({});
    });

    const sync = syncBrowserTimezone();
    await Promise.resolve();
    await Promise.resolve();

    const usage = fetchUsageHours(7);
    await Promise.resolve();
    await Promise.resolve();
    const usageStartedEarly = mocks.api.mock.calls.some(([p]) => String(p).startsWith("/usage/hours"));
    expect(usageStartedEarly).toBe(false);

    resolvePut();
    await sync;
    const hours = await usage;
    expect(hours.zone).toBe("Asia/Shanghai");

    const paths = mocks.api.mock.calls.map(([p]) => String(p));
    expect(paths.indexOf("/assistant")).toBeGreaterThanOrEqual(0);
    expect(paths.indexOf("/assistant")).toBeLessThan(paths.findIndex((p) => p.startsWith("/usage/hours")));
  });
});
