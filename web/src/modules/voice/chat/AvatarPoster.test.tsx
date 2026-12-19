// @vitest-environment jsdom
// The avatar's poster in the call's square (docs/assistant/voice.md 5.13 "Poster"): it fades in once, a new portrait
// mid-call takes its place without a blank, a picture ready before it mounted shows at once, and one that fails is
// reported so the call shows its own avatar.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AvatarPoster } from "./AvatarPoster";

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
  vi.restoreAllMocks();
});

const img = () => host.querySelector<HTMLImageElement>('[data-testid="poster"]')!;

describe("AvatarPoster", () => {
  it("fades in once, then a new portrait replaces it in place without dropping to blank", () => {
    act(() => root.render(<AvatarPoster url="blob:p1" hidden={false} testID="poster" />));
    expect(img().className).toContain("opacity-0");
    act(() => void img().dispatchEvent(new Event("load")));
    expect(img().className).toContain("opacity-100");
    act(() => root.render(<AvatarPoster url="blob:p2" hidden={false} testID="poster" />));
    expect(img().getAttribute("src")).toBe("blob:p2");
    expect(img().className).toContain("opacity-100");
  });

  it("shows a picture that was already decoded before it mounted, with no load event", () => {
    vi.spyOn(HTMLImageElement.prototype, "complete", "get").mockReturnValue(true);
    vi.spyOn(HTMLImageElement.prototype, "naturalWidth", "get").mockReturnValue(512);
    act(() => root.render(<AvatarPoster url="blob:p1" hidden={false} testID="poster" />));
    expect(img().className).toContain("opacity-100");
  });

  it("reports a picture that does not load", () => {
    const onBroken = vi.fn();
    act(() => root.render(<AvatarPoster url="blob:gone" hidden={false} testID="poster" onBroken={onBroken} />));
    act(() => void img().dispatchEvent(new Event("error")));
    expect(onBroken).toHaveBeenCalledWith("blob:gone");
  });
});
