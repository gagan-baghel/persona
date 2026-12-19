// @vitest-environment jsdom
// UI version 4's code hosting components drawn from the component showcase pages (code-review, code-browse, code-overview), and
// what pressing them sends: the action with the values it carries and the component's own.
import { act as flush } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { loadPages } from "../../lib/lazy-page";
import { setToken } from "../../lib/api";
import { readView, type UIAction, type UIItem, type UIView } from "../../lib/extension-ui";
import { resetSignedURLCache } from "../../lib/url-sign";
import { mockUrlSignFetch } from "../../test/url-sign-fixture";
import { SHOWCASE } from "../../showcase/snapshots";
import { Header } from "./CodeViews";
import { INERT, ViewMarkdownRenderer, ViewSections } from "./ViewBody";
import { ViewMarkdown } from "./ViewMarkdown";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.IS_REACT_ACT_ENVIRONMENT = true;
  g.matchMedia = (q: string) => ({ matches: q.includes("min-width"), addEventListener() {}, removeEventListener() {} });
});

let host: HTMLDivElement | null = null;
let root: Root | null = null;
afterEach(() => {
  // Unmounted inside act, so React has no work left for after the environment is torn down.
  flush(() => root?.unmount());
  root = null;
  host?.remove();
  host = null;
});

function mount(name: string, onAct: (a: UIAction, v?: Record<string, string>) => void) {
  host = document.createElement("div");
  document.body.append(host);
  const r = createRoot(host);
  root = r;
  flush(() => r.render(<ViewSections view={SHOWCASE[name]} {...INERT} onAct={onAct} />));
  return host;
}

const click = (el: Element | null | undefined) => {
  if (!el) throw new Error("not found");
  flush(() => (el as HTMLElement).click());
};
const byText = (root: Element, sel: string, text: string) => [...root.querySelectorAll(sel)].find((e) => e.textContent?.includes(text));
const type = (el: HTMLTextAreaElement, text: string) =>
  flush(() => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(el, text);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });

// the code views and the extension page are their own chunks (lib/lazy-page.ts, #1794): in before anything is drawn
beforeAll(() => loadPages(), 60_000);

describe("代码托管组件", () => {
  it.each(["code-review", "code-browse", "code-overview"])("draws %s", (name) => {
    const html = renderToStaticMarkup(
      <ViewMarkdownRenderer.Provider value={ViewMarkdown}>
        <ViewSections view={SHOWCASE[name]} {...INERT} />
      </ViewMarkdownRenderer.Provider>,
    );
    expect(html).not.toContain("undefined");
    if (name === "code-review") {
      expect(html).toContain("src/upload/client.go");
      expect(html).toContain("Should this back off");
      expect(html).toContain("time.Sleep");
    }
    if (name === "code-browse") expect(html).toContain("Retry calls f until");
    if (name === "code-overview") {
      expect(html).toContain("<table");
      expect(html).toContain("请求修改");
    }
  });

  it("opens a file from the tree with its path", () => {
    const sent: [string, Record<string, string> | undefined][] = [];
    const root = mount("code-review", (a, v) => sent.push([a.id, v]));
    click(byText(root, "[role=tree] button", "client.go"));
    expect(sent).toEqual([["open_file", { path: "src/upload/client.go" }]]);
  });

  it("asks for a directory still to load", () => {
    const sent: [string, Record<string, string> | undefined][] = [];
    const root = mount("code-browse", (a, v) => sent.push([a.id, v]));
    click(byText(root, "[role=tree] button", "docs"));
    expect(sent).toEqual([["open_dir", { path: "docs" }]]);
    click(byText(root, "nav button", "src"));
    expect(sent[1][0]).toBe("open_dir");
  });

  it("comments on a line, replies to a thread, shows hidden lines, loads a diff", () => {
    const sent: [string, Record<string, string> | undefined][] = [];
    const root = mount("code-review", (a, v) => sent.push([a.id, v]));
    click(root.querySelector('[aria-label="评论第 22 行"], [aria-label="Comment on line 22"]'));
    type(root.querySelector("textarea")!, "nit");
    click([...root.querySelectorAll("button")].find((b) => /^(评论|Comment)$/.test(b.textContent ?? "")));
    expect(sent.at(-1)?.[0]).toBe("inline_comment");
    expect(sent.at(-1)?.[1]).toMatchObject({ side: "new", body: "nit" });

    click([...root.querySelectorAll("button")].find((b) => /^(回复|Reply)…$/.test(b.textContent ?? "")));
    type(root.querySelector("textarea")!, "ok");
    click([...root.querySelectorAll("button")].filter((b) => /^(评论|Comment)$/.test(b.textContent ?? "")).at(-1));
    expect(sent.at(-1)).toEqual(["reply", { thread: "t1", body: "ok" }]);

    click(root.querySelector('[aria-label="展开上面的行"], [aria-label="Show lines above"]'));
    expect(sent.at(-1)?.[0]).toBe("expand");
    expect(sent.at(-1)?.[1]).toMatchObject({ path: "src/upload/client.go", direction: "up" });

    click(byText(root, "button", "加载改动") ?? byText(root, "button", "Load diff"));
    expect(sent.at(-1)).toEqual(["load_diff", { path: "docs/upload.md" }]);
  });

  it("finds in a file, goes to a line, wraps, and links the lines picked", () => {
    const view = structuredClone(SHOWCASE["code-browse"]);
    const code = view.sections.flatMap((x) => x.items).find((it) => it.type === "code")!;
    code.line_url = "https://example.com/blob/main/retry.go#L{start}-L{end}";
    host = document.createElement("div");
    document.body.append(host);
    const r = createRoot(host);
    root = r;
    flush(() => r.render(<ViewSections view={view} {...INERT} onAct={() => {}} />));
    const card = host.querySelector(".code-hl")!.parentElement!;
    click(card.querySelector('[aria-label="查找"], [aria-label="Find"]'));
    const input = card.querySelector("input")!;
    flush(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "retry");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(card.querySelectorAll("mark").length).toBeGreaterThan(0);
    click(card.querySelector('[aria-label="长行换行"], [aria-label="Wrap long lines"]'));
    expect(localStorage.getItem("persona.code.wrap")).toBe("1");
    const nums = [...card.querySelectorAll<HTMLButtonElement>("button[aria-label^='选中第'], button[aria-label^='Select line']")];
    click(nums[1]);
    flush(() => nums[3].dispatchEvent(new MouseEvent("click", { bubbles: true, shiftKey: true })));
    expect(byText(card, "button", "复制链接") ?? byText(card, "button", "Copy link")).toBeTruthy();
  });

  it("sends what is typed with the composer's button", () => {
    const sent: [string, Record<string, string> | undefined][] = [];
    const root = mount("code-overview", (a, v) => sent.push([a.id, v]));
    type(root.querySelector("textarea")!, "LGTM");
    click(byText(root, "button", "批准"));
    expect(sent).toEqual([["approve", { body: "LGTM" }]]);
  });
});

const HEADER_IMAGE_PATH = "/api/v1/extensions/media/-/image/eyJhIjoxfQ.c2ln";

describe("Header thumbnails (UI v16)", () => {
  function mountHeader(item: UIItem, opts?: { native?: boolean; onImageFailed?: () => void }) {
    host = document.createElement("div");
    document.body.append(host);
    const r = createRoot(host);
    root = r;
    flush(() => r.render(<Header item={item} native={opts?.native} onImageFailed={opts?.onImageFailed} />));
    return host;
  }

  it("renders a wide cover thumbnail and lets long subtitles wrap naturally", () => {
    const subtitle = "Recorded live along the northern shoreline during autumn storms, featuring eight ambient field tracks with liner notes.";
    const el = mountHeader({
      type: "header",
      title: "Field recordings",
      subtitle,
      thumbnail: { url: "https://example.com/coast.jpg", aspect: "wide" },
      badges: [{ text: "New", tone: "positive" }],
      facts: [{ label: "Tracks", value: "8" }],
    });
    const frame = el.querySelector<HTMLElement>('[data-header-thumbnail="wide"]');
    expect(frame).not.toBeNull();
    expect(frame!.className).toContain("aspect-video");
    const img = frame!.querySelector("img");
    expect(img?.getAttribute("src")).toBe("https://example.com/coast.jpg");
    expect(img?.getAttribute("alt")).toBe("");
    expect(img?.getAttribute("referrerpolicy")).toBe("no-referrer");
    expect(img?.className).toContain("object-cover");
    const sub = el.querySelector("p");
    expect(sub?.textContent).toBe(subtitle);
    expect(sub?.className).toContain("line-clamp-3");
    expect(sub?.className).toContain("whitespace-normal");
    expect(sub?.className).toContain("break-words");
    expect(sub?.className).not.toContain("truncate");
  });

  it("renders a square cover thumbnail for explicit square and omitted aspect", () => {
    for (const thumbnail of [
      { url: "https://example.com/album.jpg", aspect: "square" },
      { url: "https://example.com/default.jpg" },
    ]) {
      const el = mountHeader({ type: "header", title: "Midnight Quartet", subtitle: "Studio album", thumbnail });
      const frame = el.querySelector<HTMLElement>('[data-header-thumbnail="square"]');
      expect(frame).not.toBeNull();
      expect(frame!.className).toContain("aspect-square");
      expect(frame!.querySelector("img")?.getAttribute("src")).toBe(thumbnail.url);
      flush(() => root?.unmount());
      root = null;
      host?.remove();
      host = null;
    }
  });

  it("falls back to a clean text-only header with no empty box when the image errors or has no loadable URL", () => {
    const el = mountHeader({
      type: "header",
      title: "Missing cover",
      subtitle: "Still readable without artwork",
      thumbnail: { url: "https://example.com/broken.jpg", aspect: "wide" },
      facts: [{ label: "Year", value: "2026" }],
    });
    const img = el.querySelector("img");
    expect(img).not.toBeNull();
    flush(() => img!.dispatchEvent(new Event("error")));
    expect(el.querySelector("img")).toBeNull();
    expect(el.querySelector("[data-header-thumbnail]")).toBeNull();
    expect(el.textContent).toContain("Missing cover");
    expect(el.textContent).toContain("Still readable without artwork");

    flush(() => root?.unmount());
    root = null;
    host?.remove();
    host = null;

    // Unsigned ref without a hub path also renders cleanly without a placeholder box.
    const el2 = mountHeader({
      type: "header",
      title: "Unsigned ref",
      thumbnail: { ref: "coast-cover", aspect: "square" },
    });
    expect(el2.querySelector("img")).toBeNull();
    expect(el2.querySelector("[data-header-thumbnail]")).toBeNull();
    expect(el2.textContent).toContain("Unsigned ref");
  });

  it("keeps avatar mutually exclusive with thumbnail and omits thumbnail on native stream protocol 1", () => {
    const withBoth = mountHeader({
      type: "header",
      title: "Ada Lovelace",
      avatar: { text: "AL" },
      thumbnail: { url: "https://example.com/cover.jpg", aspect: "wide" },
    });
    expect(withBoth.querySelector("[data-header-thumbnail]")).toBeNull();
    expect(withBoth.textContent).toContain("AL");

    flush(() => root?.unmount());
    root = null;
    host?.remove();
    host = null;

    const nativeHeader = mountHeader(
      { type: "header", title: "Native stream", thumbnail: { url: "https://example.com/cover.jpg", aspect: "wide" } },
      { native: true },
    );
    expect(nativeHeader.querySelector("[data-header-thumbnail]")).toBeNull();
    expect(nativeHeader.querySelector("img")).toBeNull();
  });

  it("loads a hub-signed header thumbnail through ViewSections and notifies onImageFailed on error", async () => {
    resetSignedURLCache();
    setToken("tok");
    vi.stubGlobal("fetch", mockUrlSignFetch());
    const onImageFailed = vi.fn();
    try {
      const view: UIView = readView({
        sections: [{
          items: [{
            type: "header",
            key: "album",
            title: "Field recordings",
            subtitle: "Sounds of the coast",
            thumbnail: { ref: "coast-cover", path: HEADER_IMAGE_PATH, aspect: "wide" },
          }],
        }],
      });
      host = document.createElement("div");
      document.body.append(host);
      const r = createRoot(host);
      root = r;
      await flush(async () => r.render(<ViewSections view={view} {...INERT} onImageFailed={onImageFailed} />));
      for (let i = 0; i < 6; i++) await flush(async () => { await Promise.resolve(); });
      const img = host.querySelector<HTMLImageElement>('[data-header-thumbnail="wide"] img');
      expect(img).not.toBeNull();
      expect(img!.getAttribute("src")).toMatch(/^.*\/api\/v1\/extensions\/media\/-\/image\/eyJhIjoxfQ\.c2ln\?sig=v1\.test$/);
      expect(img!.getAttribute("src")).not.toContain("token=");
      flush(() => img!.dispatchEvent(new Event("error")));
      expect(onImageFailed).toHaveBeenCalledTimes(1);
      expect(host.querySelector("[data-header-thumbnail]")).toBeNull();
    } finally {
      resetSignedURLCache();
      vi.unstubAllGlobals();
    }
  });
});
