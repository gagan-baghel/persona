import { expect, MACHINE, test } from "./fixtures/mock-hub";

test("the session filter in machine settings applies only to that computer", async ({ openApp }) => {
  const page = await openApp();
  const other = { ...MACHINE, id: "studio", name: "Studio Mac" };
  const state: Record<string, { on: boolean; source: "machine" | "default" }> = {
    [MACHINE.id]: { on: false, source: "default" },
    [other.id]: { on: false, source: "default" },
  };
  const writes: Array<{ id: string; on: boolean }> = [];
  await page.route("**/api/v1/machines", (route) => route.fulfill({ json: { machines: [MACHINE, other] } }));
  await page.route("**/api/v1/machines/*/persona-session-filter", (route) => {
    const id = decodeURIComponent(new URL(route.request().url()).pathname.split("/").at(-2) ?? "");
    if (route.request().method() === "PUT") {
      const on = route.request().postDataJSON().on as boolean;
      state[id] = { on, source: "machine" };
      writes.push({ id, on });
    }
    return route.fulfill({ json: state[id] });
  });

  const openSettings = (id: string) => page.goto(`/machines/${id}/management`);
  const filter = page.getByRole("switch", { name: "Only show Persona sessions" });

  await openSettings(MACHINE.id);
  await expect(filter).toHaveAttribute("aria-checked", "false");
  await expect(page.getByText("Only applies to this computer.")).toBeVisible();
  await filter.click();
  await expect(filter).toBeEnabled();
  await expect(filter).toBeChecked();

  // The other computer keeps its own off state and can be toggled independently.
  await openSettings(other.id);
  await expect(filter).toHaveAttribute("aria-checked", "false");
  await filter.press("Space");
  await expect(filter).toBeEnabled();
  await expect(filter).toBeChecked();

  await openSettings(MACHINE.id);
  await expect(filter).toBeChecked();
  await filter.click();
  await expect(filter).toBeEnabled();
  await expect(filter).toHaveAttribute("aria-checked", "false");

  await openSettings(other.id);
  await expect(filter).toBeChecked();
  expect(writes).toEqual([
    { id: MACHINE.id, on: true },
    { id: other.id, on: true },
    { id: MACHINE.id, on: false },
  ]);
});

test("falls back to the legacy hub-wide session filter on older hubs", async ({ openApp }, testInfo) => {
  const page = await openApp();
  const other = { ...MACHINE, id: "studio", name: "Studio Mac" };
  let on = false;
  const writes: boolean[] = [];
  await page.route("**/api/v1/machines", (route) => route.fulfill({ json: { machines: [MACHINE, other] } }));
  await page.route("**/api/v1/machines/*/persona-session-filter", (route) => {
    testInfo.annotations.push({ type: "expected-http-404", description: route.request().url() });
    return route.fulfill({ status: 404, json: { error: "not found" } });
  });
  await page.route("**/api/v1/machines/persona-session-filter", (route) => {
    if (route.request().method() === "PUT") {
      on = route.request().postDataJSON().on;
      writes.push(on);
    }
    return route.fulfill({ json: { on, configured: writes.length > 0 } });
  });

  const openSettings = (id: string) => page.goto(`/machines/${id}/management`);
  const filter = page.getByRole("switch", { name: "Only show Persona sessions" });

  await openSettings(MACHINE.id);
  await expect(filter).toHaveAttribute("aria-checked", "false");
  await expect(page.getByText("For all computers on this hub")).toBeVisible();
  await filter.click();
  await expect(filter).toBeEnabled();
  await expect(filter).toBeChecked();

  await openSettings(other.id);
  await expect(filter).toBeChecked();
  expect(writes).toEqual([true]);
});
