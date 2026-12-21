// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const api = vi.fn();
vi.mock("../lib/api", () => ({
  api: (...a: unknown[]) => api(...a),
  enc: encodeURIComponent, onCredentialChange: () => () => {}, credentialOwner: () => "test-owner",
  getToken: () => "tok", isTemporaryViewSession: () => false,
  // lib/store.ts listens for the hub refusing this client (#30569) as it loads
  onClientCompatRefusal: () => () => {},
  fileDownloadURL: (mid: string, path: string) => `/dl/${mid}?path=${encodeURIComponent(path)}`,
  ApiError: class extends Error {},
}));

import { askPaths, pathStat, resetPathPresence } from "../lib/path-presence";
import { Markdown } from "./Markdown";
import { getPanel, closePanel } from "../lib/panel";
import { openPathRef, PathText, textPaths, writtenText } from "./PathLinks";

// lib/path-presence.ts batches what is shown together for WAIT (60 ms) before it asks; the fake timers run that out at
// once, then the faked api's answer only needs the microtasks after it.
const PRESENCE_WAIT_MS = 60;
const settle = async () => {
  await vi.advanceTimersByTimeAsync(PRESENCE_WAIT_MS);
  for (let i = 0; i < 4; i++) await Promise.resolve();
};

function rendered(markup: string) {
  const host = document.createElement("div");
  host.innerHTML = markup;
  return host;
}

function linkLabels(markup: string) {
  return [...rendered(markup).querySelectorAll("a")].map((link) => link.textContent);
}

// The machine has these (relative paths in /repo).
const there: Record<string, string> = {
  "/tmp/persona-tasks/1664-lark-test.md": "file",
  "src/a.ts": "file",
  "~/notes/": "dir",
  "/home/me/report/": "dir",
  "/home/me/report/报表_2026H2.xlsx": "file",
  "~/ドキュメント/メモ.txt": "file",
  "/tmp/report": "file",
  "/tmp/report.": "file",
  "~/notes/result..": "file",
  "/tmp/missing": "file",
  "/checkout/a/src/index.ts": "file",
  "/checkout/b/src/index.ts": "file",
  "~/项目/项目笔记.md": "file",
  "/tmp/other/项目笔记.md": "file",
  "/tmp/My Notes/meeting notes.md": "file",
  "/tmp/secret/a.ts": "denied",
  "/tmp/other/a.ts": "file",
  "/tmp/output/result.log": "file",
  "/tmp/gallery/photo.png": "file",
  "/tmp/gallery/archive.png": "dir",
  "/tmp/reports/daily.html": "file",
  "/tmp/reports/archive.htm": "dir",
  [String.raw`C:\Work Tree\source\index.ts`]: "file",
  [String.raw`C:\workspace\src\example.cs`]: "file",
  "C:/workspace/src/example.cs": "file",
};

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  resetPathPresence();
  api.mockReset();
  api.mockImplementation(async (url: string) => {
    const q = new URL(url, "http://x").searchParams;
    return { stats: q.get("paths")!.split("\n").map((p) => ({ path: p, kind: there[p] ?? "missing", size: 10 })) };
  });
});
afterEach(() => {
  resetPathPresence();
  vi.useRealTimers();
});

describe("path presence", () => {
  it("asks once per machine and directory for the paths shown together, and remembers", async () => {
    askPaths("mac", "/repo", ["src/a.ts", "/nope/x.md"]);
    askPaths("mac", "/repo", ["src/a.ts", "~/notes/"]);
    await settle();
    expect(api).toHaveBeenCalledTimes(1);
    expect(api.mock.calls[0][0]).toBe(`/machines/mac/stat?paths=${encodeURIComponent("src/a.ts\n/nope/x.md\n~/notes/")}&cwd=%2Frepo`);
    expect(pathStat("mac", "/repo", "src/a.ts")?.kind).toBe("file");
    expect(pathStat("mac", "/repo", "/nope/x.md")?.kind).toBe("missing");
    askPaths("mac", "/repo", ["src/a.ts"]);
    await settle();
    expect(api).toHaveBeenCalledTimes(1);
  });

  it("knows nothing when the machine does not answer (plain text, asked again later)", async () => {
    api.mockRejectedValue(new Error("offline"));
    askPaths("mac", "", ["/tmp/a/b.md"]);
    await settle();
    expect(pathStat("mac", "", "/tmp/a/b.md")).toBeUndefined();
  });
});

describe("links in messages", () => {
  it("shortens only verified files, using the minimum parents within this message", async () => {
    const text = "See /checkout/a/src/index.ts:98-105, /checkout/b/src/index.ts#L40, /checkout/a/src/index.ts:7, src/a.ts:12:3 and /tmp/secret/a.ts. Error: /missing/index.ts.";
    askPaths("mac", "/repo", textPaths(text));
    await settle();
    for (const html of [
      renderToStaticMarkup(<PathText text={text} mid="mac" cwd="/repo" />),
      renderToStaticMarkup(<Markdown text={text} mid="mac" cwd="/repo" />),
    ]) {
      expect(html).toContain('title="/checkout/a/src/index.ts:98-105"');
      expect(html).toContain('aria-label="/checkout/a/src/index.ts:98-105"');
      expect(html).toContain("href=\"/dl/mac?path=%2Fcheckout%2Fa%2Fsrc%2Findex.ts\"");
      expect(linkLabels(html)).toEqual(["a/src/index.ts:98-105", "b/src/index.ts#L40", "a/src/index.ts:7", "a.ts:12:3", "/tmp/secret/a.ts"]);
      expect(html).toContain("Error: /missing/index.ts.");
    }
    expect(linkLabels(renderToStaticMarkup(<PathText text="See /checkout/a/src/index.ts:7" mid="mac" cwd="/repo" />))).toEqual(["index.ts:7"]);
    const split = renderToStaticMarkup(<PathText mid="mac" cwd="/repo" text={[
      "/checkout/a/src/index.ts", <button key="attachment">Attachment</button>, "/checkout/b/src/index.ts",
    ]} />);
    expect([...rendered(split).children].map((el) => [el.tagName, el.textContent])).toEqual([
      ["A", "a/src/index.ts"], ["BUTTON", "Attachment"], ["A", "b/src/index.ts"],
    ]);
  });

  it("keeps a device path like /dev/vda1 as written instead of a basename file chip (UX review D8)", async () => {
    // Simulate an older node that classifies the block device as a regular file; the client guard must still refuse it.
    api.mockImplementation(async (url: string) => {
      const q = new URL(url, "http://x").searchParams;
      return { stats: q.get("paths")!.split("\n").map((p) => ({ path: p, kind: p === "/dev/vda1" ? "file" : "missing", size: 0 })) };
    });
    const text = "| 检查项 | 结果 | 说明 |\n| --- | --- | --- |\n| 根分区设备 | `/dev/vda1` | 挂载点 / |\n";
    askPaths("mac", "/repo", textPaths(text));
    await settle();
    for (const html of [
      renderToStaticMarkup(<Markdown text={text} mid="mac" cwd="/repo" />),
      renderToStaticMarkup(<PathText text={text} mid="mac" cwd="/repo" />),
    ]) {
      expect(linkLabels(html)).toEqual([]);
      expect(html).not.toContain("<a ");
      expect(html).toContain("/dev/vda1");
      // the label must not be shortened to the basename "vda1" with a file glyph chip
      expect(html).not.toMatch(/>\s*vda1\s*</);
    }
  });

  it("disambiguates actual Markdown links across prose and table cells, not hidden code or explicit links", async () => {
    const text = "See `~/项目/项目笔记.md` and /checkout/b/src/index.ts.\n\n" +
      "| File | Notes |\n| --- | --- |\n| `/tmp/other/项目笔记.md#L17` | `/tmp/My Notes/meeting notes.md:22` |\n\n" +
      "[Unchanged /checkout/a/src/index.ts](https://example.com/docs)\n\n`cat /checkout/a/src/index.ts`\n\n```\n/checkout/a/src/index.ts\n```";
    askPaths("mac", "/repo", [...textPaths(text), "/checkout/a/src/index.ts"]);
    await settle();
    const html = renderToStaticMarkup(<Markdown text={text} mid="mac" cwd="/repo" />);
    expect(html).toContain("<table>");
    const linkedCode = [...rendered(html).querySelectorAll("a code")];
    expect(linkedCode.map((code) => code.textContent)).toEqual(["项目/项目笔记.md", "other/项目笔记.md#L17", "meeting notes.md:22"]);
    expect(html).toContain('aria-label="/tmp/My Notes/meeting notes.md:22"');
    expect(linkLabels(html)).toEqual(["项目/项目笔记.md", "index.ts", "other/项目笔记.md#L17", "meeting notes.md:22", "Unchanged /checkout/a/src/index.ts"]);
    expect(html).toContain(">cat /checkout/a/src/index.ts</code>");
    expect(html).toContain("<pre><code>/checkout/a/src/index.ts\n</code></pre>");
  });

  it("keeps verified command-option values intact and out of the filename comparison", async () => {
    const text = "See src/a.ts. Options: --file=/tmp/other/a.ts --output /tmp/output/result.log";
    askPaths("mac", "/repo", textPaths(text));
    await settle();
    for (const html of [
      renderToStaticMarkup(<PathText text={text} mid="mac" cwd="/repo" />),
      renderToStaticMarkup(<Markdown text={text} mid="mac" cwd="/repo" />),
    ]) {
      expect(linkLabels(html)).toEqual(["a.ts", "/tmp/other/a.ts", "/tmp/output/result.log"]);
      expect(html).toContain("--file=<a ");
    }
  });

  it("shortens verified citations in prose and tables while keeping ranges and punctuation", async () => {
    const path = "/checkout/a/src/index.ts";
    const citation = `${path}:10-20,30-40`;
    const text = `See \`${citation}\` and (\`src/a.ts:12-14\`).\n\n| Source | Result |\n| --- | --- |\n| \`（${citation}）\`<br>\`readExample\` | \`${citation})\` |`;
    askPaths("mac", "/repo", textPaths(text));
    await settle();

    const host = rendered(renderToStaticMarkup(<Markdown text={text} mid="mac" cwd="/repo" />));
    const links = [...host.querySelectorAll("a.path-link")];
    expect(links.map((a) => [a.textContent, a.getAttribute("aria-label")])).toEqual([
      ["index.ts:10-20,30-40", citation],
      ["a.ts:12-14", "src/a.ts:12-14"],
      ["index.ts:10-20,30-40", citation],
      ["index.ts:10-20,30-40", citation],
    ]);
    for (const a of links) {
      expect(a.querySelector("code .path-link-glyph")).not.toBeNull();
      expect(a.querySelector("code")?.hasAttribute("data-copy-code")).toBe(false);
    }
    expect(links[1].nextSibling?.textContent).toBe(").");
    expect(links[2].previousSibling?.textContent).toBe("（");
    expect(links[2].nextSibling?.textContent).toBe("）");
    expect(links[3].nextSibling?.textContent).toBe(")");
    expect(host.querySelector("td > code[data-copy-code]")?.textContent).toBe("readExample");
  });

  it("opens authored code links at the first cited line with the verified file glyph", async () => {
    const path = "/checkout/a/src/index.ts";
    const text = `[\`${path}:10-20,30-40\`](${path}:10-20,30-40)`;
    askPaths("mac", "/repo", textPaths(text));
    await settle();
    const host = document.createElement("div");
    const root = createRoot(host);
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    try {
      act(() => root.render(<Markdown text={text} mid="mac" cwd="/repo" />));
      const link = host.querySelector<HTMLAnchorElement>("a.path-link")!;
      expect(link.textContent).toBe(`${path}:10-20,30-40`);
      expect(link.querySelector(".path-link-glyph")).not.toBeNull();
      expect(link.querySelector("code wbr")).not.toBeNull();
      act(() => link.click());
      expect(getPanel()).toMatchObject({ kind: "file", path, line: 10 });
    } finally {
      act(() => root.unmount());
      vi.unstubAllGlobals();
      closePanel();
    }
  });

  it("preserves the original Windows path and line on a verified code-span link", async () => {
    const path = String.raw`C:\Work Tree\source\index.ts`;
    const text = "Open `" + path + "#L12-L20`";
    askPaths("win", "", textPaths(text));
    await settle();
    for (const html of [renderToStaticMarkup(<PathText text={text} mid="win" />), renderToStaticMarkup(<Markdown text={text} mid="win" />)]) {
      expect(html).toContain(`title="${path}#L12-L20"`);
      expect(html).toContain(`aria-label="${path}#L12-L20"`);
      expect(linkLabels(html)).toEqual(["index.ts#L12-L20"]);
    }
  });
  it("links exact code filenames with final dots in Markdown and plain message text", async () => {
    const text = "See `/tmp/report.:12` and `~/notes/result..`";
    askPaths("mac", "/repo", textPaths(text));
    await settle();
    expect(textPaths(text)).toEqual(["/tmp/report.", "~/notes/result.."]);
    const html = renderToStaticMarkup(<Markdown text={text} mid="mac" cwd="/repo" />);
    expect(html).toContain('href="/dl/mac?path=%2Ftmp%2Freport."');
    expect([...rendered(html).querySelectorAll("a code")].map((code) => code.textContent)).toEqual(["report.:12", "result.."]);
    const plain = renderToStaticMarkup(<PathText text={text} mid="mac" cwd="/repo" />);
    expect(linkLabels(plain)).toEqual(["report.:12", "result.."]);
  });

  it("does not link a shortened filename when the exact code path is missing", async () => {
    const text = "See `/tmp/missing.`";
    askPaths("mac", "/repo", textPaths(text));
    await settle();
    expect(textPaths(text)).toEqual(["/tmp/missing."]);
    expect(renderToStaticMarkup(<PathText text={text} mid="mac" cwd="/repo" />)).not.toContain("<a ");
    expect(renderToStaticMarkup(<Markdown text={text} mid="mac" cwd="/repo" />)).not.toContain("<a ");
  });

  it("keeps genuine inner-path fallbacks in a multi-path code span", async () => {
    const text = "`src/a.ts 和 ~/notes/`";
    askPaths("mac", "/repo", textPaths(text));
    await settle();
    const html = renderToStaticMarkup(<PathText text={text} mid="mac" cwd="/repo" />);
    expect(linkLabels(html)).toEqual(["a.ts", "~/notes/"]);
  });

  it("links in a user's message only the paths that are there", async () => {
    const text = "读 /tmp/persona-tasks/1664-lark-test.md 并完整执行这个任务，别动 /tmp/other/x.md";
    askPaths("mac", "/repo", ["/tmp/persona-tasks/1664-lark-test.md", "/tmp/other/x.md"]);
    await settle();
    const html = renderToStaticMarkup(<PathText text={text} mid="mac" cwd="/repo" />);
    expect(html).toContain('class="path-link"');
    expect(linkLabels(html)).toEqual(["1664-lark-test.md"]);
    expect(html).toContain("别动 /tmp/other/x.md");
    expect(html.match(/<a /g)).toHaveLength(1);
  });

  it("is plain text until the machine answers, and without a machine", () => {
    expect(renderToStaticMarkup(<PathText text="读 /tmp/a/b.md" mid="mac" />)).toBe("读 /tmp/a/b.md");
    expect(renderToStaticMarkup(<PathText text="读 /tmp/a/b.md" />)).toBe("读 /tmp/a/b.md");
  });

  it("links an answer's paths in text and code spans, with the line, and leaves code blocks alone", async () => {
    const md = "改了 `src/a.ts:12`，见 src/a.ts:40 和 ~/notes/。\n\n```\ncat src/a.ts\n```\n\n[链接](https://example.com/src/a.ts)";
    askPaths("mac", "/repo", ["src/a.ts", "~/notes/"]);
    await settle();
    const html = renderToStaticMarkup(<Markdown text={md} mid="mac" cwd="/repo" />);
    const host = rendered(html);
    const links = [...host.querySelectorAll("a.path-link")];
    expect(links.map((link) => [link.getAttribute("title"), link.textContent])).toEqual([
      ["src/a.ts:12", "a.ts:12"], ["src/a.ts:40", "a.ts:40"], ["~/notes/", "~/notes/"],
    ]);
    expect(links[0].getAttribute("href")).toBe("/dl/mac?path=%2Frepo%2Fsrc%2Fa.ts");
    expect(links[0].querySelector("code")?.textContent).toBe("a.ts:12");
    expect(links[0].querySelector("code .path-link-start > svg.path-link-glyph")).not.toBeNull();
    expect(html).toContain("<pre><code>cat src/a.ts\n</code></pre>");
    expect(html.match(/<a /g)).toHaveLength(4); // the three paths and the link
    // without a machine (a file's own Markdown), nothing is asked or linked
    expect(renderToStaticMarkup(<Markdown text="见 src/a.ts:40" />)).not.toContain("<a ");
  });

  it("adds a decorative glyph to verified files and directories with their original link labels", async () => {
    const text = "Open /tmp/gallery/photo.png and /tmp/gallery/archive.png.";
    askPaths("mac", "/repo", textPaths(text));
    await settle();
    for (const markup of [
      renderToStaticMarkup(<PathText text={text} mid="mac" cwd="/repo" />),
      renderToStaticMarkup(<Markdown text={text} mid="mac" cwd="/repo" />),
    ]) {
      const host = rendered(markup);
      const links = [...host.querySelectorAll("a.path-link")];
      expect(links.map((link) => link.textContent)).toEqual(["photo.png", "/tmp/gallery/archive.png"]);
      const icons = links.map((link) => link.querySelector(".path-link-start > svg.path-link-glyph"));
      expect(icons.map((icon) => icon?.getAttribute("aria-hidden"))).toEqual(["true", "true"]);
      expect(icons.map((icon) => icon?.getAttribute("viewBox"))).toEqual(["0 0 24 24", "0 0 24 24"]);
      expect(icons[0]?.innerHTML).not.toBe(icons[1]?.innerHTML);
      expect(host.textContent).toBe("Open photo.png and /tmp/gallery/archive.png.");
    }
  });

  it("links a path whose names are not ASCII whole, and leaves the words glued to it out", async () => {
    const md = "已保存到 /home/me/report/报表_2026H2.xlsx，摘要在 ~/ドキュメント/メモ.txtにあります。";
    askPaths("mac", "/repo", textPaths(md));
    await settle();
    const host = rendered(renderToStaticMarkup(<Markdown text={md} mid="mac" cwd="/repo" />));
    const links = [...host.querySelectorAll("a")];
    expect(links.map((link) => link.textContent)).toEqual(["报表_2026H2.xlsx", "メモ.txt"]);
    expect(links[0].nextSibling?.textContent).toMatch(/^，/);
    expect(links[1].nextSibling?.textContent).toBe("にあります。");
    const bubble = renderToStaticMarkup(<PathText text={md} mid="mac" cwd="/repo" />);
    expect(linkLabels(bubble)).toEqual(["报表_2026H2.xlsx", "メモ.txt"]);
    expect(bubble.match(/<a /g)).toHaveLength(2);
  });

  it("while streaming, leaves out the word still being written", () => {
    expect(textPaths(writtenText("写到 /tmp/persona-tasks/1664-lark-test.md 了，再看 /tmp/jar"))).toEqual(["/tmp/persona-tasks/1664-lark-test.md"]);
    expect(writtenText("/tmp/jar")).toBe("");
    expect(writtenText("a /tmp/x/y.md\n")).toBe("a /tmp/x/y.md");
  });

  it("uses the sandboxed tab for verified HTML paths in Markdown and plain text", async () => {
    const text = "Report: `/tmp/reports/daily.html`";
    askPaths("mac", "/repo", textPaths(text));
    await settle();

    for (const html of [
      renderToStaticMarkup(<Markdown text={text} mid="mac" cwd="/repo" />),
      renderToStaticMarkup(<PathText text={text} mid="mac" cwd="/repo" />),
    ]) {
      const link = rendered(html).querySelector("a");
      expect(link?.getAttribute("href")).toBe("/machines/mac/html?path=%2Ftmp%2Freports%2Fdaily.html");
      expect(link?.target).toBe("_blank");
    }
  });

  it("lets the browser open authored HTML links and still intercepts source lines and folders", async () => {
    askPaths("mac", "/repo", ["/tmp/reports/archive.htm"]);
    await settle();

    const host = document.createElement("div");
    const root = createRoot(host);
    const text = "[Report](/tmp/reports/daily.html) [Source](/tmp/reports/daily.html#L12) [Folder](/tmp/reports/archive.htm)";
    const click = (link: HTMLAnchorElement) => {
      const event = new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 });
      act(() => { link.dispatchEvent(event); });
      return event.defaultPrevented;
    };
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    try {
      act(() => root.render(<Markdown text={text} mid="mac" cwd="/repo" />));
      const [report, source, folder] = host.querySelectorAll("a");
      expect(report.getAttribute("href")).toBe("/machines/mac/html?path=%2Ftmp%2Freports%2Fdaily.html");
      expect(click(report)).toBe(false);
      expect(getPanel()).toBeNull();
      expect(click(source)).toBe(true);
      expect(getPanel()).toMatchObject({ path: "/tmp/reports/daily.html", line: 12 });
      expect(click(folder)).toBe(true);
      expect(getPanel()).toMatchObject({ path: "/tmp/reports/archive.htm", line: undefined });
    } finally {
      act(() => root.unmount());
      vi.unstubAllGlobals();
      closePanel();
    }
  });

  it.each([String.raw`C:\workspace\src\example.cs:28`, "C:/workspace/src/example.cs:28:5"])(
    "links detected Windows reference %s only after stat and retains its line", async (path) => {
      const host = document.createElement("div");
      const root = createRoot(host);
      vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
      try {
        for (const text of [`See ${path}`, `See \`${path}\``]) {
          closePanel();
          act(() => root.render(<Markdown text={text} mid="windows-node" cwd="C:/workspace/other" />));
          await act(settle);
          const link = host.querySelector<HTMLAnchorElement>("a")!;
          expect(link).not.toBeNull();
          act(() => link.click());
          expect(getPanel()).toMatchObject({ mid: "windows-node", path: String.raw`C:\workspace\src\example.cs`, line: 28 });
        }
        const paths = api.mock.calls.flatMap(([url]) => new URL(url, "https://example.com").searchParams.get("paths")?.split("\n") ?? []);
        expect(paths).not.toContain(path);
        expect(paths).toContain(path.replace(/:28(?::5)?$/, ""));
      } finally {
        act(() => root.unmount());
        vi.unstubAllGlobals();
        closePanel();
      }
    },
  );

  it("opens a path in the file panel at its line; a modified click is the browser's", () => {
    const click = (over: Partial<React.MouseEvent> = {}) => ({ button: 0, defaultPrevented: false, preventDefault: vi.fn(), ...over }) as unknown as React.MouseEvent;
    closePanel();
    openPathRef(click({ metaKey: true }), "mac", "/repo", "src/a.ts", 12);
    openPathRef(click({ ctrlKey: true }), "mac", "/repo", "src/a.ts", 12);
    openPathRef(click({ button: 1 }), "mac", "/repo", "src/a.ts", 12);
    expect(getPanel()).toBeNull();
    const e = click();
    openPathRef(e, "mac", "/repo", "src/a.ts", 12);
    expect(e.preventDefault).toHaveBeenCalled();
    expect(getPanel()).toEqual({ kind: "file", mid: "mac", path: "/repo/src/a.ts", cwd: "/repo", line: 12 });
    openPathRef(click(), "mac", "/repo", "src/a.ts", 12, undefined, "conv-1");
    expect(getPanel()).toEqual({ kind: "file", mid: "mac", path: "/repo/src/a.ts", cwd: "/repo", line: 12, sid: "conv-1" });
    openPathRef(click(), "mac", "/repo", "~/notes/");
    expect(getPanel()).toMatchObject({ path: "~/notes", line: undefined });
    closePanel();
  });
});
