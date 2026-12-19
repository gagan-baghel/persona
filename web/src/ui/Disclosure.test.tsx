// @vitest-environment jsdom
// The one fold of the web (docs/design/DESIGN_SYSTEM.md 3.10.1): four kinds of words and no others, a quiet button that
// says whether it is open, and what it holds mounted only once it opens. ErrorNotice's details and its original text
// (with Copy) are the same fold.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../i18n";

const copied = vi.hoisted(() => vi.fn(async () => true));
vi.mock("./atoms", async (original) => ({ ...(await original<typeof import("./atoms")>()), copyText: copied }));

import { Button } from "./atoms";
import { Disclosure, disclosureLabel } from "./Disclosure";
import { ErrorDetailsText, ErrorNotice } from "./ErrorNotice";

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
  copied.mockClear();
});

const button = () => host.querySelector("button")!;

describe("disclosureLabel", () => {
  it("has four kinds of words, each folding back to Hide / Show less; the original keeps its name", () => {
    expect(disclosureLabel("details", false)).toBe(t("ui-disclosure.details"));
    expect(disclosureLabel("details", true)).toBe(t("ui-disclosure.hide"));
    expect(disclosureLabel("full", false)).toBe(t("ui-disclosure.full_text"));
    expect(disclosureLabel("full", true)).toBe(t("ui-disclosure.show_less"));
    expect(disclosureLabel("all", false, 7)).toBe(t("ui-disclosure.show_all", { count: 7 }));
    expect(disclosureLabel("all", false, 7)).toContain("7");
    expect(disclosureLabel("all", true, 7)).toBe(t("ui-disclosure.show_less"));
    expect(disclosureLabel("raw", false)).toBe(t("ui-disclosure.raw"));
    expect(disclosureLabel("raw", true)).toBe(t("ui-disclosure.raw"));
  });
});

describe("Disclosure", () => {
  it("is a button, not the browser's <details>; it mounts what it holds when it opens and says so", () => {
    act(() => root.render(<Disclosure><p data-inside>facts</p></Disclosure>));
    expect(host.querySelector("details, summary")).toBeNull();
    expect(button().getAttribute("aria-expanded")).toBe("false");
    expect(button().textContent).toBe(t("ui-disclosure.details"));
    expect(host.querySelector("[data-inside]")).toBeNull();
    act(() => button().click());
    expect(button().getAttribute("aria-expanded")).toBe("true");
    expect(button().textContent).toBe(t("ui-disclosure.hide"));
    expect(host.querySelector("[data-inside]")?.textContent).toBe("facts");
  });

  it("gives the chevron and content the same timing in both directions", () => {
    act(() => root.render(<Disclosure><p>facts</p></Disclosure>));
    const chevron = button().querySelector("svg")!;
    const panel = button().nextElementSibling as HTMLElement;
    for (const direction of ["open", "close"]) {
      act(() => button().click());
      for (const { classList } of [chevron, panel]) {
        expect(classList.contains(`fold-${direction}`)).toBe(true);
      }
    }
  });

  it("keeps lazy contents mounted when closing reverses", () => {
    act(() => root.render(<Disclosure><p data-inside>facts</p></Disclosure>));
    act(() => button().click());
    const content = host.querySelector("[data-inside]");
    expect(content).not.toBeNull();
    act(() => button().click());
    expect(host.querySelector("[data-inside]")).toBe(content);
    act(() => button().click());
    expect(host.querySelector("[data-inside]")).toBe(content);
  });

  it("nests: the original under the details", () => {
    act(() =>
      root.render(
        <Disclosure>
          <p>facts</p>
          <Disclosure kind="raw">
            <ErrorDetailsText text="raw words" />
          </Disclosure>
        </Disclosure>,
      ),
    );
    act(() => button().click());
    const raw = [...host.querySelectorAll("button")].find((b) => b.textContent === t("ui-disclosure.raw"))!;
    expect(raw.getAttribute("aria-expanded")).toBe("false");
    expect(host.querySelector("pre")).toBeNull();
    act(() => raw.click());
    expect(raw.textContent).toBe(t("ui-disclosure.raw"));
    expect(host.querySelector("pre")?.textContent).toBe("raw words");
  });
  it("outsets its quiet toggle to align the chevron and copy with surrounding content", () => {
    act(() => root.render(<Disclosure kind="raw"><ErrorDetailsText text="raw words" /></Disclosure>));
    const closedClasses = button().className.split(/\s+/);
    expect(closedClasses).toContain("-ml-2");
    expect(closedClasses).toContain("pl-1.5");
    expect(closedClasses).toContain("pr-2");
    expect(closedClasses).not.toContain("px-3");
    act(() => button().click());
    const openClasses = button().className.split(/\s+/);
    expect(openClasses).toContain("text-ink");
    expect(openClasses).not.toContain("bg-hover");
  });

  it("drops Button default px-3 when horizontal padding is explicitly provided", () => {
    act(() => root.render(<>
      <Button tone="quiet">Default</Button>
      <Button tone="quiet" className="-ml-2 px-2">Compact</Button>
      <Button tone="quiet" className="pl-1">LeftOnly</Button>
    </>));
    const [def, compact, leftOnly] = [...host.querySelectorAll("button")];
    expect(def.className.split(/\s+/)).toContain("px-3");
    expect(compact.className.split(/\s+/)).toContain("px-2");
    expect(compact.className.split(/\s+/)).not.toContain("px-3");
    expect(leftOnly.className.split(/\s+/)).toContain("pl-1");
    expect(leftOnly.className.split(/\s+/)).toContain("pr-3");
    expect(leftOnly.className.split(/\s+/)).not.toContain("px-3");
  });
});

describe("ErrorDetailsText", () => {
  it("copies every character of the original", () => {
    act(() => root.render(<ErrorDetailsText text={"line 1\n  line 2"} />));
    const copy = host.querySelector<HTMLButtonElement>("[data-copy-original]")!;
    expect(copy.getAttribute("aria-label")).toBe(t("ui-disclosure.copy"));
    act(() => copy.click());
    expect(copied).toHaveBeenCalledWith("line 1\n  line 2");
  });
});

describe("ErrorNotice", () => {
  it("folds its details with the shared Details / Hide button", () => {
    act(() => root.render(<ErrorNotice message="It stopped" details={<ErrorDetailsText text="HTTP 500" />} />));
    expect(button().textContent).toBe(t("ui-disclosure.details"));
    expect(host.querySelector("[data-error-details]")).toBeNull();
    act(() => button().click());
    expect(button().textContent).toBe(t("ui-disclosure.hide"));
    expect(host.querySelector("[data-error-details] pre")?.textContent).toBe("HTTP 500");
  });
});
