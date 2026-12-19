// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { AdmissionSettingsPage, AutomationPage, ModelsPageV2, preloadShownSettingsPage } from "./category-pages";
import { clearLastSettingsPage, writeLastSettingsPage } from "./last-page";

vi.mock("./GeneralPage", () => ({ GeneralPage: () => null }));

afterEach(() => {
  vi.restoreAllMocks();
  clearLastSettingsPage();
});

it("preloads the remembered subpage on bare entry and the explicit page instead on a deep link", () => {
  const admission = vi.spyOn(AdmissionSettingsPage, "preload").mockResolvedValue(undefined);
  const automation = vi.spyOn(AutomationPage, "preload").mockResolvedValue(undefined);
  const models = vi.spyOn(ModelsPageV2, "preload").mockResolvedValue(undefined);
  writeLastSettingsPage({ path: "/settings", search: "?tab=automation&sub=admission", hash: "" }, null);

  preloadShownSettingsPage(new URL("/settings/?safe_ui=1", location.origin));
  expect(admission).toHaveBeenCalledOnce();
  expect(automation).not.toHaveBeenCalled();
  expect(models).not.toHaveBeenCalled();

  preloadShownSettingsPage(new URL("/settings?tab=models&view=uses", location.origin));
  expect(models).toHaveBeenCalledOnce();
  expect(admission).toHaveBeenCalledOnce();
});
