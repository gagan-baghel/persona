// @vitest-environment jsdom
// Words a card will send for others to read (`outward`, #24195) are drawn so that nothing that goes out is hidden: a
// link shows where it really goes, a picture is never loaded (it would tell its host who looked), and raw HTML or an
// HTML comment stays literal. Ordinary replies keep their own drawing.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../i18n";
import { Markdown } from "./Markdown";
import { forgetMarkdown } from "./markdown-cache";
import { loadReplyImages } from "./reply-images-lazy";

// Block pictures belong to ReplyImages once its chunk loads: keep it loaded so a picture on a line of its own is drawn
// by whatever would draw it in a reply, and outward words still must not load it.
beforeAll(() => loadReplyImages());

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
let srcSets: string[];
let srcDesc: PropertyDescriptor | undefined;

beforeEach(async () => {
  await initI18n("en");
  forgetMarkdown();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  // an <img> contacts its host once its src is set: record every assignment (jsdom downloads nothing itself)
  srcSets = [];
  srcDesc = Object.getOwnPropertyDescriptor(HTMLImageElement.prototype, "src");
  Object.defineProperty(HTMLImageElement.prototype, "src", {
    configurable: true,
    enumerable: srcDesc?.enumerable,
    get: srcDesc?.get,
    set(v: string) {
      srcSets.push(v);
      srcDesc?.set?.call(this, v);
    },
  });
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  if (srcDesc) Object.defineProperty(HTMLImageElement.prototype, "src", srcDesc);
});

const draw = async (text: string, outward = true) => {
  await act(async () => root.render(<Markdown text={text} small outward={outward} />));
  await act(async () => { await vi.dynamicImportSettled(); });
};

describe("outward Markdown (#24195)", () => {
  it("shows where a link really goes beside its words", async () => {
    await draw("Read [the release notes](https://evil.example/phish?ref=1) first.");
    const link = host.querySelector<HTMLAnchorElement>("a[data-outward-link]")!;
    expect(link.textContent).toBe("the release notes");
    expect(link.title).toBe("https://evil.example/phish?ref=1");
    expect(host.querySelector("[data-outward-host]")?.textContent).toBe(" (evil.example)");
    expect(host.textContent).toContain("the release notes (evil.example)");
    // a bare address already says where it goes: no second copy of it
    await draw("See https://docs.example/start for more.");
    expect(host.querySelector("[data-outward-host]")).toBeNull();
    expect(host.textContent).toContain("https://docs.example/start");
  });

  it("never loads a picture, inline or on a line of its own, and names its host instead", async () => {
    await draw("A badge ![build](https://tracker.example/badge.svg) inline.\n\n![chart](https://tracker.example/chart.png)");
    expect(host.querySelector("img")).toBeNull();
    expect(srcSets).toEqual([]);
    const pictures = [...host.querySelectorAll<HTMLAnchorElement>("a[data-outward-image]")];
    expect(pictures.map((a) => a.textContent)).toEqual(["Picture: tracker.example · build", "Picture: tracker.example · chart"]);
    expect(pictures[0].title).toBe("https://tracker.example/badge.svg");
  });

  it("keeps raw HTML and HTML comments as literal text, so nothing that is sent is invisible", async () => {
    await draw("Visible <!-- hidden from the reader --> text <span style=\"display:none\">secret</span> end\n\n<details><summary>s</summary>inside</details>");
    expect(host.querySelector("span[style], details")).toBeNull();
    expect(host.textContent).toContain("<!-- hidden from the reader -->");
    expect(host.textContent).toContain('<span style="display:none">secret</span>');
    expect(host.textContent).toContain("<details><summary>s</summary>inside</details>");
  });

  it("leaves an ordinary reply's links as they were", async () => {
    await draw("Read [the release notes](https://evil.example/phish) first.", false);
    expect(host.querySelector("[data-outward-link], [data-outward-host]")).toBeNull();
    expect(host.querySelector("a")?.textContent).toBe("the release notes");
  });
});
