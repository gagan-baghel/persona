// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { FileContent } from "../../../lib/files";

vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});

const requested: string[] = [];
let markdownFile: FileContent;
let referencedFile: FileContent | undefined;
vi.mock("../../../lib/api", async (original) => {
  const { mockUrlSignResponse } = await import("../../../test/url-sign-fixture");
  return {
    ...(await original<typeof import("../../../lib/api")>()),
    getToken: () => "tok",
    api: async (route: string, init?: { json?: unknown }) => {
      if (route === "/auth/url-sign") return mockUrlSignResponse(init);
      requested.push(route);
      const path = new URL(route, "https://hub.invalid").searchParams.get("path");
      if (path === markdownFile.path) return markdownFile;
      if (path === referencedFile?.path) return referencedFile;
      throw new Error(`unexpected request: ${route}`);
    },
  };
});
vi.mock("../../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../../ui/atoms")>()), toast: vi.fn() }));

const { FileView } = await import("./FileView");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const file = (over: Partial<FileContent>): FileContent => ({
  path: "/w/diagram.png",
  name: "diagram.png",
  size: 9,
  mime: "image/png",
  truncated: false,
  is_dir: false,
  ...over,
});
const flush = async () => {
  for (let i = 0; i < 16; i++) await act(async () => { await Promise.resolve(); await new Promise((resolve) => setTimeout(resolve, 0)); });
};

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  requested.length = 0;
  referencedFile = undefined;
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

async function renderMarkdown(text: string, { mid = "machine", path = "/w/guide/README.md", cwd = "/w" } = {}) {
  markdownFile = file({ path, name: "README.md", size: text.length, mime: "text/markdown", text, next: 0, revision: "doc-r1" });
  const onOpenPath = vi.fn();
  await act(async () => root.render(<FileView mid={mid} path={path} cwd={cwd} onClose={() => {}} onOpenPath={onOpenPath} />));
  await flush();
  return onOpenPath;
}

async function open(mid: string, reply: FileContent) {
  referencedFile = reply;
  await renderMarkdown(`![asset](${reply.name})`, { mid, path: "/w/README.md" });
  const img = host.querySelector<HTMLImageElement>('[data-testid="file-markdown"] img');
  expect(img).not.toBeNull();
  expect(img!.dataset.machine).toBe(reply.path);
  expect(requested.filter((route) => new URL(route, "https://hub.invalid").searchParams.get("path") === reply.path)).toHaveLength(1);
  return img!;
}

describe("FileView Markdown machine images", () => {
  it("uses a short-lived signed inline download URL for a streamed PNG descriptor", async () => {
    const img = await open("stream-machine", file({ stream: true, revision: "9-1" }));
    expect(img.getAttribute("src")).toBe("/api/v1/machines/stream-machine/file/download?path=%2Fw%2Fdiagram.png&cwd=&inline=1&sig=v1.test");
  });

  it("keeps a legacy base64 PNG as a data URL", async () => {
    const img = await open("legacy-machine", file({ data: "cG5nLWRhdGE=" }));
    expect(img.getAttribute("src")).toBe("data:image/png;base64,cG5nLWRhdGE=");
  });

  it("does not turn a referenced non-image into an image source", async () => {
    const img = await open("text-machine", file({ path: "/w/notes.txt", name: "notes.txt", size: 10, mime: "text/plain", data: "bm90ZXMgYm9keQ==" }));
    expect(img.getAttribute("src")).toBeNull();
  });
});

function markdownLink() {
  const link = host.querySelector<HTMLAnchorElement>('[data-testid="file-markdown"] a');
  expect(link).not.toBeNull();
  return link!;
}

describe("FileView Markdown links", () => {
  it.each([
    ["../x.md", "/w/x.md"],
    ["x.md", "/w/guide/x.md"],
    ["docs/x.md", "/w/guide/docs/x.md"],
    ["./x.md", "/w/guide/x.md"],
  ])("opens %s relative to the displayed file", async (ref, path) => {
    const onOpenPath = await renderMarkdown(`[Open](${ref})`);
    const link = markdownLink();
    await act(async () => link.click());
    expect(onOpenPath).toHaveBeenCalledExactlyOnceWith(path);
    expect(link.hasAttribute("href")).toBe(false);
  });

  it("opens a local POSIX file URI from a Markdown preview", async () => {
    const onOpenPath = await renderMarkdown("[Open](file:///tmp/Project%20notes.md)");
    await act(async () => markdownLink().click());
    expect(onOpenPath).toHaveBeenCalledExactlyOnceWith("/tmp/Project notes.md");
  });

  it("opens a Windows relative link written with a backslash", async () => {
    const onOpenPath = await renderMarkdown(String.raw`[Open](..\x.md)`, { path: String.raw`C:\work\guide\README.md`, cwd: String.raw`C:\work` });
    await act(async () => markdownLink().click());
    expect(onOpenPath).toHaveBeenCalledExactlyOnceWith(String.raw`C:\work\x.md`);
  });

  it("keeps the source line when following a Windows file URI inside a preview", async () => {
    const onOpenPath = await renderMarkdown("[Open](file:///C:/workspace/src/example.cs:28:5)");
    await act(async () => markdownLink().click());
    expect(onOpenPath).toHaveBeenCalledExactlyOnceWith(String.raw`C:\workspace\src\example.cs`, 28);
  });

  it("exposes a focusable link that opens with Enter", async () => {
    const onOpenPath = await renderMarkdown("[Open](../x.md)");
    const link = markdownLink();
    expect(link.getAttribute("role")).toBe("link");
    expect(link.tabIndex).toBe(0);
    link.focus();
    expect(document.activeElement).toBe(link);
    await act(async () => {
      document.activeElement!.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
    });
    expect(onOpenPath).toHaveBeenCalledExactlyOnceWith("/w/x.md");
  });

  it("opens modified primary clicks in the viewer and ignores middle clicks", async () => {
    const onOpenPath = await renderMarkdown("[Open](./x.md)");
    const link = markdownLink();
    await act(async () => {
      link.dispatchEvent(new MouseEvent("auxclick", { button: 1, bubbles: true, cancelable: true }));
    });
    expect(onOpenPath).not.toHaveBeenCalled();
    expect(link.hasAttribute("href")).toBe(false);
    for (const modifier of [{ metaKey: true }, { ctrlKey: true }]) {
      await act(async () => {
        link.dispatchEvent(new MouseEvent("click", { ...modifier, bubbles: true, cancelable: true }));
      });
    }
    expect(onOpenPath.mock.calls).toEqual([["/w/guide/x.md"], ["/w/guide/x.md"]]);
  });

  it("keeps a fragment link in the current preview", async () => {
    const onOpenPath = await renderMarkdown("[Jump](#heading)\n\n## Heading");
    const link = markdownLink();
    const event = new MouseEvent("click", { bubbles: true, cancelable: true });
    await act(async () => { link.dispatchEvent(event); });
    expect(link.getAttribute("href")).toBe("#heading");
    expect(event.defaultPrevented).toBe(true);
    expect(onOpenPath).not.toHaveBeenCalled();
  });

  it("leaves an external HTTPS link to the browser", async () => {
    const onOpenPath = await renderMarkdown("[Open](https://example.com/x.md)");
    const link = markdownLink();
    const event = new MouseEvent("click", { bubbles: true, cancelable: true });
    await act(async () => { link.dispatchEvent(event); });
    expect(link.getAttribute("href")).toBe("https://example.com/x.md");
    expect(link.target).toBe("_blank");
    expect(event.defaultPrevented).toBe(false);
    expect(onOpenPath).not.toHaveBeenCalled();
  });
});
