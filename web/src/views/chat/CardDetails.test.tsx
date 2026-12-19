// @vitest-environment jsdom
// Nothing scrolls inside a waiting card (#24195, the card audit's D4): a long text folds to a few lines and Details
// shows the whole of it in the side panel where the page has one, beside the card, or in a sheet where it does not
// (a phone). The card going takes its Details with it.
import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { closePanel, getPanel, usePanel, useSidePanelHost } from "../../lib/panel";
import { CardDetails, CardText } from "./CardDetails";
import { CardDetailsPanel } from "./CardDetailsPanel";

let phone = false;
vi.hoisted(() => {
  window.matchMedia = ((query: string) => ({
    get matches() { return query.includes("max-width") && (globalThis as { __phone?: boolean }).__phone === true; },
    media: query, onchange: null, addEventListener() {}, removeEventListener() {},
    addListener() {}, removeListener() {}, dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const LONG = Array.from({ length: 30 }, (_, i) => `line ${i + 1} of what the card says`).join("\n");
let host: HTMLDivElement;
let root: Root;
let height: { mockRestore: () => void };
let room: { mockRestore: () => void };

/** The page's side panel, as App draws it: only the card's Details here. */
function Page({ withCard = true }: { withCard?: boolean }) {
  useSidePanelHost();
  const p = usePanel();
  return (
    <>
      {withCard && <CardText id="ix1:summary" title="Comment on example-org/example-repo#12" text={LONG} />}
      {p?.kind === "card-details" && <aside data-test-side-panel><CardDetailsPanel detailsKey={p.key} onClose={closePanel} /></aside>}
    </>
  );
}

function Toggle() {
  const [card, setCard] = useState(true);
  return (
    <>
      <button type="button" data-test-remove onClick={() => setCard(false)} />
      <Page withCard={card} />
    </>
  );
}

/** The card's Details button ("Hide" while open). */
const detailsButton = () => host.querySelector<HTMLButtonElement>("[data-card-text] > button[aria-expanded]");

beforeEach(async () => {
  await initI18n("en");
  (globalThis as { __phone?: boolean }).__phone = phone = false;
  closePanel();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  // laid out, the text runs past its three lines (jsdom lays nothing out)
  height = vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockImplementation(function (this: HTMLElement) {
    return this.className.includes("line-clamp") ? 600 : 0;
  });
  room = vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockImplementation(function (this: HTMLElement) {
    return this.className.includes("line-clamp") ? 60 : 0;
  });
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  height.mockRestore();
  room.mockRestore();
  closePanel();
});

describe("a card's long text (#24195)", () => {
  it("folds to three lines with no scroll inside the card, the whole text one press away", () => {
    act(() => root.render(<CardText id="ix1:summary" title="Comment" text={LONG} />));
    const folded = host.querySelector<HTMLElement>("[data-card-text-folded]")!;
    expect(folded.className).toContain("line-clamp-3");
    expect(folded.className).not.toMatch(/overflow-(y-)?auto|max-h-/);
    expect(detailsButton()?.textContent).toBe(t("ui-disclosure.details"));
  });

  it("opens Details in the side panel beside the card, and closes it when the card goes", async () => {
    act(() => root.render(<Toggle />));
    act(() => detailsButton()!.click());
    expect(getPanel()).toEqual({ kind: "card-details", key: "ix1:summary" });
    await act(async () => { await Promise.resolve(); });
    const panel = host.querySelector("[data-test-side-panel]")!;
    expect(panel.textContent).toContain("Comment on example-org/example-repo#12");
    expect(panel.querySelector("[data-card-whole-text]")?.textContent).toBe(LONG);
    // the card stays where it was, its own text still folded
    expect(host.querySelector("[data-card-text-folded]")).not.toBeNull();
    expect(detailsButton()!.getAttribute("aria-expanded")).toBe("true");
    expect(detailsButton()!.textContent).toBe(t("ui-disclosure.hide"));
    // a second press puts it away
    act(() => detailsButton()!.click());
    expect(getPanel()).toBeNull();
    act(() => detailsButton()!.click());
    expect(getPanel()?.kind).toBe("card-details");
    // answered: the card goes, and so does its Details
    act(() => host.querySelector<HTMLButtonElement>("[data-test-remove]")!.click());
    expect(getPanel()).toBeNull();
  });

  it("opens Details in a sheet on a phone, never the side panel", () => {
    (globalThis as { __phone?: boolean }).__phone = phone = true;
    act(() => root.render(<Page />));
    act(() => detailsButton()!.click());
    expect(getPanel()).toBeNull();
    const sheet = document.querySelector("[role=dialog]")!;
    expect(sheet.textContent).toContain("Comment on example-org/example-repo#12");
    expect(sheet.querySelector("[data-card-whole-text]")?.textContent).toBe(LONG);
    expect(phone).toBe(true);
  });

  // a plan card's "Choose how to approve" when its mode rows do not fit (#23693): another control opens the same panel
  it("opens the same panel from a trigger of the card's own, which says whether it is open", async () => {
    function Plan() {
      useSidePanelHost();
      const p = usePanel();
      return (
        <>
          <CardDetails id="ix2:modes" title="Agent plan" trigger={({ open, toggle, controls }) => (
            <button type="button" data-test-trigger aria-expanded={open} aria-controls={controls} onClick={toggle}>Choose</button>
          )}>
            <p data-test-rows>rows</p>
          </CardDetails>
          {p?.kind === "card-details" && <aside data-test-side-panel><CardDetailsPanel detailsKey={p.key} onClose={closePanel} /></aside>}
        </>
      );
    }
    act(() => root.render(<Plan />));
    const trigger = () => host.querySelector<HTMLButtonElement>("[data-test-trigger]")!;
    // no Details disclosure of its own beside it, and nothing to point at while closed
    expect(host.querySelectorAll("button").length).toBe(1);
    expect(trigger().getAttribute("aria-expanded")).toBe("false");
    expect(trigger().hasAttribute("aria-controls")).toBe(false);
    act(() => trigger().click());
    expect(getPanel()).toEqual({ kind: "card-details", key: "ix2:modes" });
    await act(async () => { await Promise.resolve(); });
    expect(host.querySelector("[data-test-side-panel] [data-test-rows]")).not.toBeNull();
    expect(trigger().getAttribute("aria-expanded")).toBe("true");
    const controls = trigger().getAttribute("aria-controls");
    expect(controls).toBeTruthy();
    expect(document.getElementById(controls!)?.querySelector("[data-test-rows]")).not.toBeNull();
  });

  it("aligns the Details disclosure with compact padding and honors explicit leading margin overrides", () => {
    act(() => root.render(<>
      <CardDetails id="ix3:plain" title="Plain" testId="plain-details"><p>body</p></CardDetails>
      <CardDetails id="ix3:inline" title="Inline" testId="inline-details" className="ml-0"><p>body</p></CardDetails>
    </>));
    const plain = host.querySelector<HTMLButtonElement>('[data-testid="plain-details"]')!.className.split(/\s+/);
    expect(plain).toContain("-ml-2");
    expect(plain).toContain("pl-1.5");
    expect(plain).toContain("pr-2");
    expect(plain).not.toContain("px-3");
    const inline = host.querySelector<HTMLButtonElement>('[data-testid="inline-details"]')!.className.split(/\s+/);
    expect(inline).toContain("ml-0");
    expect(inline).not.toContain("-ml-2");
  });
});
