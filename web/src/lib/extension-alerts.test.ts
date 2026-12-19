// @vitest-environment node
// Extension alert categories (#13402): the list read unwraps the wire answer and hides on a 404 or any failure, and
// a toggle goes through the existing contribution PUT with the category's extension and point ids.
import { afterEach, describe, expect, it, vi } from "vitest";
import fixture from "../../../spec/fixtures/extension-notifications/categories.json";
import { ApiError } from "./api";
import type { ExtensionAlertCategory } from "./extension-notifications-wire";

const apiMock = vi.hoisted(() => vi.fn());
const slotsRefresh = vi.hoisted(() => vi.fn());
const hub = vi.hoisted(() => ({ features: ["extensions"] as string[] }));

vi.mock("./api", async (original) => ({
  ...(await original<typeof import("./api")>()),
  api: apiMock,
}));
vi.mock("./store", async (importOriginal) => {
  const m = await importOriginal<typeof import("./store")>();
  return { ...m, getState: () => ({ ...m.getState(), features: hub.features }) };
});
vi.mock("./extension-slots", async (importOriginal) => {
  const m = await importOriginal<typeof import("./extension-slots")>();
  return { ...m, refreshExtensionPlaces: slotsRefresh };
});

const { loadAlertCategories, setAlertCategory, EXTENSION_NOTIFY_CATEGORIES_FEATURE } = await import("./extension-alerts");

const categories = fixture.cases[0].expected.categories.categories as unknown as ExtensionAlertCategory[];

afterEach(() => {
  apiMock.mockReset();
  slotsRefresh.mockReset();
  hub.features = ["extensions"];
});

describe("extension alert categories", () => {
  it("uses the feature flag name the hub announces", () => {
    expect(EXTENSION_NOTIFY_CATEGORIES_FEATURE).toBe("extension_notify_categories");
  });

  it("reads the category list from the manager route and unwraps the categories", async () => {
    apiMock.mockResolvedValueOnce(fixture.cases[0].expected.categories);
    const list = await loadAlertCategories();
    expect(list).toEqual(categories);
    expect(apiMock).toHaveBeenCalledTimes(1);
    expect(apiMock.mock.calls[0][0]).toBe("/extensions/-/notification-categories");
  });

  it("returns null on a 404 (older manager or hub)", async () => {
    apiMock.mockRejectedValueOnce(new ApiError(404, "not found", {}));
    await expect(loadAlertCategories()).resolves.toBeNull();
  });

  it("returns null on any read failure so the section stays hidden", async () => {
    apiMock.mockRejectedValueOnce(new Error("network down"));
    await expect(loadAlertCategories()).resolves.toBeNull();
  });

  it("toggles a category through the contribution PUT path and body", async () => {
    apiMock.mockResolvedValueOnce({});
    const category = categories[1]; // health-reminders / hydration, enabled and disableable
    await setAlertCategory(category, false);
    const put = apiMock.mock.calls.find((call) => call[1]?.method === "PUT");
    expect(put).toBeDefined();
    expect(put?.[0]).toBe(
      "/extensions/health-reminders/-/contributions/notification_categories/hydration?entry_lists=1&object_lists=1",
    );
    expect(put?.[1]).toMatchObject({ method: "PUT", json: { enabled: false } });
    expect(slotsRefresh).toHaveBeenCalled();
  });

  it("sends the on body for a switched-off category", async () => {
    apiMock.mockResolvedValueOnce({});
    const category = categories[2]; // movement, enabled: false
    await setAlertCategory(category, true);
    const put = apiMock.mock.calls.find((call) => call[1]?.method === "PUT");
    expect(put?.[0]).toContain("/extensions/health-reminders/-/contributions/notification_categories/movement");
    expect(put?.[1].json).toEqual({ enabled: true });
  });

  it("pins the loaded generation's credential context onto the PUT when the caller verifies it", async () => {
    apiMock.mockResolvedValueOnce({});
    const category = categories[1]; // health-reminders / hydration
    const isCurrent = () => true;
    await setAlertCategory(category, false, { token: "test-token-a", tokenOwner: "credential-7", isAuthContextCurrent: isCurrent });
    const put = apiMock.mock.calls.find((call) => call[1]?.method === "PUT");
    expect(put?.[1]).toMatchObject({
      method: "PUT",
      json: { enabled: false },
      token: "test-token-a",
      tokenOwner: "credential-7",
      isAuthContextCurrent: isCurrent,
    });
  });
});
