// @vitest-environment jsdom
// A fold whose header names its section (docs/design/DESIGN_SYSTEM.md 3.10.1): a button that says whether it is open,
// with Disclosure's chevron, and a body mounted only once it opens.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { DisclosureSection } from "./DisclosureSection";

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

const header = () => host.querySelector<HTMLButtonElement>("[data-section] > button")!;
const chevron = () => header().querySelector("svg")!;

describe("DisclosureSection", () => {
  it("keeps its own words on a button, not the browser's <details>, and keeps its folded body mounted but inert", () => {
    act(() => root.render(<DisclosureSection data-section="" header="Advanced options"><p data-inside>fields</p></DisclosureSection>));
    expect(host.querySelector("details, summary")).toBeNull();
    expect(header().getAttribute("type")).toBe("button");
    expect(header().getAttribute("aria-expanded")).toBe("false");
    expect(header().textContent).toBe("Advanced options");
    expect(chevron().classList.contains("rotate-90")).toBe(false);
    // as <details> did: a folded form's fields keep what was typed
    expect(host.querySelector("[data-inside]")?.closest("[inert]")).not.toBeNull();
    act(() => header().click());
    expect(header().getAttribute("aria-expanded")).toBe("true");
    expect(header().textContent).toBe("Advanced options");
    expect(chevron().classList.contains("rotate-90")).toBe(true);
    expect(host.querySelector("[data-inside]")?.textContent).toBe("fields");
  });

  it("starts open when asked, names its body for the header, and puts the chevron at the end of a row", () => {
    act(() => root.render(
      <DisclosureSection data-section="" defaultOpen bodyId="section-body" chevron="end" header={<><span>Swarm</span><span>2 workers</span></>}>
        <p data-inside>roster</p>
      </DisclosureSection>,
    ));
    expect(header().getAttribute("aria-expanded")).toBe("true");
    expect(header().getAttribute("aria-controls")).toBe("section-body");
    expect(host.querySelector("#section-body [data-inside]")).not.toBeNull();
    expect(header().lastElementChild?.tagName.toLowerCase()).toBe("svg");
  });

  it("mounts a lazy body only once it opens", () => {
    act(() => root.render(<DisclosureSection data-section="" lazy header="Output"><p data-inside>long output</p></DisclosureSection>));
    expect(host.querySelector("[data-inside]")).toBeNull();
    act(() => header().click());
    expect(host.querySelector("[data-inside]")?.textContent).toBe("long output");
  });
});
