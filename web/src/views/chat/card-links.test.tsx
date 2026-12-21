// @vitest-environment jsdom
// Web addresses in a waiting card's plain words (#30228): a question's title, body and options draw them as links that
// open where chat links open (another site in a new tab, a page of this app in place). Pressing or pressing Enter on an
// option's link opens it and never picks or sends the option; only http(s) addresses become links.
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
const calls = vi.hoisted(() => [] as { path: string; body: Record<string, unknown> }[]);
// the rest of lib/ops stays real: loadPages() also loads pages (the side-question panel) whose modules read its
// constants as they load
vi.mock("../../lib/ops", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/ops")>(),
  apiOp: vi.fn(async (path: string, init: { json: Record<string, unknown> }) => {
    calls.push({ path, body: init.json });
    return {};
  }),
}));
import { InteractionCard } from "./Interactions";
import { Choice } from "./Choice";
import { CardText, WholeText } from "./CardDetails";
import { cardLinkWords } from "./card-links";
import { getState } from "../../lib/store";
import type { Interaction, Session } from "../../lib/types";
import { loadPages } from "../../lib/lazy-page";

await loadPages();

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

beforeAll(() => {
  Element.prototype.getClientRects = function () {
    return [{}] as unknown as DOMRectList;
  };
});

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 5; i++) await act(async () => { await Promise.resolve(); });
};
/** Draws `ui` and waits for the links' reading (card-link-parts.tsx), which loads with the first words that may hold one. */
const show = async (ui: ReactNode) => {
  act(() => root.render(ui));
  await act(async () => { await import("./card-link-parts"); });
  await flush();
};
const links = () => [...host.querySelectorAll<HTMLAnchorElement>("a[data-card-link]")];
const linkTo = (url: string) => links().find((a) => a.getAttribute("href") === url || a.title === url || a.textContent === url)!;
/** A press on `el` as a pointer makes it. The page's own listener (after React's) keeps jsdom from navigating. */
const click = (el: Element) => act(() => {
  el.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 }));
});
const stopNavigation = (e: Event) => e.preventDefault();

const question = (q: Record<string, unknown>): Interaction => ({
  id: "q_links", machine_id: "m", session_id: "s", kind: "question", tool_name: "AskUserQuestion",
  questions: [{ question: "Which one?", multi_select: false, options: [{ label: "A" }, { label: "B" }], ...q }],
} as unknown as Interaction);

beforeEach(() => {
  calls.length = 0;
  Object.assign(getState(), { sessions: { m: [{ machine_id: "m", session_id: "s" } as Session] }, interactions: [], answered: {} });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  document.addEventListener("click", stopNavigation);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  document.removeEventListener("click", stopNavigation);
  vi.restoreAllMocks();
});

describe("addresses in a question card", () => {
  it("links an address in the title, the body and an option's name and description, opening another site in a new tab", async () => {
    await show(<InteractionCard ix={question({
      question: "The draft is ready (on your phone: http://example.test:18181/ ). Which average?",
      body: "Measured on the data at https://example.com/data.",
      options: [{ label: "Even https://example.com/even", description: "As the table at https://example.com/table does" }, { label: "Plain" }],
    })} />);
    const title = linkTo("http://example.test:18181/");
    expect(title.textContent).toBe("http://example.test:18181/");
    expect(title.target).toBe("_blank");
    expect(title.rel).toBe("noopener noreferrer");
    // the sentence's own punctuation stays text, as the chat's linkify leaves it
    expect(linkTo("https://example.com/data").textContent).toBe("https://example.com/data");
    for (const url of ["https://example.com/even", "https://example.com/table"]) {
      const link = linkTo(url);
      expect(link.closest("button")).toBeNull();
      expect(link.target).toBe("_blank");
    }
    expect(links()).toHaveLength(4);
  });

  it("pressing an option's link opens it and neither picks nor sends the option; pressing the option still answers", async () => {
    const open = vi.spyOn(window, "open").mockImplementation(() => null);
    await show(<InteractionCard ix={question({
      options: [{ label: "Even", description: "As https://example.com/table does" }, { label: "Plain" }],
    })} />);
    const link = linkTo("https://example.com/table");
    click(link);
    await flush();
    expect(host.querySelectorAll("button[aria-pressed='true']")).toHaveLength(0);
    expect(calls).toEqual([]);
    expect(open).not.toHaveBeenCalled(); // another site: the browser's new tab (target=_blank), not a script's

    // the option's own button lies under its words, named by them, and is reached before its link
    const option = host.querySelector<HTMLButtonElement>("button[aria-labelledby]")!;
    expect(document.getElementById(option.getAttribute("aria-labelledby")!)!.textContent).toContain("Even");
    expect(option.compareDocumentPosition(link) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    click(option);
    await flush();
    expect(calls).toEqual([{ path: "/interactions/q_links/resolve", body: { answers: { "Which one?": "Even" } } }]);
  });

  it("Enter on a focused option link is the link's: the card sends nothing, and its digits still pick", async () => {
    await show(<InteractionCard ix={question({
      question: "Which one? See http://example.test:18181/",
      options: [{ label: "Even", description: "As https://example.com/table does" }, { label: "Plain" }],
    })} />);
    for (const url of ["https://example.com/table", "http://example.test:18181/"]) {
      const link = linkTo(url);
      act(() => link.focus());
      act(() => {
        link.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
      });
      await flush();
      expect(calls).toEqual([]);
    }
    act(() => host.querySelector<HTMLElement>("[data-card-keys]")!.focus());
    act(() => {
      host.querySelector("[data-card-keys]")!.dispatchEvent(new KeyboardEvent("keydown", { key: "1", bubbles: true, cancelable: true }));
    });
    await flush();
    expect(calls).toEqual([{ path: "/interactions/q_links/resolve", body: { answers: { "Which one? See http://example.test:18181/": "Even" } } }]);
  });

  it("links only http(s) addresses: javascript: and other schemes stay text", async () => {
    await show(<InteractionCard ix={question({
      question: "Run javascript:alert(1) or open ftp://example.com/x or data:text/html,hi?",
      body: "javascript:alert(document.cookie) and mailto:me@example.com",
      options: [{ label: "javascript:void(0)", description: "file:///etc/hosts" }, { label: "Plain" }],
    })} />);
    expect(links()).toHaveLength(0);
    expect(host.querySelectorAll("a[href^='javascript'], a[href^='ftp'], a[href^='data'], a[href^='file']")).toHaveLength(0);
  });

  it("opens a page of this app in place, and another site in the browser's new tab", async () => {
    const own = `${location.origin}/todos?id=todo_example`;
    await show(<InteractionCard ix={question({ question: `Done? See ${own} and https://example.com/x` })} />);
    const inApp = new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 });
    document.removeEventListener("click", stopNavigation);
    act(() => {
      linkTo(own).dispatchEvent(inApp);
    });
    expect(inApp.defaultPrevented).toBe(true); // opened by the app (lib/links.ts openLink), not a new tab
    document.addEventListener("click", stopNavigation);
    const outside = new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 });
    const seen = vi.fn((e: Event) => e.defaultPrevented);
    host.addEventListener("click", seen);
    act(() => {
      linkTo("https://example.com/x").dispatchEvent(outside);
    });
    expect(seen.mock.results[0].value).toBe(false); // left to the browser: target=_blank, noopener noreferrer
  });

  it("shows a long address by its short label, the whole of it on hover", async () => {
    const long = "https://example.com/reports/2026/december/the-monthly-summary.html?tab=charts";
    await show(<InteractionCard ix={question({ question: `Read ${long} first` })} />);
    const link = linkTo(long);
    expect(link.textContent).toBe("example.com/…/the-monthly-summary.html");
    expect(link.title).toBe(long);
    expect(link.href).toBe(long);
  });
});

describe("addresses elsewhere in a card's words", () => {
  it("an option drawn as a terminal dialog's: its link opens without picking it", async () => {
    const pick = vi.fn();
    await show(<Choice on={false} label="Use https://example.com/a" desc="or see https://example.com/b" onClick={pick} />);
    click(linkTo("https://example.com/a"));
    click(linkTo("https://example.com/b"));
    expect(pick).not.toHaveBeenCalled();
    click(host.querySelector("button")!);
    expect(pick).toHaveBeenCalledTimes(1);
  });

  it("words with no address come back as they are, loading nothing", () => {
    expect(cardLinkWords("Plain words, javascript:alert(1)")).toBe("Plain words, javascript:alert(1)");
  });

  it("an option without an address keeps its one button around its words", async () => {
    await show(<Choice on={false} label="Plain" desc="no address here" row onClick={() => {}} />);
    const button = host.querySelector("button")!;
    expect(button.textContent).toContain("no address here");
    expect(button.hasAttribute("aria-labelledby")).toBe(false);
  });

  it("a card's prose links its addresses; words sent for others to read show every address whole", async () => {
    const long = "https://example.com/reports/2026/december/the-monthly-summary.html?tab=charts";
    await show(<>
      <CardText id="ix:prose" title="Note" text="See https://example.com/a" />
      <WholeText text={`Posting ${long}`} look="text" outward />
      <CardText id="ix:code" title="Command" text="curl https://example.com/c" look="code" />
    </>);
    expect(linkTo("https://example.com/a")).toBeTruthy();
    expect(linkTo(long).textContent).toBe(long);
    expect(links()).toHaveLength(2); // code stays code
  });
});
