import { afterEach, expect, it, vi } from "vitest";
const mocks = vi.hoisted(() => ({ api: vi.fn(), refresh: vi.fn(), take: vi.fn(), end: vi.fn(), owner: "owner-a" }));
vi.mock("./api", () => ({ api: mocks.api, credentialOwner: () => mocks.owner, enc: encodeURIComponent }));
vi.mock("./manager-choice", () => ({ MANAGER_HEADER: "X-Persona-Manager" }));
vi.mock("./usage-refresh", () => ({ refreshUsageWindows: mocks.refresh }));
vi.mock("./usage-windows", () => ({ startUsageRefresh: (owner: string) => ({ current: () => owner === mocks.owner, take: mocks.take, end: mocks.end }) }));
import { queryAGYQuota } from "./manual-quota";
import { MANAGER_HEADER } from "./manager-choice";
afterEach(() => { mocks.api.mockReset(); mocks.refresh.mockReset(); mocks.take.mockReset(); mocks.end.mockReset(); mocks.owner = "owner-a"; });
it("queries the selected machine and launcher under its manager and reads collected windows only", async () => {
  const reading = { accounts: [{ id: "native-account" }] };
  mocks.api.mockResolvedValueOnce({ records: [] }).mockResolvedValueOnce(reading);
  await queryAGYQuota("machine-a", "agy", "manager-a");
  expect(mocks.api).toHaveBeenNthCalledWith(1, expect.stringContaining("machine=machine-a&launcher=agy"), expect.objectContaining({ method: "POST", headers: { [MANAGER_HEADER]: "manager-a" } }));
  expect(mocks.api.mock.calls[0][0]).toMatch(/^\/launchers\/health\/quota\/check\?/);
  expect(mocks.api).toHaveBeenNthCalledWith(2, "/usage/windows", { cache: "no-store" });
  expect(mocks.take).toHaveBeenCalledWith(reading);
  expect(mocks.end).toHaveBeenCalledTimes(1);
  expect(mocks.refresh).not.toHaveBeenCalled();
});
it("does not read a replacement credential's quota after an older check returns", async () => {
  mocks.api.mockImplementation(async () => { mocks.owner = "owner-b"; return {}; });
  await expect(queryAGYQuota()).rejects.toMatchObject({ name: "AbortError" });
  expect(mocks.api).toHaveBeenCalledTimes(1);
  expect(mocks.take).not.toHaveBeenCalled();
});
it("propagates a failed readback instead of reporting refreshed readings", async () => {
  mocks.api.mockResolvedValueOnce({ records: [] }).mockRejectedValueOnce(new Error("readback unavailable"));
  await expect(queryAGYQuota()).rejects.toThrow("readback unavailable");
  expect(mocks.take).not.toHaveBeenCalled();
  expect(mocks.end).toHaveBeenCalledTimes(1);
});
it("fences a readback superseded by another credential", async () => {
  mocks.api.mockResolvedValueOnce({ records: [] }).mockImplementationOnce(async () => { mocks.owner = "owner-b"; return { accounts: [] }; });
  await expect(queryAGYQuota()).rejects.toMatchObject({ name: "AbortError" });
  expect(mocks.take).not.toHaveBeenCalled();
  expect(mocks.end).toHaveBeenCalledTimes(1);
});
