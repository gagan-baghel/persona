import { describe, expect, it } from "vitest";
import { optionPreviewText } from "./option-preview";

describe("optionPreviewText", () => {
  it("shows nothing for a missing or blank preview", () => {
    expect(optionPreviewText(undefined)).toBeUndefined();
    expect(optionPreviewText(null)).toBeUndefined();
    expect(optionPreviewText(" \n\t\n")).toBeUndefined();
    expect(optionPreviewText("```\n\n```")).toBeUndefined();
  });

  it("keeps a mockup's lines and indentation, without blank lines at its ends", () => {
    expect(optionPreviewText("\n\n  ● Parent 0/4\n    ● Child  done\n    ○ Other  not started\n  \n")).toBe("  ● Parent 0/4\n    ● Child  done\n    ○ Other  not started");
  });

  it("takes the fence off a preview that is one fenced block", () => {
    expect(optionPreviewText("```ts\nconst limit = 4;\n  return limit;\n```")).toBe("const limit = 4;\n  return limit;");
    expect(optionPreviewText("~~~\nkey: value\n~~~\n")).toBe("key: value");
  });

  it("keeps the fences of a preview with more than one block", () => {
    const two = "```\na\n```\ntext\n```\nb\n```";
    expect(optionPreviewText(two)).toBe(two);
  });
});
