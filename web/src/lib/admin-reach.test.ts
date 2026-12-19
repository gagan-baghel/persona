import { afterEach, describe, expect, it, vi } from "vitest";
import { adminReachable, resetAdminReachForTest } from "./admin-reach";

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

afterEach(() => resetAdminReachForTest());

describe("adminReachable (#21792)", () => {
  it("is true when the admin page's own state answers", async () => {
    const fetcher = vi.fn(async () => json(200, { password_set: true, logged_in: false, can_setup: false }));
    expect(await adminReachable(fetcher as unknown as typeof fetch)).toBe(true);
    expect(fetcher).toHaveBeenCalledWith("/api/v1/admin/state", expect.objectContaining({ credentials: "same-origin", cache: "no-store" }));
  });

  it("is false when the app API answers instead (out of the admin scope)", async () => {
    expect(await adminReachable((async () => json(401, { code: "invalid_token" })) as unknown as typeof fetch)).toBe(false);
    resetAdminReachForTest();
    expect(await adminReachable((async () => json(404, { error: "not found" })) as unknown as typeof fetch)).toBe(false);
  });

  it("is false for a 200 that is not the admin state, and when the request fails", async () => {
    expect(await adminReachable((async () => new Response("<!doctype html><title>Persona</title>", { status: 200 })) as unknown as typeof fetch)).toBe(false);
    resetAdminReachForTest();
    expect(await adminReachable((async () => { throw new TypeError("offline"); }) as unknown as typeof fetch)).toBe(false);
  });

  it("asks once per page load", async () => {
    const fetcher = vi.fn(async () => json(200, { password_set: false }));
    await adminReachable(fetcher as unknown as typeof fetch);
    await adminReachable(fetcher as unknown as typeof fetch);
    expect(fetcher).toHaveBeenCalledTimes(1);
  });
});
