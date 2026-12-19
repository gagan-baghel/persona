// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from "vitest";
import { getQuotes, setQuotes, storedQuotes, trimQuoteMemory, type DraftQuote } from "./drafts";

const image = { id: "img1", name: "shot.png", mime: "image/png", data: btoa("image bytes") };
const quote = (text: string): DraftQuote => ({ text, images: [image] });

beforeEach(() => localStorage.clear());

describe("quote memory bounds", () => {
  it("evicts old unmounted quote states and reloads their text without images", () => {
    setQuotes("m/a", [quote("first")]);
    setQuotes("m/b", [quote("second")]);

    expect(trimQuoteMemory(1, Number.POSITIVE_INFINITY, "m/b")).toEqual(["m/a"]);
    expect(getQuotes("m/b").list[0].text).toBe("second");
    expect(storedQuotes("m/a")[0].text).toBe("first");
    expect(storedQuotes("m/a")[0].images).toBeUndefined();
  });

  it("uses the character budget instead of only the conversation count", () => {
    setQuotes("m/a", [quote("aaaa")]);
    setQuotes("m/b", [quote("bbbb")]);

    expect(trimQuoteMemory(50, 1, "m/b")).toEqual(["m/a"]);
  });
});
