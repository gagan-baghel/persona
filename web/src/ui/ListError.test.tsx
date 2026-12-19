// @vitest-environment jsdom
// A list whose read failed (docs/design/DESIGN_SYSTEM.md 3.10, 3.10.1): plain words in the red line, Retry, and the
// error as it came folded under "Original" beside Retry when the list has one (#24360). Without it, as before.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../i18n";
import { ListError } from "./ListError";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const buttons = () => [...host.querySelectorAll("button")];
const raw = "HTTP 500: upstream timed out";

describe("ListError", () => {
  it("says the plain words and offers Retry, with no fold when there is no original", () => {
    const retry = vi.fn();
    act(() => root.render(<ListError text="Couldn't load history." onRetry={retry} />));
    expect(host.querySelector('[role="alert"]')?.textContent).toBe("Couldn't load history.");
    expect(buttons().map((b) => b.textContent)).toEqual([t("sidebar.retry")]);
    act(() => buttons()[0]!.click());
    expect(retry).toHaveBeenCalledTimes(1);
  });

  it("folds the original under Original beside Retry, the red line keeping only the plain words", () => {
    act(() => root.render(<ListError text="Couldn't load history." original={raw} onRetry={vi.fn()} />));
    expect(host.querySelector('[role="alert"]')?.textContent).toBe("Couldn't load history.");
    expect(host.textContent).not.toContain(raw);
    const fold = buttons().find((b) => b.getAttribute("aria-expanded") !== null)!;
    expect(fold.textContent).toContain(t("ui-disclosure.raw"));
    expect(fold.getAttribute("aria-expanded")).toBe("false");

    act(() => fold.click());
    expect(fold.getAttribute("aria-expanded")).toBe("true");
    expect(host.querySelector("pre")?.textContent).toBe(raw);
    expect(host.querySelector("[data-copy-original]")).not.toBeNull();
  });
});
