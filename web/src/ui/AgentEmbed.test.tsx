// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { setToken } from "../lib/api";
import { GSTATIC_TAILWIND_URL } from "../lib/agent-embed-doc";
import { closePanel, getPanel } from "../lib/panel";
import { resetPathPresence } from "../lib/path-presence";
import { AGENT_EMBED_SANDBOX } from "./AgentEmbed";
import { Markdown } from "./Markdown";
import { forgetMarkdown } from "./markdown-cache";

vi.mock("../lib/api", async (orig) => ({
  ...(await orig<typeof import("../lib/api")>()),
  api: async () => ({ stats: [] }),
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
(globalThis as { ResizeObserver?: unknown }).ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
};

function makeHtmlResponse(html: string, status = 200, contentType = "text/html; charset=utf-8"): Response {
  const bytes = new TextEncoder().encode(html);
  const stream = new ReadableStream<Uint8Array>({
    start(controller) {
      controller.enqueue(bytes);
      controller.close();
    },
  });
  return new Response(stream, {
    status,
    headers: {
      "Content-Type": contentType,
      "Content-Length": String(bytes.byteLength),
    },
  });
}

let host: HTMLDivElement;
let root: Root;

const settle = async () => {
  for (let i = 0; i < 6; i++) {
    await act(async () => {
      await vi.dynamicImportSettled();
      await new Promise((r) => setTimeout(r, 0));
    });
  }
};

beforeEach(async () => {
  resetPathPresence();
  forgetMarkdown();
  closePanel();
  setToken("tok-embed-test");
  await import("./AgentEmbed");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  closePanel();
  act(() => root.unmount());
  host.remove();
  resetPathPresence();
  vi.restoreAllMocks();
});

describe("Markdown <agent-embed> integration", () => {
  it("auto-fetches and renders trusted brain HTML inside an opaque-origin srcdoc iframe", async () => {
    const sampleHtml = `<!DOCTYPE html><html><head><script src="${GSTATIC_TAILWIND_URL}"></script></head><body><div id="ok">Hello</div></body></html>`;
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(makeHtmlResponse(sampleHtml));

    const md = "Summary above.\n\n<agent-embed src=\"file:///Users/alice/.gemini/antigravity/brain/conv-1/demo.html\"></agent-embed>\n\nNotes below.";
    await act(async () => {
      root.render(<Markdown text={md} mid="m1" cwd="/Users/alice/repo" />);
    });
    await settle();

    expect(fetchSpy).toHaveBeenCalledTimes(1);
    expect(String(fetchSpy.mock.calls[0]?.[0])).toContain("/api/v1/machines/m1/file/download?");
    const iframe = host.querySelector("iframe");
    expect(iframe).not.toBeNull();
    expect(iframe?.getAttribute("sandbox")).toBe(AGENT_EMBED_SANDBOX);
    expect(iframe?.getAttribute("sandbox")).not.toContain("allow-same-origin");
    const srcDoc = iframe?.getAttribute("srcdoc") ?? "";
    expect(srcDoc).toContain("default-src 'none'");
    expect(srcDoc).toContain("/agent-embed/tailwindcss.min.js");
    expect(srcDoc).not.toContain(GSTATIC_TAILWIND_URL);
    expect(srcDoc).toContain('<div id="ok">Hello</div>');
  });

  it("ignores <agent-embed> inside fenced and inline code, without mid, in outward mode, or in sharePreview", async () => {
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(makeHtmlResponse("<div>nope</div>"));

    const codeMd = [
      "Inline example: `<agent-embed src=\"file:///Users/alice/.gemini/antigravity/brain/c1/a.html\"></agent-embed>`",
      "",
      "```html",
      "<agent-embed src=\"file:///Users/alice/.gemini/antigravity/brain/c1/b.html\"></agent-embed>",
      "```",
    ].join("\n");

    await act(async () => {
      root.render(<Markdown text={codeMd} mid="m1" cwd="/Users/alice/repo" />);
    });
    await settle();
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(host.querySelector("iframe")).toBeNull();

    // Without mid: stays literal text.
    const rawMd = "<agent-embed src=\"file:///Users/alice/.gemini/antigravity/brain/c1/c.html\"></agent-embed>";
    await act(async () => {
      root.render(<Markdown text={rawMd} />);
    });
    await settle();
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(host.querySelector("iframe")).toBeNull();

    // Outward mode: never executes embeds.
    await act(async () => {
      root.render(<Markdown text={rawMd} mid="m1" outward />);
    });
    await settle();
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(host.querySelector("iframe")).toBeNull();

    // Share preview mode: never executes embeds.
    await act(async () => {
      root.render(<Markdown text={rawMd} mid="m1" sharePreview />);
    });
    await settle();
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(host.querySelector("iframe")).toBeNull();
  });

  it("gates untrusted paths behind a click-to-load placeholder until clicked", async () => {
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(makeHtmlResponse("<div>External path</div>"));
    const md = "<agent-embed src=\"file:///tmp/untrusted-widget.html\" />";

    await act(async () => {
      root.render(<Markdown text={md} mid="m1" cwd="/tmp" />);
    });
    await settle();

    expect(fetchSpy).not.toHaveBeenCalled();
    expect(host.querySelector('[data-agent-embed="gated"]')).not.toBeNull();
    const loadBtn = host.querySelector<HTMLButtonElement>("[data-agent-embed-load]");
    expect(loadBtn).not.toBeNull();

    await act(async () => {
      loadBtn?.click();
    });
    await settle();

    expect(fetchSpy).toHaveBeenCalledTimes(1);
    expect(host.querySelector("iframe")).not.toBeNull();
  });

  it("waits until streaming ends before fetching once", async () => {
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(makeHtmlResponse("<div>Done</div>"));
    const md = "<agent-embed src=\"file:///Users/alice/.gemini/antigravity/brain/c1/stream.html\"></agent-embed>";

    await act(async () => {
      root.render(<Markdown text={md} mid="m1" streaming />);
    });
    await settle();

    expect(fetchSpy).not.toHaveBeenCalled();
    expect(host.querySelector('[data-agent-embed="streaming"]')).not.toBeNull();

    await act(async () => {
      root.render(<Markdown text={md} mid="m1" streaming={false} />);
    });
    await settle();

    expect(fetchSpy).toHaveBeenCalledTimes(1);
    expect(host.querySelector("iframe")).not.toBeNull();
  });

  it("degrades to a clickable local file card on fetch failure and supports retry", async () => {
    const fetchSpy = vi
      .spyOn(globalThis, "fetch")
      .mockResolvedValueOnce(makeHtmlResponse("not found", 404, "text/plain"))
      .mockResolvedValueOnce(makeHtmlResponse("<div>Recovered</div>"));

    const md = "<agent-embed src=\"file:///Users/alice/.gemini/antigravity/brain/c1/missing.html\"></agent-embed>";
    await act(async () => {
      root.render(<Markdown text={md} mid="m1" cwd="/Users/alice" />);
    });
    await settle();

    expect(host.querySelector('[data-agent-embed="error"]')).not.toBeNull();
    const fallbackLink = host.querySelector<HTMLButtonElement>("[data-agent-embed-fallback-link]");
    expect(fallbackLink).not.toBeNull();
    await act(async () => {
      fallbackLink?.click();
    });
    expect(getPanel()).toMatchObject({
      kind: "file",
      mid: "m1",
      path: "/Users/alice/.gemini/antigravity/brain/c1/missing.html",
    });

    const retryBtn = host.querySelector<HTMLButtonElement>("[data-agent-embed-retry]");
    await act(async () => {
      retryBtn?.click();
    });
    await settle();

    expect(fetchSpy).toHaveBeenCalledTimes(2);
    expect(host.querySelector("iframe")).not.toBeNull();
  });

  it("applies clamped resize messages for the matching nonce and forwards theme updates", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(makeHtmlResponse("<div>Resizable</div>"));
    const md = "<agent-embed src=\"file:///Users/alice/.gemini/antigravity/brain/c1/resize.html\"></agent-embed>";

    await act(async () => {
      root.render(<Markdown text={md} mid="m1" />);
    });
    await settle();

    const iframe = host.querySelector("iframe")!;
    expect(iframe).not.toBeNull();
    const srcDoc = iframe.getAttribute("srcdoc") ?? "";
    const nonceMatch = /"nonce":"([^"]+)"/.exec(srcDoc);
    expect(nonceMatch?.[1]).toBeTruthy();
    const nonce = nonceMatch![1];

    const postSpy = vi.fn();
    Object.defineProperty(iframe, "contentWindow", {
      configurable: true,
      value: { postMessage: postSpy },
    });

    // Wrong nonce is ignored.
    await act(async () => {
      window.dispatchEvent(
        new MessageEvent("message", {
          source: iframe.contentWindow as Window,
          data: { __personaAgentEmbed: true, nonce: "wrong-nonce", kind: "resize", height: 500 },
        }),
      );
    });
    expect(iframe.style.height).toBe("160px");

    // Matching nonce updates height, clamped at 800px on wide viewport.
    await act(async () => {
      window.dispatchEvent(
        new MessageEvent("message", {
          source: iframe.contentWindow as Window,
          data: { __personaAgentEmbed: true, nonce, kind: "resize", height: 1200 },
        }),
      );
    });
    expect(iframe.style.height).toBe("800px");

    // Theme class toggle triggers postMessage to iframe without recreating srcdoc.
    const beforeSrcDoc = iframe.getAttribute("srcdoc");
    await act(async () => {
      document.documentElement.classList.toggle("dark", true);
      await new Promise((r) => setTimeout(r, 0));
    });
    expect(iframe.getAttribute("srcdoc")).toBe(beforeSrcDoc);
    expect(postSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        __personaAgentEmbed: true,
        nonce,
        kind: "theme",
        dark: true,
      }),
      "*",
    );
    document.documentElement.classList.remove("dark");
  });
});
