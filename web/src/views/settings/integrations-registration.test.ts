import { expect, it } from "vitest";
import { redirectLegacySettings } from "./nav";

it("keeps the owner, prefill and anchor when an old bookmark enters Integrations", () => {
  const prefill = encodeURIComponent(JSON.stringify({ region: "jp" }));
  const canonical = redirectLegacySettings(`?tab=extensions&extension=larkx%40work&set=${prefill}`, "#section");
  expect(canonical).toBe(`/settings?tab=integrations&manager=work&integration=ext%3Alarkx%40work&set=${prefill}#section`);
  expect(redirectLegacySettings(new URL(canonical!, "https://example.com").search, "#section")).toBeNull();
  expect(redirectLegacySettings("?tab=integrations&manager=work&integration=ext%3Alarkx%40home", "")).toBeNull();
});
