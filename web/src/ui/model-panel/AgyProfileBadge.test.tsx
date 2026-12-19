// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { AgyProfileBadge, parseAgyLauncher } from "./AgyProfileBadge";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const mount = (el: React.ReactElement) => {
  act(() => root.render(el));
  return host;
};

describe("parseAgyLauncher", () => {
  it("returns default for id 'agy'", () => {
    expect(parseAgyLauncher("agy", "agy")).toEqual({ profileId: "agy", isDefault: true });
  });
  it("returns managed for 'agy@work'", () => {
    expect(parseAgyLauncher("agy@work", "agy")).toEqual({ profileId: "work", isDefault: false });
  });
  it("ignores non-agy ids even if engine is agy", () => {
    expect(parseAgyLauncher("claude", "agy")).toBeNull();
  });
  it("returns null when engine is not agy and id does not start with agy", () => {
    expect(parseAgyLauncher("codex", "codex")).toBeNull();
  });
  it("rejects the bare prefix 'agy@'", () => {
    expect(parseAgyLauncher("agy@", "agy")).toBeNull();
  });
});

describe("AgyProfileBadge", () => {
  it("renders nothing for non-agy launchers", () => {
    const h = mount(<AgyProfileBadge id="claude" engine="claude" />);
    expect(h.querySelector("[data-agy-profile-badge]")).toBeNull();
  });
  it("renders default badge for id 'agy'", () => {
    const h = mount(<AgyProfileBadge id="agy" engine="agy" />);
    const el = h.querySelector("[data-agy-profile-badge]");
    expect(el).not.toBeNull();
    expect(el!.getAttribute("data-profile-id")).toBe("agy");
    expect(el!.className).toContain("ai");
  });
  it("renders managed profile badge for 'agy@work'", () => {
    const h = mount(<AgyProfileBadge id="agy@work" engine="agy" />);
    const el = h.querySelector("[data-agy-profile-badge]");
    expect(el).not.toBeNull();
    expect(el!.getAttribute("data-profile-id")).toBe("work");
    expect(el!.className).toContain("accent");
  });
});
