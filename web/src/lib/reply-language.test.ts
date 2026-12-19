import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { initI18n } from "../i18n";
import { offersTranslation } from "./reply-translation";

// The hub reads each reply's language off its text (server/internal/textlang, Item.text_lang); the web only compares it
// with the interface language, for each case of the file the hub and the iPhone read too (#21695).
const doc = JSON.parse(readFileSync(new URL("../../../spec/fixtures/reply-language/cases.json", import.meta.url), "utf8")) as {
  cases: { name: string; expected: { lang: string | null; offer: Record<string, boolean> } }[];
};

describe("offersTranslation", () => {
  it.each(doc.cases.flatMap((c) => Object.entries(c.expected.offer).map(([target, offer]) => [c.name, c.expected.lang, target, offer] as const)))(
    "%s (%s) under %s: %s", (_name, lang, target, offer) => {
      expect(offersTranslation(lang ?? undefined, target)).toBe(offer);
    });

  it("follows the interface language by default", async () => {
    await initI18n("zh-Hans");
    expect(offersTranslation("zh")).toBe(false);
    expect(offersTranslation("en")).toBe(true);
    await initI18n("en");
    expect(offersTranslation("en")).toBe(false);
  });
});
