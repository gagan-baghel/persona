// @vitest-environment jsdom
// A forward whose chat this page does not have (deleted, or another account's) still reads in full (#29430): in the
// box its words open in place, and in a sent bubble a click shows them instead of going to a chat that is not there.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { navigate } from "../../lib/router";
import type { Context } from "../../lib/turns";
import { ForwardBar } from "./ForwardBar";
import { ForwardBlock } from "./ForwardCard";

vi.mock("../../lib/router", async (orig) => ({ ...(await orig<typeof import("../../lib/router")>()), navigate: vi.fn() }));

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

const words = Array.from({ length: 12 }, (_, i) => `Line ${i + 1} of what was forwarded`).join("\n");
const gone: Context = { kind: "forward", title: "Claude", url: "persona://session/old-mac/deleted-chat", text: words, attrs: { author: "Claude", chat: "Release checks", msg: "item-7" } };

describe("a forward whose chat is not on this page", () => {
  it("opens its whole text in the sent bubble rather than a chat that is gone", async () => {
    act(() => root.render(<ForwardBlock c={gone} />));
    act(() => host.querySelector<HTMLButtonElement>("[data-forward] button")!.click());
    expect(navigate).not.toHaveBeenCalled();
    await vi.waitFor(() => expect(host.querySelector("[data-forward] [data-scroll-box]")).not.toBeNull());
    expect(host.querySelector("[data-forward] [aria-expanded=\"true\"]")?.textContent).toBe(t("chat-forward.collapse"));
  });

  it("shows its words over the box and opens them in place", () => {
    vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockImplementation(function (this: HTMLElement) { return this.hasAttribute("data-reference-text") ? 200 : 0; });
    vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockImplementation(function (this: HTMLElement) { return this.hasAttribute("data-reference-text") ? 40 : 0; });
    const onRemove = vi.fn();
    act(() => root.render(<ForwardBar forward={{ title: gone.title ?? "", text: gone.text, attrs: gone.attrs }} onRemove={onRemove} />));
    const bar = host.querySelector("[data-forward-bar]")!;
    expect(bar.querySelector("[data-reference-heading]")?.textContent).toContain("Release checks");
    const toggle = bar.querySelector<HTMLButtonElement>("[data-reference-toggle]")!;
    expect(toggle.textContent).toBe(t("chat-forward.show_all"));
    act(() => toggle.click());
    expect(bar.querySelector<HTMLElement>("[data-reference-text]")!.dataset.open).toBe("true");
    expect(bar.querySelector("[data-reference-text]")!.textContent).toContain("Line 12");
    act(() => bar.querySelector<HTMLButtonElement>(`button[aria-label="${t("chat-forward.remove")}"]`)!.click());
    expect(onRemove).toHaveBeenCalledOnce();
  });
});
