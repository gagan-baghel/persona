// @vitest-environment jsdom
// A selected passage's one-shot translation (#20849), the cache the reply translation kept before #20777.
import { beforeEach, describe, expect, it, vi } from "vitest";

const request = vi.hoisted(() => vi.fn());
vi.mock("./api", async (original) => ({ ...await original<typeof import("./api")>(), api: request }));

import { initI18n } from "../i18n";
import { setToken } from "./api";
import { resetSelectionTranslationsForTests, translateSelectionText } from "./selection-translation";

let owner = 0;
beforeEach(async () => {
  await initI18n("en");
  resetSelectionTranslationsForTests();
  setToken(`test-selection-translation-${++owner}`);
  request.mockReset();
  request.mockResolvedValue({ text: "A translated passage" });
});

describe("a selection's translation", () => {
  it("shares both pending and completed requests without another model call", async () => {
    let resolve!: (value: { text: string }) => void;
    request.mockReturnValue(new Promise((done) => { resolve = done; }));
    const first = translateSelectionText("Original **passage**", "zh-Hans", "assistant");
    expect(translateSelectionText("Original **passage**", "zh-Hans", "assistant")).toBe(first);
    expect(request).toHaveBeenCalledExactlyOnceWith("/translate/message", {
      method: "POST", json: { text: "Original **passage**", target: "zh-Hans" },
      headers: { "X-Persona-Manager": "assistant" },
    });
    resolve({ text: "A translated passage" });
    await expect(first).resolves.toBe("A translated passage");
    await translateSelectionText("Original **passage**", "zh-Hans", "assistant");
    expect(request).toHaveBeenCalledTimes(1);
  });

  it("partitions source edits, target languages, managers and signed-in owners", async () => {
    await translateSelectionText("Original", "en", "assistant");
    await translateSelectionText("Edited", "en", "assistant");
    await translateSelectionText("Original", "ja", "assistant");
    await translateSelectionText("Original", "en", "other-assistant");
    setToken("test-another-owner");
    await translateSelectionText("Original", "en", "assistant");
    expect(request).toHaveBeenCalledTimes(5);
  });

  it("does not cache failures or empty translations, so an explicit retry can succeed", async () => {
    request.mockRejectedValueOnce(new Error("Offline")).mockResolvedValueOnce({ text: " " });
    await expect(translateSelectionText("Original", "en", "assistant")).rejects.toThrow("Offline");
    await expect(translateSelectionText("Original", "en", "assistant")).rejects.toThrow("Translation failed");
    await expect(translateSelectionText("Original", "en", "assistant")).resolves.toBe("A translated passage");
    expect(request).toHaveBeenCalledTimes(3);
  });
});
