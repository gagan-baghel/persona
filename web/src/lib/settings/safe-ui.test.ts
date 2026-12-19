import { describe, expect, it } from "vitest";
import { isSafeUiMode, preserveSafeUi } from "./safe-ui";

describe("safe UI", () => {
  it("requires the exact recovery value", () => {
    expect(isSafeUiMode("?safe_ui=1&tab=advanced")).toBe(true);
    expect(isSafeUiMode("?safe_ui=0&safe_ui=1")).toBe(true);
    for (const search of ["", "?safe_ui", "?safe_ui=0", "?safe_ui=true", "?SAFE_UI=1", "?next=safe_ui%3D1"]) {
      expect(isSafeUiMode(search)).toBe(false);
    }
  });

  it("preserves an encoded deep link, its query and hash on an SPA redirect", () => {
    const path = "/persona/kb/team%2Fmeeting?tab=details#agenda";
    expect(preserveSafeUi(path, new URL("https://hub.example.test/persona/?safe_ui=1")))
      .toBe("/persona/kb/team%2Fmeeting?tab=details&safe_ui=1#agenda");
    expect(preserveSafeUi(path, new URL("https://hub.example.test/persona/"))).toBe(path);
  });
});
